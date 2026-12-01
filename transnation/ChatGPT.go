package transnation

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	req "github.com/imroc/req/v3"
	"github.com/oneclickvirt/UnlockTests/model"
	"github.com/oneclickvirt/UnlockTests/utils"
)

var chatGPTTitle = regexp.MustCompile(`(?i)<title\b[^>]*>\s*ChatGPT(?:\s*:[^<]*)?\s*</title>`)

type chatGPTEndpoints struct {
	web, ios, android, policy, models, trace string
}

// OpenAI checks the web entry, with OpenAI's mobile and API endpoints as
// alternatives when the web response cannot establish availability.
func OpenAI(c *http.Client) model.Result {
	return checkChatGPT(c, chatGPTEndpoints{
		web:     "https://chatgpt.com/",
		ios:     "https://ios.chat.openai.com/",
		android: "https://android.chat.openai.com/",
		policy:  "https://api.openai.com/compliance/cookie_requirements",
		models:  "https://api.openai.com/v1/models",
		trace:   "https://chatgpt.com/cdn-cgi/trace",
	})
}

func checkChatGPT(c *http.Client, endpoints chatGPTEndpoints) model.Result {
	const hostname = "chatgpt.com"
	if c == nil {
		return model.Result{Name: "ChatGPT"}
	}
	result := checkChatGPTEntry(context.Background(), c, utils.Req(c), endpoints.web, "Web entry")
	if result.Status != model.StatusYes && result.Status != model.StatusRateLimited {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		client := aiFallbackClient(c)
		for _, mobile := range []struct{ url, label string }{
			{endpoints.ios, "iOS entry"},
			{endpoints.android, "Android entry"},
		} {
			alternate := checkChatGPTEntry(ctx, c, client, mobile.url, mobile.label)
			if alternate.Status == model.StatusYes {
				result = alternate
				break
			}
			// A device-specific denial only settles that device. Preserve a
			// challenge on the web entry until another route is verified.
			if result.Status != model.StatusNo && alternate.Status != model.StatusNo {
				result = utils.ResolveProbeFallback(result, alternate)
			}
		}
		if result.Status != model.StatusYes {
			// The compliance endpoint can return an explicit country
			// denial. Its ordinary cookie settings confirm only the policy
			// endpoint's response.
			policy := checkChatGPTEntry(ctx, c, client, endpoints.policy, "")
			if policy.Status == model.StatusNo || result.Status != model.StatusNo {
				result = utils.ResolveProbeFallback(result, policy)
			}
			result = addModelAPIEvidence(ctx, c, result, modelCatalogProbe{url: endpoints.models})
		}
	}

	switch result.Status {
	case model.StatusYes, model.StatusNo, model.StatusRateLimited, model.StatusErr:
		result.Region, _ = cloudflareTraceLocation(c, hostname, endpoints.trace)
	}
	if result.Status == model.StatusYes {
		if result.Region == "t1" {
			result.Region = "tor"
		}
		checkedEndpoint := endpoints.web
		switch result.Info {
		case "iOS entry":
			checkedEndpoint = endpoints.ios
		case "Android entry":
			checkedEndpoint = endpoints.android
		case utils.APIAuthenticationInfo:
			checkedEndpoint = endpoints.models
		}
		if checkedURL, err := url.Parse(checkedEndpoint); err == nil {
			result1, result2, result3 := utils.CheckDNS(checkedURL.Hostname())
			result.UnlockType = utils.GetUnlockType(result1, result2, result3)
		}
	}
	return result
}

func checkChatGPTEntry(ctx context.Context, c *http.Client, client *req.Client, endpoint, label string) model.Result {
	const name = "ChatGPT"
	request := client.R().SetContext(ctx)
	if label == "" {
		request.SetHeader("Accept", "application/json").
			SetHeader("Origin", "https://platform.openai.com").
			SetHeader("Referer", "https://platform.openai.com/")
	} else if label != "Web entry" {
		request.SetHeader("Accept", "application/json, text/html")
	}
	resp, err := request.Get(endpoint)
	if err != nil {
		return utils.HandleNetworkError(c, "", err, name)
	}
	defer resp.Body.Close()
	result := classifyChatGPTResponse(resp.StatusCode, resp.String())
	if label == "iOS entry" || label == "Android entry" {
		if err := utils.CloudflareAPIChallenge(resp.StatusCode, resp.Bytes()); err != nil {
			return utils.HandleNetworkError(c, "", err, name)
		}
	}
	if result.Status == model.StatusYes {
		if label == "" {
			return model.Result{Name: name, Status: model.StatusUnexpected}
		}
		result.Info = label
	}
	return result
}

func classifyChatGPTResponse(status int, body string) model.Result {
	const name = "ChatGPT"
	switch status {
	case http.StatusTooManyRequests:
		return model.Result{Name: name, Status: model.StatusRateLimited, Info: "HTTP 429"}
	case http.StatusUnavailableForLegalReasons:
		return model.Result{Name: name, Status: model.StatusNo, Info: "Region unavailable"}
	case http.StatusOK:
		if chatGPTTitle.MatchString(body) &&
			(strings.Contains(body, "__reactRouterContext") || strings.Contains(body, "https://chatgpt.com/auth/login")) {
			return model.Result{Name: name, Status: model.StatusYes, Info: "Web entry"}
		}
		return model.Result{Name: name, Status: model.StatusUnexpected, Info: "Entry unverified"}
	case http.StatusForbidden, http.StatusBadRequest:
		var response struct {
			Error struct {
				Code string `json:"code"`
			} `json:"error"`
		}
		if json.Unmarshal([]byte(body), &response) == nil &&
			(response.Error.Code == "unsupported_country" || response.Error.Code == "unsupported_country_region_territory") {
			return model.Result{Name: name, Status: model.StatusNo, Info: "Region unavailable"}
		}
	}
	return model.Result{Name: name, Status: model.StatusUnexpected, Info: fmt.Sprintf("HTTP %d", status)}
}
