package transnation

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"

	"github.com/oneclickvirt/UnlockTests/model"
	"github.com/oneclickvirt/UnlockTests/utils"
)

func TestAIModelCatalogFallback(t *testing.T) {
	for _, tt := range []struct {
		name                      string
		webCode, apiCode          int
		challenge                 bool
		apiBody, status, wantInfo string
		wantCalls                 int32
	}{
		{"official API returns a model catalog", 403, 200, true, `{"data":[{"id":"poe-test","object":"model"}]}`, model.StatusYes, "", 1},
		{"Anthropic catalog model type", 403, 200, true, `{"data":[{"id":"claude-test","type":"model"}]}`, model.StatusYes, "", 1},
		{"official API requires authentication", 403, 401, true, `{"type":"error","error":{"type":"authentication_error"}}`, model.StatusYes, "", 1},
		{"official API can return a bare 401", 403, 401, true, "", model.StatusYes, "", 1},
		{"401 with a device challenge", 403, 401, true, `{"type":"dc","cf_details":"opaque"}`, model.StatusErr, "Cloudflare challenge", 1},
		{"403 from the API is an error", 403, 403, true, `{"error":{"code":"forbidden"}}`, model.StatusErr, "Cloudflare challenge / API 403", 1},
		{"429 from the API carries the status", 403, 429, true, "", model.StatusErr, "Cloudflare challenge / API 429", 1},
		{"502 from the API carries the status", 403, 502, true, "", model.StatusErr, "Cloudflare challenge / API 502", 1},
		{"empty catalog is inconclusive", 403, 200, true, `{"data":[]}`, model.StatusErr, "Cloudflare challenge / API 200", 1},
		{"an unrelated object is inconclusive", 403, 200, true, `{"data":[{"id":"other","object":"page"}]}`, model.StatusErr, "Cloudflare challenge / API 200", 1},
		{"ordinary region denial skips API", 451, 200, false, "", model.StatusNo, "", 0},
		{"ordinary web 401 is inconclusive", 401, 401, false, "", model.StatusUnexpected, "HTTP 401", 0},
		{"ordinary web success skips API", 200, 200, false, "", model.StatusYes, "", 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/login":
					if tt.challenge {
						w.Header().Set("CF-Mitigated", "challenge")
					}
					w.WriteHeader(tt.webCode)
				case "/models":
					calls.Add(1)
					if r.Header.Get("anthropic-version") != "2023-06-01" || r.Header.Get("Authorization") != "" {
						t.Error("unexpected model-catalog request headers")
					}
					w.WriteHeader(tt.apiCode)
					_, _ = w.Write([]byte(tt.apiBody))
				case "/cdn-cgi/trace":
					_, _ = w.Write([]byte("loc=US\n"))
				default:
					t.Errorf("unexpected probe %q", r.URL.Path)
				}
			}))
			defer server.Close()

			probe := aiRegionalProbe{
				name: "Test AI", hostname: "127.0.0.1", url: server.URL + "/login",
				traceURL: server.URL + "/cdn-cgi/trace",
				okCodes:  map[int]bool{http.StatusOK: true},
				noCodes:  map[int]bool{http.StatusUnavailableForLegalReasons: true},
				modelCatalog: modelCatalogProbe{
					url: server.URL + "/models", version: "2023-06-01",
				},
			}
			got := utils.NormalizeResult(server.Client(), checkAIRegionalStatus(server.Client(), probe), "")
			if got.Status != tt.status || got.Info != tt.wantInfo || calls.Load() != tt.wantCalls {
				t.Fatalf("result %#v with %d fallback calls", got, calls.Load())
			}
			if got.Status == model.StatusYes && got.Err != nil {
				t.Fatalf("successful result retained a challenge: %v", got.Err)
			}
		})
	}
}

