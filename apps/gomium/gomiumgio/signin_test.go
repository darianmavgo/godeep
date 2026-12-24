package gomiumgio

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

// accounts are the sessions of a site that people sign in to.
type accounts struct {
	mu       sync.Mutex
	sessions map[string]string // cookie → who
	codes    map[string]string // given once: code → who, or what it was asked with
}

func newAccounts() *accounts {
	return &accounts{sessions: map[string]string{}, codes: map[string]string{}}
}

func (a *accounts) put(m map[string]string, v string) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	k := rand.Text()
	m[k] = v
	return k
}

func (a *accounts) take(code string) (string, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	v, ok := a.codes[code]
	delete(a.codes, code)
	return v, ok
}

// signIn gives the browser a session that stays after a restart.
func (a *accounts) signIn(w http.ResponseWriter, who string) {
	http.SetCookie(w, &http.Cookie{Name: "__Host-session", Value: a.put(a.sessions, who), Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: 86400})
}

func (a *accounts) who(r *http.Request) string {
	c, err := r.Cookie("__Host-session")
	if err != nil {
		return ""
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.sessions[c.Value]
}

func sendHTML(w http.ResponseWriter, format string, args ...any) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprintf(w, "<!doctype html><style>input,button,a{display:block;width:300px;height:30px;margin:10px}</style>"+format, args...)
}

// home is a page that only who is signed in sees; others go to /login.
func (a *accounts) home(w http.ResponseWriter, r *http.Request) {
	who := a.who(r)
	if who == "" {
		http.Redirect(w, r, "/login?next="+url.QueryEscape(r.URL.RequestURI()), http.StatusFound)
		return
	}
	sendHTML(w, `<title>Hello %s</title><p>You are signed in.`, who)
}

// A password, then a code, with redirects between them, and the site knows
// who it is after Gomium has been restarted.
func TestSignInPassword(t *testing.T) {
	s, a := newWebSite(t), newAccounts()
	s.at("app.test", a.home)
	s.at("app.test/login", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			form := rand.Text()
			http.SetCookie(w, &http.Cookie{Name: "form", Value: form, Path: "/login", Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode})
			http.SetCookie(w, &http.Cookie{Name: "visit", Value: "1", Path: "/", Secure: true})
			sendHTML(w, `<title>Sign in</title><form method=post><input type=hidden name=form value=%s>
				<input id=user name=user autocomplete=username><input id=password type=password name=password><button id=go>Next</button></form>`, form)
			return
		}
		if c, err := r.Cookie("form"); err != nil || c.Value != r.PostFormValue("form") || r.Header.Get("Origin") != "https://app.test" {
			http.Error(w, "not from this site's form", http.StatusForbidden)
			return
		}
		if r.PostFormValue("user") != "ada" || r.PostFormValue("password") != "corréct & horse+1" {
			sendHTML(w, `<title>Wrong password</title><a id=again href="%s">Try again</a>`, r.URL.RequestURI())
			return
		}
		http.SetCookie(w, &http.Cookie{Name: "half", Value: a.put(a.codes, "ada"), Path: "/code", Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: 300})
		http.Redirect(w, r, "/code?"+r.URL.RawQuery, http.StatusSeeOther)
	})
	s.at("app.test/code", func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie("half")
		if err != nil {
			http.Error(w, "no password yet", http.StatusForbidden)
			return
		}
		if r.Method != http.MethodPost {
			sendHTML(w, `<title>Code</title><form method=post><input id=code name=code inputmode=numeric autocomplete=one-time-code maxlength=6 autofocus></form>`)
			return
		}
		who, ok := a.take(c.Value)
		if !ok || r.PostFormValue("code") != "123456" {
			http.Error(w, "wrong code", http.StatusForbidden)
			return
		}
		http.SetCookie(w, &http.Cookie{Name: "half", Path: "/code", MaxAge: -1})
		a.signIn(w, who)
		http.Redirect(w, r, r.URL.Query().Get("next"), http.StatusSeeOther)
	})
	st := s.profile()
	b := s.open(t, st, "https://app.test/inbox?folder=1&x=y")
	b.title("Sign in")
	b.write("user", "ada")
	b.write("password", "wrong")
	b.click("go")
	b.title("Wrong password")
	b.click("again")
	b.title("Sign in")
	b.write("user", "ada")
	b.write("password", "corréct & horse+1")
	b.enter()
	b.title("Code")
	if !b.wait(5*time.Second, func() bool { return b.win.tab().web.typing() }) {
		t.Fatal("the code's field doesn't have the keys")
	}
	b.keys("1234567") // it takes six
	b.enter()
	b.title("Hello ada")
	if got := b.win.tab().currentURL(); got != "https://app.test/inbox?folder=1&x=y" {
		t.Errorf("signed in at %s", got)
	}
	b.quit()

	b = s.open(t, st, "https://app.test/")
	b.title("Hello ada")
	last := s.asked("GET https://app.test/ ")
	if len(last) != 1 || strings.Contains(last[0], "visit=") || strings.Contains(last[0], "half=") {
		t.Errorf("after a restart the site got %v", last)
	}
	b.quit()

	b = s.open(t, s.profile(), "https://app.test/") // someone else's profile
	b.title("Sign in")
}

