package webref

// authcheck drives a sign-in flow up to (never past) the password prompt in
// Gomium (pkg/web/content + pkg/web/fetch) and in a real local Chromium over
// CDP, then compares what each reached and what each sent on the wire.
// It types only a benign test identifier and never a password.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Sign-in targets authcheck knows.
const (
	AuthSiteGoogle = "google"
	AuthSiteGitHub = "github"

	GoogleSignInURL = "https://accounts.google.com"
	GitHubLoginURL  = "https://github.com/login"

	// GoogleLookupRPC is the batchexecute RPC Google's identifier page calls
	// with the typed email (and its BotGuard bgRequest) when Next is clicked.
	GoogleLookupRPC = "MI613e"
)

// AuthCheckOptions configures RunAuthCheck.
type AuthCheckOptions struct {
	Sites      []string // AuthSiteGoogle, AuthSiteGitHub
	Email      string   // benign Google identifier (default test@gmail.com)
	User       string   // benign GitHub login (default testuser)
	OutDir     string
	ChromePath string // empty: FindChrome
	NoChrome   bool   // Gomium only
	Headful    bool   // run Chromium with a window instead of --headless=new
	ViaGo      bool   // Chromium's MI613e is re-sent through Go net/http (see authcheck_viago.go)
	GomiumUA   string // Gomium User-Agent: a fetch preset name, a literal string, or "chromium" for the local Chromium's
	Width      int
	Height     int
	Wait       time.Duration // how long to wait for the server after Next (default 15s)
	Log        io.Writer     // progress lines; nil discards
}

// AuthStep is one checked step of a flow.
type AuthStep struct {
	Name   string `json:"name"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail"`
}

// HeaderKV is one request or response header, name lowercased. Cookie values
// are replaced by their names and lengths (see redactCookieHeader).
type HeaderKV struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// HTTPRecord is one HTTP hop as sent on the wire.
type HTTPRecord struct {
	Seq         int        `json:"seq"`
	Method      string     `json:"method"`
	URL         string     `json:"url"`
	Status      int        `json:"status"`
	Headers     []HeaderKV `json:"headers"`
	Body        string     `json:"body,omitempty"`
	RespHeaders []HeaderKV `json:"resp_headers,omitempty"`
	RespBody    string     `json:"resp_body,omitempty"` // batchexecute responses only (preview)
	Error       string     `json:"error,omitempty"`
}

// Header returns the first value of header name (case-insensitive).
func (r HTTPRecord) Header(name string) string {
	name = strings.ToLower(name)
	for _, h := range r.Headers {
		if h.Name == name {
			return h.Value
		}
	}
	return ""
}

// BatchCall is one Google batchexecute request, decoded.
type BatchCall struct {
	URL     string            `json:"url"`
	RPCIDs  string            `json:"rpcids"`
	Query   map[string]string `json:"query"`
	FReqRaw string            `json:"f_req_raw,omitempty"`
	// Inner is the RPC's own JSON argument array (the string inside f.req).
	Inner []any `json:"inner,omitempty"`
	// BgRequest is the BotGuard token (a string starting with "!") found
	// anywhere in Inner, and BgRequestPath its index path.
	BgRequest     string     `json:"bg_request,omitempty"`
	BgRequestPath string     `json:"bg_request_path,omitempty"`
	HasAt         bool       `json:"has_at"` // XSRF "at" form field present
	Verdict       string     `json:"verdict,omitempty"`
	RespBody      string     `json:"resp_body,omitempty"`
	BodyKeys      []string   `json:"body_keys,omitempty"`
	Headers       []HeaderKV `json:"headers"`
	Status        int        `json:"status"`
	ParseErr      string     `json:"parse_err,omitempty"`
}

