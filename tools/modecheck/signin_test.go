//go:build signin

package main

import (
	"compress/gzip"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"godeep/apps/gomium"
	"github.com/darianmavgo/gomium/web/content"
	"github.com/darianmavgo/gomium/web/debuglog"
	"github.com/darianmavgo/gomium/web/mode"
	"godeep/tools/webref"
	"godeep/tools/wiretap"
)

// Signing in with a user name and a password, in Chromium 162 and in Gomium as
// chromium162, with every byte of both recorded (docs/Testing.md, "Signing in
// on real sites"):
//
//	go test -tags signin -v -count=1 -run TestSignInHere ./tools/modecheck    a site on this computer
//	go test -tags signin -v -count=1 -run TestSignInLive ./tools/modecheck    practice sites on the internet
//	    -args -look    only opens their sign-in pages, and types nothing
//	go test -tags signin -v -count=1 -timeout 20m -run TestSignInGitHub ./tools/modecheck -args -github
//	    an account at GitHub made for this, from godeep.db: go run ./tools/modecheck -account https://github.com
var (
	look   = flag.Bool("look", false, "open the sign-in pages, and type nothing")
	save   = flag.String("save", "", "the folder for the captures (default: a new one in ../godeep-private/captures)")
	gitHub = flag.Bool("github", false, "TestSignInGitHub may sign in, once with each browser")
)

// signIn is a site with a form. The names and passwords of the live ones are
// not accounts: the sites print them on the page, for anyone to try a form with.
type signIn struct {
	name, start            string
	user, password, button string // selectors
	as, secret             string
	inside                 string // text of the page behind the form
	again                  string // a page that shows whether the sign-in holds; "": none does
	signedIn               string // a script that says "yes" behind the form, instead of inside
	refused                string // a script that says "yes" if the site turned the sign-in down
	window                 bool   // Chromium in a window; and if the site wants more, a person does it there
}

var practice = []signIn{
	{name: "the-internet", start: "https://the-internet.herokuapp.com/login", user: "#username", password: "#password", button: "button[type=submit]",
		as: "tomsmith", secret: "SuperSecretPassword!", inside: "You logged into a secure area!", again: "https://the-internet.herokuapp.com/secure"},
	{name: "quotes", start: "https://quotes.toscrape.com/login", user: "#username", password: "#password", button: "input[type=submit]",
		as: "gomium", secret: "gomium", inside: "Logout", again: "https://quotes.toscrape.com/"},
	{name: "practicetestautomation", start: "https://practicetestautomation.com/practice-test-login/", user: "#username", password: "#password", button: "#submit",
		as: "student", secret: "Password123", inside: "Logged In Successfully"},
}

func TestSignInLive(t *testing.T) {
	dir := *save
	if dir == "" {
		private := filepath.Join("..", "..", "..", "godeep-private")
		if _, err := os.Stat(private); err != nil {
			t.Fatalf("no %s for the captures: name a folder outside this repository with -args -save DIR", private)
		}
		what := "practice-sign-in"
		if *look {
			what = "practice-sign-in-pages"
		}
		dir = newFolder(t, filepath.Join(private, "captures", time.Now().Format("2006-01-02-")+what))
	}
	for _, s := range practice { // each opened once by each browser
		t.Run(s.name, func(t *testing.T) {
			t.Parallel()
			signInBoth(t, s, filepath.Join(dir, s.name), nil, nil)
		})
	}
	t.Log("the captures go into", dir)
}

