package webref

import (
	"bufio"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"godeep/pkg/settings"
	"github.com/darianmavgo/gomium/web/cookies"
)

// DefaultCookieSyncURL is the default sign-in page opened by `godev sync-cookies`.
const DefaultCookieSyncURL = "https://accounts.google.com"

// DefaultCookieSyncPort is the default localhost Chrome DevTools Protocol port.
const DefaultCookieSyncPort = 9222

// DefaultCookieSyncDomains are the default domain suffixes synced into Gomium.
var DefaultCookieSyncDomains = []string{"google.com", "youtube.com", "github.com"}

// CDPCookie matches the Chrome DevTools Protocol Network.Cookie object returned
// by Network.getAllCookies and Storage.getCookies.
type CDPCookie struct {
	Name     string  `json:"name"`
	Value    string  `json:"value"`
	Domain   string  `json:"domain"`
	Path     string  `json:"path"`
	Expires  float64 `json:"expires"`
	Size     int     `json:"size"`
	HTTPOnly bool    `json:"httpOnly"`
	Secure   bool    `json:"secure"`
	Session  bool    `json:"session"`
	SameSite string  `json:"sameSite"`

	// PartitionKey is set for a Partitioned cookie.
	PartitionKey *CDPPartitionKey `json:"partitionKey"`
}

// CDPPartitionKey is the DevTools Protocol's Network.CookiePartitionKey.
type CDPPartitionKey struct {
	TopLevelSite         string `json:"topLevelSite"`
	HasCrossSiteAncestor bool   `json:"hasCrossSiteAncestor"`
}

// CookieSyncOptions configures a CDP cookie pull from local Chrome/Chromium.
type CookieSyncOptions struct {
	URL        string        // initial URL opened when launching Chrome (default DefaultCookieSyncURL)
	Domains    []string      // domain suffix allowlist (nil -> DefaultCookieSyncDomains)
	CDPPort    int           // localhost debugging port (default DefaultCookieSyncPort)
	ProfileDir string        // persistent Chrome user-data-dir (default DefaultSyncProfileDir())
	ChromePath string        // optional binary override (default FindChrome())
	Wait       bool          // wait for user sign-in before pulling cookies
	AutoWait   bool          // while waiting, auto-complete once auth cookies appear
	PollEvery  time.Duration // poll interval for AutoWait (default 1s)
	PromptIn   io.Reader     // input stream for pressing Enter (default os.Stdin)
	Log        io.Writer     // status output; NEVER logs cookie values
}

// DefaultSyncProfileDir returns the persistent per-user Chromium profile
// directory used by `godev sync-cookies`.
func DefaultSyncProfileDir() (string, error) {
	base, err := os.UserCacheDir()
	if err != nil || strings.TrimSpace(base) == "" {
		base, err = os.UserConfigDir()
	}
	if err != nil || strings.TrimSpace(base) == "" {
		return "", errors.New("webref: could not resolve user cache or config directory for chrome sync profile")
	}
	return filepath.Join(base, "godeep", "chrome-sync-profile"), nil
}

// ParseDomainList splits a comma-separated list of domain suffixes into
// normalized lowercase suffixes without leading or trailing dots.
func ParseDomainList(raw string) []string {
	var out []string
	seen := map[string]bool{}
	for _, part := range strings.Split(raw, ",") {
		d := normalizeDomain(part)
		if d == "" || seen[d] {
			continue
		}
		seen[d] = true
		out = append(out, d)
	}
	return out
}

func normalizeDomain(raw string) string {
	d := strings.ToLower(strings.TrimSpace(raw))
	d = strings.TrimPrefix(d, ".")
	d = strings.TrimSuffix(d, ".")
	return d
}