// AuthFlow is what one engine reached on one site.
type AuthFlow struct {
	Engine          string        `json:"engine"` // "gomium" or "chromium"
	EngineVersion   string        `json:"engine_version,omitempty"`
	UserAgent       string        `json:"user_agent,omitempty"`
	Site            string        `json:"site"`
	Steps           []AuthStep    `json:"steps"`
	FinalURL        string        `json:"final_url"`
	Screen          string        `json:"screen"` // classifyGoogleURL / github state
	Heading         string        `json:"heading"`
	Text            string        `json:"text"`
	PasswordReached bool          `json:"password_reached"`
	JSErrorPosts    int           `json:"jserror_posts"`
	ConsoleErrors   []string      `json:"console_errors,omitempty"`
	Screenshots     []string      `json:"screenshots,omitempty"`
	HTTP            []HTTPRecord  `json:"http"`
	Batch           []BatchCall   `json:"batch,omitempty"`
	ViaGo           []ViaGoResult `json:"via_go,omitempty"`
	API             APISurface    `json:"-"` // apiSurfaceJS on the first page
	Err             string        `json:"error,omitempty"`
}

func (f *AuthFlow) step(name string, ok bool, format string, args ...any) {
	f.Steps = append(f.Steps, AuthStep{Name: name, OK: ok, Detail: fmt.Sprintf(format, args...)})
}

// AuthSiteReport pairs the Gomium and Chromium flows for one site.
type AuthSiteReport struct {
	Site     string    `json:"site"`
	URL      string    `json:"url"`
	Gomium   *AuthFlow `json:"gomium"`
	Chromium *AuthFlow `json:"chromium,omitempty"`
	// APIGaps is what Gomium lacks of Chromium's JS API surface on the page.
	APIGaps []APIGap `json:"api_gaps,omitempty"`
}

// AuthCheckReport is the whole run.
type AuthCheckReport struct {
	Started time.Time         `json:"started"`
	OutDir  string            `json:"out_dir"`
	Sites   []*AuthSiteReport `json:"sites"`
}

// ParseAuthSites expands "all", "google", "github" (comma or space lists).
func ParseAuthSites(args []string) ([]string, error) {
	var out []string
	seen := map[string]bool{}
	add := func(s string) {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	for _, a := range args {
		for _, s := range strings.Split(a, ",") {
			switch strings.ToLower(strings.TrimSpace(s)) {
			case "":
			case "all":
				add(AuthSiteGoogle)
				add(AuthSiteGitHub)
			case "google", "accounts.google.com":
				add(AuthSiteGoogle)
			case "github", "github.com":
				add(AuthSiteGitHub)
			default:
				return nil, fmt.Errorf("authcheck: unknown site %q (want google, github or all)", s)
			}
		}
	}
	if len(out) == 0 {
		add(AuthSiteGoogle)
		add(AuthSiteGitHub)
	}
	return out, nil
}

// ValidateTestIdentifier refuses identifiers that look like they could be a
// password or a secret rather than a login name: authcheck only types a
// benign identifier and stops at the password prompt.
func ValidateTestIdentifier(kind, v string) error {
	if strings.TrimSpace(v) == "" {
		return fmt.Errorf("authcheck: --%s must not be empty", kind)
	}
	if len(v) > 254 || strings.ContainsAny(v, " \t\r\n") {
		return fmt.Errorf("authcheck: --%s %q is not a login identifier", kind, v)
	}
	if kind == "email" && !strings.Contains(v, "@") {
		return fmt.Errorf("authcheck: --email %q is not an email address", v)
	}
	return nil
}

// GoogleScreen names the accounts.google.com screen a URL shows.
func GoogleScreen(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return "unknown"
	}
	p := strings.ToLower(u.Path)
	switch {
	case strings.Contains(p, "/challenge/pwd"):
		return "password"
	case strings.Contains(p, "/signin/rejected"):
		return "rejected"
	case strings.Contains(p, "/challenge/"):
		return "challenge"
	case strings.Contains(p, "/deniedsigninrejected"), strings.Contains(p, "/unknownerror"):
		return "rejected"
	case strings.Contains(p, "/identifier"), strings.Contains(p, "/interactivelogin"),
		p == "/" || p == "" || strings.HasPrefix(p, "/signin/v2"), strings.Contains(p, "/servicelogin"):
		return "identifier"
	}
	if strings.Contains(strings.ToLower(u.RawQuery), "rejected") {
		return "rejected"
	}
	return "other"
}

