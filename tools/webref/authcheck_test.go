package webref

import (
	"net/url"
	"reflect"
	"strings"
	"testing"

	"github.com/darianmavgo/gomium/web/dom"
)

func TestParseAuthSites(t *testing.T) {
	cases := []struct {
		in   []string
		want []string
		err  bool
	}{
		{nil, []string{AuthSiteGoogle, AuthSiteGitHub}, false},
		{[]string{"all"}, []string{AuthSiteGoogle, AuthSiteGitHub}, false},
		{[]string{"github"}, []string{AuthSiteGitHub}, false},
		{[]string{"GitHub,google", "google"}, []string{AuthSiteGitHub, AuthSiteGoogle}, false},
		{[]string{"accounts.google.com"}, []string{AuthSiteGoogle}, false},
		{[]string{"bank"}, nil, true},
	}
	for _, c := range cases {
		got, err := ParseAuthSites(c.in)
		if (err != nil) != c.err || (!c.err && !reflect.DeepEqual(got, c.want)) {
			t.Errorf("ParseAuthSites(%q) = %v, %v; want %v (err %v)", c.in, got, err, c.want, c.err)
		}
	}
}

func TestValidateTestIdentifier(t *testing.T) {
	ok := [][2]string{{"email", "test@gmail.com"}, {"user", "testuser"}}
	bad := [][2]string{{"email", ""}, {"email", "testuser"}, {"user", "two words"}, {"user", strings.Repeat("a", 300)}}
	for _, c := range ok {
		if err := ValidateTestIdentifier(c[0], c[1]); err != nil {
			t.Errorf("%v: %v", c, err)
		}
	}
	for _, c := range bad {
		if err := ValidateTestIdentifier(c[0], c[1]); err == nil {
			t.Errorf("%v accepted", c)
		}
	}
}

func TestGoogleScreenAndOutcome(t *testing.T) {
	screens := map[string]string{
		"https://accounts.google.com/v3/signin/challenge/pwd?TL=x":                "password",
		"https://accounts.google.com/v3/signin/rejected?continue=x":               "rejected",
		"https://accounts.google.com/v3/signin/challenge/recaptcha?TL=x":          "challenge",
		"https://accounts.google.com/v3/signin/identifier?flowName=GlifWebSignIn": "identifier",
		"https://accounts.google.com/":                                            "identifier",
		"https://accounts.google.com/signin/v2/deniedsigninrejected":              "rejected",
		"https://accounts.google.com/v3/signin/other":                             "other",
		"https://accounts.google.com/x?reason=rejected":                           "rejected",
	}
	for u, want := range screens {
		if got := GoogleScreen(u); got != want {
			t.Errorf("GoogleScreen(%s) = %s, want %s", u, got, want)
		}
	}
	id := "https://accounts.google.com/v3/signin/identifier"
	if got := GoogleOutcome(id, "Couldn’t find your Google Account"); got != "account-not-found" {
		t.Errorf("not found outcome = %s", got)
	}
	if got := GoogleOutcome(id, "Type the text you hear or see"); got != "captcha" {
		t.Errorf("captcha outcome = %s", got)
	}
	if got := GoogleOutcome(id, "Sign in"); got != "identifier" {
		t.Errorf("plain outcome = %s", got)
	}
	if got := GoogleOutcome("https://accounts.google.com/v3/signin/rejected", "Couldn't find your Google Account"); got != "rejected" {
		t.Errorf("rejected outcome = %s", got)
	}
	for o, want := range map[string]bool{"password": true, "challenge": true, "account-not-found": true, "rejected": false, "captcha": false, "identifier": false} {
		if GoogleLookupAccepted(o) != want {
			t.Errorf("GoogleLookupAccepted(%s) != %v", o, want)
		}
	}
}

