package gomiumgio

import (
	"fmt"
	"image"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/io/pointer"

	"godeep/fs/memfs"
	"godeep/pkg/settings"
)

// loginSite signs in whoever has the password made-up-N, with a page, an error
// or the form again. The accounts are the test's own.
func loginSite(t *testing.T) *httptest.Server {
	const form = `<!doctype html><title>Sign in</title><form id="f" action="/in" method="post"><input id="u" name="user"><input id="p" name="pass" type="password"><button id="b">Sign in</button></form>`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		pass := r.FormValue("pass")
		switch {
		case r.URL.Path == "/change":
			_, _ = fmt.Fprint(w, `<!doctype html><title>Change</title><form id="f" action="/in" method="post"><input id="o" type="password" autocomplete="current-password"><input id="n" name="pass" type="password" autocomplete="new-password"><input id="c" type="password" autocomplete="new-password"><button id="b">Change</button></form>`)
		case r.URL.Path != "/in" || pass == "wrong":
			_, _ = fmt.Fprint(w, form)
		case pass == "refused":
			w.WriteHeader(http.StatusForbidden)
			_, _ = fmt.Fprint(w, `<!doctype html><title>No</title>no`)
		default:
			_, _ = fmt.Fprint(w, `<!doctype html><title>In</title><p>Welcome`)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

// hasQuestion waits for the question about a password to come up, or not to.
func (r *settingsRig) hasQuestion(want bool) *saveQuestion {
	r.t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		r.run()
		r.win.awaitHistory(r.t.Context())
		if r.run(); !want || r.win.tab().signs.shown != nil {
			break
		}
	}
	q := r.win.tab().signs.shown
	if (q != nil) != want {
		r.t.Fatalf("the question is there: %v, want %v", q != nil, want)
	}
	return q
}

// answer clicks a button of the question, once it can be.
func (r *settingsRig) answer(name string) {
	r.t.Helper()
	at, ok := r.win.tab().signs.at[name]
	if !ok {
		r.t.Fatalf("no button %q", name)
	}
	r.frame(time.Second, r.win.Frame)
	c := at.Min.Add(at.Size().Div(2)).Add(image.Pt(0, int(stripH)))
	p := f32.Pt(float32(c.X), float32(c.Y))
	r.router.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: p},
		pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: p})
	r.run()
	r.win.awaitHistory(r.t.Context())
	r.run()
}

func (r *settingsRig) signIn(address, user, pass string) {
	r.t.Helper()
	r.win.tab().navigate(address, true)
	r.run()
	r.do(fmt.Sprintf(`u.value = %q; p.value = %q; b.click(); 1`, user, pass))
}

