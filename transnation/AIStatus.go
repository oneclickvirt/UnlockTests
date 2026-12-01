package transnation

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	req "github.com/imroc/req/v3"
	"github.com/oneclickvirt/UnlockTests/model"
	"github.com/oneclickvirt/UnlockTests/utils"
)

type aiStatusProbe struct {
	name       string
	hostname   string
	url        string
	noRedirect bool
	okCodes    map[int]bool
	noCodes    map[int]bool
}

type aiRegionalProbe struct {
	name                string
	hostname            string
	url                 string
	traceURL            string
	noRedirect          bool
	okCodes             map[int]bool
	noCodes             map[int]bool
	bannedCodes         map[int]bool
	forbiddenCodes      map[int]bool
	supportCountries    []string
	restrictedCountries []string
	wafKeywords         []string
	acceptedBody        func(string) bool
	regionDeniedPath    string
	regionDeniedHost    string
	modelCatalog        modelCatalogProbe
}

type modelCatalogProbe struct {
	url     string
	version string // Anthropic API version if required
}

var aiGlobalRestrictedCountries = []string{"cn", "ru", "ir", "kp", "cu", "sy"}

var mistralAIRestrictedCountries = []string{"ru", "by", "kp", "ir", "sy", "cu", "cn", "tm"}

func checkAIStatus(c *http.Client, probe aiStatusProbe) model.Result {
	if c == nil {
		return model.Result{Name: probe.name}
	}
	client := utils.Req(c)
	if probe.noRedirect {
		client.SetRedirectPolicy(req.NoRedirectPolicy())
	}
	resp, err := client.R().Get(probe.url)
	if err != nil {
		return utils.HandleNetworkError(c, probe.hostname, err, probe.name)
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusTooManyRequests:
		return model.Result{Name: probe.name, Status: model.StatusRateLimited, Info: "HTTP 429"}
	case probe.okCodes[resp.StatusCode]:
		return model.Result{Name: probe.name, Status: model.StatusYes}
	case probe.noCodes[resp.StatusCode]:
		return model.Result{Name: probe.name, Status: model.StatusNo}
	default:
		return model.Result{
			Name:   probe.name,
			Status: model.StatusUnexpected,
			Err:    fmt.Errorf("unexpected status code: %d", resp.StatusCode),
		}
	}
}

