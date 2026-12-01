package transnation

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"

	"github.com/oneclickvirt/UnlockTests/model"
	"github.com/oneclickvirt/UnlockTests/utils"
)

func extractRegionFromPage(body string) string {
	re1 := regexp.MustCompile(`"country"\s*:\s*"([A-Z]{2})"`)
	if matches := re1.FindStringSubmatch(body); len(matches) > 1 {
		return matches[1]
	}
	re2 := regexp.MustCompile(`"requestCountry"\s*:\s*\{\s*"id"\s*:\s*"([A-Z]{2})"`)
	if matches := re2.FindStringSubmatch(body); len(matches) > 1 {
		return matches[1]
	}
	re3 := regexp.MustCompile(`"preferredLocale"\s*:\s*\{\s*"country"\s*:\s*"([A-Z]{2})"`)
	if matches := re3.FindStringSubmatch(body); len(matches) > 1 {
		return matches[1]
	}
	re4 := regexp.MustCompile(`"geo"\s*:\s*\{[^}]*"country"\s*:\s*"([A-Z]{2})"`)
	if matches := re4.FindStringSubmatch(body); len(matches) > 1 {
		return matches[1]
	}
	re5 := regexp.MustCompile(`data-country\s*=\s*"([A-Z]{2})"`)
	if matches := re5.FindStringSubmatch(body); len(matches) > 1 {
		return matches[1]
	}
	return ""
}

// NetflixCDN
// api.fast.com 双栈 get 请求
func NetflixCDN(c *http.Client) model.Result {
	name := "Netflix CDN"
	hostname := "fast.com"
	if c == nil {
		return model.Result{Name: name}
	}
	url := "https://api.fast.com/netflix/speedtest/v2?https=true&token=YXNkZmFzZGxmbnNkYWZoYXNkZmhrYWxm&urlCount=5"
	client := utils.Req(c)
	resp, err := client.R().Get(url)
	if err != nil {
		return utils.HandleNetworkError(c, hostname, err, name)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		return model.Result{Name: name, Status: model.StatusNetworkErr, Err: fmt.Errorf("can not parse body")}
	}
	if resp.StatusCode == 403 || resp.StatusCode == 451 {
		return model.Result{Name: name, Status: model.StatusNo, Info: "IP Banned By Netflix"}
	}
	type netflixCdnTarget struct {
		Name     string `json:"name"`
		Url      string `json:"url"`
		Location struct {
			City    string `json:"city"`
			Country string `json:"country"`
		} `json:"location"`
	}
	var res struct {
		Targets []netflixCdnTarget `json:"targets"`
	}
	if err := json.Unmarshal(b, &res); err != nil {
		return model.Result{Name: name, Status: model.StatusErr, Err: err}
	}
	if len(res.Targets) > 0 && res.Targets[0].Location.Country != "" {
		result1, result2, result3 := utils.CheckDNS(hostname)
		unlockType := utils.GetUnlockType(result1, result2, result3)
		netflixResult := Netflix(c)
		if netflixResult.Status == model.StatusNo || netflixResult.Status == model.StatusBanned {
			return model.Result{
				Name: name, Status: model.StatusNo,
				Region: res.Targets[0].Location.Country,
				Info:   "Main Service Unavailable",
			}
		}
		return model.Result{
			Name: name, Status: model.StatusYes,
			Region:     res.Targets[0].Location.Country,
			UnlockType: unlockType,
		}
	}
	return model.Result{Name: name, Status: model.StatusUnexpected,
		Err: fmt.Errorf("get api.fast.com failed with code: %d", resp.StatusCode)}
}

// Netflix
// www.netflix.com 双栈 且 get 请求
func Netflix(c *http.Client) model.Result {
	return checkNetflix(c, "netflix.com",
		"https://www.netflix.com/title/70143836", // 绝命毒师
		"https://www.netflix.com/title/81280792", // 乐高
		"https://www.netflix.com/title/80018499", // Test Patterns
	)
}