// TestSignInGitHub signs in at GitHub with the account that godeep.db has for it.
// What GitHub may want besides, such as a code, a person types in the window;
// nothing here answers it. The captures have the password. What the test prints
// has neither that nor the name.
func TestSignInGitHub(t *testing.T) {
	if !*gitHub {
		t.Skip("signs in at a real site: only with -args -github")
	}
	const site = "https://github.com"
	st, err := hostSettings()
	if err != nil {
		t.Fatal(err)
	}
	l, err := st.WebSecretList(t.Context(), site)
	if err != nil {
		t.Fatal(err)
	}
	if len(l) != 1 {
		t.Fatalf("godeep.db has %d accounts for %s, and the test takes one: go run ./tools/modecheck -account %s", len(l), site, site)
	}
	c, ok, err := st.WebSecretGet(t.Context(), site, l[0].Username)
	if err != nil || !ok {
		t.Fatalf("the password for %s can't be read: %v", site, err)
	}
	dir := *save
	if dir == "" {
		private := filepath.Join("..", "..", "..", "godeep-private")
		if _, err := os.Stat(private); err != nil {
			t.Fatalf("no %s for the captures", private)
		}
		dir = newFolder(t, filepath.Join(private, "captures", time.Now().Format("2006-01-02-")+"github-sign-in"))
	}
	signInBoth(t, signIn{name: "github", start: site + "/login", user: "#login_field", password: "#password", button: "input[type=submit][name=commit]",
		as: c.Username, secret: c.Password, window: true,
		signedIn: "document.querySelector('meta[name=user-login]')?.content ? 'yes' : 'no'",
		refused:  "location.pathname == '/session' && document.querySelector('.flash-error') ? 'yes' : 'no'"}, dir, nil, nil)
	t.Log("the captures are in", dir)
}

func newFolder(t *testing.T, path string) string {
	for i := 1; ; i++ {
		p := path
		if i > 1 {
			p = fmt.Sprintf("%s-%d", path, i)
		}
		if _, err := os.Stat(p); errors.Is(err, os.ErrNotExist) {
			p, err := filepath.Abs(p)
			if err != nil {
				t.Fatal(err)
			}
			return p
		}
	}
}

// TestSignInHere is the same with a site of this test: a form with a token, a
// cookie and a redirect.
func TestSignInHere(t *testing.T) { signInHere(t, false) }

// TestSignInHerePerson has a site that wants something more after the form, and
// both browsers in a window for it. The site gets it by itself in a while.
func TestSignInHerePerson(t *testing.T) { signInHere(t, true) }

func signInHere(t *testing.T, more bool) {
	token, held, secret := rand.Text(), rand.Text(), rand.Text()
	srv, err := newServer(newRecord())
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	html := Header{"Content-Type", "text/html; charset=utf-8"}
	srv.answer = func(q *Seen) Answer {
		switch q.Method + " " + q.Path {
		case "GET /login":
			return Answer{200, []Header{html, {"Set-Cookie", "visit=" + token + "; HttpOnly; Path=/"}}, `<!doctype html><title>Sign in</title>
<form method=post action=/login><input type=hidden name=token value="` + token + `"><p><input id=username name=username>
<p><input id=password name=password type=password><p><button type=submit>Sign in</button></form>`}
		case "POST /login":
			f, _ := url.ParseQuery(string(q.Body))
			if f.Get("token") == token && f.Get("username") == "someone" && f.Get("password") == secret && strings.Contains(q.cookies(), "visit="+token) {
				next := "/inside"
				if more {
					next = "/more"
				}
				return Answer{302, []Header{{"Location", next}, {"Set-Cookie", "session=" + held + "; HttpOnly; Secure; Path=/"}}, ""}
			}
			return Answer{403, []Header{html}, "<!doctype html><p>Wrong"}
		case "GET /more":
			return Answer{200, []Header{html}, "<!doctype html><title>More</title><p>One moment<script>setTimeout(()=>location='/inside',6000)</script>"}
		case "GET /inside":
			if strings.Contains(q.cookies(), "session="+held) {
				return Answer{200, []Header{html}, "<!doctype html><title>Inside</title><h1>Welcome inside</h1>"}
			}
			return Answer{403, []Header{html}, "<!doctype html><p>Not signed in"}
		}
		return Answer{404, []Header{html}, "no"}
	}
	dir := *save
	if dir == "" {
		dir = t.TempDir()
	}
	cert, err := theCert()
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(cert.Leaf)
	s := signIn{name: "here", start: "https://localhost/login", user: "#username", password: "#password", button: "button[type=submit]",
		as: "someone", secret: secret, inside: "Welcome inside", again: "https://localhost/inside"}
	if more {
		s.window, s.signedIn, s.refused = true, "location.pathname=='/inside'?'yes':'no'", "'no'"
	}
	signInBoth(t, s, dir, map[string]string{"localhost": srv.TLS.Addr().String()}, pool)
}

