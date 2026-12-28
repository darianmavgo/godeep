package gomiumgio

import (
	"context"
	"errors"
	"fmt"
	"image"
	"strings"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/io/pointer"

	"godeep/fs/memfs"
	"godeep/pkg/settings"
	"github.com/darianmavgo/gomium/web/content"
)

// pushes clicks a button of the dialog, once it can be.
func (r *settingsRig) pushes(name string) {
	r.t.Helper()
	r.frame(time.Second, r.win.Frame)
	at, ok := r.win.tab().autos.at[name]
	if !ok {
		r.t.Fatalf("no button %q in %v", name, r.win.tab().autos.at)
	}
	c := at.Min.Add(at.Size().Div(2)).Add(image.Pt(0, int(stripH)))
	p := f32.Pt(float32(c.X), float32(c.Y))
	r.router.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: p},
		pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: p})
	r.run()
	r.win.awaitHistory(r.t.Context())
	r.run()
}

// until runs the window till ok.
func (r *settingsRig) until(what string, ok func() bool) {
	r.t.Helper()
	for end := time.Now().Add(5 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			r.t.Fatal("not in time:", what)
		}
		r.run()
		r.win.awaitHistory(r.t.Context())
	}
}

func (r *settingsRig) asks() bool {
	s := &r.win.tab().autos
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ask != nil
}

func (r *settingsRig) explains() bool {
	s := &r.win.tab().autos
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.tells
}