// DomainMatchesAny reports whether cookieDomain matches any suffix in suffixes.
// Both exact matches ("google.com" == "google.com") and subdomain matches
// ("accounts.google.com" ends with ".google.com") succeed, while lookalikes
// such as "evilgoogle.com" are rejected.
func DomainMatchesAny(cookieDomain string, suffixes []string) bool {
	dom := normalizeDomain(cookieDomain)
	if dom == "" {
		return false
	}
	if len(suffixes) == 0 {
		return true
	}
	for _, s := range suffixes {
		suf := normalizeDomain(s)
		if suf == "" {
			continue
		}
		if suf == "*" {
			return true
		}
		if dom == suf || strings.HasSuffix(dom, "."+suf) {
			return true
		}
	}
	return false
}

// MapCDPSameSite converts a CDP Network.Cookie SameSite string into the
// net/http.SameSite integer stored by pkg/web/cookies and pkg/settings.
func MapCDPSameSite(raw string) int {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "strict":
		return int(http.SameSiteStrictMode)
	case "lax":
		return int(http.SameSiteLaxMode)
	case "none":
		return int(http.SameSiteNoneMode)
	default:
		return int(http.SameSiteDefaultMode)
	}
}

// ConvertCDPCookie maps one CDP Network.Cookie into Gomium's settings.WebCookie
// schema. It returns false for malformed or already-expired cookies.
//
// Matching pkg/web/cookies/cookies.go:
//   - Domain is always canonical lowercase without a leading dot.
//   - HostOnly is true when CDP's domain did not carry a leading dot.
//   - Session cookies (Session == true or Expires <= 0) store ExpiresMS = 0,
//     which settings.Store.WebCookiesLoad and cookies.AttachStore preserve.
func ConvertCDPCookie(c CDPCookie, now time.Time) (settings.WebCookie, bool) {
	name := strings.TrimSpace(c.Name)
	rawDom := strings.TrimSpace(c.Domain)
	if name == "" || rawDom == "" {
		return settings.WebCookie{}, false
	}
	hostOnly := !strings.HasPrefix(rawDom, ".")
	dom := normalizeDomain(rawDom)
	if dom == "" {
		return settings.WebCookie{}, false
	}
	path := strings.TrimSpace(c.Path)
	if path == "" || !strings.HasPrefix(path, "/") {
		path = "/"
	}
	nowMS := now.UnixMilli()
	var expiresMS int64
	if !c.Session && c.Expires > 0 {
		expiresMS = int64(math.Round(c.Expires * 1000))
		if expiresMS <= nowMS {
			return settings.WebCookie{}, false
		}
	}
	partition := ""
	if k := c.PartitionKey; k != nil {
		top, err := url.Parse(k.TopLevelSite)
		if err == nil {
			partition = cookies.PartitionKey(top, top, k.HasCrossSiteAncestor)
		}
		if partition == "" {
			return settings.WebCookie{}, false // an opaque one: its page is gone
		}
	}
	return settings.WebCookie{
		Domain:    dom,
		Path:      path,
		Name:      name,
		Value:     c.Value,
		HostOnly:  hostOnly,
		Secure:    c.Secure,
		HttpOnly:  c.HTTPOnly,
		SameSite:  MapCDPSameSite(c.SameSite),
		ExpiresMS: expiresMS,
		CreatedMS: nowMS,

		PartitionKey: partition,
	}, true
}

// ConvertCDPCookies filters CDP cookies by domain suffix and converts all
// valid, non-expired cookies into settings.WebCookie rows.
func ConvertCDPCookies(in []CDPCookie, domains []string, now time.Time) []settings.WebCookie {
	out := make([]settings.WebCookie, 0, len(in))
	for _, c := range in {
		if !DomainMatchesAny(c.Domain, domains) {
			continue
		}
		wc, ok := ConvertCDPCookie(c, now)
		if !ok {
			continue
		}
		out = append(out, wc)
	}
	return out
}

