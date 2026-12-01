package utils

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	req "github.com/imroc/req/v3"
	"github.com/oneclickvirt/UnlockTests/model"
)

type probeInterception struct {
	code   string
	reason string
}

func (e *probeInterception) Error() string { return e.reason }

var (
	cloudflareChallenge = &probeInterception{"cloudflare_challenge", "Cloudflare challenge"}
	cloudflareBlock     = &probeInterception{"cloudflare_block", "Cloudflare access blocked"}
	awsWAFChallenge     = &probeInterception{"aws_waf_challenge", "AWS WAF challenge"}

	cloudflareChallengeTitle  = regexp.MustCompile(`<title\b[^>]*>\s*(?:just a moment(?:\.{3}|…)?|attention required!?\s*\|\s*cloudflare)\s*</title>`)
	cloudflareChallengeSetup  = regexp.MustCompile(`\b_cf_chl_opt\s*=`)
	cloudflareChallengeScript = regexp.MustCompile(`(?:<script\b[^>]*\bsrc\s*=\s*|\.src\s*=\s*)["']/cdn-cgi/challenge-platform/[^"']*/orchestrate/chl_page/`)
	cloudflareVerifyForm      = regexp.MustCompile(`\bid\s*=\s*["'](?:cf-browser-verification|challenge-form)["']`)
	cloudflareErrorDetails    = regexp.MustCompile(`\bid\s*=\s*["']cf-error-details["']`)
	cloudflareTextBlock       = regexp.MustCompile(
		`^(?:error code|错误代码|錯誤代碼|エラーコード|오류 코드|code d['’]erreur|fehlercode|código (?:de|do) error?|` +
			`codice di errore|код ошибки|رمز الخطأ|kode kesalahan|mã lỗi|รหัสข้อผิดพลาด|त्रुटि कोड|foutcode|hata kodu|kod błędu)` +
			`\s*[:：]\s*(?:100[6-9]|101[02]|1020)$`)
)

// CloudflareAPIChallenge recognizes the native ChatGPT clients' JSON challenge.
func CloudflareAPIChallenge(status int, body []byte) error {
	if status != http.StatusForbidden && status != http.StatusUnauthorized {
		return nil
	}
	var response struct {
		Type      string `json:"type"`
		CFDetails string `json:"cf_details"`
	}
	if json.Unmarshal(body, &response) == nil && response.Type == "dc" && response.CFDetails != "" {
		return cloudflareChallenge
	}
	return nil
}

const APIAuthenticationInfo = "API 401"

// APIAuthenticationRequired applies to successful HTTP exchanges with a known
// service API. A challenge, proxy credential request or redirected response
// does not establish that the API reached its authentication layer.
func APIAuthenticationRequired(response *req.Response, endpoint string) bool {
	if response == nil || response.Response == nil || response.StatusCode != http.StatusUnauthorized ||
		response.Header.Get("Proxy-Authenticate") != "" || response.Response.Request == nil ||
		CloudflareAPIChallenge(response.StatusCode, response.Bytes()) != nil {
		return false
	}
	target, err := url.Parse(endpoint)
	actual := response.Response.Request.URL
	return err == nil && actual != nil && actual.Scheme == target.Scheme &&
		strings.EqualFold(actual.Host, target.Host) && actual.EscapedPath() == target.EscapedPath()
}

// ProbeInterceptionCode identifies a challenge or denial from an intermediary.
func ProbeInterceptionCode(err error) string {
	var blocked *probeInterception
	if errors.As(err, &blocked) {
		return blocked.code
	}
	return ""
}

// ResolveProbeFallback chooses a verified alternate outcome. If both probes
// are inconclusive, retain the challenge details from either response.
func ResolveProbeFallback(primary, alternate model.Result) model.Result {
	switch alternate.Status {
	case model.StatusYes, model.StatusNo, model.StatusRestricted:
		if alternate.Err == nil {
			return alternate
		}
	}
	if ProbeInterceptionCode(primary.Err) == "" && ProbeInterceptionCode(alternate.Err) != "" {
		return alternate
	}
	return primary
}

func interceptedProbeResult(result model.Result) (model.Result, bool) {
	var blocked *probeInterception
	if !errors.As(result.Err, &blocked) {
		return result, false
	}
	result.Status = model.StatusErr
	if result.Info != blocked.reason && !strings.HasPrefix(result.Info, blocked.reason+" / ") {
		result.Info = blocked.reason
	}
	return result, true
}

func rejectProbeInterception(_ *req.Client, response *req.Response) error {
	if response.Response == nil {
		return nil
	}
	if strings.EqualFold(strings.TrimSpace(response.Header.Get("Cf-Mitigated")), "challenge") {
		return cloudflareChallenge
	}
	switch strings.ToLower(strings.TrimSpace(response.Header.Get("X-Amzn-Waf-Action"))) {
	case "challenge", "captcha":
		return awsWAFChallenge
	}

	body := response.Bytes()
	if len(body) == 0 {
		return nil
	}
	const maxInspectionBytes = 96 << 10
	body = bytes.TrimSpace(bytes.TrimPrefix(body[:min(len(body), maxInspectionBytes)], []byte("\xef\xbb\xbf")))
	cloudflareEdge := strings.EqualFold(response.Header.Get("Server"), "cloudflare") ||
		response.Header.Get("Cf-Ray") != ""
	if !bytes.HasPrefix(body, []byte("<")) {
		if cloudflareEdge && response.StatusCode == http.StatusForbidden && cloudflareTextBlock.Match(bytes.ToLower(body)) {
			return cloudflareBlock
		}
		return nil
	}

	// Use Cloudflare's own page markup independently of the displayed
	// language. Ordinary pages can load JS detection or Turnstile too.
	body = bytes.ToLower(body)
	challengePath := bytes.Contains(body, []byte("/cdn-cgi/challenge-platform/"))
	challengeTitle := cloudflareChallengeTitle.Match(body)
	if cloudflareChallengeScript.Match(body) ||
		(challengePath && cloudflareChallengeSetup.Match(body)) ||
		(cloudflareVerifyForm.Match(body) && (challengeTitle ||
			bytes.Contains(body, []byte("/cdn-cgi/l/chk_jschl")) ||
			bytes.Contains(body, []byte("/cdn-cgi/l/chk_captcha")) ||
			(challengePath && cloudflareEdge))) {
		return cloudflareChallenge
	}
	if response.StatusCode == http.StatusForbidden && cloudflareErrorDetails.Match(body) &&
		(cloudflareEdge || bytes.Contains(body, []byte("cf-wrapper")) ||
			bytes.Contains(body, []byte("cloudflare ray id"))) &&
		(bytes.Contains(body, []byte("cf-error-code")) ||
			bytes.Contains(body, []byte("sorry, you have been blocked")) ||
			challengeTitle) {
		return cloudflareBlock
	}
	return nil
}
