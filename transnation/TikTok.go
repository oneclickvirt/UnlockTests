package transnation

import (
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strings"

	"github.com/oneclickvirt/UnlockTests/model"
	"github.com/oneclickvirt/UnlockTests/utils"
)

var tiktokAppData = regexp.MustCompile(`(?is)<script\b[^>]*\s+id\s*=\s*["']__UNIVERSAL_DATA_FOR_REHYDRATION__["'][^>]*>(.*?)</script\s*>`)

func TikTok(c *http.Client) model.Result {
	if c == nil {
		return model.Result{Name: "TikTok"}
	}
	result := checkTikTok(c, "https://www.tiktok.com/explore")
	if result.Status == model.StatusUnexpected {
		return checkTikTok(c, "https://www.tiktok.com/")
	}
	return result
}

func checkTikTok(c *http.Client, endpoint string) model.Result {
	const name = "TikTok"
	const hostname = "tiktok.com"
	resp, err := utils.Req(c).R().Get(endpoint)
	if err != nil {
		return utils.HandleNetworkError(c, hostname, err, name)
	}
	defer resp.Body.Close()

	if final := resp.Response.Request; final != nil && final.URL != nil &&
		final.URL.Hostname() == "www.tiktok.com" && strings.TrimRight(final.URL.Path, "/") == "/hk/notfound" {
		return model.Result{Name: name, Status: model.StatusNo, Region: "hk"}
	}
	switch resp.StatusCode {
	case http.StatusTooManyRequests:
		return model.Result{Name: name, Status: model.StatusRateLimited, Info: "HTTP 429"}
	case http.StatusUnavailableForLegalReasons:
		return model.Result{Name: name, Status: model.StatusNo}
	case http.StatusOK:
		if region := parseTikTokRegion(resp.Bytes()); region != "" {
			result1, result2, result3 := utils.CheckDNS(hostname)
			return model.Result{Name: name, Status: model.StatusYes, Region: region,
				UnlockType: utils.GetUnlockType(result1, result2, result3)}
		}
		return model.Result{Name: name, Status: model.StatusUnexpected, Info: "TikTok app region missing"}
	default:
		return model.Result{Name: name, Status: model.StatusUnexpected, Info: fmt.Sprintf("HTTP %d", resp.StatusCode)}
	}
}

func parseTikTokRegion(body []byte) string {
	match := tiktokAppData.FindSubmatch(body)
	if len(match) < 2 {
		return ""
	}
	var bootstrap struct {
		Scope struct {
			AppContext struct {
				Region string `json:"region"`
			} `json:"webapp.app-context"`
		} `json:"__DEFAULT_SCOPE__"`
	}
	if json.Unmarshal(match[1], &bootstrap) != nil {
		return ""
	}
	return parseCountryCode(bootstrap.Scope.AppContext.Region)
}