func TestChatGPTAppAndAPIFallbacks(t *testing.T) {
	const validEntry = `<title>ChatGPT</title><script>window.__reactRouterContext={}</script>`
	for _, tt := range []struct {
		name, ios, android, policy, models, info, status string
		webChallenge                                     bool
	}{
		{"iOS works", validEntry, "", "", "", "iOS entry", model.StatusYes, true},
		{"Android works", "challenge", validEntry, "", "", "Android entry", model.StatusYes, true},
		{"official model API returns a catalog", "challenge", "challenge", "", "catalog", "", model.StatusYes, true},
		{"cookie settings do not establish ChatGPT access", "challenge", "challenge", "cookie settings", "", "Cloudflare challenge / API 200", model.StatusErr, true},
		{"official model API authentication settles a web challenge", "challenge", "challenge", "cookie settings", "auth", "", model.StatusYes, true},
		{"official model API authentication settles a native challenge", "", "challenge", "cookie settings", "auth", "", model.StatusYes, false},
		{"mobile and cookie 401 alone are inconclusive", "auth", "auth", "auth", "", "Cloudflare challenge / API 200", model.StatusErr, true},
		{"explicit country denial", "challenge", "challenge", "denied", "auth", "Region unavailable", model.StatusNo, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body string
				switch r.URL.Path {
				case "/web":
					if tt.webChallenge {
						w.Header().Set("CF-Mitigated", "challenge")
						w.WriteHeader(http.StatusForbidden)
					}
					return
				case "/ios":
					body = tt.ios
				case "/android":
					body = tt.android
				case "/policy":
					body = tt.policy
				case "/models":
					body = tt.models
				case "/trace":
					body = "loc=US\n"
				default:
					t.Errorf("unexpected endpoint %q", r.URL.Path)
				}
				switch body {
				case "challenge":
					w.WriteHeader(http.StatusForbidden)
					body = `{"type":"dc","cf_details":"opaque"}`
				case "denied":
					w.WriteHeader(http.StatusForbidden)
					body = `{"error":{"code":"unsupported_country_region_territory"}}`
				case "catalog":
					body = `{"data":[{"id":"test-model","object":"model"}]}`
				case "auth":
					w.WriteHeader(http.StatusUnauthorized)
					body = `{"error":{"type":"invalid_request_error"}}`
				case "cookie settings":
					body = `{"cookie_consent_required":false}`
				}
				_, _ = w.Write([]byte(body))
			}))
			defer server.Close()

			got := checkChatGPT(server.Client(), chatGPTEndpoints{
				web: server.URL + "/web", ios: server.URL + "/ios", android: server.URL + "/android",
				policy: server.URL + "/policy", models: server.URL + "/models", trace: server.URL + "/trace",
			})
			if got.Status != tt.status || got.Info != tt.info {
				t.Fatalf("got %#v, want %q with %q", got, tt.status, tt.info)
			}
			if got.Status == model.StatusYes && got.Err != nil {
				t.Fatalf("successful result retained an error: %v", got.Err)
			}
		})
	}
}

func TestMetaAIOnlyAcceptsAuthenticationFromTheAPI(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/challenge":
			w.Header().Set("Cf-Mitigated", "challenge")
		case "/proxy":
			w.Header().Set("Proxy-Authenticate", `Basic realm="gateway"`)
		case "/redirect":
			http.Redirect(w, r, "/login", http.StatusFound)
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer server.Close()
	for _, tc := range []struct {
		path   string
		api    bool
		status string
	}{
		{"/", false, model.StatusUnexpected},
		{"/ajax", true, model.StatusYes},
		{"/challenge", true, model.StatusErr},
		{"/proxy", true, model.StatusUnexpected},
		{"/redirect", true, model.StatusUnexpected},
	} {
		client := server.Client()
		got, status := checkMetaAIEntry(client, utils.ReqDefault(client), server.URL+tc.path, tc.api)
		if status != http.StatusUnauthorized || got.Status != tc.status || tc.status == model.StatusYes && (got.Info != "" || got.Err != nil) {
			t.Errorf("%s api=%t: got %#v, want %s", tc.path, tc.api, got, tc.status)
		}
	}
}