func checkAIRegionalStatus(c *http.Client, probe aiRegionalProbe) model.Result {
	if c == nil {
		return model.Result{Name: probe.name}
	}
	client := utils.Req(c)
	if probe.noRedirect {
		client.SetRedirectPolicy(req.NoRedirectPolicy())
	}
	resp, err := client.R().
		SetHeader("User-Agent", model.UA_Browser).
		Get(probe.url)
	if err != nil {
		result := utils.HandleNetworkError(c, probe.hostname, err, probe.name)
		if utils.ProbeInterceptionCode(err) != "" {
			result = addModelAPIEvidence(context.Background(), c, result, probe.modelCatalog)
			result.Region, _ = cloudflareTraceLocation(c, probe.hostname, probe.traceURL)
		}
		return result
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusTooManyRequests {
		loc, _ := cloudflareTraceLocation(c, probe.hostname, probe.traceURL)
		return model.Result{Name: probe.name, Status: model.StatusRateLimited, Region: loc, Info: "HTTP 429"}
	}
	if isAIRegionDenialRedirect(resp.StatusCode, resp.Header.Get("Location"), probe) {
		loc, _ := cloudflareTraceLocation(c, probe.hostname, probe.traceURL)
		return model.Result{Name: probe.name, Status: model.StatusNo, Region: loc, Info: "Region unavailable"}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return utils.HandleNetworkError(c, probe.hostname, err, probe.name)
	}
	bodyText := strings.ToLower(string(body))
	// A 403 can mean either an actual WAF block or a provider's normal
	// regional restriction. Resolve the trace region first for probes that
	// explicitly classify forbidden responses; otherwise a Cloudflare page
	// would incorrectly turn restricted countries into Banned.
	switch {
	case probe.forbiddenCodes[resp.StatusCode]:
		return aiForbiddenRegionResult(c, probe)
	case probe.bannedCodes[resp.StatusCode]:
		loc, ok := cloudflareTraceLocation(c, probe.hostname, probe.traceURL)
		if ok {
			return model.Result{Name: probe.name, Status: model.StatusBanned, Region: loc}
		}
		return model.Result{Name: probe.name, Status: model.StatusBanned}
	case probe.noCodes[resp.StatusCode]:
		loc, ok := cloudflareTraceLocation(c, probe.hostname, probe.traceURL)
		if ok {
			return model.Result{Name: probe.name, Status: model.StatusNo, Region: loc}
		}
		return model.Result{Name: probe.name, Status: model.StatusNo}
	case probe.okCodes[resp.StatusCode]:
		if aiWAFBody(bodyText, probe.wafKeywords) {
			return model.Result{Name: probe.name, Status: model.StatusBanned, Info: "WAF"}
		}
		if probe.acceptedBody != nil && !probe.acceptedBody(bodyText) {
			return model.Result{Name: probe.name, Status: model.StatusUnexpected, Info: "Entry unverified"}
		}
		loc, ok := cloudflareTraceLocation(c, probe.hostname, probe.traceURL)
		if !ok {
			return model.Result{Name: probe.name, Status: model.StatusYes}
		}
		return aiRegionResult(probe.name, probe.hostname, loc, probe.supportCountries, probe.restrictedCountries)
	default:
		if aiWAFBody(bodyText, probe.wafKeywords) {
			return model.Result{Name: probe.name, Status: model.StatusBanned, Info: "WAF"}
		}
		return model.Result{
			Name:   probe.name,
			Status: model.StatusUnexpected,
			Info:   fmt.Sprintf("HTTP %d", resp.StatusCode),
		}
	}
}

func aiFallbackClient(c *http.Client) *req.Client {
	timeout := 4 * time.Second
	if c.Timeout > 0 {
		timeout = min(timeout, c.Timeout)
	}
	return utils.ReqDefault(c).SetTimeout(timeout).
		SetRedirectPolicy(req.NoRedirectPolicy()).
		SetMaxResponseSize(2 << 20)
}

func addModelAPIEvidence(ctx context.Context, c *http.Client, result model.Result, probe modelCatalogProbe) model.Result {
	if probe.url == "" || utils.ProbeInterceptionCode(result.Err) == "" {
		return result
	}
	request := aiFallbackClient(c).R().SetContext(ctx).SetHeader("Accept", "application/json")
	if probe.version != "" {
		request.SetHeader("anthropic-version", probe.version)
	}
	resp, err := request.Get(probe.url)
	if resp == nil || resp.Response == nil {
		return result
	}
	if resp.Body != nil {
		defer resp.Body.Close()
	}

	if err == nil && utils.APIAuthenticationRequired(resp, probe.url) {
		return model.Result{Name: result.Name, Status: model.StatusYes}
	}
	if err == nil && resp.StatusCode == http.StatusOK {
		var catalog struct {
			Data []struct {
				ID     string `json:"id"`
				Object string `json:"object"`
				Type   string `json:"type"`
			} `json:"data"`
		}
		if json.Unmarshal(resp.Bytes(), &catalog) == nil {
			for _, entry := range catalog.Data {
				if strings.TrimSpace(entry.ID) != "" && (entry.Object == "model" || entry.Type == "model") {
					return model.Result{Name: result.Name, Status: model.StatusYes}
				}
			}
		}
	}
	return noteAPIFailure(result, resp.StatusCode)
}

func noteAPIFailure(result model.Result, status int) model.Result {
	if status == 0 || status == http.StatusUnauthorized {
		return result
	}
	if result.Info != "" {
		result.Info += " / "
	}
	result.Info += fmt.Sprintf("API %d", status)
	result.Status = model.StatusErr
	return result
}

func isAIRegionDenialRedirect(code int, location string, probe aiRegionalProbe) bool {
	if code < 300 || code >= 400 || probe.regionDeniedPath == "" {
		return false
	}
	destination, err := url.Parse(location)
	if err != nil || strings.TrimRight(destination.Path, "/") != probe.regionDeniedPath {
		return false
	}
	host := destination.Hostname()
	return host == "" || strings.EqualFold(host, probe.hostname) || strings.EqualFold(host, probe.regionDeniedHost)
}

func aiWAFBody(body string, keywords []string) bool {
	for _, keyword := range keywords {
		if strings.TrimSpace(keyword) != "" && strings.Contains(body, strings.ToLower(keyword)) {
			return true
		}
	}
	return false
}

func cloudflareTraceLocation(c *http.Client, hostname, traceURL string) (string, bool) {
	loc, _, err := cloudflareTraceLocationStatus(c, hostname, traceURL)
	return loc, err == nil
}

func cloudflareTraceLocationStatus(c *http.Client, hostname, traceURL string) (string, int, error) {
	if strings.TrimSpace(traceURL) == "" {
		traceURL = "https://" + hostname + "/cdn-cgi/trace"
	}
	client := utils.Req(c)
	timeout := 4 * time.Second
	if c.Timeout > 0 {
		timeout = min(timeout, c.Timeout)
	}
	resp, err := client.SetTimeout(timeout).SetMaxResponseSize(64<<10).R().
		SetHeader("User-Agent", model.UA_Browser).
		Get(traceURL)
	if err != nil {
		return "", 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", resp.StatusCode, fmt.Errorf("trace HTTP %d", resp.StatusCode)
	}
	loc := parseCloudflareTraceLocation(resp.String())
	if loc == "" {
		return "", resp.StatusCode, fmt.Errorf("trace country missing")
	}
	return loc, resp.StatusCode, nil
}

func parseCloudflareTraceLocation(body string) string {
	for _, line := range strings.Split(body, "\n") {
		if strings.HasPrefix(line, "loc=") {
			value := strings.TrimSpace(strings.TrimPrefix(line, "loc="))
			if strings.EqualFold(value, "t1") {
				return "t1"
			}
			if value := parseCountryCode(value); value != "" {
				return value
			}
		}
	}
	return ""
}

func parseCountryCode(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	if len(value) == 2 && value != "xx" &&
		value[0] >= 'a' && value[0] <= 'z' && value[1] >= 'a' && value[1] <= 'z' {
		return value
	}
	return ""
}

func aiRegionResult(name, hostname, loc string, supportCountries, restrictedCountries []string) model.Result {
	if loc == "t1" {
		return model.Result{Name: name, Status: model.StatusYes, Region: "tor"}
	}
	if !aiRegionAllowed(loc, supportCountries, restrictedCountries) {
		return model.Result{Name: name, Status: model.StatusNo, Region: loc}
	}
	result1, result2, result3 := utils.CheckDNS(hostname)
	unlockType := utils.GetUnlockType(result1, result2, result3)
	return model.Result{Name: name, Status: model.StatusYes, Region: loc, UnlockType: unlockType}
}

func aiForbiddenRegionResult(c *http.Client, probe aiRegionalProbe) model.Result {
	loc, ok := cloudflareTraceLocation(c, probe.hostname, probe.traceURL)
	if !ok {
		return model.Result{Name: probe.name, Status: model.StatusBanned}
	}
	if aiRegionAllowed(loc, probe.supportCountries, probe.restrictedCountries) {
		return model.Result{Name: probe.name, Status: model.StatusBanned, Region: loc}
	}
	return model.Result{Name: probe.name, Status: model.StatusNo, Region: loc}
}

func aiRegionAllowed(loc string, supportCountries, restrictedCountries []string) bool {
	loc = strings.ToLower(strings.TrimSpace(loc))
	if loc == "" {
		return false
	}
	if len(restrictedCountries) > 0 && utils.GetRegion(loc, restrictedCountries) {
		return false
	}
	return len(supportCountries) == 0 || utils.GetRegion(loc, supportCountries)
}

func defaultAIWAFKeywords() []string {
	return []string{
		"attention required",
		"cf-chl",
		"checking your browser",
		"just a moment",
		"access denied",
		"request blocked",
		"unusual traffic",
	}
}