// The page shows a code, a phone that is signed in approves it, and the page
// goes on by itself: through another host, as Facebook's and Google's do.
func TestSignInWithPhone(t *testing.T) {
	s, a := newWebSite(t), newAccounts()
	var mu sync.Mutex
	approved := map[string]string{}
	s.at("app.test", a.home)
	s.at("app.test/login", func(w http.ResponseWriter, r *http.Request) {
		sendHTML(w, `<title>Scan the code</title><canvas id=qr width=100 height=100 data-code=%q></canvas><p id=state>Waiting<script>
			const code = qr.dataset.code;
			(async () => {
				for (;;) {
					const r = await fetch("/poll", { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ code }) });
					const a = await r.json();
					if (r.ok && a.state === "APPROVED") { state.textContent = "Approved"; window.location = a.next; return; }
					await new Promise((r) => setTimeout(r, 40));
				}
			})();</script>`, rand.Text())
	})
	s.at("app.test/poll", func(w http.ResponseWriter, r *http.Request) {
		var ask struct{ Code string }
		_ = json.NewDecoder(r.Body).Decode(&ask)
		mu.Lock()
		who := approved[ask.Code]
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if who == "" {
			w.WriteHeader(http.StatusAccepted)
			_, _ = io.WriteString(w, `{"state":"PENDING","next":null}`)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"state": "APPROVED", "next": "https://id.test/finish?code=" + a.put(a.codes, who)})
	})
	s.at("app.test/approve", func(w http.ResponseWriter, r *http.Request) {
		if who := a.who(r); who != "" && r.Method == http.MethodPost {
			mu.Lock()
			approved[r.PostFormValue("code")] = who
			mu.Unlock()
		}
	})
	s.at("id.test/finish", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://app.test/finish?"+r.URL.RawQuery, http.StatusFound)
	})
	s.at("app.test/finish", func(w http.ResponseWriter, r *http.Request) {
		who, ok := a.take(r.URL.Query().Get("code"))
		if !ok {
			http.Error(w, "used", http.StatusForbidden)
			return
		}
		a.signIn(w, who)
		http.Redirect(w, r, "/", http.StatusFound)
	})
	b := s.open(t, s.profile(), "https://app.test/")
	b.title("Scan the code")
	if !b.wait(10*time.Second, func() bool { return len(s.asked("POST https://app.test/poll")) > 3 }) {
		t.Fatal("the page doesn't ask")
	}
	b.has("qr")
	form := url.Values{"code": {b.win.tab().web.page.Doc.ByID("qr").Get("data-code")}}
	phone, _ := http.NewRequest(http.MethodPost, "https://app.test/approve", strings.NewReader(form.Encode()))
	phone.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	phone.AddCookie(&http.Cookie{Name: "__Host-session", Value: a.put(a.sessions, "grace")})
	tr := s.transport()
	defer tr.CloseIdleConnections()
	res, err := tr.RoundTrip(phone)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	b.title("Hello grace")
}