func (s *Seen) cookies() string { // HTTP/2 may send them in several headers
	var all []string
	for _, h := range s.Headers {
		if strings.EqualFold(h.Name, "cookie") {
			all = append(all, h.Value)
		}
	}
	return strings.Join(all, "; ")
}

// driver is a browser, as a person at the keyboard and mouse uses it.
type driver interface {
	open(ctx context.Context, address string) error
	fill(ctx context.Context, selector, text string) error
	click(ctx context.Context, selector string) error
	wait(d time.Duration)
	eval(ctx context.Context, script string) (string, error)
	picture(ctx context.Context, path string) error
	person(ctx context.Context, done func() bool) error // lets a person go on until done
}

func signInBoth(t *testing.T, s signIn, dir string, route map[string]string, roots *x509.CertPool) {
	limit := 4 * time.Minute
	if s.window { // a person can be part of it
		limit = 16 * time.Minute
	}
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	as, err := mode.Builtin().Mode("chromium162", mode.Platform())
	if err != nil {
		t.Fatal(err)
	}
	var seen [2]*wiretap.Traffic
	for i, name := range []string{"chromium162", "gomium"} {
		at := filepath.Join(dir, name)
		if err := os.MkdirAll(at, 0o755); err != nil {
			t.Fatal(err)
		}
		tap := &wiretap.Tap{Route: route}
		var keys []byte
		run := func(b driver) error { return signInWith(ctx, t, b, name, s, tap, at) }
		if i == 0 {
			keys, err = withChromium(ctx, as, tap, roots != nil, s.window, at, run)
		} else {
			keys, err = withGomium(ctx, tap, roots, at, run)
		}
		if err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if seen[i], err = keep(at, tap, keys); err != nil {
			t.Fatal(err)
		}
		for _, l := range seen[i].Conns {
			if l.Error != "" {
				t.Logf("%s: connection to %s: %s", name, l.Addr, l.Error)
			}
		}
	}
	text := compareTraffic(seen[0], seen[1])
	for what, v := range map[string]string{"(password)": s.secret, "(name)": s.as} { // for messages; the captures have them
		if s.window {
			text = strings.NewReplacer(v, what, url.QueryEscape(v), what).Replace(text)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "differences.txt"), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	if s.window { // of a person's page not even addresses are printed
		lines := strings.Split(strings.TrimSpace(text), "\n")
		t.Log(lines[0], lines[len(lines)-1])
	} else {
		t.Log("\n" + text)
	}
	if roots != nil { // of our own site it is known what has to be seen
		for i, tr := range seen {
			var got []string
			for _, e := range tr.Exchanges {
				if strings.Contains(e.URL, "passwordsleakcheck") {
					t.Errorf("browser %d looked the password up: %s", i, e.URL)
				}
				if strings.HasPrefix(e.URL, "https://localhost/") && !strings.HasSuffix(e.URL, "/favicon.ico") {
					got = append(got, fmt.Sprintf("%s %s %d", e.Method, e.URL, e.Status))
				}
			}
			want := []string{"GET https://localhost/login 200", "POST https://localhost/login 302", "GET https://localhost/inside 200", "GET https://localhost/inside 200"}
			if s.window {
				want = slices.Insert(want, 2, "GET https://localhost/more 200")
			}
			if *look {
				want = want[:1]
			}
			if !slices.Equal(got, want) {
				t.Errorf("recorded of browser %d: %q, want %q", i, got, want)
			}
		}
	}
}

func signInWith(ctx context.Context, t *testing.T, b driver, name string, s signIn, tap *wiretap.Tap, dir string) error {
	quiet := func() {
		begun := time.Now()
		for ctx.Err() == nil && time.Since(begun) < 20*time.Second {
			b.wait(100 * time.Millisecond)
			if min(time.Since(tap.Last()), time.Since(begun)) > 2*time.Second {
				return
			}
		}
	}
	says := func(script string) bool {
		v, err := b.eval(ctx, script)
		return err == nil && v == "yes"
	}
	inside := func(when string) error {
		if s.signedIn != "" {
			if !says(s.signedIn) {
				return fmt.Errorf("%s: not signed in", when)
			}
			t.Logf("%s: %s: signed in", name, when)
			return nil
		}
		page, err := b.eval(ctx, "location.href+'\\n'+document.body.innerText")
		if err != nil {
			return err
		}
		address, text, _ := strings.Cut(page, "\n")
		if !strings.Contains(text, s.inside) {
			return fmt.Errorf("%s: not signed in: %s has no %q", when, address, s.inside)
		}
		t.Logf("%s: %s: signed in, at %s", name, when, address)
		return nil
	}
	if err := b.open(ctx, s.start); err != nil {
		return err
	}
	quiet()
	for _, field := range []string{s.user, s.password, s.button} {
		n, err := b.eval(ctx, fmt.Sprintf("String(document.querySelectorAll(%q).length)", field))
		if err != nil {
			return err
		}
		if n == "0" {
			_ = b.picture(ctx, filepath.Join(dir, "1-form.png"))
			return fmt.Errorf("the page has no %s", field)
		}
	}
	if err := b.picture(ctx, filepath.Join(dir, "1-form.png")); err != nil {
		return err
	}
	if *look {
		t.Logf("%s: the form is there; nothing was typed", name)
		return nil
	}
	if err := errors.Join(b.fill(ctx, s.user, s.as), b.fill(ctx, s.password, s.secret), b.click(ctx, s.button)); err != nil {
		return err
	}
	quiet()
	if s.window && !says(s.signedIn) {
		_ = b.picture(ctx, filepath.Join(dir, "2-asked.png"))
		if says(s.refused) {
			return errors.New("the site refused the name or the password; not tried again")
		}
		fmt.Printf("\n%s: the site wants something more. Do it in that browser's window; the test goes on by itself when you are signed in (5 minutes at most).\n\n", name)
		ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
		err := b.person(ctx, func() bool { return says(s.signedIn) })
		cancel()
		if err != nil {
			return fmt.Errorf("the site wanted something more, and the sign-in didn't get through: %w", err)
		}
		quiet()
	}
	if err := errors.Join(b.picture(ctx, filepath.Join(dir, "2-after.png")), inside("after the form")); err != nil || s.again == "" {
		return err
	}
	if err := b.open(ctx, s.again); err != nil {
		return err
	}
	quiet()
	return errors.Join(b.picture(ctx, filepath.Join(dir, "3-again.png")), inside("on the next page"))
}

type inGomium struct {
	s      *gomium.WebSession
	chosen chan string // takes the path of a file once the page asks for one
}

func withGomium(ctx context.Context, tap *wiretap.Tap, roots *x509.CertPool, dir string, run func(driver) error) ([]byte, error) {
	keys, err := os.Create(filepath.Join(dir, "keys.log"))
	if err != nil {
		return nil, err
	}
	log, err := os.Create(filepath.Join(dir, "debug-log.jsonl"))
	if err != nil {
		return nil, err
	}
	defer log.Close()
	chosen := make(chan string)
	choose := func(context.Context, content.FileAsk) ([]content.ChosenFile, error) {
		path := <-chosen
		data, err := os.ReadFile(path)
		return []content.ChosenFile{{Name: filepath.Base(path), Modified: time.Now().UnixMilli(), Data: data}}, err
	}
	s, err := gomium.NewWebSession(ctx, &gomium.WebTermOptions{Width: 1280, Height: 800, Scale: 1, Settle: 100 * time.Millisecond, AsyncImages: true, Mode: "chromium162", NoDB: true, ChooseFiles: choose},
		gomium.WebTermEnv{Dial: tap.Dial, TLS: &tls.Config{KeyLogWriter: keys, RootCAs: roots}})
	if err != nil {
		return nil, err
	}
	s.Debug(debuglog.New(log, "Gomium as chromium162"))
	err = run(inGomium{s, chosen})
	s.Close()
	if cerr := keys.Close(); err == nil {
		err = cerr
	}
	b, rerr := os.ReadFile(keys.Name())
	return b, errors.Join(err, rerr)
}

func (g inGomium) open(ctx context.Context, address string) error {
	return g.s.Open(ctx, address, true)
}
func (g inGomium) wait(d time.Duration) { g.s.Tick(context.Background(), d) }
func (g inGomium) fill(ctx context.Context, selector, text string) error {
	return errors.Join(g.click(ctx, selector), g.s.Exec(ctx, "type "+text))
}
func (g inGomium) click(ctx context.Context, selector string) error {
	return g.s.Exec(ctx, "click "+selector)
}
func (g inGomium) picture(_ context.Context, path string) error {
	_, err := g.s.Screenshot(path)
	return err
}
func (g inGomium) eval(_ context.Context, script string) (string, error) {
	v, err := g.s.Eval(script)
	var s string
	if json.Unmarshal([]byte(v), &s) == nil { // the console shows texts in quotes
		v = s
	}
	return v, err
}

type inChromium struct{ d *devtools }

func withChromium(ctx context.Context, as *mode.Mode, tap *wiretap.Tap, ownSite, window bool, dir string, run func(driver) error) ([]byte, error) {
	program, err := webref.FindFor(as)
	if err != nil {
		return nil, err
	}
	profile, err := os.MkdirTemp("", "signin-chromium-*")
	if err != nil {
		return nil, err
	}
	defer removeSoon(profile)
	// No password is looked up at Google, not even a made-up one. The feature's switch alone doesn't stop that.
	if err := errors.Join(os.Mkdir(filepath.Join(profile, "Default"), 0o755), os.WriteFile(filepath.Join(profile, "Default", "Preferences"), []byte(`{"profile":{"password_manager_leak_detection":false},"credentials_enable_service":false}`), 0o644)); err != nil {
		return nil, err
	}
	at, stop, err := tap.Listen()
	if err != nil {
		return nil, err
	}
	defer stop()
	file := func(name string) string { return filepath.Join(dir, name) }
	args := []string{"--mute-audio", "--user-data-dir=" + profile, "--no-first-run", "--no-default-browser-check", "--window-size=1280,800",
		"--disable-extensions", "--disable-background-networking", "--disable-component-update", "--disable-sync", "--disable-quic", "--disable-features=PasswordLeakDetection",
		"--remote-debugging-port=0",
		"--host-resolver-rules=MAP * " + at, "--ssl-key-log-file=" + file("keys.log"),
		"--log-net-log=" + file("net.json"), "--net-log-capture-mode=Everything"}
	if !window {
		args = append(args, "--headless=new")
	}
	if ownSite {
		cert, err := theCert()
		if err != nil {
			return nil, err
		}
		sum := sha256.Sum256(cert.Leaf.RawSubjectPublicKeyInfo)
		args = append(args, "--ignore-certificate-errors-spki-list="+base64.StdEncoding.EncodeToString(sum[:]))
	}
	cmd := exec.CommandContext(ctx, program, append(args, "about:blank")...)
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	ended := make(chan error, 1)
	go func() { ended <- cmd.Wait() }()
	d, err := attach(ctx, profile)
	if err != nil {
		_ = cmd.Process.Kill()
		<-ended
		return nil, err
	}
	defer d.close()
	err = run(&inChromium{d})
	_ = d.send(ctx, "", "Browser.close", nil)
	select {
	case <-ended:
	case <-time.After(20 * time.Second):
		_ = cmd.Process.Kill()
		<-ended
	}
	keys, kerr := os.ReadFile(file("keys.log"))
	return keys, errors.Join(err, kerr, pack(file("net.json")))
}

func (c *inChromium) open(ctx context.Context, address string) error {
	if c.d.tab == "" {
		return c.d.open(ctx, address)
	}
	return c.d.send(ctx, c.d.tab, "Page.navigate", map[string]any{"url": address})
}
func (c *inChromium) wait(d time.Duration) { time.Sleep(d) }
func (c *inChromium) eval(ctx context.Context, script string) (string, error) {
	m, err := c.d.call(ctx, c.d.tab, "Runtime.evaluate", map[string]any{"expression": script, "returnByValue": true})
	s, _ := m.Result.Result.Value.(string)
	return s, err
}
func (c *inChromium) click(ctx context.Context, selector string) error {
	at, err := c.eval(ctx, fmt.Sprintf("(()=>{const e=document.querySelector(%q);e.scrollIntoViewIfNeeded();const r=e.getBoundingClientRect();return JSON.stringify([r.x+r.width/2,r.y+r.height/2])})()", selector))
	if err != nil {
		return err
	}
	var p [2]float64
	if err := json.Unmarshal([]byte(at), &p); err != nil {
		return fmt.Errorf("%s has no place: %w", selector, err)
	}
	for _, what := range []string{"mousePressed", "mouseReleased"} {
		if err := c.d.send(ctx, c.d.tab, "Input.dispatchMouseEvent", map[string]any{"type": what, "x": p[0], "y": p[1], "button": "left", "clickCount": 1}); err != nil {
			return err
		}
	}
	return nil
}
func (c *inChromium) fill(ctx context.Context, selector, text string) error {
	return errors.Join(c.click(ctx, selector), c.d.send(ctx, c.d.tab, "Input.insertText", map[string]any{"text": text}))
}
func (c *inChromium) picture(ctx context.Context, path string) error {
	m, err := c.d.call(ctx, c.d.tab, "Page.captureScreenshot", nil)
	if err != nil {
		return err
	}
	b, err := base64.StdEncoding.DecodeString(m.Result.Data)
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o644)
}