func TestAutomaticSignIn(t *testing.T) {
	srv, st, ctx := loginSite(t), settings.Open(memfs.New("GODEEPDATA")), t.Context()
	save := func(user, password string) {
		t.Helper()
		if err := st.WebLoginSave(ctx, madeLogin(srv.URL, user, password, "")); err != nil {
			t.Fatal(err)
		}
	}
	save("ann", "made-up-1")
	r := openWith(t, st, srv.URL+"/")
	ask := func(mediation string) {
		t.Helper()
		r.do(fmt.Sprintf(`globalThis.got = "waits"; navigator.credentials.get({ password: true, mediation: %q }).then((c) => { got = c ? c.type + " " + c.id + " " + c.password : "none"; }, (e) => { got = e.name; }); 1`, mediation))
	}
	got := func(want string) {
		t.Helper()
		r.until("the answer "+want, func() bool { return r.eval(`got`) == want })
	}

	// Till they have been told, they are asked, and a silent request gets none.
	ask("silent")
	got("none")
	ask("optional")
	r.until("the question", r.asks)
	r.pushes("Cancel")
	got("none")
	ask("optional")
	r.until("the question", r.asks)
	r.do(`globalThis.second = ""; navigator.credentials.get({ password: true }).catch((e) => { second = e.name; }); 1`)
	if s := r.eval(`second`); s != "InvalidStateError" {
		t.Errorf("a second request: %q", s)
	}
	r.pushes("Sign in")
	got("password ann made-up-1")
	r.until("the explanation", r.explains)
	r.pushes("OK, got it")
	if r.explains() || r.value(autoSignIn) != "true" {
		t.Error("OK leaves it on")
	}

	// From now on it goes by itself, and says so.
	ask("silent")
	got("password ann made-up-1")
	if as := r.win.tab().signedAs; as != "ann" {
		t.Errorf("the bubble names %q", as)
	}
	r.frame(4*time.Second, r.win.Frame)
	r.run()
	if as := r.win.tab().signedAs; as != "" {
		t.Error("the bubble stays")
	}

	// A program that drives the browser gets nothing.
	r.win.ensureFetcher().Automated = func(time.Time) bool { return true }
	ask("optional")
	got("none")
	r.win.ensureFetcher().Automated = nil

	// After signing out the person picks again.
	r.do(`navigator.credentials.preventSilentAccess(); 1`)
	r.win.awaitHistory(ctx)
	ask("silent")
	got("none")
	ask("optional")
	r.until("the question", r.asks)
	r.pushes("ann")
	got("password ann made-up-1")
	ask("silent")
	got("password ann made-up-1")
	ask("required")
	r.until("the question", r.asks)
	r.pushes("Cancel")
	got("none")

	// Nor after cookies are deleted, until they sign in by hand.
	if err := r.win.profile.clear(ctx, map[string]bool{"cookies": true}, time.Time{}); err != nil {
		t.Fatal(err)
	}
	ask("silent")
	got("none")
	r.signIn(srv.URL+"/", "ann", "made-up-1")
	r.hasQuestion(false)
	ask("silent")
	got("password ann made-up-1")

	// With two of them there is a choice.
	save("bob", "made-up-2")
	save("", "made-up-3")
	ask("silent")
	got("none")
	ask("optional")
	r.until("the question", r.asks)
	r.pushes("bob")
	got("password bob made-up-2")

	// A page can store one: a known one is changed, another is asked for.
	r.do(`navigator.credentials.store(new PasswordCredential({ id: "bob", password: "made-up-4" })); 1`)
	r.hasQuestion(false)
	r.do(`navigator.credentials.store(new PasswordCredential({ id: "cid", password: "made-up-5" })); 1`)
	if q := r.hasQuestion(true); q.Username != "cid" || q.update {
		t.Error("the question is another")
	}
	r.answer("Save")
	all, err := st.WebLoginsOf(ctx, srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	has := map[string]string{}
	for _, l := range all {
		has[l.Username] = l.Password
	}
	if len(has) != 4 || has["bob"] != "made-up-4" || has["cid"] != "made-up-5" {
		t.Errorf("%d are kept, not as they should be", len(has))
	}
	// A page that goes takes its question with it.
	ask("optional")
	r.until("the question", r.asks)
	r.win.tab().navigate(srv.URL+"/change", true)
	r.until("the end of the question", func() bool { return !r.asks() })
}

// Whoever turns it off is asked every time.
func TestAutomaticSignInOff(t *testing.T) {
	srv, st, ctx := loginSite(t), settings.Open(memfs.New("GODEEPDATA")), t.Context()
	if err := st.WebLoginSave(ctx, madeLogin(srv.URL, "ann", "made-up-1", "")); err != nil {
		t.Fatal(err)
	}
	r := openWith(t, st, srv.URL+"/")
	const ask = `globalThis.got = "waits"; navigator.credentials.get({ password: true, mediation: "silent" }).then((c) => { got = String(c && c.id); }); 1`
	r.do(ask)
	r.until("the answer", func() bool { return r.eval(`got`) == "null" })
	r.signIn(srv.URL+"/", "ann", "made-up-1") // it could have gone by itself
	r.until("the explanation", r.explains)
	r.pushes("Turn off")
	if r.value(autoSignIn) != "false" || r.explains() {
		t.Error("it is still on")
	}
	r.do(ask)
	r.until("the answer", func() bool { return r.eval(`got`) == "null" })
	r.do(strings.Replace(ask, "silent", "optional", 1))
	r.until("the question", r.asks)
	r.pushes("Sign in")
	r.until("the answer", func() bool { return r.eval(`got`) == "ann" })
	r.win.tab().navigate(passwordsPrefs, true)
	r.run()
	if got := r.eval(`auto.ariaChecked`); got != "false" {
		t.Error("the setting shows", got)
	}
	r.do(`auto.click(); 1`)
	if r.value(autoSignIn) != "true" {
		t.Error("the setting can't be turned on")
	}
	r.win.tab().navigate(srv.URL+"/", true)
	r.run()
	r.do(strings.Replace(ask, "silent", "optional", 1))
	r.until("the answer without a question", func() bool { return r.eval(`got`) == "ann" })
	if r.asks() {
		t.Error("it asks")
	}
}

// The form at chrome://password-manager.
func TestEditPasswords(t *testing.T) {
	st, ctx := settings.Open(memfs.New("GODEEPDATA")), t.Context()
	if err := st.WebLoginsSave(ctx, []settings.WebLogin{madeLogin("https://a.example.com", "ann", "made-up-1", "a <note>"), madeLogin("https://a.example.com", "bob", "made-up-2", "")}); err != nil {
		t.Fatal(err)
	}
	if err := st.WebLoginNever(ctx, "https://new.test", true); err != nil {
		t.Fatal(err)
	}
	r := openWith(t, st, passwordsOf+"example.com")
	kept := func(want ...string) {
		t.Helper()
		all, err := st.WebLoginsAll(ctx)
		if err != nil {
			t.Fatal(err)
		}
		has := map[string]bool{}
		for _, l := range all {
			has[l.Origin+" "+l.Username+" "+l.Password+" "+l.Note] = true
		}
		for _, w := range want {
			if !has[w] {
				t.Errorf("%q isn't kept", w)
			}
		}
		if len(all) != len(want) {
			t.Errorf("%d are kept, want %d", len(all), len(want))
		}
	}
	const typed = `for (const f of [fsite, fuser, fpass, fnote]) f.dispatchEvent(new Event("input"));`
	const can = `formsave.hasAttribute("href")`
	if got := r.eval(`[...document.querySelectorAll(".note")].map((e) => e.textContent).join("|")`); got != "No note added|a <note>" {
		t.Errorf("the notes are %q", got)
	}
	r.do(`[...document.querySelectorAll(".edit")].at(-1).click(); 1`)
	if got := r.eval(`[form.hidden, formtitle.textContent, fuser.value, fpass.type, fpass.value, fnote.value, ` + can + `].join()`); got != "false,Edit password,ann,password,made-up-1,a <note>,true" {
		t.Fatalf("the form is %q", got)
	}
	for change, want := range map[string]string{
		`fuser.value = "bob"`:                                       "false,You already saved a password with this username for a.example.com,",
		`fuser.value = "ann"; fpass.value = ""`:                     "false,,",
		`fpass.value = "made-up-1"; fnote.value = "n".repeat(1001)`: "false,,1001/1000",
		`fnote.value = "n".repeat(1000)`:                            "true,,1000/1000",
	} {
		if got := r.eval(`fuser.value = "ann"; fpass.value = "made-up-1"; fnote.value = ""; ` + change + `; ` + typed + ` [` + can + `, userbad.textContent, notefoot.lastChild.textContent].join()`); got != want {
			t.Errorf("%s: %q, want %q", change, got, want)
		}
	}
	r.do(`fuser.value = "cid"; fpass.value = "made-up-3"; fnote.value = "zebra"; ` + typed + ` formsave.click(); 1`)
	kept("https://a.example.com cid made-up-3 zebra", "https://a.example.com bob made-up-2 ")
	if got := r.eval(`[...document.querySelectorAll(".login input[aria-label=Username]")].map((e) => e.value).join()`); !strings.Contains(got, "cid") || strings.Contains(got, "ann") {
		t.Errorf("the page shows %q", got)
	}
	for _, h := range r.win.tab().history {
		if strings.Contains(h, "made-up") {
			t.Error("a password is in an address")
		}
	}

	r.win.tab().navigate(PasswordsURL, true)
	r.run()
	r.do(`add.click(); 1`)
	for site, want := range map[string]string{
		"example":           "false,Did you mean example.com?",
		"ftp://a.test":      "false,Not a valid web address",
		"a b.test":          "false,Not a valid web address",
		"a.example.com":     "true,",
		"127.0.0.1:81/x":    "true,",
		"https://new.test/": "true,",
	} {
		if got := r.eval(fmt.Sprintf(`fsite.value = %q; fuser.value = "ann"; fpass.value = "x"; `+typed+` fsite.dispatchEvent(new Event("blur")); [`+can+`, sitebad.textContent].join()`, site)); got != want {
			t.Errorf("%s: %q, want %q", site, got, want)
		}
	}
	if got := r.eval(`fsite.value = "a.example.com"; fuser.value = "bob"; ` + typed + can); got != "false" {
		t.Error("one that is there can be added")
	}
	r.do(`fsite.value = "new.test/in?a=b"; fuser.value = " dora "; fpass.value = "made-up-4"; fnote.value = "mine"; ` + typed + ` formsave.click(); 1`)
	kept("https://a.example.com cid made-up-3 zebra", "https://a.example.com bob made-up-2 ", "https://new.test dora made-up-4 mine")
	if never, _ := st.WebLoginNevers(ctx); len(never) != 0 {
		t.Error("the site stays one whose passwords aren't saved")
	}

	r.win.ensureFetcher().Automated = func(time.Time) bool { return true }
	r.win.tab().navigate(passwordsOf+"example.com", true)
	r.run()
	r.do(`[...document.querySelectorAll(".edit")].at(-1).click(); 1`)
	if got := r.eval(`form.hidden + " " + document.documentElement.outerHTML.includes("zebra")`); got != "true false" {
		t.Error("a program sees them:", got)
	}
}

func TestImportAndExport(t *testing.T) {
	st, ctx := settings.Open(memfs.New("GODEEPDATA")), t.Context()
	if err := st.WebLoginSave(ctx, madeLogin("https://a.test", "ann", "made-up-1", "mine")); err != nil {
		t.Fatal(err)
	}
	r := openWith(t, st, passwordsPrefs)
	w := r.win.tab()
	file, deleted, out := "", "", ""
	r.win.opt.ChooseFiles = func(context.Context, content.FileAsk) ([]content.ChosenFile, error) {
		switch file {
		case "":
			return nil, nil
		case "broken":
			return nil, errors.New("no")
		}
		return []content.ChosenFile{{Name: "in.csv", Path: "/x/in.csv", Data: []byte(file)}}, nil
	}
	r.win.opt.Files = &FileManager{Delete: func(p string) error { deleted = p; return nil },
		SaveOwn: func(_ context.Context, name string, data []byte) (string, error) {
			out = name + "\n" + string(data)
			return "/x/" + name, nil
		}}
	w.opt = r.win.opt
	shown := func() bool { return r.eval(`imported.hidden`) == "false" }
	says := func(want string) {
		t.Helper()
		r.until("the dialog", shown)
		if got := r.eval(`importtitle.textContent + "|" + importtext.textContent + "|" + [...document.querySelectorAll("#imported .button")].filter((b) => !b.hidden).map((b) => b.textContent).join()`); got != want {
			t.Errorf("it says %q, want %q", got, want)
		}
	}

	r.do("document.getElementById(`import`).click(); 1")
	if shown() {
		t.Error("nothing was chosen, and there is a dialog")
	}
	file = "url,password\n"
	r.do("document.getElementById(`import`).click(); 1")
	says("Something went wrong|Can't import passwords. Check in.csv and make sure it's formatted correctly.|Close,Select file")
	file = "url,username,password,note\nhttps://a.test,ann,made-up-2,no\nhttps://b.test,bob,made-up-3,yes\nb.test,bob,x\n"
	r.do(`importagain.click(); 1`)
	r.until("the next one", func() bool { return r.eval(`importtitle.textContent`) == "1 existing password found" })
	if r.eval(`importreplace.hasAttribute("href") + " " + importlist.textContent.includes("made-up")`) != "false false" {
		t.Error("nothing is ticked, and nothing should show")
	}
	r.do(`document.querySelector("#importlist input").click(); importreplace.click(); 1`)
	r.until("the end", func() bool { return r.eval(`importtitle.textContent`) == "Import complete" })
	says("Import complete|2 passwords imported to Password Manager on this device|Close,View passwords")
	if got := r.eval(`importlist.textContent`); !strings.Contains(got, "1 password not imported") || !strings.Contains(got, rowBadURL) {
		t.Errorf("the list is %q", got)
	}
	r.do(`importview.click(); 1`)
	if w.currentURL() != PasswordsURL || deleted != "" {
		t.Error("then it shows", w.currentURL(), deleted)
	}

	r.win.tab().navigate(passwordsPrefs, true)
	r.run()
	r.do("document.getElementById(`export`).click(); 1")
	lines := strings.Split(strings.ReplaceAll(out, "\r", ""), "\n")
	if want := "Gomium Passwords.csv|name,url,username,password,note|a.test,https://a.test/,ann,made-up-2,mine|b.test,https://b.test/,bob,made-up-3,yes|"; strings.Join(lines, "|") != want {
		t.Errorf("exported: %q", lines)
	}

	file = "url,username,password\nhttps://c.test,cid,made-up-4\n"
	r.do("document.getElementById(`import`).click(); 1")
	r.until("the end", shown)
	says("Import successful!|1 password imported to Password Manager on this device|Close,View passwords")
	r.do(`deletefile.click(); importclose.click(); 1`)
	if deleted != "/x/in.csv" || w.currentURL() != passwordsPrefs {
		t.Error("deleted is", deleted)
	}
	r.win.ensureFetcher().Automated = func(time.Time) bool { return true }
	out = ""
	r.do("document.getElementById(`export`).click(); 1")
	if out != "" {
		t.Error("a program can export them")
	}
}