func checkNetflix(c *http.Client, hostname, firstTitleURL, secondTitleURL, originalURL string) model.Result {
	const name = "Netflix"
	if c == nil {
		return model.Result{Name: name}
	}
	client1 := utils.Req(c)
	resp1, err1 := client1.R().Get(firstTitleURL)
	if err1 != nil && utils.ProbeInterceptionCode(err1) == "" {
		return utils.HandleNetworkError(c, hostname, err1, name)
	}
	if err1 == nil {
		defer resp1.Body.Close()
	}
	client2 := utils.Req(c)
	resp2, err2 := client2.R().Get(secondTitleURL)
	if err2 == nil {
		defer resp2.Body.Close()
	}
	if utils.ProbeInterceptionCode(err1) != "" || utils.ProbeInterceptionCode(err2) != "" {
		alternate, blocked := resp1, err2
		if err1 != nil {
			alternate, blocked = resp2, err1
			if err2 != nil {
				alternate = nil
			}
		}
		if alternate != nil && (alternate.StatusCode == 200 || alternate.StatusCode == 301) {
			body := alternate.String()
			if netflixHasLicensedTitle(body) {
				return netflixTitleResult(c, body, originalURL, hostname)
			}
		}
		return utils.HandleNetworkError(c, hostname, blocked, name)
	}
	if err2 != nil {
		return utils.HandleNetworkError(c, hostname, err2, name)
	}
	if resp1.StatusCode == 404 && resp2.StatusCode == 404 {
		return model.Result{Name: name, Status: model.StatusRestricted, Info: "Originals Only"}
	}
	if resp1.StatusCode == 403 && resp2.StatusCode == 403 {
		return model.Result{Name: name, Status: model.StatusBanned}
	}
	if (resp1.StatusCode == 200 || resp1.StatusCode == 301) || (resp2.StatusCode == 200 || resp2.StatusCode == 301) {
		var bodyToCheck string
		var hasOhNo1, hasOhNo2 bool
		if resp1.StatusCode == 200 || resp1.StatusCode == 301 {
			b1, err := io.ReadAll(resp1.Body)
			if err != nil {
				return model.Result{Name: name, Status: model.StatusNetworkErr, Err: fmt.Errorf("can not parse body")}
			}
			body1 := string(b1)
			hasOhNo1 = strings.Contains(body1, "Oh no!")
			if netflixHasLicensedTitle(body1) {
				bodyToCheck = body1
			}
		}
		if bodyToCheck == "" && (resp2.StatusCode == 200 || resp2.StatusCode == 301) {
			b2, err := io.ReadAll(resp2.Body)
			if err != nil {
				return model.Result{Name: name, Status: model.StatusNetworkErr, Err: fmt.Errorf("can not parse body")}
			}
			body2 := string(b2)
			hasOhNo2 = strings.Contains(body2, "Oh no!")
			if netflixHasLicensedTitle(body2) {
				bodyToCheck = body2
			}
		}
		if bodyToCheck != "" {
			return netflixTitleResult(c, bodyToCheck, originalURL, hostname)
		}
		if hasOhNo1 && hasOhNo2 {
			return model.Result{Name: name, Status: model.StatusNo}
		}
		return model.Result{Name: name, Status: model.StatusRestricted, Info: "Originals Only"}
	}
	if (resp1.StatusCode == 301 || resp1.StatusCode == 302) && (resp2.StatusCode == 301 || resp2.StatusCode == 302) {
		location1 := resp1.Header.Get("Location")
		location2 := resp2.Header.Get("Location")
		if (location1 != "" && strings.Contains(location1, "browse")) || (location2 != "" && strings.Contains(location2, "browse")) {
			return model.Result{Name: name, Status: model.StatusNo}
		}
	}
	return model.Result{Name: name, Status: model.StatusUnexpected,
		Err: fmt.Errorf("get www.netflix.com failed with code: %d %d", resp1.StatusCode, resp2.StatusCode)}
}

func netflixHasLicensedTitle(body string) bool {
	return strings.Contains(body, `property="og:video"`) ||
		strings.Contains(body, `data-uia="episodes"`) || strings.Contains(body, "playableVideo")
}

func netflixTitleResult(c *http.Client, body, originalURL, hostname string) model.Result {
	region := strings.ToLower(extractRegionFromPage(body))
	if region == "" {
		// The original title request supplies region only. A blocked
		// response here does not invalidate verified licensed content.
		if resp, err := utils.Req(c).R().Get(originalURL); err == nil {
			defer resp.Body.Close()
			if request := resp.Response.Request; request != nil && request.URL != nil &&
				request.URL.Hostname() == "www.netflix.com" && request.URL.String() != originalURL {
				language := strings.SplitN(strings.Trim(request.URL.Path, "/"), "/", 2)[0]
				region = parseCountryCode(strings.SplitN(language, "-", 2)[0])
			}
		}
		if region == "" {
			region = "unknown"
		}
	}
	result1, result2, result3 := utils.CheckDNS(hostname)
	return model.Result{Name: "Netflix", Status: model.StatusYes, Region: region,
		UnlockType: utils.GetUnlockType(result1, result2, result3)}
}
