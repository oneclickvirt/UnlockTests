package transnation

import (
	"net/http"

	"github.com/oneclickvirt/UnlockTests/model"
)

// Sora keeps the original result entry for the discontinued Sora service.
// https://help.openai.com/en/articles/20001152-what-to-know-about-the-sora-discontinuation
func Sora(c *http.Client) model.Result {
	const name = "Sora"
	if c == nil {
		return model.Result{Name: name}
	}
	return model.Result{Name: name, Status: model.StatusNo, Info: "Service discontinued"}
}