func TestNetflixAlternateLicensedTitle(t *testing.T) {
	for _, tt := range []struct {
		name, blocker, alternateBody, status string
		alternateCode                        int
	}{
		{"second title proves access", "/first", `<div data-uia="episodes">Episodes</div><script>{"country":"US"}</script>`, model.StatusYes, 200},
		{"first title proves access", "/second", `<div data-uia="episodes">Episodes</div><script>{"country":"US"}</script>`, model.StatusYes, 200},
		{"plain 200 cannot settle access", "/first", "<title>Netflix</title>", model.StatusErr, 200},
		{"other title missing cannot settle access", "/second", "", model.StatusErr, 404},
	} {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == tt.blocker {
					w.Header().Set("CF-Mitigated", "challenge")
					w.WriteHeader(http.StatusForbidden)
					return
				}
				if r.URL.Path == "/original" {
					t.Error("an original title cannot establish licensed access")
				}
				w.WriteHeader(tt.alternateCode)
				_, _ = w.Write([]byte(tt.alternateBody))
			}))
			defer server.Close()
			got := checkNetflix(server.Client(), "127.0.0.1", server.URL+"/first", server.URL+"/second", server.URL+"/original")
			if got.Status != tt.status || got.Status == model.StatusYes && (got.Err != nil || got.Region != "us") ||
				got.Status == model.StatusErr && utils.ProbeInterceptionCode(got.Err) != "cloudflare_challenge" {
				t.Fatalf("unexpected result: %#v", got)
			}
		})
	}
}

func TestClaudeRegionRedirectAndCloudflare(t *testing.T) {
	for _, tt := range []struct {
		name, location, region, status, info, body string
		code                                       int
		challenge                                  bool
	}{
		{"region denial", "https://claude.com/app-unavailable-in-region#_", "cn", model.StatusNo, "Region unavailable", "", 302, false},
		{"different host", "https://example.org/app-unavailable-in-region", "", model.StatusUnexpected, "HTTP 302", "", 302, false},
		{"Cloudflare on supported route", "", "us", model.StatusErr, "Cloudflare challenge", "", 403, true},
		{"Cloudflare on unsupported route", "", "cn", model.StatusErr, "Cloudflare challenge", "", 403, true},
		{"successful login", "", "us", model.StatusYes, "", "<title>Sign in or create an account | Claude.ai</title>", 200, false},
		{"generic 200", "", "", model.StatusUnexpected, "Entry unverified", "<title>Claude</title>", 200, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/cdn-cgi/trace" {
					_, _ = w.Write([]byte("loc=" + tt.region + "\n"))
					return
				}
				if tt.location != "" {
					w.Header().Set("Location", tt.location)
				}
				if tt.challenge {
					w.Header().Set("Cf-Mitigated", "challenge")
				}
				w.WriteHeader(tt.code)
				_, _ = w.Write([]byte(tt.body))
			}))
			defer server.Close()

			got := checkAIRegionalStatus(server.Client(), aiRegionalProbe{
				name: "Claude", hostname: "127.0.0.1", url: server.URL + "/login",
				traceURL: server.URL + "/cdn-cgi/trace", noRedirect: true,
				okCodes:          map[int]bool{http.StatusOK: true},
				regionDeniedPath: "/app-unavailable-in-region", regionDeniedHost: "claude.com",
				supportCountries: model.ClaudeSupportCountry,
				acceptedBody:     claudeLoginPage,
			})
			if got.Status != tt.status || got.Info != tt.info || got.Region != tt.region {
				t.Fatalf("unexpected result: %#v", got)
			}
		})
	}
}

