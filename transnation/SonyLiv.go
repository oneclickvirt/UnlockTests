package transnation

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"

	"github.com/oneclickvirt/UnlockTests/model"
	"github.com/oneclickvirt/UnlockTests/utils"
)

var sonyLIVInitialState = regexp.MustCompile(`\bwindow\.INITIAL_STATE\s*=\s*`)

// SonyLiv
// www.sonyliv.com 双栈 且 get 请求
func SonyLiv(c *http.Client) model.Result {
	name := "SonyLiv"
	hostname := "www.sonyliv.com"
	if c == nil {
		return model.Result{Name: name}
	}
	url := "https://www.sonyliv.com/signin"
	client := utils.Req(c)
	resp1, err1 := client.R().Get(url)
	if err1 != nil {
		return model.Result{Name: name, Status: model.StatusNetworkErr, Err: err1}
	}
	defer resp1.Body.Close()
	if resp1.StatusCode == http.StatusTooManyRequests {
		return model.Result{Name: name, Status: model.StatusRateLimited, Info: "HTTP 429"}
	}
	if resp1.StatusCode == 403 {
		return model.Result{Name: name, Status: model.StatusBanned}
	}
	if resp1.StatusCode != http.StatusOK {
		return model.Result{Name: name, Status: model.StatusUnexpected, Info: fmt.Sprintf("Sign-in HTTP %d", resp1.StatusCode)}
	}
	b, err := io.ReadAll(resp1.Body)
	if err != nil {
		return utils.HandleNetworkError(c, hostname, err, name)
	}
	body1 := string(b)
	if strings.Contains(body1, "geolocation_notsupported") {
		return model.Result{Name: name, Status: model.StatusNo}
	}
	region := utils.ReParse(body1, `country_code:"([A-Z]{2})"`)
	exit := utils.GetRegion(region, model.SonyLivSupportCountry)
	if region != "" && exit {
		result1, result2, result3 := utils.CheckDNS(hostname)
		unlockType := utils.GetUnlockType(result1, result2, result3)
		return model.Result{Name: name, Status: model.StatusYes, UnlockType: unlockType, Region: strings.ToLower(region)}
	}
	jwtToken := utils.ReParse(body1, `resultObj:"([^"]+)`)
	if jwtToken == "" {
		if location := parseSonyLIVRegion(b); location != "" {
			return model.Result{Name: name, Status: model.StatusUnexpected, Region: location, Info: "Sign-in only"}
		}
		return model.Result{Name: name, Status: model.StatusErr, Err: fmt.Errorf("can not find jwtToken")}
	}
	// fmt.Println(jwtToken)
	headers2 := map[string]string{
		"accept":         "application/json, text/plain, */*",
		"referer":        "https://www.sonyliv.com/",
		"device_id":      "767cba5309634d129d8839d4f5e6dc59-1736780961139",
		"app_version":    "3.6.3",
		"security_token": jwtToken,
	}
	url2 := "https://apiv2.sonyliv.com/AGL/1.4/A/ENG/WEB/ALL/USER/ULD"
	client = utils.SetReqHeaders(client, headers2)
	resp2, err2 := client.R().Get(url2)
	if err2 != nil {
		return model.Result{Name: name, Status: model.StatusNetworkErr, Err: err2}
	}
	defer resp2.Body.Close()
	b, err = io.ReadAll(resp2.Body)
	if err != nil {
		return utils.HandleNetworkError(c, hostname, err, name)
	}
	body2 := string(b)
	// fmt.Println(body2)
	// var region string
	if body2 != "" && strings.Contains(body2, "country_code") {
		var res1 struct {
			ResultObj struct {
				CountryCode string `json:"country_code"`
			} `json:"resultObj"`
		}
		if err := json.Unmarshal([]byte(body2), &res1); err != nil {
			return model.Result{Name: name, Status: model.StatusErr, Err: err}
		}
		region = res1.ResultObj.CountryCode
		if region == "" {
			return model.Result{Name: name, Status: model.StatusErr, Err: fmt.Errorf("can not found region")}
		}
	} else {
		return model.Result{Name: name, Status: model.StatusErr, Err: fmt.Errorf("can not found region")}
	}

	headers3 := map[string]string{
		"upgrade-insecure-requests": "1",
		"accept":                    "application/json, text/plain, */*",
		"origin":                    "https://www.sonyliv.com",
		"referer":                   "https://www.sonyliv.com/",
		"device_id":                 "767cba5309634d129d8839d4f5e6dc59-1736780961139",
		"security_token":            jwtToken,
	}
	// 1000273613 1000045427
	url3 := "https://apiv2.sonyliv.com/AGL/3.8/A/ENG/WEB/" + region + "/ALL/CONTENT/VIDEOURL/VOD/1000045427/prefetch"
	client = utils.SetReqHeaders(client, headers3)
	resp3, err3 := client.R().Get(url3)
	if err3 != nil {
		return model.Result{Name: name, Status: model.StatusNetworkErr, Err: err3}
	}
	defer resp3.Body.Close()
	b, err = io.ReadAll(resp3.Body)
	if err != nil {
		return utils.HandleNetworkError(c, hostname, err, name)
	}
	body3 := string(b)
	// fmt.Println(body3)
	var res2 struct {
		ResultCode string `json:"resultCode"`
	}
	if err := json.Unmarshal([]byte(body3), &res2); err != nil {
		return model.Result{Name: name, Status: model.StatusErr, Err: err}
	}
	if res2.ResultCode == "OK" {
		result1, result2, result3 := utils.CheckDNS(hostname)
		unlockType := utils.GetUnlockType(result1, result2, result3)
		return model.Result{Name: name, Status: model.StatusYes, UnlockType: unlockType,
			Region: strings.ToLower(region)}
	}
	if res2.ResultCode == "KO" || strings.Contains(body3, "It seems you are trying to access SonyLIV via <b>VPN, Proxy</b> or a <b>Routed Service</b>.") {
		return model.Result{Name: name, Status: model.StatusNo, Info: "Proxy Detected", Region: strings.ToLower(region)}
	}
	return model.Result{Name: name, Status: model.StatusNo}
	// return model.Result{Name: name, Status: model.StatusUnexpected,
	// 	Err: fmt.Errorf("get apiv2.sonyliv.com failed with code: %d", resp3.StatusCode)}
}

func parseSonyLIVRegion(body []byte) string {
	assignment := sonyLIVInitialState.FindIndex(body)
	if assignment == nil {
		return ""
	}
	var state struct {
		Country struct {
			ResultCode string `json:"resultCode"`
			ResultObj  struct {
				CountryCode string `json:"country_code"`
			} `json:"resultObj"`
		} `json:"country"`
	}
	data := json.NewDecoder(bytes.NewReader(body[assignment[1]:]))
	if data.Decode(&state) != nil || state.Country.ResultCode != "OK" {
		return ""
	}
	return parseCountryCode(state.Country.ResultObj.CountryCode)
}
