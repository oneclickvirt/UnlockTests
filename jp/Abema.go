package jp

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	req "github.com/imroc/req/v3"
	"github.com/oneclickvirt/UnlockTests/model"
	"github.com/oneclickvirt/UnlockTests/utils"
)

// Abema
// api.abema.io 仅 ipv4 且 get 请求
func Abema(c *http.Client) model.Result {
	const hostname = "abema.io"
	result := checkAbema(c, "https://api.abema.io/v1/ip/check")
	if result.Status == model.StatusYes {
		result1, result2, result3 := utils.CheckDNS(hostname)
		result.UnlockType = utils.GetUnlockType(result1, result2, result3)
	}
	return result
}

func checkAbema(c *http.Client, endpoint string) model.Result {
	const name = "Abema.TV"
	if c == nil {
		return model.Result{Name: name}
	}
	client := utils.ReqDefault(c)
	result := checkAbemaDevice(c, client, endpoint, "android", model.UA_Dalvik)
	if utils.ProbeInterceptionCode(result.Err) == "" {
		return result
	}
	timeout := 4 * time.Second
	if c.Timeout > 0 {
		timeout = min(timeout, c.Timeout)
	}
	client.SetTimeout(timeout)
	for _, device := range []string{"ios", "pc"} {
		alternate := checkAbemaDevice(c, client, endpoint, device, "")
		result = utils.ResolveProbeFallback(result, alternate)
		if utils.ProbeInterceptionCode(result.Err) == "" {
			break
		}
	}
	return result
}

func checkAbemaDevice(c *http.Client, client *req.Client, endpoint, device, agent string) model.Result {
	const name = "Abema.TV"
	request := client.R().SetQueryParam("device", device)
	if agent != "" {
		request.SetHeader("User-Agent", agent)
	}
	resp, err := request.Get(endpoint)
	if err != nil {
		return utils.HandleNetworkError(c, "", err, name)
	}
	defer resp.Body.Close()
	result := classifyAbemaIPCheck(resp.StatusCode, resp.Bytes())
	if result.Status == model.StatusUnexpected && utils.APIAuthenticationRequired(resp, endpoint) {
		return model.Result{Name: name, Status: model.StatusYes, Info: utils.APIAuthenticationInfo}
	}
	return result
}

func classifyAbemaIPCheck(status int, body []byte) model.Result {
	const name = "Abema.TV"
	var abemaRes struct {
		Message        string `json:"message"`
		IsoCountryCode string `json:"isoCountryCode"`
	}
	err := json.Unmarshal(body, &abemaRes)
	if err == nil {
		switch abemaRes.Message {
		case "blocked_location":
			return model.Result{Name: name, Status: model.StatusNo, Info: "Region unavailable"}
		case "anonymous_ip":
			return model.Result{Name: name, Status: model.StatusNo, Info: "Anonymous IP"}
		}
	}
	switch status {
	case http.StatusTooManyRequests:
		return model.Result{Name: name, Status: model.StatusRateLimited, Info: "HTTP 429"}
	case http.StatusForbidden:
		return model.Result{Name: name, Status: model.StatusBanned}
	case http.StatusOK:
		country := strings.ToUpper(strings.TrimSpace(abemaRes.IsoCountryCode))
		if country == "JP" {
			return model.Result{Name: name, Status: model.StatusYes, Region: country}
		}
		if len(country) == 2 && country != "XX" &&
			country[0] >= 'A' && country[0] <= 'Z' && country[1] >= 'A' && country[1] <= 'Z' {
			return model.Result{Name: name, Status: model.StatusYes, Info: "Oversea Only"}
		}
	}
	return model.Result{Name: name, Status: model.StatusUnexpected, Info: fmt.Sprintf("IP check HTTP %d", status)}
}