func TestIsJSErrorReport(t *testing.T) {
	if !IsJSErrorReport("POST", "https://accounts.google.com/_/AccountsSignInUi/jserror?script=1") {
		t.Error("jserror POST not detected")
	}
	if IsJSErrorReport("GET", "https://accounts.google.com/_/AccountsSignInUi/jserror") || IsJSErrorReport("POST", "https://a/b") {
		t.Error("false positive")
	}
}

func TestCookieRedactionAndHeaderDiff(t *testing.T) {
	if got := redactCookieHeader("NID=abc; __Host-GAPS=12345;  ; SID="); got != "NID=<3B>; __Host-GAPS=<5B>; SID=<0B>" {
		t.Errorf("redact = %q", got)
	}
	n := normalizeHeaders(map[string][]string{
		":authority": {"x"}, "Cookie": {"b=2", "a=1"}, "User-Agent": {"UA"},
		"Set-Cookie": {"NID=1; Path=/\nAEC=2; Secure"}, "Accept": {"a", "b"},
	})
	want := []HeaderKV{{"accept", "a, b"}, {"cookie", "b=<1B>; a=<1B>"}, {"set-cookie", "NID, AEC"}, {"user-agent", "UA"}}
	if !reflect.DeepEqual(n, want) {
		t.Errorf("normalizeHeaders = %v", n)
	}
	chromium := []HeaderKV{{"accept", "*/*"}, {"content-length", "10"}, {"cookie", "a=<1B>; b=<2B>"}, {"priority", "u=1, i"}}
	gomium := []HeaderKV{{"accept", "*/*"}, {"content-length", "99"}, {"cookie", "b=<9B>; a=<1B>"}, {"x-extra", "1"}}
	d := DiffHeaders(chromium, gomium)
	wantD := []HeaderDelta{{"priority", "u=1, i", "(absent)"}, {"x-extra", "(absent)", "1"}}
	if !reflect.DeepEqual(d, wantD) {
		t.Errorf("DiffHeaders = %+v", d)
	}
	d = DiffHeaders([]HeaderKV{{"cookie", "a=<1B>"}}, []HeaderKV{{"cookie", "c=<1B>"}})
	if len(d) != 1 || d[0].Chromium != "a" || d[0].Gomium != "c" {
		t.Errorf("cookie name diff = %+v", d)
	}
}

func batchRecord(token string, extra string) HTTPRecord {
	inner := `[null,"test@gmail.com",null,null,` + extra + `[1,null,[[null,"` + token + `"]]]]`
	freq := `[[["MI613e",` + jsonString(inner) + `,null,"generic"]]]`
	return HTTPRecord{
		Method: "POST",
		URL:    "https://accounts.google.com/v3/signin/_/AccountsSignInUi/data/batchexecute?rpcids=MI613e&source-path=%2Fv3%2Fsignin%2Fidentifier&hl=en",
		Body:   url.Values{"f.req": {freq}, "at": {"tok"}}.Encode(),
	}
}

