package devtools

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

// issues are the codes and details of the issues that c was told of.
func (c *talker) issues() (l []string) {
	for _, e := range c.events {
		var m struct {
			Method string
			Params struct {
				Issue struct {
					Code    string
					Details map[string]map[string]any
				}
			}
		}
		if err := json.Unmarshal([]byte(e), &m); err != nil {
			c.t.Fatal(err)
		}
		if m.Method != "Audits.issueAdded" {
			continue
		}
		for _, d := range m.Params.Issue.Details {
			for _, k := range []string{"frameId", "loaderId", "documentNodeId", "violatingNodeId"} {
				if v, ok := d[k]; ok && (v == "" || v == 0.0) {
					c.t.Errorf("%s: no %s", m.Params.Issue.Code, k)
				}
				delete(d, k)
			}
			b, _ := json.Marshal(d)
			l = append(l, m.Params.Issue.Code+" "+string(b))
		}
	}
	return l
}

func TestIssues(t *testing.T) {
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/wrong" {
			w.Header().Set("Access-Control-Allow-Origin", "https://a.test")
		}
		_, _ = io.WriteString(w, "x")
	}))
	defer other.Close()
	at := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		switch r.URL.Path {
		case "/":
			w.Header().Set("Content-Security-Policy", "script-src 'nonce-a'; img-src 'none'")
			_, _ = io.WriteString(w, `<title>One</title><script nonce=a>let n = 0; const done = () => { if (++n === 3) document.title = "done"; };
const ask = () => { fetch("`+other.URL+`/none").catch(done); fetch("`+other.URL+`/wrong").catch(done); fetch("`+other.URL+`/none", { method: "PUT" }).catch(done); }; ask();</script>
<script>document.title = "ran"</script><img src=/x.png>`)
		case "/forms":
			_, _ = io.WriteString(w, `<!doctype html><title>Two</title><form><label>one</label><label for=email>mail</label><label for=no>no</label>
<input name=email><input id=a autocomplete=""><input id=a autocomplete=zip-code><input aria-labelledby="a b"><input type=checkbox></form>`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer at.Close()
	b := newTab(t, at.URL+"/")
	c := newTalker(t, b)
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if b.tick(); c.eval("document.title") == "done" {
			break
		}
	}
	if len(c.issues()) != 0 {
		t.Error("issues before Audits.enable")
	}
	c.ask("Audits.enable", "{}")
	if slices.ContainsFunc(c.issues(), func(i string) bool { return strings.HasPrefix(i, "CorsIssue") }) {
		t.Error("a refused answer is told of that came before Network.enable")
	}
	c.ask("Network.enable", "{}")
	c.eval("n = 0; document.title = 'again'; ask(); 0")
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if b.tick(); c.eval("document.title") == "done" {
			break
		}
	}
	cors := func(url, code, parameter string) string {
		return `CorsIssue {"clientSecurityState":{"initiatorIPAddressSpace":"Loopback","initiatorIsSecureContext":true,"localNetworkAccessRequestPolicy":"PermissionBlock"},"corsErrorStatus":{"corsError":"` + code + `","failedParameter":"` + parameter + `"},"initiatorOrigin":"` + at.URL + `/","isWarning":false,"request":{"url":"` + url + `"}}`
	}
	got := c.issues()
	for i := range got {
		got[i] = requestID.ReplaceAllString(got[i], "")
	}
	for _, want := range []string{
		`QuirksModeIssue {"isLimitedQuirksMode":false,"url":"` + at.URL + `/"}`,
		cors(other.URL+"/none", "MissingAllowOriginHeader", ""),
		cors(other.URL+"/wrong", "AllowOriginMismatch", "https://a.test"),
		cors(other.URL+"/none", "PreflightMissingAllowOriginHeader", ""),
	} {
		if !slices.Contains(got, want) {
			t.Errorf("no %s", want)
		}
	}
	for _, want := range []string{`"contentSecurityPolicyViolationType":"kInlineViolation","isReportOnly":false`, `"blockedURL":"` + at.URL + `/x.png","contentSecurityPolicyViolationType":"kURLViolation","isReportOnly":false`} {
		if !strings.Contains(strings.Join(got, "\n"), want) {
			t.Errorf("no %s", want)
		}
	}
	if t.Failed() {
		t.Logf("got\n%s", strings.Join(got, "\n"))
	}

	c.events = nil
	b.Navigate(at.URL + "/forms")
	b.tick()
	want := []string{
		`{"errorType":"FormLabelHasNeitherForNorNestedInputError","violatingNodeAttribute":""}`,
		`{"errorType":"FormInputAssignedAutocompleteValueToIdOrNameAttributeError","violatingNodeAttribute":"name"}`,
		`{"errorType":"FormAutocompleteAttributeEmptyError","violatingNodeAttribute":"autocomplete"}`,
		`{"errorType":"FormInputHasWrongButWellIntendedAutocompleteValueError","violatingNodeAttribute":"autocomplete"}`,
		`{"errorType":"FormAriaLabelledByToNonExistingIdError","violatingNodeAttribute":"aria-labelledby"}`,
		`{"errorType":"FormEmptyIdAndNameAttributesForInputError","violatingNodeAttribute":""}`,
		`{"errorType":"FormDuplicateIdForInputError","violatingNodeAttribute":"id"}`,
		`{"errorType":"FormDuplicateIdForInputError","violatingNodeAttribute":"id"}`,
		`{"errorType":"FormLabelForNameError","violatingNodeAttribute":"for"}`,
		`{"errorType":"FormLabelForMatchesNonExistingIdError","violatingNodeAttribute":"for"}`,
	}
	for i := range want {
		want[i] = "GenericIssue " + want[i]
	}
	// They come twice by themselves, and once more when asked for but for the labels'.
	for _, want := range [][]string{append(slices.Clone(want), want...), want[:len(want)-2]} {
		if got := c.issues(); !slices.Equal(got, want) {
			t.Errorf("forms: got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
		}
		c.events = nil
		if got := c.ask("Audits.checkFormsIssues", "{}"); got != `{"formIssues":[]}` {
			t.Error(got)
		}
	}
}

var requestID = regexp.MustCompile(`"requestId":"1000\.\d+",`)