// HasAuthCookies reports whether cookies contain recognizable signed-in
// session cookies for any of the requested domains (used by --auto-wait).
func HasAuthCookies(cookies []CDPCookie, domains []string) bool {
	for _, c := range cookies {
		if !DomainMatchesAny(c.Domain, domains) || c.Value == "" {
			continue
		}
		dom := normalizeDomain(c.Domain)
		switch {
		case dom == "google.com" || strings.HasSuffix(dom, ".google.com"):
			switch c.Name {
			case "SID", "SAPISID", "__Secure-1PSID", "__Secure-3PSID":
				return true
			}
		case dom == "youtube.com" || strings.HasSuffix(dom, ".youtube.com"):
			switch c.Name {
			case "LOGIN_INFO", "SAPISID", "__Secure-3PSID":
				return true
			}
		case dom == "github.com" || strings.HasSuffix(dom, ".github.com"):
			switch c.Name {
			case "user_session", "dotcom_user":
				return true
			case "logged_in":
				if strings.EqualFold(c.Value, "yes") {
					return true
				}
			}
		}
	}
	return false
}

// SummarizeCookies returns a safe, value-free summary of synced cookies grouped
// by domain (e.g. "synced 42 cookies (google.com: 28, youtube.com: 14)").
// It NEVER includes cookie values or cookie names.
func SummarizeCookies(cookies []settings.WebCookie) string {
	if len(cookies) == 0 {
		return "synced 0 cookies"
	}
	counts := map[string]int{}
	for _, c := range cookies {
		counts[c.Domain]++
	}
	type pair struct {
		dom string
		n   int
	}
	list := make([]pair, 0, len(counts))
	for d, n := range counts {
		list = append(list, pair{d, n})
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].n != list[j].n {
			return list[i].n > list[j].n
		}
		return list[i].dom < list[j].dom
	})
	parts := make([]string, len(list))
	for i, p := range list {
		parts[i] = fmt.Sprintf("%s: %d", p.dom, p.n)
	}
	return fmt.Sprintf("synced %d cookies (%s)", len(cookies), strings.Join(parts, ", "))
}

// FormatCookieUpsertSQL formats cookies as idempotent SQLite UPSERT statements
// targeting godeep.db's cookie tables. Text columns are encoded via
// CAST(X'<hex>' AS TEXT) so arbitrary cookie values (quotes, newlines, NULs,
// shell metacharacters) are always safe.
//
// Callers MUST treat the returned SQL as sensitive and never print or log it.
func FormatCookieUpsertSQL(cookies []settings.WebCookie) string {
	var b strings.Builder
	for _, c := range cookies {
		b2i := func(v bool) int {
			if v {
				return 1
			}
			return 0
		}
		table, column, value, key := "web_cookies", "", "", ""
		if c.PartitionKey != "" {
			table, column, value, key = "web_cookies_partitioned", ", partition_key", ", "+sqlHexText(c.PartitionKey), "partition_key, "
		}
		fmt.Fprintf(&b,
			"INSERT INTO "+table+"(domain, path, name, value, host_only, secure, http_only, same_site, expires_ms, created_ms"+column+") "+
				"VALUES(%s, %s, %s, %s, %d, %d, %d, %d, %d, %d"+value+") "+
				"ON CONFLICT("+key+"domain, path, name) DO UPDATE SET "+
				"value = excluded.value, host_only = excluded.host_only, secure = excluded.secure, "+
				"http_only = excluded.http_only, same_site = excluded.same_site, "+
				"expires_ms = excluded.expires_ms, created_ms = excluded.created_ms;\n",
			sqlHexText(c.Domain),
			sqlHexText(c.Path),
			sqlHexText(c.Name),
			sqlHexText(c.Value),
			b2i(c.HostOnly),
			b2i(c.Secure),
			b2i(c.HttpOnly),
			c.SameSite,
			c.ExpiresMS,
			c.CreatedMS,
		)
	}
	return b.String()
}

func sqlHexText(s string) string {
	return "CAST(X'" + hex.EncodeToString([]byte(s)) + "' AS TEXT)"
}

