package transnation

import (
	"net/http"
	"strings"

	"github.com/oneclickvirt/UnlockTests/model"
)

func claudeLoginPage(body string) bool {
	return strings.Contains(body, "sign in or create an account") && strings.Contains(body, "claude")
}

// Claude 检测
func Claude(c *http.Client) model.Result {
	if c == nil {
		return model.Result{Name: "Claude"}
	}
	return checkAIRegionalStatus(c, aiRegionalProbe{
		name:             "Claude",
		hostname:         "claude.ai",
		url:              "https://claude.ai/login",
		traceURL:         "https://claude.ai/cdn-cgi/trace",
		noRedirect:       true,
		okCodes:          map[int]bool{http.StatusOK: true},
		noCodes:          map[int]bool{http.StatusUnavailableForLegalReasons: true},
		supportCountries: model.ClaudeSupportCountry,
		wafKeywords:      defaultAIWAFKeywords(),
		acceptedBody:     claudeLoginPage,
		regionDeniedPath: "/app-unavailable-in-region",
		regionDeniedHost: "claude.com",
		modelCatalog:     modelCatalogProbe{url: "https://api.anthropic.com/v1/models", version: "2023-06-01"},
	})
}
