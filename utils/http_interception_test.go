package utils

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	req "github.com/imroc/req/v3"
	"github.com/oneclickvirt/UnlockTests/model"
)

func TestProbeInterception(t *testing.T) {
	for _, tt := range []struct {
		name   string
		status int
		header http.Header
		body   string
		code   string
	}{
		{"Cloudflare header", 403, http.Header{"Cf-Mitigated": {"challenge"}}, "verifying", "cloudflare_challenge"},
		{"Cloudflare header with 200", 200, http.Header{"Cf-Mitigated": {"CHALLENGE"}}, "", "cloudflare_challenge"},
		{"Cloudflare challenge HTML", 503, nil, `<!doctype html><title>Just a moment...</title><script src="/cdn-cgi/challenge-platform/h/b/orchestrate/chl_page/v1"></script>`, "cloudflare_challenge"},
		{"Cloudflare block HTML", 403, nil, `<title>Attention Required! | Cloudflare</title><div id="cf-error-details"><h1>Sorry, you have been blocked</h1>Cloudflare Ray ID</div>`, "cloudflare_block"},
		{"Cloudflare block text", 403, http.Header{"Cf-Ray": {"fixture"}}, "error code: 1020", "cloudflare_block"},
		{"AWS challenge", 202, http.Header{"X-Amzn-Waf-Action": {"challenge"}}, "", "aws_waf_challenge"},
		{"Cloudflare CDN", 200, http.Header{"Server": {"cloudflare"}}, `<title>Real app</title><script src="/cdn-cgi/challenge-platform/scripts/jsd/main.js"></script>`, ""},
		{"Cloudflare Turnstile widget", 200, http.Header{"Server": {"cloudflare"}}, `<title>Verifica tu identidad</title><form><script src="https://challenges.cloudflare.com/turnstile/v0/api.js"></script></form>`, ""},
		{"Cloudflare path documented on normal page", 200, nil, `<title>Documentation</title><code>/cdn-cgi/challenge-platform/h/b/orchestrate/chl_page/v1</code>`, ""},
		{"Cloudflare localized 1020", 403, http.Header{"Cf-Ray": {"fixture"}}, "錯誤代碼：1020", "cloudflare_block"},
		{"Cloudflare localized legacy captcha", 403, nil, `<title>브라우저 확인</title><form id="challenge-form" action="/cdn-cgi/l/chk_captcha"></form>`, "cloudflare_challenge"},
		{"Cloudflare ordinary 403", 403, http.Header{"Cf-Ray": {"fixture"}}, `{"error":"unsupported_country"}`, ""},
		{"Cloudflare ordinary 429", 429, http.Header{"Cf-Ray": {"fixture"}}, "Too Many Requests", ""},
		{"ordinary 503", 503, nil, "Temporarily unavailable", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				for name, values := range tt.header {
					w.Header()[name] = values
				}
				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte(tt.body))
			}))
			defer server.Close()

			for _, newClient := range []func(*http.Client) *req.Client{Req, ReqDefault} {
				resp, err := newClient(server.Client()).R().Get(server.URL)
				if got := ProbeInterceptionCode(err); got != tt.code {
					t.Fatalf("got interception code %q (%v), want %q", got, err, tt.code)
				}
				if tt.code == "" {
					if err != nil || resp.StatusCode != tt.status || resp.String() != tt.body {
						t.Fatalf("ordinary response changed: %#v, %v", resp, err)
					}
					continue
				}
				wrapped := fmt.Errorf("fixture: %w", err)
				for _, got := range []model.Result{
					HandleNetworkError(server.Client(), "", wrapped, "fixture"),
					NormalizeResult(server.Client(), model.Result{Name: "fixture", Status: model.StatusNo, Err: wrapped}, ""),
				} {
					if got.Status != model.StatusErr || got.Info == "" {
						t.Fatalf("interception result = %#v, want Error with reason", got)
					}
				}
			}
		})
	}
}

func TestLocalizedInterception(t *testing.T) {
	locales := map[string]string{
		"zh-CN": "正在验证您的浏览器",
		"zh-TW": "正在驗證您的瀏覽器",
		"ja":    "ブラウザを確認しています",
		"ko":    "브라우저를 확인하는 중",
		"fr":    "Vérification de votre navigateur",
		"de":    "Ihr Browser wird überprüft",
		"es":    "Verificando su navegador",
		"pt":    "Verificando seu navegador",
		"it":    "Verifica del browser",
		"ru":    "Выполняется проверка браузера",
		"ar":    "جارٍ التحقق من المتصفح",
		"hi":    "आपके ब्राउज़र की जाँच",
		"vi":    "Đang kiểm tra trình duyệt",
		"id":    "Memeriksa peramban Anda",
		"th":    "กำลังตรวจสอบเบราว์เซอร์",
	}
	for locale, title := range locales {
		t.Run(locale, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusForbidden)
				_, _ = fmt.Fprintf(w, `<html lang="%s"><title>%s</title><script>window._cf_chl_opt={};let s=document.createElement("script");s.src="/cdn-cgi/challenge-platform/h/b/orchestrate/chl_page/v1";</script></html>`, locale, title)
			}))
			defer server.Close()
			_, err := ReqDefault(server.Client()).R().Get(server.URL)
			if got := ProbeInterceptionCode(err); got != "cloudflare_challenge" {
				t.Fatalf("incorrect result for %s: %q (%v)", locale, got, err)
			}
		})
	}
}

func TestCloudflareMobileResponse(t *testing.T) {
	for _, body := range []string{
		`{"type":"dc","cf_details":null}`,
		`{"type":"dc","cf_details":""}`,
		`{"error":{"code":"unsupported_country"}}`,
		`{"type":"login_required","cf_details":"present"}`,
	} {
		if got := CloudflareAPIChallenge(http.StatusForbidden, []byte(body)); got != nil {
			t.Errorf("ordinary app response classified as challenge: %s", body)
		}
	}
	got := CloudflareAPIChallenge(http.StatusForbidden, []byte(`{"type":"dc","cf_details":"opaque"}`))
	if ProbeInterceptionCode(got) != "cloudflare_challenge" {
		t.Fatalf("native challenge = %v", got)
	}
}
