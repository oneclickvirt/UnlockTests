package jp

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/oneclickvirt/UnlockTests/model"
	"github.com/oneclickvirt/UnlockTests/utils"
)

// DMMTV
// api.beacon.dmm.com 双栈 且 post 请求
func DMMTV(c *http.Client) model.Result {
	name := "DMM TV"
	hostname := "dmm.com"
	if c == nil {
		return model.Result{Name: name}
	}
	const apiURL = "https://api.beacon.dmm.com/v1/streaming/start"
	resp, body, err := utils.PostJson(c, apiURL,
		`{"player_name":"dmmtv_browser","player_version":"0.0.0","content_type_detail":"VOD_SVOD","content_id":"11uvjcm4fw2wdu7drtd1epnvz","purchase_product_id":null}`,
		map[string]string{"User-Agent": model.UA_Browser},
	)
	if err != nil {
		return utils.HandleNetworkError(c, hostname, err, name)
	}
	defer resp.Body.Close()
	var res struct {
		IsBkocked   bool   `json:"is_blocked"`
		BlockStatus string `json:"block_status"`
	}
	parseErr := json.Unmarshal([]byte(body), &res)
	if resp.StatusCode == http.StatusForbidden || res.IsBkocked || (parseErr != nil && strings.Contains(body, "FOREIGN")) {
		return model.Result{Name: name, Status: model.StatusNo}
	}
	if utils.APIAuthenticationRequired(resp, apiURL) {
		return model.Result{Name: name, Status: model.StatusYes, Info: utils.APIAuthenticationInfo}
	}
	if resp.StatusCode == http.StatusUnauthorized {
		return model.Result{Name: name, Status: model.StatusUnexpected, Info: "HTTP 401"}
	}
	if parseErr != nil {
		if strings.Contains(body, "UNAUTHORIZED") {
			result1, result2, result3 := utils.CheckDNS(hostname)
			unlockType := utils.GetUnlockType(result1, result2, result3)
			return model.Result{Name: name, Status: model.StatusYes, UnlockType: unlockType}
		}
		return model.Result{Name: name, Status: model.StatusErr, Err: parseErr}
	}
	result1, result2, result3 := utils.CheckDNS(hostname)
	unlockType := utils.GetUnlockType(result1, result2, result3)
	return model.Result{Name: name, Status: model.StatusYes, UnlockType: unlockType}
}