func jsonString(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

func TestParseBatchExecuteAndDiffPayload(t *testing.T) {
	tok := "!" + strings.Repeat("A", 120)
	bc, ok := ParseBatchExecute(batchRecord(tok, ""))
	if !ok || bc.ParseErr != "" {
		t.Fatalf("parse: %v %+v", ok, bc)
	}
	if bc.RPCIDs != "MI613e" || bc.Query["hl"] != "en" || !bc.HasAt || !reflect.DeepEqual(bc.BodyKeys, []string{"at", "f.req"}) {
		t.Errorf("batch fields: %+v", bc)
	}
	if bc.BgRequest != tok || bc.BgRequestPath != "[4][2][0][1]" {
		t.Errorf("bgRequest %q at %s", bc.BgRequest, bc.BgRequestPath)
	}
	if _, ok := ParseBatchExecute(HTTPRecord{URL: "https://accounts.google.com/v3/signin/identifier"}); ok {
		t.Error("non-batch URL parsed")
	}
	other, _ := ParseBatchExecute(batchRecord("!"+strings.Repeat("B", 80), `2,`))
	d := DiffPayload(bc.Inner, other.Inner)
	paths := map[string]bool{}
	for _, x := range d {
		paths[x.Path] = true
	}
	if !paths["[4]"] || !paths[".length"] {
		t.Errorf("DiffPayload = %+v", d)
	}
	if d := DiffPayload(bc.Inner, bc.Inner); len(d) != 0 {
		t.Errorf("self diff = %+v", d)
	}
	same, _ := ParseBatchExecute(batchRecord("!A"+strings.Repeat("C", 119), ""))
	if d := DiffPayload(bc.Inner, same.Inner); len(d) != 0 {
		t.Errorf("equal-length tokens differ: %+v", d)
	}
}

func TestBatchVerdict(t *testing.T) {
	cases := map[string]string{
		`)]}'` + "\n" + `[["wrb.fr","MI613e","[null,\"https://accounts.google.com/v3/signin/rejected?x\"]"]]`: "rejected",
		`)]}'` + "\n" + `[["wrb.fr","MI613e","[[\"gf.alr\",5]]"]]`:                                            "accepted",
		``: "unknown",
	}
	for body, want := range cases {
		if got := batchVerdict(body); got != want {
			t.Errorf("batchVerdict(%q) = %s, want %s", body, got, want)
		}
	}
}

func TestDiffAPISurface(t *testing.T) {
	c, err := ParseAPISurface(`{"window":{"fetch":"function","ab":"function","WIZ_x":"object","chrome":"object"},
		"CanvasRenderingContext2D.prototype":{"arcTo":"function","fillRect":"function","width":"number","later":"undefined"},
		"AudioContext.prototype":{"createGain":"function"}}`)
	if err != nil {
		t.Fatal(err)
	}
	g, _ := ParseAPISurface(`{"window":{"fetch":"function"},"CanvasRenderingContext2D.prototype":{"fillRect":"function","width":"string"}}`)
	got := DiffAPISurface(c, g)
	want := []APIGap{
		{"CanvasRenderingContext2D.prototype.arcTo", "function", "undefined"},
		{"AudioContext.prototype", "object", "undefined"},
		{"CanvasRenderingContext2D.prototype.width", "number", "string"},
		{"window.chrome", "object", "undefined"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("DiffAPISurface =\n%+v\nwant\n%+v", got, want)
	}
}

func TestSelector(t *testing.T) {
	doc, err := dom.ParseString(`<!doctype html><html><body>
		<form id="login" class="auth main"><input id="login_field" name="login" type="TEXT">
		<input type="password" id="password"><input type="hidden" name="authenticity_token" value="x"></form>
		<div id="identifierNext"><div><button class="b">Next</button></div></div></body></html>`)
	if err != nil {
		t.Fatal(err)
	}
	cases := map[string]string{
		"#login_field":                     "login_field",
		"input[type=password]":             "password",
		"input[type=\"text\"]":             "login_field",
		"form.auth.main input[name=login]": "login_field",
		"#identifierNext button":           "",
		"#nope, #password":                 "password",
		"input[name=authenticity_token]":   "",
	}
	for sel, wantID := range cases {
		n := queryFirst(doc, sel)
		if n == nil {
			t.Errorf("%s: no match", sel)
			continue
		}
		if wantID != "" && n.Get("id") != wantID {
			t.Errorf("%s: matched #%s, want #%s", sel, n.Get("id"), wantID)
		}
	}
	all, err := queryAll(doc, "form input")
	if err != nil || len(all) != 3 {
		t.Errorf("form input = %d, %v", len(all), err)
	}
	if n := queryFirst(doc, "#identifierNext span"); n != nil {
		t.Error("span matched")
	}
	if _, err := parseSelector("input[type"); err == nil {
		t.Error("bad selector parsed")
	}
}