func TestWikipediaEditPermissions(t *testing.T) {
	for _, tt := range []struct {
		name, body, status, info string
		code                     int
	}{
		{"allowed", `{"query":{"pages":[{"pageid":123,"actions":{"edit":[]},"wouldautocreate":{"edit":true}}]}}`, model.StatusYes, "", 200},
		{"IP blocked", `{"query":{"pages":[{"pageid":123,"actions":{"edit":[{"code":"protectedpage"},{"code":"blocked"}]},"wouldautocreate":{"edit":true}}]}}`, model.StatusNo, "IP blocked", 200},
		{"login required", `{"query":{"pages":[{"pageid":123,"actions":{"edit":[{"code":"permissiondenied"}]}}]}}`, model.StatusNo, "Edit denied", 200},
		{"missing action", `{"query":{"pages":[{"pageid":123,"actions":{"edit":null}}]}}`, model.StatusUnexpected, "Edit unknown", 200},
		{"missing page", `{"query":{"pages":[{"missing":true,"actions":{"edit":[]}}]}}`, model.StatusUnexpected, "Edit unknown", 200},
		{"html instead of JSON", `<title>View source</title>`, model.StatusUnexpected, "Edit unknown", 200},
		{"rate limited", "", model.StatusRateLimited, "HTTP 429", 429},
	} {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet {
					t.Errorf("unexpected method %s", r.Method)
				}
				w.WriteHeader(tt.code)
				_, _ = w.Write([]byte(tt.body))
			}))
			defer server.Close()

			if got := checkWikipediaEdit(server.Client(), server.URL, server.URL+"/edit"); got.Status != tt.status || got.Info != tt.info {
				t.Fatalf("got %#v, want %s (%s)", got, tt.status, tt.info)
			}
		})
	}
}

func TestWikipediaEditFormAfterChallenge(t *testing.T) {
	for _, tt := range []struct{ name, body, status, info string }{
		{"editable", `<form id="editform" method="post"><textarea id="wpTextbox1">draft</textarea><button id="wpSave" type="submit">Save</button><input name="wpEditToken" type="hidden" value="fixture"></form>`, model.StatusYes, ""},
		{"read-only", `<textarea id="wpTextbox1" readonly>draft</textarea>`, model.StatusNo, "Read-only"},
		{"disabled publish button", `<form method="post" id="editform"><textarea id="wpTextbox1">draft</textarea><button disabled id="wpSave" type="submit"></button><input name="wpEditToken" type="hidden" value="fixture"></form>`, model.StatusErr, "Cloudflare challenge"},
		{"missing edit token field", `<form method="post" id="editform"><textarea id="wpTextbox1">draft</textarea><button id="wpSave" type="submit"></button></form>`, model.StatusErr, "Cloudflare challenge"},
		{"plain page", "<title>Wikipedia</title>", model.StatusErr, "Cloudflare challenge"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet {
					t.Errorf("unexpected method %q", r.Method)
				}
				if r.URL.Path == "/api" {
					w.Header().Set("Cf-Mitigated", "challenge")
					w.WriteHeader(http.StatusForbidden)
					return
				}
				_, _ = w.Write([]byte(tt.body))
			}))
			defer server.Close()
			result := checkWikipediaEdit(server.Client(), server.URL+"/api", server.URL+"/edit")
			if result.Status != tt.status || result.Info != tt.info ||
				result.Status == model.StatusYes && result.Err != nil {
				t.Fatalf("unexpected result: %#v", result)
			}
		})
	}
}

func TestViuUsesFinalTerritoryPath(t *testing.T) {
	for _, tt := range []struct {
		destination, status, region string
		code                        int
	}{
		{"https://www.viu.com/ott/no-service/", model.StatusNo, "", 200},
		{"https://www.viu.com/ott/hk/zh-hk/", model.StatusYes, "hk", 200},
		{"https://www.viu.com/ott/sg/?next=no-service", model.StatusYes, "sg", 200},
		{"https://www.viu.com/ott/sg/", model.StatusUnexpected, "", 503},
		{"https://www.viu.com/ott/", model.StatusUnexpected, "", 200},
		{"https://example.org/ott/sg/", model.StatusUnexpected, "", 200},
	} {
		destination, err := url.Parse(tt.destination)
		if err != nil {
			t.Fatal(err)
		}
		got := classifyViuResponse(&http.Response{StatusCode: tt.code, Request: &http.Request{URL: destination}})
		if got.Status != tt.status || got.Region != tt.region {
			t.Errorf("%s (HTTP %d) = %#v", tt.destination, tt.code, got)
		}
	}
}

