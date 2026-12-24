package gomiumgio

import (
	"fmt"
	"net/http"
	"testing"
	"time"
)

// The answer to a form is shown where the form says: in its own frame, in one
// with a name, or in the whole tab.
func TestSignInFormInFrame(t *testing.T) {
	s := newWebSite(t)
	s.at("bank.test/enter", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprintf(w, `<!doctype html><title>answer %s</title><script>if (parent !== self) parent.postMessage("%s %s %s " + (top === parent), "*")</script>`,
			r.Form.Get("user"), r.Method, r.Form.Get("user"), r.Header.Get("Origin"))
	})
	for _, c := range []struct{ name, form, sandbox, title string }{
		{"get", ``, "", "told GET ann true"},
		{"post", `method=post`, "", "told POST ann https://bank.test true"},
		{"post in a sandbox", `method=post`, `sandbox="allow-scripts allow-forms"`, "told POST ann null true"},
		{"post without referrer", `method=post referrerpolicy=no-referrer rel=noreferrer`, "", "told POST ann null true"},
		{"get to the tab", `target=_top`, "", "answer ann"},
		{"post to the tab", `method=post target=_top`, "", "answer ann"},
		{"post to the tab from a sandbox", `method=post target=_top`, `sandbox="allow-scripts allow-forms"`, "waiting"},
	} {
		for _, by := range []string{"click", "script"} {
			t.Run(c.name+" by "+by, func(t *testing.T) {
				if by == "script" && c.title == "answer ann" {
					t.Skip("another site's frame has to be used first")
				}
				script := ""
				if by == "script" {
					script = `<script>document.forms[0].submit()</script>`
				}
				s.page("bank.test/form", `<!doctype html><body style="margin:0"><form action="/enter" `+c.form+`><input type=hidden name=user value=ann><button style="width:300px;height:140px">in</button></form>`+script)
				s.page("app.test/", `<!doctype html><title>waiting</title><script>onmessage = (e) => document.title = "told " + e.data</script><iframe id=in width=300 height=150 src="https://bank.test/form" `+c.sandbox+`></iframe>`)
				b := s.open(t, s.profile(), "https://app.test/")
				defer b.quit()
				b.title("waiting")
				if by == "click" {
					b.wait(5*time.Second, func() bool { return len(s.asked("GET https://bank.test/form")) > 0 && !b.win.tab().loading })
					b.wait(300*time.Millisecond, func() bool { return false })
					b.click("in")
				}
				if c.title == "waiting" {
					b.wait(time.Second, func() bool { return b.win.tab().title() != "waiting" })
				}
				b.title(c.title)
			})
		}
	}

	s.page("app.test/", `<!doctype html><title>waiting</title><script>onmessage = (e) => document.title = "told " + e.data</script>
		<iframe name=answer></iframe><form action="https://bank.test/enter" method=post target=answer><input type=hidden name=user value=bob><button id=send>send</button></form>`)
	b := s.open(t, s.profile(), "https://app.test/")
	defer b.quit()
	b.title("waiting")
	b.click("send")
	b.title("told POST bob https://app.test true")
}