// PullCookiesCDP connects to an existing local Chromium CDP endpoint on
// 127.0.0.1:<CDPPort> (or launches a headful Chromium instance using
// FindChrome and a persistent profile directory), optionally waits for the
// user to complete sign-in, and returns the matching cookies converted to
// settings.WebCookie rows.
func PullCookiesCDP(ctx context.Context, opts CookieSyncOptions) ([]settings.WebCookie, error) {
	if opts.CDPPort <= 0 {
		opts.CDPPort = DefaultCookieSyncPort
	}
	if strings.TrimSpace(opts.URL) == "" {
		opts.URL = DefaultCookieSyncURL
	}
	if opts.Domains == nil {
		opts.Domains = append([]string(nil), DefaultCookieSyncDomains...)
	}
	if opts.PollEvery <= 0 {
		opts.PollEvery = time.Second
	}
	if opts.PromptIn == nil {
		opts.PromptIn = os.Stdin
	}
	logf := func(format string, args ...any) {
		if opts.Log != nil {
			fmt.Fprintf(opts.Log, format, args...)
		}
	}

	wsURL, useStorageAPI, attached, err := probeExistingCDP(ctx, opts.CDPPort)
	var launchedCmd *exec.Cmd
	if err != nil {
		chromePath := strings.TrimSpace(opts.ChromePath)
		if chromePath == "" {
			chromePath, err = FindChrome()
			if err != nil {
				return nil, err
			}
		}
		profileDir := strings.TrimSpace(opts.ProfileDir)
		if profileDir == "" {
			profileDir, err = DefaultSyncProfileDir()
			if err != nil {
				return nil, err
			}
		}
		if err := os.MkdirAll(profileDir, 0o700); err != nil {
			return nil, fmt.Errorf("webref: create chrome profile dir %q: %w", profileDir, err)
		}

		args := []string{
			fmt.Sprintf("--remote-debugging-port=%d", opts.CDPPort),
			"--remote-debugging-address=127.0.0.1",
			"--user-data-dir=" + profileDir,
			"--no-first-run",
			"--no-default-browser-check",
			"--disable-dev-shm-usage",
			opts.URL,
		}
		logf("sync-cookies: launching Chromium on 127.0.0.1:%d (profile: %s)\n", opts.CDPPort, profileDir)
		cmd := exec.CommandContext(ctx, chromePath, args...)
		cmd.Stdout = io.Discard
		cmd.Stderr = io.Discard
		if err := cmd.Start(); err != nil {
			return nil, fmt.Errorf("webref: launch chrome: %w", err)
		}
		launchedCmd = cmd
		defer func() {
			if launchedCmd != nil && launchedCmd.Process != nil {
				_ = launchedCmd.Process.Kill()
				_ = launchedCmd.Wait()
			}
		}()

		wsURL, useStorageAPI, err = waitForCDPPort(ctx, opts.CDPPort, 15*time.Second)
		if err != nil {
			return nil, err
		}
	} else if attached {
		logf("sync-cookies: attached to running Chromium on 127.0.0.1:%d\n", opts.CDPPort)
	}

	cdp, err := newCDPClient(ctx, wsURL)
	if err != nil {
		return nil, fmt.Errorf("webref: connect CDP: %w", err)
	}
	defer cdp.close()

	if opts.Wait {
		if err := waitForSignIn(ctx, cdp, useStorageAPI, opts, logf); err != nil {
			return nil, err
		}
	}

	rawCookies, err := fetchAllCDPCookies(ctx, cdp, useStorageAPI)
	if err != nil {
		return nil, err
	}
	return ConvertCDPCookies(rawCookies, opts.Domains, time.Now()), nil
}

