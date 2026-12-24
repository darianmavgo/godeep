package gomium

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"godeep/pkg/settings"
)

// The sign-in log keeps what happened at each step of a sign-in, so that one
// that fails can be understood later: `gomium --signin-log` prints it. It has
// no value that belongs to a person: of an address it keeps the host, the path
// without its long or personal parts, and a few parameters that say which step
// it is; of a request and its answer the kind, the status and where it leads.
// It never has a cookie, a header's value, or what was sent or received.

// SignInPackage is the import path the log is kept under in godeep.db.
const SignInPackage = "godeep/apps/gomium/signin"

// SignInStep is one line of the log.
type SignInStep struct {
	Time   string `json:"time"`
	What   string `json:"what"` // "request", "page", "console" or "says"
	Method string `json:"method,omitempty"`
	Kind   string `json:"kind,omitempty"` // Sec-Fetch-Dest: document, iframe, empty (a script's), script, …
	Where  string `json:"where"`
	Status int    `json:"status,omitempty"`
	To     string `json:"to,omitempty"`     // where a redirect leads
	Name   string `json:"name,omitempty"`   // the browser the request says it is from: "Gomium" or "Chrome"
	Driven bool   `json:"driven,omitempty"` // navigator.webdriver is true
	Text   string `json:"text,omitempty"`
}

func (s SignInStep) String() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s  %-8s", s.Time, s.What)
	for _, p := range []string{s.Method, s.Kind, s.Where} {
		if p != "" {
			b.WriteString(" " + p)
		}
	}
	if s.Status != 0 {
		fmt.Fprintf(&b, "  %d", s.Status)
	}
	if s.To != "" {
		b.WriteString(" -> " + s.To)
	}
	if s.Name != "" {
		b.WriteString("  as " + s.Name)
	}
	if s.Driven {
		b.WriteString("  (driven by a program)")
	}
	if s.Text != "" {
		b.WriteString("  " + s.Text)
	}
	return b.String()
}

const signInSteps = 600 // kept

// SignInHosts are where people sign in, with the beginnings of the paths that
// are about it; none: all of them.
var SignInHosts = map[string][]string{
	"accounts.google.com":  nil,
	"accounts.youtube.com": nil,
	"www.facebook.com":     {"/login", "/checkpoint", "/two_", "/auth_platform", "/recover"},
}

// AtSignIn reports whether u is a place the log is about.
func AtSignIn(u *url.URL) bool {
	if u == nil {
		return false
	}
	paths, ok := SignInHosts[strings.ToLower(u.Hostname())]
	return ok && (len(paths) == 0 || slices.ContainsFunc(paths, func(p string) bool { return strings.HasPrefix(u.Path, p) }))
}

// stepParams say which step of a sign-in an address is, and nothing of who.
var stepParams = []string{"rpcids", "rrk", "flowName", "flowEntry", "source-path"}

var plainPart = regexp.MustCompile(`^[A-Za-z][A-Za-z_.\-]*[0-9]{0,3}$`)

// SafeAddress is u with what may be private left out.
func SafeAddress(u *url.URL) string {
	if u == nil {
		return ""
	}
	path := func(p string) string {
		parts := strings.Split(p, "/")
		for i, s := range parts {
			if s != "" && s != "_" && (len(s) > 32 || !plainPart.MatchString(s)) {
				parts[i] = "…"
			}
		}
		return strings.Join(parts, "/")
	}
	out := u.Host + path(u.Path)
	q := u.Query()
	sep := "?"
	for _, k := range stepParams {
		if v := q.Get(k); v != "" {
			switch {
			case k == "rrk" && len(v) <= 4: // a number: why it was refused
			case k == "rpcids" && aCall.MatchString(v): // what is asked of the site
			default:
				v = path(v)
			}
			out += sep + k + "=" + v
			sep = "&"
		}
	}
	return out
}

var (
	aCall     = regexp.MustCompile("^[A-Za-z0-9,]{1,40}$")
	anAddress = regexp.MustCompile(`(?i)\b(?:https?|wss?|blob|data):[^\s"'<>)]+`)
	aMail     = regexp.MustCompile(`[^\s"'<>:=(]+(?:@|%40)[^\s"'<>),]+`)
	aSecret   = regexp.MustCompile(`[A-Za-z0-9_\-+/=.%]*[0-9][A-Za-z0-9_\-+/=.%]{15,}|[A-Za-z0-9_\-+/=%]{40,}`)
	aNumber   = regexp.MustCompile(`[0-9][0-9 \-]{4,}[0-9]`)
)