func TestPasswordsAreSaved(t *testing.T) {
	srv, st, ctx := loginSite(t), settings.Open(memfs.New("GODEEPDATA")), t.Context()
	r := openWith(t, st, srv.URL+"/")
	kept := func(want string) {
		t.Helper()
		all, err := st.WebLoginsOf(ctx, srv.URL)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, l := range all {
			got = append(got, l.Username+"="+l.Password)
		}
		if strings.Join(got, " ") != want {
			t.Errorf("%d are kept, not as they should be", len(got))
		}
	}

	r.signIn(srv.URL+"/", "ann", "wrong")
	r.hasQuestion(false)
	r.signIn(srv.URL+"/", "ann", "refused")
	r.hasQuestion(false)

	r.signIn(srv.URL+"/", "ann", "made-up-1")
	if q := r.hasQuestion(true); q.update || q.Username != "ann" {
		t.Error("the question is another")
	}
	r.answer("Save")
	kept("ann=made-up-1")
	r.hasQuestion(false)

	r.signIn(srv.URL+"/", "ann", "made-up-1") // known
	r.hasQuestion(false)
	if all, _ := st.WebLoginList(ctx); len(all) != 1 || all[0].Used != 2 || all[0].Action != srv.URL+"/in" {
		t.Errorf("used: %+v", all)
	}

	r.signIn(srv.URL+"/", "ann", "made-up-2")
	if q := r.hasQuestion(true); !q.update {
		t.Error("it doesn't ask to update")
	}
	r.answer("No thanks")
	kept("ann=made-up-1")
	r.signIn(srv.URL+"/", "ann", "made-up-2")
	r.hasQuestion(true)
	r.answer("Update password")
	kept("ann=made-up-2")

	r.win.tab().navigate(srv.URL+"/change", true)
	r.run()
	r.do(`o.value = "made-up-2"; n.value = c.value = "made-up-3"; b.click(); 1`)
	if q := r.hasQuestion(true); !q.update || q.Username != "ann" {
		t.Error("a changed password isn't put to its account")
	}
	r.answer("Update password")
	kept("ann=made-up-3")

	// With the offer turned off nothing is asked.
	f := r.win.ensureFetcher()
	was := f.Mode()
	f.SetMode(was.With(savePasswords, "false"))
	r.signIn(srv.URL+"/", "bob", "made-up-4")
	r.hasQuestion(false)
	f.SetMode(was)

	// Whoever drives the browser is not asked, and can't answer.
	r.win.ensureFetcher().Automated = func(time.Time) bool { return true }
	r.signIn(srv.URL+"/", "bob", "made-up-4")
	r.hasQuestion(false)
	r.win.ensureFetcher().Automated = nil

	r.signIn(srv.URL+"/", "bob", "made-up-4")
	r.hasQuestion(true)
	r.answer("Never")
	kept("ann=made-up-3")
	r.signIn(srv.URL+"/", "bob", "made-up-4")
	r.hasQuestion(false)
	if n, err := st.WebLoginNevers(ctx); err != nil || len(n) != 1 || n[0] != srv.URL {
		t.Errorf("never: %q, %v", n, err)
	}

	// What is saved comes back into the form.
	r.win.tab().navigate(srv.URL+"/", true)
	r.run()
	for end := time.Now().Add(5 * time.Second); r.eval(`p.matches(":autofill")`) != "true"; r.run() {
		if time.Now().After(end) {
			t.Fatal("nothing is filled in")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if got := r.eval(`u.value + p.value`); got != "" {
		t.Error("the page can read it before a click")
	}
}

func TestPasswordsPage(t *testing.T) {
	st, ctx := settings.Open(memfs.New("GODEEPDATA")), t.Context()
	for _, l := range [][3]string{{"https://a.example.com", "ann", "made-up-1"}, {"https://b.example.com", "bob", "made-up-2"}, {"https://other.test", "ann", "made-up-3"}} {
		if err := st.WebSecretSet(ctx, l[0], l[1], l[2]); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.WebLoginNever(ctx, "https://never.test", true); err != nil {
		t.Fatal(err)
	}
	r := openWith(t, st, PasswordsURL)
	const rows = `[...document.querySelectorAll("#list .row")].filter((e) => !e.hidden).map((e) => e.innerText.trim()).join("|")`
	if got := r.eval(rows); !strings.Contains(got, "example.com") || !strings.Contains(got, "2 accounts") || !strings.Contains(got, "other.test") {
		t.Fatalf("the list is %q", got)
	}
	r.do(`search.value = "BOB"; search.dispatchEvent(new Event("input")); 1`)
	if got := r.eval(rows); !strings.Contains(got, "example.com") || strings.Contains(got, "other") {
		t.Errorf("found: %q", got)
	}
	r.do(`document.querySelector("#list .row").click(); 1`)
	if got := r.win.tab().currentURL(); got != passwordsOf+"example.com" {
		t.Fatal("it opened", got)
	}
	secret := func() string {
		return r.eval(`[document.documentElement.outerHTML.includes("made-up"), ...[...document.querySelectorAll(".login input[id]")].map((e) => e.type)].join()`)
	}
	if got := secret(); got != "false,password,password" {
		t.Error("before anybody asks:", got)
	}
	all, err := st.WebLoginList(ctx)
	if err != nil {
		t.Fatal(err)
	}
	id := func(user string) (n int64) {
		for _, l := range all {
			if l.Username == user && passwordsGroup(l.Origin) == "example.com" {
				n = l.ID
			}
		}
		return n
	}
	field := fmt.Sprintf(`document.getElementById("password-%d")`, id("bob"))
	show := fmt.Sprintf(`document.getElementById("show-%d").click(); 1`, id("bob"))

	r.win.ensureFetcher().Automated = func(time.Time) bool { return true }
	r.do(show)
	if got := secret(); got != "false,password,password" {
		t.Error("a program sees it:", got)
	}
	r.win.ensureFetcher().Automated = nil
	r.do(show)
	if got := r.eval(field + `.type + " " + ` + field + `.value`); got != "text made-up-2" {
		t.Errorf("shown is %q", got)
	}
	r.do(show)
	if got := secret(); got != "false,password,password" {
		t.Error("hidden again:", got)
	}

	r.do(fmt.Sprintf(`document.getElementById("delete-%d").click(); 1`, id("bob")))
	if got := r.eval(`shade.hidden`); got != "false" {
		t.Error("it doesn't ask before it deletes")
	}
	r.do(`cancel.click(); 1`)
	if left, _ := st.WebLoginList(ctx); len(left) != 3 {
		t.Error("deleted without a yes")
	}
	for _, user := range []string{"bob", "ann"} {
		r.do(fmt.Sprintf(`document.getElementById("delete-%d").click(); really.click(); 1`, id(user)))
	}
	if left, _ := st.WebLoginList(ctx); len(left) != 1 || left[0].Origin != "https://other.test" {
		t.Errorf("left are %+v", left)
	}
	if got := r.win.tab().currentURL(); got != PasswordsURL {
		t.Error("after the last one the page is", got)
	}

	r.do(`document.getElementById("settings").click(); 1`)
	if got := r.eval(`save.ariaChecked + document.querySelectorAll(".never").length`); got != "true1" {
		t.Error("the settings are", got)
	}
	r.do(`document.querySelector(".never a").click(); 1`)
	r.do(`save.click(); 1`)
	if got := r.eval(`save.ariaChecked + document.querySelectorAll(".never").length`); got != "false0" || r.value(savePasswords) != "false" {
		t.Error("the settings are", got)
	}

	// A web page can't ask for any of it.
	srv := loginSite(t)
	r.win.tab().navigate(srv.URL+"/", true)
	r.run()
	r.win.tab().navigate(string(passwordsDoes("delete", id("ann"))), true)
	r.run()
	if left, _ := st.WebLoginList(ctx); len(left) != 1 {
		t.Error("a page can delete a password")
	}
	r.signIn(srv.URL+"/", "ann", "made-up-1") // and with the setting off nothing asks
	r.hasQuestion(false)
}
