package transnation

import (
	"fmt"
	"net/http"
	"strings"

	req "github.com/imroc/req/v3"
	"github.com/oneclickvirt/UnlockTests/model"
	"github.com/oneclickvirt/UnlockTests/utils"
)

const metaVerificationInfo = "Meta verification"

func MetaAI(c *http.Client) model.Result {
	const name = "MetaAI"
	const hostname = "www.meta.ai"
	if c == nil {
		return model.Result{Name: name}
	}
	webURL := "https://" + hostname + "/"
	result, _ := checkMetaAIEntry(c, utils.Req(c), webURL, false)
	if result.Info == metaVerificationInfo || utils.ProbeInterceptionCode(result.Err) != "" || result.Status == model.StatusUnexpected {
		alternate, status := checkMetaAIEntry(c, aiFallbackClient(c), webURL+"ajax", true)
		result = utils.ResolveProbeFallback(result, alternate)
		if result.Status != model.StatusYes && result.Status != model.StatusNo {
			result = noteAPIFailure(result, status)
		}
	}
	if result.Status == model.StatusYes {
		result1, result2, result3 := utils.CheckDNS(hostname)
		result.UnlockType = utils.GetUnlockType(result1, result2, result3)
	}
	return result
}

func checkMetaAIEntry(c *http.Client, client *req.Client, endpoint string, api bool) (model.Result, int) {
	resp, err := client.R().SetHeader("Accept-Language", "en-US,en;q=0.9").Get(endpoint)
	status := 0
	if resp != nil && resp.Response != nil {
		status = resp.StatusCode
		if resp.Body != nil {
			defer resp.Body.Close()
		}
	}
	if err != nil {
		return utils.HandleNetworkError(c, "", err, "MetaAI"), status
	}
	result := classifyMetaAIResponse(status, resp.String())
	if api && result.Status == model.StatusUnexpected && utils.APIAuthenticationRequired(resp, endpoint) {
		return model.Result{Name: result.Name, Status: model.StatusYes}, status
	}
	return result, status
}

func classifyMetaAIResponse(status int, body string) model.Result {
	const name = "MetaAI"
	switch {
	case strings.Contains(body, "__rd_verify_") && strings.Contains(body, "executeChallenge"):
		return model.Result{Name: name, Status: model.StatusErr, Info: metaVerificationInfo}
	case status == http.StatusTooManyRequests || strings.Contains(body, "AbraRateLimitedErrorRoot"):
		return model.Result{Name: name, Status: model.StatusRateLimited}
	case status == http.StatusUnavailableForLegalReasons || strings.Contains(body, "GeoBlockedErrorRoot"):
		return model.Result{Name: name, Status: model.StatusNo, Info: "Region unavailable"}
	case status == http.StatusOK &&
		(strings.Contains(body, "AbraHomeRoot.react") ||
			strings.Contains(body, "AbraHomeRootConversationQuery") ||
			strings.Contains(body, "KadabraRootContainer")):
		return model.Result{Name: name, Status: model.StatusYes}
	case status != http.StatusOK:
		return model.Result{Name: name, Status: model.StatusUnexpected, Info: fmt.Sprintf("HTTP %d", status)}
	default:
		return model.Result{Name: name, Status: model.StatusUnexpected, Info: "Entry unverified"}
	}
}
