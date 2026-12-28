package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/pprof"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"

	"godeep/apps/gomium"
	"github.com/darianmavgo/gomium/web/debuglog"
	"github.com/darianmavgo/gomium/web/mode"
	"godeep/tools/webref"
)

type logOptions struct {
	chrome, mode, out   string
	session             string // a folder: a person uses Chrome
	anyVersion, private bool
	behind              bool // with session: the window opens minimized
	profile             bool // with speed: write what Gomium's time goes to
}

const (
	chromeRuns = 2 // what they don't agree on is chance
	quietFor   = 1500 * time.Millisecond
	longest    = 15 * time.Second
	atWork     = 45 * time.Second // more for a page that computes
)

// compareLogs has both browsers open the same pages and log what they do, and
// tells where the logs part.
func compareLogs(as *mode.Mode, o logOptions, pages []string) error {
	want := "Chromium "
	if as.Get("browser_identity.brand") == "Google Chrome" {
		want = "Google Chrome "
	}
	want += as.Get("compared_with.source")
	if o.chrome == "" {
		var err error
		if o.chrome, err = webref.FindFor(as); err != nil {
			return err
		}
	}
	if o.session != "" {
		return session(o, want, o.session, pages)
	}
	if len(pages) == 0 {
		for _, p := range logPages {
			pages = append(pages, p.name)
		}
	}
	cert, err := theCert()
	if err != nil {
		return err
	}
	pool := x509.NewCertPool()
	pool.AddCert(cert.Leaf)
	x509.SetFallbackRoots(pool)
	texts := make([]strings.Builder, len(pages))
	found := make([][]difference, len(pages))
	errs := make([]error, len(pages))
	var wg sync.WaitGroup
	atOnce := 2 // pages: each is three browsers
	if slices.ContainsFunc(pages, func(p string) bool { return archiveIn(p) != "" }) {
		atOnce = 1 // whole sites are work
	}
	slots := make(chan struct{}, atOnce)
	for i, page := range pages {
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			found[i], errs[i] = comparePage(o, want, page, &texts[i])
		})
	}
	wg.Wait()
	for i := range texts {
		fmt.Print(texts[i].String())
	}
	if len(pages) > 1 {
		var b strings.Builder
		names := slices.Clone(pages)
		for i, p := range names {
			names[i] = filepath.Base(p)
		}
		bySites(&b, names, found)
		if err := os.WriteFile(filepath.Join(o.out, "by-sites.txt"), []byte(b.String()), 0o644); err != nil {
			return err
		}
	}
	fmt.Printf("\nThe logs are in %s\n", o.out)
	return errors.Join(errs...)
}