// keep writes down what tap has: the bytes of each connection as they went, and
// what they say.
func keep(dir string, tap *wiretap.Tap, keys []byte) (*wiretap.Traffic, error) {
	conns := tap.Conns()
	tr := wiretap.Read(conns, wiretap.ParseKeys(keys))
	zipped := func(name string, b []byte) error {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		f, err := os.Create(path + ".gz")
		if err != nil {
			return err
		}
		z := gzip.NewWriter(f)
		_, err = z.Write(b)
		return errors.Join(err, z.Close(), f.Close())
	}
	var errs []error
	for i, c := range conns {
		errs = append(errs, zipped(fmt.Sprintf("raw/%02d-sent.bin", i), c.Out.Data), zipped(fmt.Sprintf("raw/%02d-received.bin", i), c.In.Data))
	}
	for i, e := range tr.Exchanges {
		if len(e.Body) > 0 {
			errs = append(errs, zipped(fmt.Sprintf("bodies/%03d-sent", i), e.Body))
		}
		if b, err := e.Text(); len(b) > 0 {
			errs = append(errs, zipped(fmt.Sprintf("bodies/%03d-received", i), b))
		} else if err != nil {
			errs = append(errs, zipped(fmt.Sprintf("bodies/%03d-received-as-sent", i), e.AnswerBody))
		}
	}
	f, err := os.Create(filepath.Join(dir, "traffic.json"))
	if err != nil {
		return tr, err
	}
	j := json.NewEncoder(f)
	j.SetEscapeHTML(false)
	j.SetIndent("", " ")
	errs = append(errs, j.Encode(tr), f.Close())
	return tr, errors.Join(errs...)
}
