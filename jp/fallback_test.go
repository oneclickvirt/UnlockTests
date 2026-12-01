package jp

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"

	"github.com/oneclickvirt/UnlockTests/model"
	"github.com/oneclickvirt/UnlockTests/utils"
)

func TestAbemaDeviceFallback(t *testing.T) {
	for _, tt := range []struct {
		name, iOSBody, pcBody, status, region string
		challenge                             bool
		devices                               []string
	}{
		{"iOS succeeds", `{"isoCountryCode":"JP"}`, "", model.StatusYes, "JP", true, []string{"android", "ios"}},
		{"web succeeds after invalid iOS response", `{}`, `{"isoCountryCode":"JP"}`, model.StatusYes, "JP", true, []string{"android", "ios", "pc"}},
		{"alternates inconclusive", `{}`, `{}`, model.StatusErr, "", true, []string{"android", "ios", "pc"}},
		{"Android policy responds", "", "", model.StatusNo, "", false, []string{"android"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var mu sync.Mutex
			var devices []string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				device := r.URL.Query().Get("device")
				mu.Lock()
				devices = append(devices, device)
				mu.Unlock()
				switch device {
				case "android":
					if tt.challenge {
						w.Header().Set("CF-Mitigated", "challenge")
						w.WriteHeader(http.StatusForbidden)
						return
					}
					w.WriteHeader(http.StatusForbidden)
					_, _ = w.Write([]byte(`{"message":"anonymous_ip"}`))
				case "ios":
					_, _ = w.Write([]byte(tt.iOSBody))
				case "pc":
					_, _ = w.Write([]byte(tt.pcBody))
				}
			}))
			defer server.Close()
			got := checkAbema(server.Client(), server.URL)
			mu.Lock()
			defer mu.Unlock()
			if got.Status != tt.status || got.Region != tt.region || !slices.Equal(devices, tt.devices) {
				t.Fatalf("unexpected result %#v, requested devices %v", got, devices)
			}
			if got.Status == model.StatusErr && utils.ProbeInterceptionCode(got.Err) != "cloudflare_challenge" {
				t.Fatalf("expected original challenge, got %v", got.Err)
			}
		})
	}
}
