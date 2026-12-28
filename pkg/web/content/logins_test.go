package content

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/darianmavgo/gomium/web/dom"
	"godeep/pkg/web/fetch"
	"github.com/darianmavgo/gomium/web/layout"
)

// accounts are saved passwords of the test's own.
type accounts struct {
	mu   sync.Mutex
	of   map[string][]Login
	sent []SignIn
	done []bool
}

func (a *accounts) Logins(_ context.Context, origin string) []Login {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.of[origin]
}

func (a *accounts) Sent(s SignIn, done bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.sent, a.done = append(a.sent, s), append(a.done, done)
}

const loginPage = `<!doctype html><body><script>
window.log = [];
for (const k of ["focus", "keydown", "input", "change", "keyup", "blur", "mousedown"])
	document.addEventListener(k, (e) => { if (e.target.id) log.push(k + " " + e.target.id + " " + (e.target.value || "").length); }, true);
</script>
<form id="f" action="/in?next=1" method="post"><input name="q" type="hidden" value="x">
<input id="u" name="user"><input id="p" name="pass" type="password"><button id="b">Sign in</button></form><p id="t">text`

// loginServer serves pages by path, and gives the page at path with accounts.
func loginServer(t *testing.T, pages map[string]string) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, ok := pages[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		_, _ = fmt.Fprint(w, body)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func openLogin(t *testing.T, address string, a *accounts) *Page {
	t.Helper()
	p, err := LoadWithOptions(t.Context(), address, Options{ViewportWidth: 800, ViewportHeight: 600, Fetcher: fetch.New(), Passwords: a, WallClock: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Close() })
	p.LayoutBox(800, nil)
	return p
}

// ticked has the page go on for a while, as a window does.
func ticked(p *Page, for_ time.Duration, ok func() bool) bool {
	for end := time.Now().Add(for_); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		p.Tick()
		p.LayoutBox(p.viewportW, nil)
		if ok() {
			return true
		}
	}
	return ok()
}

func TestLoginFilledIn(t *testing.T) {
	srv := loginServer(t, map[string]string{"/": loginPage})
	a := &accounts{of: map[string][]Login{srv.URL: {{"ann", "made-up-1"}, {"bob", "made-up-2"}}}}
	p := openLogin(t, srv.URL+"/", a)
	pass, user := p.Doc.ByID("p"), p.Doc.ByID("u")
	if !ticked(p, 5*time.Second, func() bool { return pass.Suggested != "" }) {
		t.Fatal("nothing was filled in")
	}
	if user.Suggested != "ann" || pass.Suggested != "made-up-1" {
		t.Error("not the account that was used last")
	}
	if box := layoutBoxText(p, user); box != "ann" {
		t.Errorf("the field for the name shows %q", box)
	}
	if box := layoutBoxText(p, pass); box != strings.Repeat("•", 9) {
		t.Errorf("the field for the password shows %q", box)
	}
	for _, c := range [][2]string{
		{`p.value + u.value + new FormData(f).get("pass") + p.getAttribute("value") + f.outerHTML.includes("made")`, "nullfalse"},
		{`p.value.length + "," + (p.scrollWidth == p.clientWidth) + "," + log.length`, "0,true,0"},
		{`p.cloneNode(true).value + document.importNode(p, true).value`, ""},
		{`p.matches(":autofill") + "," + p.matches(":-webkit-autofill") + "," + getComputedStyle(p).backgroundColor`, "true,true,rgb(232, 240, 254)"},
		{`p.dispatchEvent(new MouseEvent("mousedown", {bubbles: true})); b.click === undefined; p.focus(); p.select(); getSelection().toString() + p.value`, ""},
		{`log = []; p.blur(); log = []; ""`, ""},
	} {
		if got := eval(t, p, c[0]); got != c[1] {
			t.Errorf("before a click: %s = %q, want %q", c[0], got, c[1])
		}
	}
	clickOn(t, p, "t", nil)
	if got := eval(t, p, `u.value + " " + p.value`); got != "ann made-up-1" {
		t.Error("after a click the page doesn't have it")
	}
	want := "focus u 0,keydown u 0,input u 3,change u 3,keyup u 3,blur u 3,focus p 0,keydown p 0,input p 9,change p 9,keyup p 9,blur p 9,mousedown t 0"
	if got := eval(t, p, `log.join()`); got != want {
		t.Errorf("events:\n%s\nwant\n%s", got, want)
	}
	clickOn(t, p, "b", nil)
	if len(a.sent) != 1 || a.done[0] || a.sent[0].Username != "ann" || a.sent[0].Password != "made-up-1" || a.sent[0].Origin != srv.URL || a.sent[0].Action != srv.URL+"/in" || a.sent[0].User != "user" || a.sent[0].Pass != "pass" {
		t.Errorf("%d forms were sent, %v", len(a.sent), a.done)
	}
	if !p.AsksAgain(a.sent[0]) {
		t.Error("the form is still there")
	}
	eval(t, p, `f.remove(); ""`)
	if p.AsksAgain(a.sent[0]) {
		t.Error("the form is gone")
	}
}