func comparePage(o logOptions, want, page string, w io.Writer) ([]difference, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	name := strings.Trim(notInNames.Replace(page), "-")
	saved := archiveIn(page) != ""
	if saved {
		name = filepath.Base(page)
	}
	dir := filepath.Join(o.out, name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	late := time.AfterFunc(2*time.Minute+20*time.Second, func() { // something doesn't end with ctx
		if f, err := os.Create(filepath.Join(dir, "stuck.txt")); err == nil {
			_ = pprof.Lookup("goroutine").WriteTo(f, 2)
			_ = f.Close()
		}
	})
	defer late.Stop()
	first := make(chan struct{}) // with whole sites Chrome's second run waits for the first
	if !saved {
		close(first)
	}
	var wg sync.WaitGroup
	chromes := make([][]debuglog.Event, chromeRuns)
	errs := make([]error, chromeRuns+1)
	var ours []debuglog.Event
	for i := range chromeRuns + 1 {
		wg.Go(func() {
			if i == 0 && saved {
				defer close(first)
			} else if i == 1 {
				<-first
			}
			s, err := openLogSite(page)
			if err != nil {
				errs[i] = err
				return
			}
			defer s.close()
			var l []debuglog.Event
			file := "gomium.jsonl"
			if i < chromeRuns {
				file = fmt.Sprintf("chromium%d.jsonl", i+1)
				l, err = chromeLog(ctx, o, want, s)
				chromes[i] = s.clean(l)
				l = chromes[i]
			} else {
				l, err = gomiumLog(ctx, o.mode, s)
				ours = s.clean(l)
				l = ours
			}
			if err != nil {
				errs[i] = fmt.Errorf("%s, %s: %w", page, file, err)
				return
			}
			errs[i] = writeLog(filepath.Join(dir, file), l)
		})
	}
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s against %s\n", ours[0].Where, chromes[0][0].Where)
	ds := compare(chromes, ours)
	tell(&b, name, ds)
	if _, err := io.WriteString(w, b.String()); err != nil {
		return nil, err
	}
	return ds, os.WriteFile(filepath.Join(dir, "differences.txt"), []byte(b.String()), 0o644)
}

var notInNames = strings.NewReplacer("://", "-", "/", "-", `\`, "-", ":", "-", "?", "-", "&", "-", "*", "-", "|", "-", "<", "-", ">", "-", `"`, "-")

func writeLog(path string, l []debuglog.Event) error {
	var b strings.Builder
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	for _, v := range l {
		if err := e.Encode(v); err != nil {
			return err
		}
	}
	return os.WriteFile(path, []byte(b.String()), 0o644)
}

// compareFiles compares logs that are there: Chrome's, Gomium's.
func compareFiles(two string) error {
	a, b, _ := strings.Cut(two, ",")
	var l [2][]debuglog.Event
	for i, p := range []string{a, b} {
		f, err := os.Open(p)
		if err != nil {
			return err
		}
		var r io.Reader = f
		if strings.HasSuffix(p, ".gz") {
			r, err = gzip.NewReader(f)
		}
		if err == nil {
			l[i], err = debuglog.Read(r)
		}
		f.Close()
		if err != nil {
			return fmt.Errorf("%s: %w", p, err)
		}
		if len(l[i]) == 0 || l[i][0].What != debuglog.Version {
			return fmt.Errorf("%s doesn't say which browser it is of", p)
		}
		fmt.Println(p, "is of", l[i][0].Where)
	}
	tell(os.Stdout, two, compare([][]debuglog.Event{atTheEnd(l[0])}, atTheEnd(fromFirst(l[1]))))
	return nil
}

// thePin is the key of theCert as --ignore-certificate-errors-spki-list has it.
func thePin() (string, error) {
	cert, err := theCert()
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(cert.Leaf.RawSubjectPublicKeyInfo)
	return base64.StdEncoding.EncodeToString(sum[:]), nil
}

// chromeLog has Chrome open the page of s, and reads what it wrote of it.
func chromeLog(ctx context.Context, o logOptions, want string, s *logSite) ([]debuglog.Event, error) {
	dir, err := os.MkdirTemp("", "modecheck-logs-*")
	if err != nil {
		return nil, err
	}
	defer removeSoon(dir) // with what it wrote, which has values of cookies
	capture := "IncludeSensitive"
	if o.private {
		capture = "Default"
	}
	file := func(name string) string { return filepath.Join(dir, name) }
	// Trusted by its key: with --ignore-certificate-errors nothing is cached.
	pin, err := thePin()
	if err != nil {
		return nil, err
	}
	hosts := "~NOTFOUND" // no page of others is ever loaded
	if s.saved != nil {
		hosts = s.saved.at
	}
	cmd := exec.CommandContext(ctx, o.chrome, "--headless=new", "--mute-audio", "--user-data-dir="+file("profile"), "--no-first-run",
		"--no-default-browser-check", "--ignore-certificate-errors-spki-list="+pin, "--window-size=1280,800", "--disable-extensions",
		"--disable-background-networking", "--disable-component-update", "--disable-sync", "--remote-debugging-port=0",
		// A relay of WebRTC isn't this server: Chromium 162's network service ends
		// itself over an address that isn't the one it was told.
		"--host-resolver-rules=MAP *-turn.* ~NOTFOUND , MAP *:443 "+hosts+" , MAP *:80 "+hosts+" , MAP * ~NOTFOUND , EXCLUDE localhost , EXCLUDE 127.0.0.1",
		"--enable-logging", "--v=0", "--log-file="+file("chrome.log"),
		"--log-net-log="+file("net.json"), "--net-log-capture-mode="+capture,
		"--trace-startup=-*,devtools.timeline,blink.user_timing,v8", "--trace-startup-duration=0",
		"--trace-startup-file="+file("trace.json"), "--trace-startup-format=json", "about:blank")
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	ended := make(chan error, 1)
	go func() { ended <- cmd.Wait() }()
	stop := func() error {
		_ = cmd.Process.Kill()
		<-ended
		return errors.New("Chrome was stopped before it had written its logs")
	}
	tools, err := attach(ctx, file("profile"))
	if err != nil {
		return nil, errors.Join(err, stop())
	}
	defer tools.close()
	if err := tools.open(ctx, s.start); err != nil {
		return nil, errors.Join(err, stop())
	}
	for slow := true; slow; { // a page that is at work, or waits for Chrome's storage, asks for nothing either
		s.quiet(ctx, time.Sleep)
		begun := time.Now()
		if err := tools.send(ctx, tools.tab, "Runtime.evaluate", map[string]any{"expression": "1"}); err != nil {
			return nil, errors.Join(err, stop())
		}
		slow = time.Since(begun) > 300*time.Millisecond
	}
	_ = tools.send(ctx, "", "Browser.close", nil)
	select {
	case <-ended:
	case <-time.After(45 * time.Second):
		return nil, stop()
	}
	if b, err := os.ReadFile(file("chrome.log")); err == nil && bytes.Contains(b, []byte("Network service crashed")) {
		return nil, errors.New("Chrome's network service crashed, and its log began anew")
	}
	events, browser, err := readLogs(dir, false, tools.storage)
	if err != nil {
		return nil, err
	}
	return events, versionOK(browser, want, o.anyVersion)
}

func gomiumLog(ctx context.Context, inMode string, s *logSite) ([]debuglog.Event, error) {
	r, w := io.Pipe()
	var l []debuglog.Event
	var rerr error
	read := make(chan struct{})
	go func() {
		defer close(read)
		l, rerr = debuglog.Read(r)
		_, _ = io.Copy(io.Discard, r)
	}()
	var env gomium.WebTermEnv
	if s.saved != nil {
		env.Dial = s.saved.dial
	}
	// The page of a headless Chromium with a window of 1280 x 800, on this dark Windows.
	b, err := gomium.NewWebSession(ctx, &gomium.WebTermOptions{Width: 1262, Height: 648, Dark: true, Scale: 1, Settle: 100 * time.Millisecond, AsyncImages: true, Mode: inMode, NoFreeSound: true}, env)
	if err != nil {
		return nil, err
	}
	b.Debug(debuglog.New(w, "Gomium as "+inMode))
	err = b.Open(ctx, s.start, true)
	if err == nil {
		s.quiet(ctx, func(d time.Duration) { b.Tick(ctx, d) })
	}
	b.Close()
	w.Close()
	<-read
	return fromFirst(l), errors.Join(err, rerr)
}

// devtools is a connection to Chrome's own debugging port. It is there to open
// the page, to hear of changed storage, which no log tells, and to have Chrome
// end by itself, so that it writes its logs to the end.
type devtools struct {
	c    *websocket.Conn
	tab  string // the session of the page
	id   int
	done chan struct{}
	come chan message // answers

	mu     sync.Mutex
	stored []stored
}

type stored struct {
	at    time.Time
	where string
}

type message struct {
	ID     int
	Method string
	Error  *struct{ Message string }
	Result struct {
		Data   string   // of a picture
		Result struct { // of a script
			Value    any
			ObjectID string
		}
		SessionID   string
		TargetInfos []struct{ TargetID, Type, URL string }
		Metrics     []struct {
			Name  string
			Value float64
		}
	}
	Params struct {
		StorageID struct{ IsLocalStorage bool }
		Key       string
	}
}

func attach(ctx context.Context, profile string) (*devtools, error) {
	var b []byte
	for range 100 {
		var err error
		if b, err = os.ReadFile(filepath.Join(profile, "DevToolsActivePort")); err == nil && strings.Contains(string(b), "\n") {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	port, path, ok := strings.Cut(strings.TrimSpace(string(b)), "\n")
	if !ok {
		return nil, errors.New("Chrome didn't start")
	}
	c, _, err := websocket.Dial(ctx, "ws://127.0.0.1:"+strings.TrimSpace(port)+strings.TrimSpace(path), nil)
	if err != nil {
		return nil, err
	}
	c.SetReadLimit(64 << 20)
	d := &devtools{c: c, done: make(chan struct{}), come: make(chan message, 16)}
	go func() {
		defer close(d.done)
		for {
			_, b, err := c.Read(context.Background())
			if err != nil {
				return
			}
			var m message
			_ = json.Unmarshal(b, &m) // other messages have other types
			if m.ID != 0 {
				d.come <- m
				continue
			}
			what := map[string]string{"DOMStorage.domStorageItemAdded": "set", "DOMStorage.domStorageItemUpdated": "set",
				"DOMStorage.domStorageItemRemoved": "remove", "DOMStorage.domStorageItemsCleared": "clear"}[m.Method]
			if what != "" {
				d.mu.Lock()
				d.stored = append(d.stored, stored{time.Now(), pick(m.Params.StorageID.IsLocalStorage, "local ", "session ") + what + " " + debuglog.Text("http://localhost/", m.Params.Key)})
				d.mu.Unlock()
			}
		}
	}()
	return d, nil
}

func (d *devtools) close() {
	_ = d.c.CloseNow()
	<-d.done
}

func (d *devtools) send(ctx context.Context, session, method string, params map[string]any) error {
	_, err := d.call(ctx, session, method, params)
	return err
}

func (d *devtools) call(ctx context.Context, session, method string, params map[string]any) (message, error) {
	d.id++
	q := map[string]any{"id": d.id, "method": method}
	if session != "" {
		q["sessionId"] = session
	}
	if params != nil {
		q["params"] = params
	}
	b, err := json.Marshal(q)
	if err != nil {
		return message{}, err
	}
	if err := d.c.Write(ctx, websocket.MessageText, b); err != nil {
		return message{}, err
	}
	for {
		select {
		case m := <-d.come:
			if m.ID != d.id {
				continue
			}
			if m.Error != nil {
				return m, fmt.Errorf("%s: %s", method, m.Error.Message)
			}
			return m, nil
		case <-d.done:
			return message{}, fmt.Errorf("%s: Chrome is gone", method)
		case <-ctx.Done():
			return message{}, ctx.Err()
		}
	}
}

// open opens address in Chrome's first tab.
func (d *devtools) open(ctx context.Context, address string) error {
	m, err := d.call(ctx, "", "Target.getTargets", nil)
	if err != nil {
		return err
	}
	for _, t := range m.Result.TargetInfos {
		if t.Type != "page" || t.URL != "about:blank" {
			continue
		}
		if m, err = d.call(ctx, "", "Target.attachToTarget", map[string]any{"targetId": t.TargetID, "flatten": true}); err != nil {
			return err
		}
		d.tab = m.Result.SessionID
		if err := d.send(ctx, d.tab, "DOMStorage.enable", nil); err != nil {
			return err
		}
		return d.send(ctx, d.tab, "Page.navigate", map[string]any{"url": address})
	}
	return errors.New("Chrome has no tab")
}

// storage is what was stored, in Chrome's time.
func (d *devtools) storage(offset float64) (out []ticks) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, s := range d.stored {
		out = append(out, event(float64(s.at.UnixMicro())/1000-offset, debuglog.Storage, s.where))
	}
	return out
}

// logSite is where one browser gets a page from.
type logSite struct {
	start string
	s     *Server // nil: another program's, or saved
	saved *archive
	stop  func() // of saved
	clear *strings.Replacer
	mu    sync.Mutex
	last  time.Time
	asks  int
}

// openLogSite serves the made-up page of that name or the folder; an address
// has to be of this computer.
func openLogSite(page string) (*logSite, error) {
	l := &logSite{clear: strings.NewReplacer(), last: time.Now()}
	if strings.Contains(page, "://") {
		u, err := url.Parse(page)
		if err != nil {
			return nil, err
		}
		if !debuglog.Local(u) {
			return nil, fmt.Errorf("%s isn't of this computer, and pages of others aren't opened by a program: see docs/os/BrowserLogs.md for how to do it by hand", page)
		}
		l.start = page
		return l, nil
	}
	if at := archiveIn(page); at != "" {
		a, err := readArchive(at)
		if err != nil {
			return nil, err
		}
		a.asked = l.asked
		if l.stop, err = a.serve(); err != nil {
			return nil, err
		}
		l.saved, l.start = a, a.start
		return l, nil
	}
	i := slices.IndexFunc(logPages, func(p logPage) bool { return p.name == page })
	var answer func(*Seen) Answer
	path := "/"
	other := func() string { return "https://127.0.0.1:" + port(l.s.TLS.Addr().String()) }
	if i >= 0 {
		answer, path = logPages[i].answer(other), "/start"
	} else {
		st, err := os.Stat(page)
		if err != nil {
			return nil, fmt.Errorf("%s is no made-up page, address or folder", page)
		}
		if !st.IsDir() {
			page, path = filepath.Dir(page), "/"+url.PathEscape(filepath.Base(page))
		}
		answer = folder(page)
	}
	s, err := newServer(newRecord())
	if err != nil {
		return nil, err
	}
	l.s = s
	s.answer = func(q *Seen) Answer {
		l.asked()
		return answer(q)
	}
	l.start = "https://localhost:" + port(s.TLS.Addr().String()) + path
	l.clear = strings.NewReplacer(":"+port(s.TLS.Addr().String()), "", ":"+port(s.Plain.Addr().String()), ":80")
	return l, nil
}

func (l *logSite) asked() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.asks++
	l.last = time.Now()
}

func (l *logSite) close() {
	if l.stop != nil {
		l.stop()
	}
	if l.s != nil {
		l.s.Close()
	}
}

// quiet waits until the browser has asked for nothing for a while. wait lets the
// time pass; where it takes long, the page is at work, which isn't quiet and
// doesn't count against the longest wait: a busy computer mustn't cut it off.
func (l *logSite) quiet(ctx context.Context, wait func(time.Duration)) {
	begun := time.Now()
	worked, work := begun, time.Duration(0)
	for ctx.Err() == nil && time.Since(begun) < longest+min(work, atWork) {
		at := time.Now()
		wait(50 * time.Millisecond)
		if took := time.Since(at); took > 300*time.Millisecond {
			worked, work = time.Now(), work+took
		}
		l.mu.Lock()
		still, asks := min(time.Since(l.last), time.Since(worked)), l.asks
		l.mu.Unlock()
		if l.s == nil && l.saved == nil && time.Since(begun) > 4*time.Second || asks > 0 && still > quietFor {
			return
		}
	}
}

// clean takes out what differs with each run.
func (l *logSite) clean(in []debuglog.Event) []debuglog.Event {
	if l.saved != nil { // what Chrome asks for by itself isn't the site's; with every host mapped to one its log has the ports
		in = slices.DeleteFunc(in, func(e debuglog.Event) bool { return strings.Contains(e.Where, "//content-autofill.googleapis.com/") })
	}
	for i, e := range in {
		if l.saved != nil && e.What == debuglog.Connection {
			e.Where = strings.TrimSuffix(e.Where, ":443")
		}
		in[i].Where = l.clear.Replace(e.Where)
		for k, v := range e.Facts {
			v = headless.ReplaceAllString(l.clear.Replace(v), "Chrome/")
			e.Facts[k] = v
		}
	}
	return in
}