// SafeText is a message with the addresses, names and long values in it cut.
func SafeText(s string) string {
	var b strings.Builder
	words := func(s string) {
		s = aMail.ReplaceAllString(s, "…")
		s = aSecret.ReplaceAllString(s, "…")
		b.WriteString(aNumber.ReplaceAllString(s, "…"))
	}
	at := 0
	for _, m := range anAddress.FindAllStringIndex(s, -1) {
		words(s[at:m[0]])
		if u, err := url.Parse(strings.TrimRight(s[m[0]:m[1]], ":,.")); err == nil && u.Host != "" {
			b.WriteString(SafeAddress(u))
		} else {
			b.WriteString("…")
		}
		at = m[1]
	}
	words(s[at:])
	s = b.String()
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > 240 {
		s = string(r[:240]) + "…"
	}
	return s
}

// SignInLog writes the log. Its methods don't wait for the disk, and a nil one
// does nothing.
type SignInLog struct {
	steps chan SignInStep
	done  chan struct{}
	once  sync.Once
	quit  chan struct{}
}

// KeepSignInLog begins a log in st.
func KeepSignInLog(st *settings.Store, start func(name string, fn func(context.Context))) *SignInLog {
	l := &SignInLog{steps: make(chan SignInStep, 256), done: make(chan struct{}), quit: make(chan struct{})}
	start("gomium-signin-log", func(ctx context.Context) {
		defer close(l.done)
		t := settings.ForPackage[SignInStep](st, SignInPackage)
		var keys []string
		had := false
		write := func(s SignInStep) {
			if !had { // read once there is something to say
				old, err := t.Map(ctx)
				if err != nil {
					return
				}
				for k := range old {
					keys = append(keys, k)
				}
				slices.Sort(keys)
				had = true
			}
			k := time.Now().UTC().Format("20060102T150405.000000000")
			if n := len(keys); n > 0 && k <= keys[n-1] {
				k = keys[n-1] + "+"
			}
			if t.Put(ctx, k, s) != nil {
				return
			}
			keys = append(keys, k)
			for len(keys) > signInSteps {
				_ = t.Delete(ctx, keys[0])
				keys = keys[1:]
			}
		}
		for {
			select {
			case s := <-l.steps:
				write(s)
			case <-ctx.Done():
				return
			case <-l.quit:
				for {
					select {
					case s := <-l.steps:
						write(s)
					default:
						return
					}
				}
			}
		}
	})
	return l
}

// Close writes what is left; the channel is closed when it has.
func (l *SignInLog) Close() <-chan struct{} {
	l.once.Do(func() { close(l.quit) })
	return l.done
}

// Add adds a step. If the disk can't keep up, it is left out.
func (l *SignInLog) Add(s SignInStep) {
	if l == nil {
		return
	}
	s.Time = time.Now().Format("2006-01-02 15:04:05.000")
	select {
	case l.steps <- s:
	default:
	}
}

// Request is a fetch.Fetcher's Observe.
func (l *SignInLog) Request(req *http.Request, resp *http.Response, err error) {
	if l == nil || !AtSignIn(req.URL) {
		return
	}
	s := SignInStep{What: "request", Method: req.Method, Kind: req.Header.Get("Sec-Fetch-Dest"), Where: SafeAddress(req.URL), Name: "Gomium"}
	if !strings.Contains(req.Header.Get("User-Agent"), "Gomium/") {
		s.Name = "Chrome"
	}
	if resp != nil {
		s.Status = resp.StatusCode
		if to, lerr := resp.Location(); lerr == nil {
			s.To = SafeAddress(to)
		}
	}
	var u *url.Error
	if errors.As(err, &u) {
		err = u.Err // without the address
	}
	if err != nil {
		s.Text = SafeText(err.Error())
	}
	l.Add(s)
}

// PrintSignInLog writes the log to w, the oldest step first.
func PrintSignInLog(ctx context.Context, st *settings.Store, w io.Writer) error {
	if st == nil {
		return errors.New("gomium: godeep.db isn't there")
	}
	m, err := settings.ForPackage[SignInStep](st, SignInPackage).Map(ctx)
	if err != nil {
		return err
	}
	if len(m) == 0 {
		_, err := fmt.Fprintln(w, "no sign-in has been tried")
		return err
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.SortFunc(keys, cmp.Compare[string])
	for _, k := range keys {
		if _, err := fmt.Fprintln(w, m[k]); err != nil {
			return err
		}
	}
	return nil
}