// GoogleOutcome refines GoogleScreen with what the identifier page shows in
// place after Next: Google answers an accepted lookup for an unknown
// address with "Couldn't find your Google Account" and a suspicious one with
// a CAPTCHA, neither of which changes the URL.
func GoogleOutcome(rawURL, text string) string {
	s := GoogleScreen(rawURL)
	if s != "identifier" {
		return s
	}
	t := strings.ToLower(strings.ReplaceAll(text, "’", "'"))
	switch {
	case strings.Contains(t, "couldn't find your google account"), strings.Contains(t, "couldn't find this account"),
		strings.Contains(t, "enter a valid email"):
		return "account-not-found"
	case strings.Contains(t, "type the text you hear or see"), strings.Contains(t, "type the text you see"):
		return "captcha"
	}
	return s
}

// GoogleLookupAccepted reports whether an outcome means Google accepted the
// browser's lookup: it answered about the account rather than rejecting the
// browser. Only an existing account goes on to the password screen.
func GoogleLookupAccepted(outcome string) bool {
	switch outcome {
	case "password", "challenge", "account-not-found":
		return true
	}
	return false
}

// IsJSErrorReport reports whether a request is a page reporting its own
// JavaScript errors to the server (Google's /jserror endpoint).
func IsJSErrorReport(method, raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	return strings.EqualFold(method, "POST") && strings.Contains(strings.ToLower(u.Path), "jserror")
}

// redactCookieHeader turns "a=1; b=xyz" into "a=<1B>; b=<3B>": the names
// and sizes are what differ between engines; values are session state.
func redactCookieHeader(v string) string {
	var parts []string
	for _, c := range strings.Split(v, ";") {
		c = strings.TrimSpace(c)
		if c == "" {
			continue
		}
		name, val, _ := strings.Cut(c, "=")
		parts = append(parts, fmt.Sprintf("%s=<%dB>", name, len(val)))
	}
	return strings.Join(parts, "; ")
}

