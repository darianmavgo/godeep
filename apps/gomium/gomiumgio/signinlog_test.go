package gomiumgio

import (
	"net/http"
	"strings"
	"testing"

	"godeep/apps/gomium"
)

// The log of a sign-in has each step and what the site said, and nothing
// that was typed, sent or set.
func TestSignInLog(t *testing.T) {
	gomium.SignInHosts["accounts.test"] = nil
	defer delete(gomium.SignInHosts, "accounts.test")
	s := newWebSite(t)
	s.at("accounts.test/signin", func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "GAPS", Value: "cookie-secret-77", Path: "/", Secure: true})
		if r.Method == http.MethodPost {
			http.Redirect(w, r, "/challenge?who=ada%40example.org&TL=token-secret-88", http.StatusSeeOther)
			return
		}
		sendHTML(w, `<title>Sign in</title><form method=post><input id=user name=user><button id=go>Next</button></form>`)
	})
	s.page("accounts.test/challenge", `<title>Password</title><style>button,input{width:200px;height:30px}</style><p hidden>Wrong password</p><h1 id=h></h1><input id=pw type=password><button id=go onclick="
		fetch('/check?rpcids=abc&who=ada%40example.org',{method:'POST',body:pw.value}).then(r=>{history.pushState(0,'','/signin/rejected?rrk=46&TL=token-secret-99');h.textContent='Couldn’t sign you in';document.title='Refused';console.error('refused ada@example.org')})">Next</button>`)
	s.at("accounts.test/check", func(w http.ResponseWriter, r *http.Request) { http.Error(w, "answer-secret-66", http.StatusForbidden) })
	st := s.profile()
	b := s.open(t, st, "https://accounts.test/signin")
	b.title("Sign in")
	b.write("user", "ada@example.org")
	b.click("go")
	b.title("Password")
	b.write("pw", "typed-secret-55")
	b.click("go")
	b.title("Refused")
	b.frame()
	b.quit()
	var out strings.Builder
	if err := gomium.PrintSignInLog(t.Context(), st, &out); err != nil {
		t.Fatal(err)
	}
	log := out.String()
	at := 0
	for _, step := range []string{
		"GET document accounts.test/signin  200", "POST document accounts.test/signin  303 -> accounts.test/challenge",
		"GET document accounts.test/challenge  200", "POST empty accounts.test/check?rpcids=abc  403",
		"page     accounts.test/signin/rejected?rrk=46",
	} {
		i := strings.Index(log[at:], step)
		if i < 0 {
			t.Errorf("no %q in its place", step)
			continue
		}
		at += i
	}
	for _, line := range []string{"says     accounts.test/signin/rejected?rrk=46  Couldn’t sign you in", "console  accounts.test/signin/rejected?rrk=46  refused …"} {
		if !strings.Contains(log, line) {
			t.Errorf("no %q", line)
		}
	}
	for _, private := range []string{"secret", "ada", "example.org", "GAPS", "Wrong password"} {
		if strings.Contains(log, private) {
			t.Errorf("the log has %q", private)
		}
	}
	if t.Failed() {
		t.Log("\n" + log)
	}
}
