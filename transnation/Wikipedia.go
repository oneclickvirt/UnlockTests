package transnation

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	req "github.com/imroc/req/v3"
	"github.com/oneclickvirt/UnlockTests/model"
	"github.com/oneclickvirt/UnlockTests/utils"
	"golang.org/x/net/html"
)

func WikipediaEditable(c *http.Client) model.Result {
	const wiki = "https://zh.wikipedia.org"
	const title = "Wikipedia%3A%E6%B2%99%E7%9B%92"
	return checkWikipediaEdit(c,
		wiki+"/w/api.php?action=query&prop=info&titles="+title+
			"&intestactions=edit&intestactionsdetail=full&intestactionsautocreate=1&redirects=1&format=json&formatversion=2&errorformat=plaintext",
		wiki+"/w/index.php?title="+title+"&action=edit")
}

const wikipediaEditability = "Wikipedia Editability"

func checkWikipediaEdit(c *http.Client, apiURL, editURL string) model.Result {
	if c == nil {
		return model.Result{Name: wikipediaEditability}
	}
	client := utils.ReqDefault(c).SetMaxResponseSize(2 << 20)
	client.SetCommonHeader("User-Agent", "UnlockTests/"+model.UnlockTestsVersion+" (https://github.com/oneclickvirt/UnlockTests)")
	// These are read-only checks of the same page and its anonymous edit
	// permission, including Wikimedia's temporary account policy.
	result := wikipediaEditCheck(c, client, apiURL, "application/json", classifyWikipediaPermissions)
	if utils.ProbeInterceptionCode(result.Err) != "" || result.Status == model.StatusUnexpected {
		timeout := 5 * time.Second
		if c.Timeout > 0 {
			timeout = min(timeout, c.Timeout)
		}
		client.SetTimeout(timeout)
		alternate := wikipediaEditCheck(c, client, editURL, "text/html", classifyWikipediaEditForm)
		return utils.ResolveProbeFallback(result, alternate)
	}
	return result
}

func wikipediaEditCheck(c *http.Client, client *req.Client, endpoint, accept string, classify func([]byte) model.Result) model.Result {
	resp, err := client.R().SetHeader("Accept", accept).Get(endpoint)
	if err != nil {
		return utils.HandleNetworkError(c, "", err, wikipediaEditability)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusTooManyRequests {
		return model.Result{Name: wikipediaEditability, Status: model.StatusRateLimited, Info: "HTTP 429"}
	}
	if resp.StatusCode != http.StatusOK {
		return model.Result{Name: wikipediaEditability, Status: model.StatusUnexpected, Info: fmt.Sprintf("HTTP %d", resp.StatusCode)}
	}
	return classify(resp.Bytes())
}

func classifyWikipediaPermissions(body []byte) model.Result {
	const name = wikipediaEditability
	var response struct {
		Query struct {
			Pages []struct {
				PageID  int `json:"pageid"`
				Actions struct {
					Edit []struct {
						Code string `json:"code"`
					} `json:"edit"`
				} `json:"actions"`
			} `json:"pages"`
		} `json:"query"`
	}
	if json.Unmarshal(body, &response) != nil || len(response.Query.Pages) != 1 ||
		response.Query.Pages[0].PageID <= 0 || response.Query.Pages[0].Actions.Edit == nil {
		return model.Result{Name: name, Status: model.StatusUnexpected, Info: "Edit unknown"}
	}
	editDenials := response.Query.Pages[0].Actions.Edit
	if len(editDenials) == 0 {
		return model.Result{Name: name, Status: model.StatusYes}
	}
	info := ""
	for _, denial := range editDenials {
		switch denial.Code {
		case "blocked", "autoblocked", "globalblocking-ipblocked":
			return model.Result{Name: name, Status: model.StatusNo, Info: "IP blocked"}
		case "":
		default:
			info = "Edit denied"
		}
	}
	if info != "" {
		return model.Result{Name: name, Status: model.StatusNo, Info: info}
	}
	return model.Result{Name: name, Status: model.StatusUnexpected, Info: "Edit unknown"}
}

func classifyWikipediaEditForm(body []byte) model.Result {
	tokenizer := html.NewTokenizer(bytes.NewReader(body))
	var form, editable, readOnly, save, editToken bool
	for {
		switch tokenizer.Next() {
		case html.ErrorToken:
			if readOnly {
				return model.Result{Name: wikipediaEditability, Status: model.StatusNo, Info: "Read-only"}
			}
			return model.Result{Name: wikipediaEditability, Status: model.StatusUnexpected, Info: "Edit form missing"}
		case html.EndTagToken:
			if tag, _ := tokenizer.TagName(); form && string(tag) == "form" {
				if editable && save && editToken {
					return model.Result{Name: wikipediaEditability, Status: model.StatusYes}
				}
				form = false
			}
		case html.StartTagToken, html.SelfClosingTagToken:
			token := tokenizer.Token()
			if token.Data != "form" && token.Data != "textarea" && token.Data != "button" && token.Data != "input" {
				continue
			}
			var id, name, method, inputType, value string
			var disabled bool
			for _, attr := range token.Attr {
				switch attr.Key {
				case "id":
					id = attr.Val
				case "name":
					name = attr.Val
				case "method":
					method = attr.Val
				case "type":
					inputType = attr.Val
				case "value":
					value = attr.Val
				case "disabled", "readonly":
					disabled = true
				}
			}
			switch {
			case token.Data == "form":
				form = id == "editform" && method == "post"
				editable, save, editToken = false, false, false
			case token.Data == "textarea" && id == "wpTextbox1":
				readOnly = readOnly || disabled
				editable = form && !disabled
			case form && id == "wpSave" && inputType == "submit":
				save = !disabled
			case form && token.Data == "input" && name == "wpEditToken" && inputType == "hidden":
				editToken = !disabled && value != ""
			}
		}
	}
}
