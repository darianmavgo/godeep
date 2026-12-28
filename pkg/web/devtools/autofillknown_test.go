package devtools

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

// Which forms are filled in at all, from Chromium 162. DEVTOOLS_CHROMIUM asks it again.
func TestAutofillKnown(t *testing.T) {
	const file = "testdata/autofillknown.txt"
	at := site(t, map[string]string{"/": "<!doctype html><title>One</title>", "/search": "<!doctype html><title>Search</title>"})
	const card = `<input autocomplete=cc-number><input autocomplete=cc-name>`
	forms := []string{
		`<p><input><p>`, // Chromium may not have drawn the page yet, and then takes no field for one that can have the focus
		`<form>` + card + `</form>`, card, `<form><input autocomplete=cc-number></form>`, `<form><input></form>`, `<form action="/search"><input></form>`, `<form action="/Search.php?a=b"><input></form>`, `<form action="/search/all"><input></form>`,
		`<form action="/searching"><input></form>`, `<form action="/research"><input></form>`, `<form action="/search"><input><input style="display:none"></form>`, `<form action="/search"><input><select><option>1</select></form>`, `<form><input type=password></form>`,
		`<form action="/search">` + card + `</form>`, `<form action="/Search.php?a=b">` + card + `</form>`, `<form action="/search/all">` + card + `</form>`,
		`<form action="/searching">` + card + `</form>`, `<form action="/research">` + card + `</form>`, `<form action="/find">` + card + `</form>`,
		`<form><select autocomplete=cc-exp-month><option>01<option>02</select></form>`, `<form><textarea autocomplete=street-address></textarea></form>`,
	}
	ask := func(open func(address string) asker) string {
		var out strings.Builder
		for _, page := range []string{at + "/", at + "/search", "about:blank"} {
			c := open(page)
			fmt.Fprintln(&out, "== "+strings.TrimPrefix(page, at))
			c.do("Autofill.enable", "")
			for _, form := range forms {
				q, _ := json.Marshal(`document.body.innerHTML = ` + "`" + form + "`" + `; document.querySelector("input,select,textarea")`)
				var v struct {
					Result struct {
						Result struct{ ObjectID string }
						Node   struct{ BackendNodeID int }
					}
				}
				got := c.do("Runtime.evaluate", fmt.Sprintf(`{"expression":%s}`, q))
				_ = json.Unmarshal([]byte(got[len(got)-1]), &v)
				got = c.do("DOM.describeNode", fmt.Sprintf(`{"objectId":%q}`, v.Result.Result.ObjectID))
				_ = json.Unmarshal([]byte(got[len(got)-1]), &v)
				said := ""
				for range 15 { // Chromium looks for forms a little later
					got = c.do("Autofill.trigger", fmt.Sprintf(`{"fieldId":%d,"card":{"number":"4444444444444444","name":"J S","expiryMonth":"01","expiryYear":"2030","cvc":"123"}}`, v.Result.Node.BackendNodeID))
					said = "known"
					if _, message, ok := strings.Cut(got[len(got)-1], `"message":`); ok {
						said, _, _ = strings.Cut(message, "}")
					}
					if _, ok := c.(*own); ok || said == "known" {
						break
					}
					time.Sleep(100 * time.Millisecond)
				}
				fmt.Fprintln(&out, form+": "+said)
			}
		}
		return out.String()
	}
	if path := os.Getenv("DEVTOOLS_CHROMIUM"); path != "" {
		if err := os.WriteFile(file, []byte(ask(func(a string) asker { return newChromium(t, path, a) })), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if got := ask(func(a string) asker { return newOwn(t, a) }); got != strings.ReplaceAll(string(b), "\r\n", "\n") {
		t.Errorf("got\n%s\nwant\n%s", got, b)
	}
}