func probeExistingCDP(ctx context.Context, port int) (wsURL string, useStorageAPI bool, attached bool, err error) {
	pctx, cancel := context.WithTimeout(ctx, 1200*time.Millisecond)
	defer cancel()
	wsURL, useStorageAPI, err = discoverCDPTargetOnPort(pctx, port)
	if err != nil {
		return "", false, false, err
	}
	return wsURL, useStorageAPI, true, nil
}

func waitForCDPPort(ctx context.Context, port int, timeout time.Duration) (wsURL string, useStorageAPI bool, err error) {
	deadline := time.Now().Add(timeout)
	var lastErr error
	for time.Now().Before(deadline) {
		if err := ctx.Err(); err != nil {
			return "", false, err
		}
		pctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
		ws, storage, derr := discoverCDPTargetOnPort(pctx, port)
		cancel()
		if derr == nil && ws != "" {
			return ws, storage, nil
		}
		lastErr = derr
		select {
		case <-ctx.Done():
			return "", false, ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
	if lastErr != nil {
		return "", false, fmt.Errorf("webref: timed out waiting for Chrome CDP on 127.0.0.1:%d: %w", port, lastErr)
	}
	return "", false, fmt.Errorf("webref: timed out waiting for Chrome CDP on 127.0.0.1:%d", port)
}

func discoverCDPTargetOnPort(ctx context.Context, port int) (wsURL string, useStorageAPI bool, err error) {
	host := fmt.Sprintf("127.0.0.1:%d", port)
	if pageWS, perr := discoverPageTarget(ctx, "ws://"+host+"/devtools/browser"); perr == nil && pageWS != "" {
		return pageWS, false, nil
	}
	verURL := "http://" + host + "/json/version"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, verURL, nil)
	if err != nil {
		return "", false, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", false, fmt.Errorf("webref: %s returned HTTP %d", verURL, resp.StatusCode)
	}
	var ver struct {
		WebSocketDebuggerURL string `json:"webSocketDebuggerUrl"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&ver); err != nil {
		return "", false, err
	}
	if ver.WebSocketDebuggerURL == "" {
		return "", false, errors.New("webref: empty webSocketDebuggerUrl in /json/version")
	}
	return ver.WebSocketDebuggerURL, true, nil
}

func fetchAllCDPCookies(ctx context.Context, cdp *cdpClient, useStorageAPI bool) ([]CDPCookie, error) {
	method := "Network.getAllCookies"
	if useStorageAPI {
		method = "Storage.getCookies"
	}
	raw, err := cdp.call(ctx, method, nil)
	if err != nil && !useStorageAPI {
		// Fallback to Storage.getCookies if Network.getAllCookies is unavailable.
		raw, err = cdp.call(ctx, "Storage.getCookies", nil)
	}
	if err != nil {
		return nil, err
	}
	var res struct {
		Cookies []CDPCookie `json:"cookies"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return nil, fmt.Errorf("webref: decode CDP cookies response: %w", err)
	}
	return res.Cookies, nil
}

func waitForSignIn(ctx context.Context, cdp *cdpClient, useStorageAPI bool, opts CookieSyncOptions, logf func(string, ...any)) error {
	if opts.AutoWait {
		logf("sync-cookies: sign in in Chromium (auto-detecting auth cookies, or press Enter to sync now)...\n")
	} else {
		logf("sync-cookies: sign in in Chromium, then press Enter to sync cookies...\n")
	}

	enterCh := make(chan error, 1)
	go func() {
		br := bufio.NewReader(opts.PromptIn)
		_, err := br.ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			enterCh <- err
			return
		}
		enterCh <- nil
	}()

	if !opts.AutoWait {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case err := <-enterCh:
			return err
		}
	}

	ticker := time.NewTicker(opts.PollEvery)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case err := <-enterCh:
			return err
		case <-ticker.C:
			cookies, err := fetchAllCDPCookies(ctx, cdp, useStorageAPI)
			if err == nil && HasAuthCookies(cookies, opts.Domains) {
				logf("sync-cookies: detected authenticated session cookies.\n")
				return nil
			}
		}
	}
}