// cookieNames returns the sorted cookie names in a redacted Cookie header.
func cookieNames(v string) []string {
	var names []string
	for _, c := range strings.Split(v, ";") {
		name, _, _ := strings.Cut(strings.TrimSpace(c), "=")
		if name != "" {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return names
}

// normalizeHeaders lowercases, drops HTTP/2 pseudo-headers, redacts
// cookies and sorts by name, so two engines' requests compare directly.
func normalizeHeaders(in map[string][]string) []HeaderKV {
	var out []HeaderKV
	for k, vs := range in {
		lk := strings.ToLower(strings.TrimSpace(k))
		if lk == "" || strings.HasPrefix(lk, ":") {
			continue
		}
		v := strings.Join(vs, ", ")
		switch lk {
		case "cookie":
			v = redactCookieHeader(strings.Join(vs, "; "))
		case "set-cookie":
			var names []string
			for _, sc := range vs {
				for _, line := range strings.Split(sc, "\n") {
					n, _, _ := strings.Cut(strings.TrimSpace(line), "=")
					if n != "" {
						names = append(names, n)
					}
				}
			}
			v = strings.Join(names, ", ")
		}
		out = append(out, HeaderKV{Name: lk, Value: v})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// HeaderDelta is one difference between two requests' headers.
type HeaderDelta struct {
	Name     string `json:"name"`
	Chromium string `json:"chromium"`
	Gomium   string `json:"gomium"`
}

// volatileHeaders differ between any two requests (body length) and say
// nothing about fidelity: they compare by presence only.
var volatileHeaders = map[string]bool{"content-length": true}

// DiffHeaders compares Chromium's and Gomium's headers for the same request.
// Cookies compare by name set; volatile headers compare by presence only.
func DiffHeaders(chromium, gomium []HeaderKV) []HeaderDelta {
	cm := map[string]string{}
	gm := map[string]string{}
	for _, h := range chromium {
		cm[h.Name] = h.Value
	}
	for _, h := range gomium {
		gm[h.Name] = h.Value
	}
	names := map[string]bool{}
	for k := range cm {
		names[k] = true
	}
	for k := range gm {
		names[k] = true
	}
	var keys []string
	for k := range names {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var out []HeaderDelta
	for _, k := range keys {
		cv, cok := cm[k]
		gv, gok := gm[k]
		if cok && gok {
			if k == "cookie" {
				if strings.Join(cookieNames(cv), ",") == strings.Join(cookieNames(gv), ",") {
					continue
				}
				cv = strings.Join(cookieNames(cv), ", ")
				gv = strings.Join(cookieNames(gv), ", ")
			} else if volatileHeaders[k] || cv == gv {
				continue
			}
		}
		if !cok {
			cv = "(absent)"
		}
		if !gok {
			gv = "(absent)"
		}
		out = append(out, HeaderDelta{Name: k, Chromium: cv, Gomium: gv})
	}
	return out
}

// ParseBatchExecute decodes a batchexecute request: rpcids and query from the
// URL, f.req (the RPC list) and at from the form body, and the RPC's inner
// argument array with its BotGuard bgRequest token.
func ParseBatchExecute(rec HTTPRecord) (BatchCall, bool) {
	u, err := url.Parse(rec.URL)
	if err != nil || !strings.Contains(u.Path, "batchexecute") {
		return BatchCall{}, false
	}
	bc := BatchCall{URL: rec.URL, Headers: rec.Headers, Status: rec.Status, Query: map[string]string{}, RespBody: rec.RespBody}
	if rec.RespBody != "" {
		bc.Verdict = batchVerdict(rec.RespBody)
	}
	for k, vs := range u.Query() {
		bc.Query[k] = strings.Join(vs, ",")
	}
	bc.RPCIDs = bc.Query["rpcids"]
	form, err := url.ParseQuery(rec.Body)
	if err != nil {
		bc.ParseErr = "body: " + err.Error()
		return bc, true
	}
	for k := range form {
		bc.BodyKeys = append(bc.BodyKeys, k)
	}
	sort.Strings(bc.BodyKeys)
	bc.HasAt = form.Get("at") != ""
	bc.FReqRaw = form.Get("f.req")
	if bc.FReqRaw == "" {
		bc.ParseErr = "no f.req in body"
		return bc, true
	}
	var outer []any
	if err := json.Unmarshal([]byte(bc.FReqRaw), &outer); err != nil {
		bc.ParseErr = "f.req: " + err.Error()
		return bc, true
	}
	// [[["MI613e","<inner json>",null,"generic"], ...]]
	if len(outer) > 0 {
		if calls, ok := outer[0].([]any); ok {
			for _, c := range calls {
				call, ok := c.([]any)
				if !ok || len(call) < 2 {
					continue
				}
				id, _ := call[0].(string)
				if bc.RPCIDs != "" && !strings.Contains(bc.RPCIDs, id) {
					continue
				}
				if s, ok := call[1].(string); ok {
					var inner []any
					if err := json.Unmarshal([]byte(s), &inner); err != nil {
						bc.ParseErr = "inner: " + err.Error()
					} else {
						bc.Inner = inner
					}
					break
				}
			}
		}
	}
	if path, tok, ok := findBgRequest(bc.Inner, ""); ok {
		bc.BgRequest, bc.BgRequestPath = tok, path
	}
	return bc, true
}

// findBgRequest finds a BotGuard token: a string starting with "!" and long
// enough to be one (they are hundreds to thousands of bytes).
func findBgRequest(v any, path string) (string, string, bool) {
	switch t := v.(type) {
	case string:
		if strings.HasPrefix(t, "!") && len(t) > 32 {
			return path, t, true
		}
	case []any:
		for i, e := range t {
			if p, s, ok := findBgRequest(e, fmt.Sprintf("%s[%d]", path, i)); ok {
				return p, s, ok
			}
		}
	}
	return "", "", false
}

// PayloadDelta is one difference between two RPC argument arrays.
type PayloadDelta struct {
	Path     string `json:"path"`
	Chromium string `json:"chromium"`
	Gomium   string `json:"gomium"`
}

// describeJSON summarizes a decoded JSON value: its type, size and a short
// preview, with long strings (tokens) shown by length and prefix only.
func describeJSON(v any) string {
	switch t := v.(type) {
	case nil:
		return "null"
	case bool:
		return fmt.Sprintf("bool %v", t)
	case float64:
		return fmt.Sprintf("num %v", t)
	case string:
		if len(t) > 48 {
			return fmt.Sprintf("str(%d) %q…", len(t), t[:24])
		}
		return fmt.Sprintf("str(%d) %q", len(t), t)
	case []any:
		return fmt.Sprintf("array(%d)", len(t))
	case map[string]any:
		return fmt.Sprintf("object(%d)", len(t))
	}
	return fmt.Sprintf("%T", v)
}

// DiffPayload walks two RPC argument arrays together and reports every
// position whose type, length or (for short scalars) value differs. Long
// strings of equal length (tokens, which change per page load) only differ
// by their prefix: BotGuard tokens start with a version marker.
func DiffPayload(chromium, gomium any) []PayloadDelta {
	var out []PayloadDelta
	var walk func(a, b any, path string, depth int)
	walk = func(a, b any, path string, depth int) {
		aa, aIsArr := a.([]any)
		ba, bIsArr := b.([]any)
		if aIsArr && bIsArr && depth < 6 {
			n := max(len(aa), len(ba))
			for i := 0; i < n; i++ {
				var x, y any = "(missing)", "(missing)"
				if i < len(aa) {
					x = aa[i]
				}
				if i < len(ba) {
					y = ba[i]
				}
				walk(x, y, fmt.Sprintf("%s[%d]", path, i), depth+1)
			}
			if len(aa) != len(ba) {
				out = append(out, PayloadDelta{Path: path + ".length", Chromium: fmt.Sprint(len(aa)), Gomium: fmt.Sprint(len(ba))})
			}
			return
		}
		as, aStr := a.(string)
		bs, bStr := b.(string)
		if aStr && bStr && len(as) > 48 && len(bs) > 48 {
			if len(as) != len(bs) || as[:2] != bs[:2] {
				out = append(out, PayloadDelta{Path: path, Chromium: describeJSON(a), Gomium: describeJSON(b)})
			}
			return
		}
		if da, db := describeJSON(a), describeJSON(b); da != db {
			out = append(out, PayloadDelta{Path: path, Chromium: da, Gomium: db})
		}
	}
	walk(chromium, gomium, "", 0)
	return out
}

// firstBatch returns the first batchexecute call for rpc, or nil.
func firstBatch(calls []BatchCall, rpc string) *BatchCall {
	for i := range calls {
		if strings.Contains(calls[i].RPCIDs, rpc) {
			return &calls[i]
		}
	}
	return nil
}

// firstDocument returns the first GET of a URL on host (the navigation).
func firstDocument(recs []HTTPRecord, host string) *HTTPRecord {
	for i := range recs {
		u, err := url.Parse(recs[i].URL)
		if err == nil && strings.EqualFold(u.Host, host) && recs[i].Method == "GET" &&
			strings.Contains(recs[i].Header("accept"), "text/html") {
			return &recs[i]
		}
	}
	for i := range recs {
		u, err := url.Parse(recs[i].URL)
		if err == nil && strings.EqualFold(u.Host, host) && recs[i].Method == "GET" {
			return &recs[i]
		}
	}
	return nil
}

// RunAuthCheck runs every requested site in Gomium and (unless NoChrome) in
// local Chromium, writes screenshots and logs to OutDir, and returns the report.
func RunAuthCheck(ctx context.Context, opt AuthCheckOptions) (*AuthCheckReport, error) {
	if opt.Email == "" {
		opt.Email = "test@gmail.com"
	}
	if opt.User == "" {
		opt.User = "testuser"
	}
	if err := ValidateTestIdentifier("email", opt.Email); err != nil {
		return nil, err
	}
	if err := ValidateTestIdentifier("user", opt.User); err != nil {
		return nil, err
	}
	if opt.Width <= 0 {
		opt.Width = defaultViewportWidth
	}
	if opt.Height <= 0 {
		opt.Height = defaultViewportHeight
	}
	if opt.Wait <= 0 {
		opt.Wait = 15 * time.Second
	}
	if opt.OutDir == "" {
		opt.OutDir = "bin/webref/authcheck"
	}
	if opt.Log == nil {
		opt.Log = io.Discard
	}
	if len(opt.Sites) == 0 {
		opt.Sites = []string{AuthSiteGoogle, AuthSiteGitHub}
	}
	if err := os.MkdirAll(opt.OutDir, 0o755); err != nil {
		return nil, err
	}
	chromePath := opt.ChromePath
	if !opt.NoChrome && chromePath == "" {
		p, err := FindChrome()
		if err != nil {
			fmt.Fprintf(opt.Log, "authcheck: %v; running Gomium only\n", err)
			opt.NoChrome = true
		}
		chromePath = p
	}

	if strings.EqualFold(opt.GomiumUA, "chromium") {
		if opt.NoChrome {
			return nil, fmt.Errorf("authcheck: --ua chromium needs Chromium")
		}
		ua, err := chromiumUserAgent(ctx, chromePath, opt)
		if err != nil {
			return nil, fmt.Errorf("authcheck: read Chromium's User-Agent: %w", err)
		}
		opt.GomiumUA = ua
	}

	rep := &AuthCheckReport{Started: time.Now(), OutDir: opt.OutDir}
	for _, site := range opt.Sites {
		sr := &AuthSiteReport{Site: site}
		switch site {
		case AuthSiteGoogle:
			sr.URL = GoogleSignInURL
		case AuthSiteGitHub:
			sr.URL = GitHubLoginURL
		default:
			return nil, fmt.Errorf("authcheck: unknown site %q", site)
		}
		fmt.Fprintf(opt.Log, "authcheck: %s in Gomium...\n", site)
		sr.Gomium = runGomiumAuth(ctx, site, opt)
		if !opt.NoChrome {
			fmt.Fprintf(opt.Log, "authcheck: %s in Chromium (%s)...\n", site, chromePath)
			sr.Chromium = runChromiumAuth(ctx, site, chromePath, opt)
		}
		if sr.Chromium != nil && sr.Chromium.API != nil && sr.Gomium.API != nil {
			sr.APIGaps = DiffAPISurface(sr.Chromium.API, sr.Gomium.API)
		}
		for _, fl := range []*AuthFlow{sr.Gomium, sr.Chromium} {
			if fl == nil {
				continue
			}
			for _, rec := range fl.HTTP {
				if bc, ok := ParseBatchExecute(rec); ok {
					fl.Batch = append(fl.Batch, bc)
				}
			}
		}
		rep.Sites = append(rep.Sites, sr)
		if err := ctx.Err(); err != nil {
			return rep, err
		}
	}
	if err := writeAuthLogs(rep); err != nil {
		return rep, err
	}
	return rep, nil
}

// writeAuthLogs saves report.json and one network log per flow.
func writeAuthLogs(rep *AuthCheckReport) error {
	b, err := json.MarshalIndent(rep, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(rep.OutDir, "report.json"), b, 0o644); err != nil {
		return err
	}
	for _, sr := range rep.Sites {
		if len(sr.APIGaps) > 0 {
			var sb strings.Builder
			for _, g := range sr.APIGaps {
				fmt.Fprintf(&sb, "%-60s chromium=%-9s gomium=%s\n", g.Path, g.Chromium, g.Gomium)
			}
			if err := os.WriteFile(filepath.Join(rep.OutDir, sr.Site+"-api-gaps.txt"), []byte(sb.String()), 0o644); err != nil {
				return err
			}
		}
		for _, fl := range []*AuthFlow{sr.Gomium, sr.Chromium} {
			if fl == nil {
				continue
			}
			var sb strings.Builder
			for _, r := range fl.HTTP {
				fmt.Fprintf(&sb, "#%d %s %s -> %d %s\n", r.Seq, r.Method, r.URL, r.Status, r.Error)
				for _, h := range r.Headers {
					fmt.Fprintf(&sb, "  > %s: %s\n", h.Name, h.Value)
				}
				if r.Body != "" {
					fmt.Fprintf(&sb, "  > [body %dB] %s\n", len(r.Body), truncate(r.Body, 4096))
				}
				for _, h := range r.RespHeaders {
					fmt.Fprintf(&sb, "  < %s: %s\n", h.Name, h.Value)
				}
			}
			name := fmt.Sprintf("%s-%s-network.log", fl.Engine, sr.Site)
			if err := os.WriteFile(filepath.Join(rep.OutDir, name), []byte(sb.String()), 0o644); err != nil {
				return err
			}
		}
	}
	return nil
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + fmt.Sprintf("…(+%dB)", len(s)-n)
}

func yesNo(b bool) string {
	if b {
		return "YES"
	}
	return "no"
}

// PrintAuthCheck writes the side-by-side Gomium vs Chromium report.
func PrintAuthCheck(w io.Writer, rep *AuthCheckReport) {
	for _, sr := range rep.Sites {
		g, c := sr.Gomium, sr.Chromium
		cname := "Chromium"
		if c != nil && c.EngineVersion != "" {
			cname = c.EngineVersion
		}
		fmt.Fprintf(w, "\n=== authcheck %s (%s) ===\n", sr.Site, sr.URL)
		row := func(label, gv, cv string) {
			fmt.Fprintf(w, "  %-18s %-52s %s\n", label, truncate(gv, 52), truncate(cv, 90))
		}
		row("", "Gomium", cname)
		val := func(fl *AuthFlow, fn func(*AuthFlow) string) string {
			if fl == nil {
				return "-"
			}
			return fn(fl)
		}
		var cSteps []AuthStep
		if c != nil {
			cSteps = c.Steps
		}
		for _, name := range stepNames(g.Steps, cSteps) {
			gs, cs := findStep(g.Steps, name), findStep(cSteps, name)
			fmtStep := func(s AuthStep) string {
				if s.Name == "" {
					return "-"
				}
				mark := "ok"
				if !s.OK {
					mark = "FAIL"
				}
				return mark + " " + s.Detail
			}
			cv := "-"
			if c != nil {
				cv = fmtStep(cs)
			}
			row(name, fmtStep(gs), cv)
		}
		row("final URL", g.FinalURL, val(c, func(f *AuthFlow) string { return f.FinalURL }))
		row("screen", g.Screen, val(c, func(f *AuthFlow) string { return f.Screen }))
		row("heading", fmt.Sprintf("%q", g.Heading), val(c, func(f *AuthFlow) string { return fmt.Sprintf("%q", f.Heading) }))
		row("password prompt", yesNo(g.PasswordReached), val(c, func(f *AuthFlow) string { return yesNo(f.PasswordReached) }))
		if sr.Site == AuthSiteGoogle {
			row("lookup accepted", yesNo(GoogleLookupAccepted(g.Screen)), val(c, func(f *AuthFlow) string { return yesNo(GoogleLookupAccepted(f.Screen)) }))
		}
		row("jserror POSTs", fmt.Sprint(g.JSErrorPosts), val(c, func(f *AuthFlow) string { return fmt.Sprint(f.JSErrorPosts) }))
		row("console errors", fmt.Sprint(len(g.ConsoleErrors)), val(c, func(f *AuthFlow) string { return fmt.Sprint(len(f.ConsoleErrors)) }))
		row("requests", fmt.Sprint(len(g.HTTP)), val(c, func(f *AuthFlow) string { return fmt.Sprint(len(f.HTTP)) }))
		if g.Err != "" || (c != nil && c.Err != "") {
			row("error", g.Err, val(c, func(f *AuthFlow) string { return f.Err }))
		}
		for i, e := range g.ConsoleErrors {
			if i >= 5 {
				fmt.Fprintf(w, "    ... %d more Gomium console errors\n", len(g.ConsoleErrors)-5)
				break
			}
			fmt.Fprintf(w, "    gomium console: %s\n", truncate(e, 160))
		}
		if len(g.Screenshots) > 0 {
			fmt.Fprintf(w, "  screenshots: %s\n", strings.Join(append(append([]string{}, g.Screenshots...), val(c, func(f *AuthFlow) string { return strings.Join(f.Screenshots, " ") })), " "))
		}
		if c == nil {
			continue
		}
		if len(sr.APIGaps) > 0 {
			nf := 0
			for _, g := range sr.APIGaps {
				if g.Chromium == "function" {
					nf++
				}
			}
			fmt.Fprintf(w, "\n  [JS API surface] %d gaps vs Chromium (%d missing functions; all in %s-api-gaps.txt)\n", len(sr.APIGaps), nf, sr.Site)
			for i, g := range sr.APIGaps {
				if i >= 40 {
					fmt.Fprintf(w, "    ... %d more\n", len(sr.APIGaps)-40)
					break
				}
				fmt.Fprintf(w, "    %-58s chromium=%-9s gomium=%s\n", g.Path, g.Chromium, g.Gomium)
			}
		}
		host := "accounts.google.com"
		if sr.Site == AuthSiteGitHub {
			host = "github.com"
		}
		gd, cd := firstDocument(g.HTTP, host), firstDocument(c.HTTP, host)
		if gd != nil && cd != nil {
			fmt.Fprintf(w, "\n  [headers: first navigation GET %s] chromium vs gomium\n", host)
			printHeaderDeltas(w, DiffHeaders(cd.Headers, gd.Headers))
		}
		if sr.Site != AuthSiteGoogle {
			continue
		}
		gb, cb := firstBatch(g.Batch, GoogleLookupRPC), firstBatch(c.Batch, GoogleLookupRPC)
		fmt.Fprintf(w, "\n  [batchexecute rpcids=%s]\n", GoogleLookupRPC)
		describe := func(b *BatchCall) string {
			if b == nil {
				return "not sent"
			}
			s := fmt.Sprintf("HTTP %d, verdict %s, body keys %v, inner %d elems", b.Status, b.Verdict, b.BodyKeys, len(b.Inner))
			if b.BgRequest != "" {
				s += fmt.Sprintf(", bgRequest %s str(%d) %q…", b.BgRequestPath, len(b.BgRequest), b.BgRequest[:min(8, len(b.BgRequest))])
			} else {
				s += ", NO bgRequest"
			}
			if b.ParseErr != "" {
				s += ", parse error: " + b.ParseErr
			}
			return s
		}
		fmt.Fprintf(w, "    chromium: %s\n    gomium:    %s\n", describe(cb), describe(gb))
		if gb != nil && cb != nil {
			fmt.Fprintf(w, "  [batchexecute headers] chromium vs gomium\n")
			printHeaderDeltas(w, DiffHeaders(cb.Headers, gb.Headers))
			var qd []HeaderDelta
			keys := map[string]bool{}
			for k := range cb.Query {
				keys[k] = true
			}
			for k := range gb.Query {
				keys[k] = true
			}
			var ks []string
			for k := range keys {
				ks = append(ks, k)
			}
			sort.Strings(ks)
			for _, k := range ks {
				cv, cok := cb.Query[k]
				gv, gok := gb.Query[k]
				if k == "_reqid" || k == "f.sid" {
					// per-request counter and per-session id: presence only
					if cok == gok {
						continue
					}
				} else if cok && gok && cv == gv {
					continue
				}
				if !cok {
					cv = "(absent)"
				}
				if !gok {
					gv = "(absent)"
				}
				qd = append(qd, HeaderDelta{Name: k, Chromium: cv, Gomium: gv})
			}
			fmt.Fprintf(w, "  [batchexecute query] chromium vs gomium\n")
			printHeaderDeltas(w, qd)
			fmt.Fprintf(w, "  [batchexecute f.req %s payload] chromium vs gomium\n", GoogleLookupRPC)
			pd := DiffPayload(cb.Inner, gb.Inner)
			if len(pd) == 0 {
				fmt.Fprintf(w, "    (same shape)\n")
			}
			for _, d := range pd {
				fmt.Fprintf(w, "    %-14s chromium=%s\n    %-14s gomium=   %s\n", d.Path, d.Chromium, "", d.Gomium)
			}
		}
	}
}

// stepNames merges two flows' step names in order, each name once.
func stepNames(a, b []AuthStep) []string {
	var out []string
	seen := map[string]bool{}
	for _, list := range [][]AuthStep{a, b} {
		for _, s := range list {
			if !seen[s.Name] {
				seen[s.Name] = true
				out = append(out, s.Name)
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return stepOrder(out[i]) < stepOrder(out[j]) })
	return out
}

// stepOrder sorts by the leading step number ("2 click Next" -> 2).
func stepOrder(name string) int {
	n := 0
	for _, r := range name {
		if r < '0' || r > '9' {
			break
		}
		n = n*10 + int(r-'0')
	}
	return n
}

func findStep(steps []AuthStep, name string) AuthStep {
	for _, s := range steps {
		if s.Name == name {
			return s
		}
	}
	return AuthStep{}
}

func printHeaderDeltas(w io.Writer, ds []HeaderDelta) {
	if len(ds) == 0 {
		fmt.Fprintf(w, "    (identical)\n")
		return
	}
	for _, d := range ds {
		fmt.Fprintf(w, "    %-28s chromium=%s\n    %-28s gomium=   %s\n", d.Name, truncate(d.Chromium, 140), "", truncate(d.Gomium, 140))
	}
}

// errString is err.Error() or "".
func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

var errNoNode = errors.New("element not found")