func layoutBoxText(p *Page, n *dom.Node) (s string) {

	b := layout.FindBox(p.LayoutBox(p.viewportW, nil), n)
	for _, l := range b.Children[0].Lines {
		for _, r := range l.Runs {
			s += r.Text
		}
	}
	return s
}

func TestLoginNotFilledIn(t *testing.T) {
	fields := func(user, pass string) string {
		return `<!doctype html><body><p id="t">x</p><form><input id="u" ` + user + `><input id="p" type="password" ` + pass + `></form>`
	}
	pages := map[string]string{
		"/other":    fields(`value="carl"`, ""),
		"/known":    fields(`value="Bob"`, ""),
		"/new":      fields("", `autocomplete="new-password"`),
		"/otp":      fields("", `autocomplete="one-time-code"`),
		"/cvc":      fields("", `name="cvc"`),
		"/readonly": fields("", "readonly"),
		"/has":      fields("", `value="own"`),
		"/set":      fields("", ""),
		"/plain":    `<!doctype html><body><p id="t">x</p><input id="u"><input id="p">`,
	}
	srv := loginServer(t, pages)
	a := &accounts{of: map[string][]Login{srv.URL: {{"ann", "made-up-1"}, {"bob", "made-up-2"}}}}
	for path, want := range map[string]string{"/other": "carl/", "/known": "Bob/made-up-2", "/new": "/", "/otp": "/", "/cvc": "/", "/readonly": "/", "/has": "/own", "/plain": "/"} {
		p := openLogin(t, srv.URL+path, a)
		pass := p.Doc.ByID("p")
		ticked(p, 600*time.Millisecond, func() bool { return pass.Suggested != "" })
		clickOn(t, p, "t", nil)
		if got := eval(t, p, `u.value + "/" + p.value`); got != want {
			t.Errorf("%s: %q, want %q", path, got, want)
		}
	}
	// What a script puts there counts, and a field that isn't one for a password
	// any more gets none.
	for _, js := range []string{`p.value = ""`, `p.type = "text"`, `p.remove()`, `p.disabled = true`, `p.form.reset()`} {
		p := openLogin(t, srv.URL+"/set", a)
		pass := p.Doc.ByID("p")
		if !ticked(p, 5*time.Second, func() bool { return pass.Suggested != "" }) {
			t.Fatal("nothing was filled in")
		}
		if got := eval(t, p, `const p2 = p; `+js+`; window.kept = p2; kept.value`); got != "" {
			t.Errorf("%s: a script has the password", js)
		}
		clickOn(t, p, "t", nil)
		if got := eval(t, p, `kept.value`); got != "" {
			t.Errorf("%s: a script has the password after a click", js)
		}
	}
}

func TestLoginInFrames(t *testing.T) {
	own := loginServer(t, map[string]string{"/in": loginPage})
	pages := map[string]string{"/in": loginPage}
	srv := loginServer(t, pages)
	pages["/"] = `<!doctype html><body><p id="t">x</p><iframe id="same" src="/in"></iframe><iframe id="other" src="` + strings.Replace(own.URL, "127.0.0.1", "localhost", 1) + `/in"></iframe><iframe id="box" sandbox="allow-scripts" src="/in"></iframe>`
	a := &accounts{of: map[string][]Login{srv.URL: {{"ann", "made-up-1"}}, strings.Replace(own.URL, "127.0.0.1", "localhost", 1): {{"eve", "made-up-3"}}}}
	p := openLogin(t, srv.URL+"/", a)
	field := func(id string) *dom.Node {
		if f := p.frames[p.Doc.ByID(id)]; f != nil && f.page != nil && f.page.Doc != nil {
			return f.page.Doc.ByID("p")
		}
		return nil
	}
	if !ticked(p, 10*time.Second, func() bool { n := field("same"); return n != nil && n.Suggested != "" }) {
		t.Fatal("a frame of the page's own origin isn't filled in")
	}
	ticked(p, 600*time.Millisecond, func() bool { return false })
	for _, id := range []string{"other", "box"} {
		if n := field(id); n == nil || n.Suggested != "" {
			t.Errorf("%s: there is no field, or it is filled in", id)
		}
	}
	clickOn(t, p, "t", nil)
	if got := eval(t, p, `same.contentDocument.getElementById("p").value`); got != "" {
		t.Error("a click beside the frame gave its password to scripts")
	}
}

