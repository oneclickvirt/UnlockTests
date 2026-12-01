package transnation

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/oneclickvirt/UnlockTests/model"
	"github.com/oneclickvirt/UnlockTests/utils"
)

func ViuCom(c *http.Client) model.Result {
	const name = "Viu.com"
	const hostname = "www.viu.com"
	if c == nil {
		return model.Result{Name: name}
	}
	resp, err := utils.Req(c).R().Get("https://" + hostname + "/")
	if err != nil {
		return utils.HandleNetworkError(c, hostname, err, name)
	}
	defer resp.Body.Close()

	result := classifyViuResponse(resp.Response)
	if result.Status == model.StatusYes {
		result1, result2, result3 := utils.CheckDNS(hostname)
		result.UnlockType = utils.GetUnlockType(result1, result2, result3)
	}
	return result
}

func classifyViuResponse(resp *http.Response) model.Result {
	const name = "Viu.com"
	switch resp.StatusCode {
	case http.StatusTooManyRequests:
		return model.Result{Name: name, Status: model.StatusRateLimited, Info: "HTTP 429"}
	case http.StatusUnavailableForLegalReasons:
		return model.Result{Name: name, Status: model.StatusNo}
	case http.StatusOK:
		if resp.Request != nil && resp.Request.URL != nil && resp.Request.URL.Hostname() == "www.viu.com" {
			path := strings.Split(strings.Trim(resp.Request.URL.Path, "/"), "/")
			if len(path) >= 2 && path[0] == "ott" {
				if path[1] == "no-service" {
					return model.Result{Name: name, Status: model.StatusNo, Info: "Region unavailable"}
				}
				if region := parseCountryCode(path[1]); region != "" {
					return model.Result{Name: name, Status: model.StatusYes, Region: region}
				}
			}
		}
		return model.Result{Name: name, Status: model.StatusUnexpected, Info: "Unrecognized Viu destination"}
	default:
		return model.Result{Name: name, Status: model.StatusUnexpected, Info: fmt.Sprintf("HTTP %d", resp.StatusCode)}
	}
}
