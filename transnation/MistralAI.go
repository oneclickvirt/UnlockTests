package transnation

import (
	"net/http"

	"github.com/oneclickvirt/UnlockTests/model"
)

func MistralAI(c *http.Client) model.Result {
	return checkAIRegionalStatus(c, aiRegionalProbe{
		name:                "Mistral AI",
		hostname:            "chat.mistral.ai",
		url:                 "https://chat.mistral.ai/",
		traceURL:            "https://chat.mistral.ai/cdn-cgi/trace",
		okCodes:             map[int]bool{http.StatusOK: true},
		noCodes:             map[int]bool{http.StatusUnavailableForLegalReasons: true},
		restrictedCountries: mistralAIRestrictedCountries,
		wafKeywords:         defaultAIWAFKeywords(),
		modelCatalog:        modelCatalogProbe{url: "https://api.mistral.ai/v1/models"},
	})
}