// provider is id.test, which other sites let people sign in with. It knows
// nobody at first, and gives a code to the page that asked.
func provider(s *webSite, a *accounts) {
	s.at("id.test/authorize", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if r.Method == http.MethodPost && r.PostFormValue("user") != "" {
			a.signIn(w, r.PostFormValue("user"))
			http.Redirect(w, r, r.URL.RequestURI(), http.StatusSeeOther)
			return
		}
		who := a.who(r)
		if who == "" {
			sendHTML(w, `<title>id.test</title><form method=post><input id=user name=user><button id=go>Sign in</button></form>`)
			return
		}
		code := a.put(a.codes, who+" "+q.Get("code_challenge"))
		switch q.Get("mode") {
		case "message":
			sendHTML(w, `<title>One moment</title><script>
				window.opener.postMessage({ code: %q, state: %q }, "https://wrong.example");
				window.opener.postMessage({ code: %q, state: %q }, %q);
				window.close();</script>`, "leaked", q.Get("state"), code, q.Get("state"), q.Get("origin"))
		case "form_post":
			sendHTML(w, `<title>One moment</title><body onload="document.forms[0].submit()"><form method=post action=%q>
				<input type=hidden name=code value=%q><input type=hidden name=state value=%q></form>`, q.Get("redirect_uri"), code, q.Get("state"))
		default:
			http.Redirect(w, r, q.Get("redirect_uri")+"?"+url.Values{"code": {code}, "state": {q.Get("state")}}.Encode(), http.StatusFound)
		}
	})
	s.at("id.test/token", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "https://app.test")
		w.Header().Set("Access-Control-Allow-Headers", "content-type, x-client")
		if r.Method == http.MethodOptions {
			return
		}
		var ask struct{ Code, Verifier string }
		_ = json.NewDecoder(r.Body).Decode(&ask)
		sum := sha256.Sum256([]byte(ask.Verifier))
		had, _ := a.take(ask.Code)
		who, challenge, _ := strings.Cut(had, " ")
		w.Header().Set("Content-Type", "application/json")
		if who == "" || challenge != base64.RawURLEncoding.EncodeToString(sum[:]) {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"error":"invalid_grant"}`)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"token": a.put(a.codes, who)})
	})
}

// with is app.test: /session takes what id.test gave.
func with(s *webSite, a *accounts, login string) {
	s.at("app.test", a.home)
	s.at("app.test/login", func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "none", Value: "1", Path: "/", Secure: true, SameSite: http.SameSiteNoneMode})
		http.SetCookie(w, &http.Cookie{Name: "lax", Value: "1", Path: "/", Secure: true, SameSite: http.SameSiteLaxMode})
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, `<!doctype html><title>Sign in</title><style>button{display:block;width:300px;height:30px}</style>`+login)
	})
	s.at("app.test/session", func(w http.ResponseWriter, r *http.Request) {
		had, _ := a.take(r.PostFormValue("code"))
		who, _, _ := strings.Cut(had, " ")
		if who == "" {
			http.Error(w, "no such code", http.StatusForbidden)
			return
		}
		a.signIn(w, who)
		http.Redirect(w, r, "/", http.StatusSeeOther)
	})
}

// atProvider signs in at id.test, in the tab that shows it.
func (b *browser) atProvider(who string) {
	b.t.Helper()
	b.title("id.test")
	b.write("user", who)
	b.click("go")
}

// "Sign in with…" in a pop-up, which tells the page that opened it and closes.
func TestSignInPopup(t *testing.T) {
	const listen = `<script>
		let popup;
		addEventListener("message", async (e) => {
			if (e.origin !== "https://id.test" || e.source !== popup || e.data.state !== "s1") { document.title = "not from the pop-up: " + e.origin; return; }
			while (!popup.closed) await new Promise((r) => setTimeout(r, 20));
			const r = await fetch("/session", { method: "POST", body: new URLSearchParams({ code: e.data.code }) });
			location.href = r.url;
		});
		const ask = "https://id.test/authorize?mode=message&state=s1&origin=" + encodeURIComponent(location.origin);
	</script>`
	for name, login := range map[string]string{
		"open":  listen + `<button id=with onclick='popup = window.open(ask, "signin", "width=500,height=600")'>Sign in with id.test</button>`,
		"later": listen + `<button id=with onclick='popup = window.open("", "signin", "popup"); setTimeout(() => { popup.location.href = ask; }, 50)'>Sign in with id.test</button>`,
		"set":   listen + `<button id=with onclick='popup = window.open("about:blank"); setTimeout(() => { popup.location = ask; }, 50)'>Sign in with id.test</button>`,
		// The provider sends the pop-up back to the site, which tells its own page.
		"callback": `<script>
			let popup;
			addEventListener("message", (e) => { if (e.origin === location.origin && e.data.code) location.href = "/finish?code=" + e.data.code; });
		</script><button id=with onclick='popup = window.open("https://id.test/authorize?state=s1&redirect_uri=" + encodeURIComponent("https://app.test/callback"))'>Sign in with id.test</button>`,
	} {
		t.Run(name, func(t *testing.T) {
			s, a := newWebSite(t), newAccounts()
			provider(s, a)
			with(s, a, login)
			s.page("app.test/callback", `<!doctype html><script>
				opener.postMessage({ code: new URLSearchParams(location.search).get("code") }, location.origin); close();</script>`)
			s.at("app.test/finish", func(w http.ResponseWriter, r *http.Request) {
				had, _ := a.take(r.URL.Query().Get("code"))
				who, _, _ := strings.Cut(had, " ")
				a.signIn(w, who)
				http.Redirect(w, r, "/", http.StatusFound)
			})
			b := s.open(t, s.profile(), "https://app.test/")
			b.title("Sign in")
			b.click("with")
			b.atProvider("ada")
			b.title("Hello ada")
			if n := b.win.Tabs(); n != 1 {
				t.Errorf("%d tabs are left", n)
			}
		})
	}
}

// "Sign in with…" that takes the whole page there and back: with a code and
// its proof kept in sessionStorage, and with a form that the provider posts.
func TestSignInRedirect(t *testing.T) {
	const proof = `<button id=with>Sign in with id.test</button><script type=module>
		const b64 = (b) => btoa(String.fromCharCode(...new Uint8Array(b))).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");
		document.getElementById("with").addEventListener("click", async () => {
			const verifier = b64(crypto.getRandomValues(new Uint8Array(32))), state = crypto.randomUUID();
			sessionStorage.setItem("signin", JSON.stringify({ verifier, state }));
			const q = new URLSearchParams({ state, redirect_uri: location.origin + "/callback",
				code_challenge: b64(await crypto.subtle.digest("SHA-256", new TextEncoder().encode(verifier))) });
			location.assign("https://id.test/authorize?" + q);
		});</script>`
	const callback = `<!doctype html><title>Callback</title><script type=module>
		const q = new URLSearchParams(location.search), had = JSON.parse(sessionStorage.getItem("signin") || "{}");
		history.replaceState(null, "", "/callback");
		if (q.get("state") !== had.state) document.title = "wrong state";
		else {
			const r = await fetch("https://id.test/token", { method: "POST", headers: { "Content-Type": "application/json", "X-Client": "app" },
				body: JSON.stringify({ code: q.get("code"), verifier: had.verifier }) });
			const { token, error } = await r.json();
			if (error) document.title = error;
			else location.replace((await fetch("/session", { method: "POST", body: new URLSearchParams({ code: token }) })).url);
		}</script>`
	t.Run("proof", func(t *testing.T) {
		s, a := newWebSite(t), newAccounts()
		provider(s, a)
		with(s, a, proof)
		s.page("app.test/callback", callback)
		b := s.open(t, s.profile(), "https://app.test/")
		b.title("Sign in")
		b.click("with")
		b.atProvider("ada")
		b.title("Hello ada")
		if n := len(s.asked("OPTIONS https://id.test/token")); n != 1 {
			t.Errorf("the provider was asked %d times whether app.test may send that", n)
		}
	})
	t.Run("form", func(t *testing.T) {
		s, a := newWebSite(t), newAccounts()
		provider(s, a)
		with(s, a, `<button id=with onclick='location.href = "https://id.test/authorize?mode=form_post&state=s1&redirect_uri=" + encodeURIComponent("https://app.test/session")'>Sign in with id.test</button>`)
		b := s.open(t, s.profile(), "https://app.test/")
		b.title("Sign in")
		b.click("with")
		b.atProvider("ada")
		b.title("Hello ada")
		if got := s.asked("POST https://app.test/session"); len(got) != 1 || !strings.Contains(got[0], "none=1") || strings.Contains(got[0], "lax=1") {
			t.Errorf("the provider's form brought %v, want the cookie none and not lax", got)
		}
	})
}

// A form that slides in when a button is pressed, takes the focus once it has
// arrived, and is typed into at once; and a page whose field has the focus
// from its markup, typed into while a script holds the page up.
func TestSignInWhileItMoves(t *testing.T) {
	waitLikeTheWindow(t)
	s := newWebSite(t)
	s.at("app.test/slow.js", func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(400 * time.Millisecond)
		w.Header().Set("Content-Type", "text/javascript")
		_, _ = io.WriteString(w, `document.documentElement.dataset.ready = "1"`)
	})
	s.at("app.test/password", func(w http.ResponseWriter, r *http.Request) {
		if r.PostFormValue("password") != "" {
			sendHTML(w, `<title>Hello %s, %s</title>`, r.PostFormValue("user"), r.PostFormValue("password"))
			return
		}
		sendHTML(w, `<title>Password</title><form method=post><input type=hidden name=user value=%q><input id=password type=password name=password autofocus></form>
			<script src=/slow.js></script>`, r.PostFormValue("user"))
	})
	s.page("app.test/", `<!doctype html><title>Choose</title><style>
		#views { width: 400px; overflow: hidden; white-space: nowrap } .view { display: inline-block; width: 400px; transition: transform .25s ease }
		.next .view { transform: translateX(-400px) } input, button { width: 300px; height: 30px }</style>
		<div id=views><div class=view><button id=other>Use another account</button></div><div class=view id=form></div></div>
		<script src=/slow.js defer></script><script>
		other.addEventListener("click", () => {
			form.innerHTML = '<form method=post action=/password><input id=user name=user disabled></form>';
			form.addEventListener("transitionend", () => { user.disabled = false; user.focus(); }, { once: true });
			requestAnimationFrame(() => requestAnimationFrame(() => views.classList.add("next")));
		});</script>`)
	b := s.open(t, s.profile(), "https://app.test/")
	b.title("Choose")
	b.click("other")
	if !b.wait(5*time.Second, func() bool { return b.win.tab().web.typing() }) {
		t.Fatal("the form never takes the keys")
	}
	b.keys("ada")
	b.enter()
	if !b.wait(5*time.Second, func() bool {
		return len(s.asked("GET https://app.test/slow.js")) > 1 || b.win.tab().title() == "Password"
	}) {
		t.Fatal("the form isn't sent")
	}
	b.keys("secret") // the script is on its way
	if !b.wait(5*time.Second, func() bool { return b.win.tab().title() == "Password" && b.win.tab().web.typing() }) {
		t.Fatal("the password's field doesn't have the keys")
	}
	b.enter()
	b.title("Hello ada, secret")
}