func TestTikTokReadsAppRegion(t *testing.T) {
	body := `<script id="__UNIVERSAL_DATA_FOR_REHYDRATION__" type="application/json">{"__DEFAULT_SCOPE__":{"webapp.video-detail":{"region":"ttp2"},"webapp.app-context":{"region":"US"}}}</script>`
	if got := parseTikTokRegion([]byte(body)); got != "us" {
		t.Fatalf("got %q, want us", got)
	}
	for _, input := range []string{
		`<script>{"region":"US"}</script>`,
		`<script id="__UNIVERSAL_DATA_FOR_REHYDRATION__">{"__DEFAULT_SCOPE__":{"webapp.app-context":{"region":"ttp2"}}}</script>`,
		`<script id="__UNIVERSAL_DATA_FOR_REHYDRATION__">{"__DEFAULT_SCOPE__":{"webapp.video-detail":{"region":"US"}}}</script>`,
	} {
		if got := parseTikTokRegion([]byte(input)); got != "" {
			t.Fatalf("unexpected region %q", got)
		}
	}
}

func TestMetaAIRequiresAppEvidence(t *testing.T) {
	for _, tt := range []struct {
		body, status string
		code         int
	}{
		{`<title>Meta AI</title><script src="/__rd_verify_fixture"></script><script>executeChallenge()</script>`, model.StatusErr, 403},
		{"AbraRateLimitedErrorRoot", model.StatusRateLimited, 200},
		{"GeoBlockedErrorRoot", model.StatusNo, 200},
		{"AbraHomeRootConversationQuery", model.StatusYes, 200},
		{"AbraHomeRootConversationQuery", model.StatusUnexpected, 403},
		{"<title>Meta AI</title>", model.StatusUnexpected, 200},
	} {
		if got := classifyMetaAIResponse(tt.code, tt.body); got.Status != tt.status {
			t.Errorf("HTTP %d, body %q: got %#v, want %s", tt.code, tt.body, got, tt.status)
		}
	}
}

func TestChatGPTUsesWebAppProof(t *testing.T) {
	for _, tt := range []struct {
		body, status string
		code         int
	}{
		{`<title>ChatGPT</title><script>window.__reactRouterContext={};</script>`, model.StatusYes, 200},
		{`<title>ChatGPT: Chat, Work, Create &amp; Code with AI</title><a href="https://chatgpt.com/auth/login">Log in</a>`, model.StatusYes, 200},
		{`{"error":{"code":"unsupported_country_region_territory"}}`, model.StatusNo, 403},
		{`{"cf_details":{},"type":"unknown"}`, model.StatusUnexpected, 403},
		{"<title>ChatGPT</title>", model.StatusUnexpected, 200},
	} {
		if got := classifyChatGPTResponse(tt.code, tt.body); got.Status != tt.status {
			t.Errorf("HTTP %d, body %q: got %#v, want %s", tt.code, tt.body, got, tt.status)
		}
	}
}

func TestDeepSeekAWSChallengeIsError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("X-Amzn-Waf-Action", "challenge")
		w.WriteHeader(http.StatusAccepted)
	}))
	defer server.Close()

	got := checkDeepSeek(server.Client(), server.URL)
	if got.Status != model.StatusErr || utils.ProbeInterceptionCode(got.Err) != "aws_waf_challenge" {
		t.Fatalf("unexpected result: %#v", got)
	}
}

func TestSonyLIVReadsSignInCountry(t *testing.T) {
	body := `<script>window.INITIAL_STATE = {"other":{"country_code":"IN"},"country":{"resultCode":"OK","resultObj":{"country_code":"US"}}};</script>`
	if got := parseSonyLIVRegion([]byte(body)); got != "us" {
		t.Fatalf("got %q, want us", got)
	}
	for _, invalid := range []string{
		`<script>window.INITIAL_STATE = {"other":{"country_code":"US"}};</script>`,
		`<script>window.INITIAL_STATE = {"country":{"resultCode":"KO","resultObj":{"country_code":"US"}}};</script>`,
	} {
		if got := parseSonyLIVRegion([]byte(invalid)); got != "" {
			t.Fatalf("unexpected region %q", got)
		}
	}
}