func TestLoginList(t *testing.T) {
	srv := loginServer(t, map[string]string{"/": loginPage})
	a := &accounts{of: map[string][]Login{srv.URL: {{"ann", "made-up-1"}, {"bob", "made-up-2"}, {"", "made-up-4"}}}}
	p := openLogin(t, srv.URL+"/", a)
	pass, user := p.Doc.ByID("p"), p.Doc.ByID("u")
	ticked(p, 5*time.Second, func() bool { return pass.Suggested != "" })
	clickOn(t, p, "u", nil)
	p.LayoutBox(800, user)
	if p.menu == nil || p.menu.Menu == nil || len(p.menu.Rows) != 3 {
		t.Fatal("no list of three accounts at the field")
	}
	row := p.menu.Rows[1]
	pick := func() {
		p.Click(p.menu.Box.X+5, row.Y+row.H/2, user)
	}
	pick()
	if got := eval(t, p, `u.value`); got != "ann" {
		t.Errorf("one was picked at once: %q", got)
	}
	clickOn(t, p, "u", user)
	p.LayoutBox(800, user)
	time.Sleep(loginReady)
	pick()
	if got := eval(t, p, `u.value + " " + p.value`); got != "bob made-up-2" {
		t.Error("picking one doesn't fill it in")
	}
	// By the keyboard, and only those that begin so.
	eval(t, p, `u.value = p.value = ""; ""`)
	p.KeyInput(user, KeyInputEvent{Text: "a"})
	p.LayoutBox(800, user)
	if p.menu == nil || len(p.menu.Rows) != 1 {
		t.Fatal("typing doesn't bring the account that begins so")
	}
	time.Sleep(loginReady)
	p.KeyInput(user, KeyInputEvent{Key: "ArrowDown"})
	p.KeyInput(user, KeyInputEvent{Key: "Enter"})
	if got := eval(t, p, `u.value + " " + p.value`); got != "ann made-up-1" || len(a.sent) != 0 {
		t.Errorf("the key Enter doesn't pick one, or sent the form (%d)", len(a.sent))
	}
}

// A form that a script sends: it goes once an answer has come.
func TestLoginByScript(t *testing.T) {
	const page = `<!doctype html><body><div id="d"><input id="u" name="user"><input id="p" name="pass" type="password"><button id="b" onclick="go()">Go</button></div><script>
	function go() { fetch(p.value == "right" ? "/ok" : "/no").then((r) => { if (r.ok) d.remove(); }); }</script><p id="t">x`
	srv := loginServer(t, map[string]string{"/": page, "/ok": "ok"})
	for _, right := range []bool{true, false} {
		a := &accounts{}
		p := openLogin(t, srv.URL+"/", a)
		typed := func(id, text string) {
			n := p.Doc.ByID(id)
			clickOn(t, p, id, nil)
			for _, r := range text {
				p.KeyInput(n, KeyInputEvent{Text: string(r)})
			}
		}
		typed("u", "dan")
		typed("p", map[bool]string{true: "right", false: "wrong"}[right])
		p.LayoutBox(800, nil)
		clickOn(t, p, "b", nil)
		got := ticked(p, map[bool]time.Duration{true: 5 * time.Second, false: 800 * time.Millisecond}[right], func() bool { return len(a.sent) > 0 })
		if got != right {
			t.Errorf("right: %v, told of it: %v", right, got)
		} else if right && (!a.done[0] || a.sent[0].Username != "dan" || a.sent[0].Password != "right") {
			t.Errorf("%v, done: %v", a.sent[0], a.done[0])
		}
	}
}

func TestLoginChange(t *testing.T) {
	const page = `<!doctype html><body><form id="f" action="/x" onsubmit="event.preventDefault"><input id="u" name="u" value="ann"><input id="a" type="password" name="a"><input id="b" type="password" name="b"><input id="c" type="password" name="c"></form>`
	srv := loginServer(t, map[string]string{"/": page})
	for vals, want := range map[string]string{
		"old,new,new": "old>new", "new,new,": ">new", "one,,": ">one", "old,new,": "old>new", "same,same,same": ">same", ",,": "",
	} {
		a := &accounts{}
		p := openLogin(t, srv.URL+"/", a)
		v := strings.Split(vals, ",")
		eval(t, p, fmt.Sprintf(`a.value = %q; b.value = %q; c.value = %q; f.submit(); ""`, v[0], v[1], v[2]))
		got := ""
		if len(a.sent) > 0 {
			got = a.sent[0].Old + ">" + a.sent[0].Password
		}
		if got != want {
			t.Errorf("%s: %q, want %q", vals, got, want)
		}
	}
	if s := fmt.Sprintf("%v %+v %#v", SignIn{Login: Login{"u", "hidden"}, Old: "hidden"}, Login{"u", "hidden"}, SignIn{Old: "hidden"}); strings.Contains(s, "hidden") {
		t.Error("printing shows a password: " + s)
	}
}
