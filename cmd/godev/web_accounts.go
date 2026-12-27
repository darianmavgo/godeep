package godev

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"godeep/pkg/settings"
)

const (
	imageWebAccountsFile = "apps/sh/secrets/web_accounts.json"
	gomiumSettingsNS     = "godeep/apps/gomium/gomiumgio"
	googleAccountKey     = "google_account"
)

var defaultGoogleDomains = []string{
	"google.com",
	"youtube.com",
	"googleapis.com",
	"googleusercontent.com",
	"gstatic.com",
}

// webStorageEntry is one persisted localStorage item.
type webStorageEntry struct {
	Origin string `json:"origin"`
	Key    string `json:"key"`
	Value  string `json:"value"`
}

// webAccountBundle holds one saved web login session (cookies + localStorage)
// stored in PRIVATE_DIR/web/<provider>.json and embedded via gitignored
// apps/sh/secrets/web_accounts.json.
type webAccountBundle struct {
	Account      string               `json:"account"`
	Provider     string               `json:"provider"`
	Domains      []string             `json:"domains"`
	UpdatedMS    int64                `json:"updated_ms"`
	Cookies      []settings.WebCookie `json:"cookies,omitempty"`
	LocalStorage []webStorageEntry    `json:"local_storage,omitempty"`
}

type googleAccountPref struct {
	Email     string `json:"email"`
	UpdatedMS int64  `json:"updated_ms,omitempty"`
}

func init() {
	addArgs("web-account-pull", "pull logged-in Google/YouTube cookies and localStorage from a live Mac over GoOutside into PRIVATE_DIR/web/google.json (never prints values): web-account-pull [HOST:PORT] [EMAIL]", func(r *Run, args []string) error {
		return r.webAccountPull(args)
	})
}

func isGoogleWebHost(host string) bool {
	h := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(host), "."))
	if h == "" {
		return false
	}
	for _, d := range defaultGoogleDomains {
		if h == d || strings.HasSuffix(h, "."+d) {
			return true
		}
	}
	return false
}

func isGoogleWebOrigin(origin string) bool {
	base, _, _ := strings.Cut(origin, "^")
	u, err := url.Parse(base)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") {
		return false
	}
	return isGoogleWebHost(u.Hostname())
}

func decodeHexText(s string) (string, error) {
	if s == "" {
		return "", nil
	}
	b, err := hex.DecodeString(s)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func parseSQLRows(out string, wantCols int) ([][]string, error) {
	var rows [][]string
	lines := strings.Split(out, "\n")
	headerSeen := false
	for _, raw := range lines {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "settings:") || strings.HasPrefix(line, "error:") {
			return nil, errors.New(line)
		}
		fields := strings.Fields(line)
		if !headerSeen {
			headerSeen = true
			continue
		}
		if len(fields) != wantCols {
			return nil, fmt.Errorf("unexpected column count %d (want %d) in row", len(fields), wantCols)
		}
		rows = append(rows, fields)
	}
	return rows, nil
}

func parsePulledCookies(out string) ([]settings.WebCookie, error) {
	// Columns: host_hex, top_hex, crossed, name_hex, path_hex, scheme, port, val_hex,
	// created_ms, expires_ms, last_access_ms, last_update_ms, secure, httponly, samesite, priority, source_type.
	// Note: empty string in tabwriter collapses with Fields, so SQL encodes empty as '-'.
	rows, err := parseSQLRows(out, 17)
	if err != nil {
		return nil, err
	}
	var cookies []settings.WebCookie
	unhex := func(s string) (string, error) {
		if s == "-" {
			return "", nil
		}
		return decodeHexText(s)
	}
	for _, f := range rows {
		hostKey, err := unhex(f[0])
		if err != nil {
			return nil, err
		}
		hostOnly := !strings.HasPrefix(hostKey, ".")
		domain := strings.TrimPrefix(hostKey, ".")
		if !isGoogleWebHost(domain) {
			continue
		}
		topKey, err := unhex(f[1])
		if err != nil {
			return nil, err
		}
		name, err := unhex(f[3])
		if err != nil {
			return nil, err
		}
		path, err := unhex(f[4])
		if err != nil {
			return nil, err
		}
		val, err := unhex(f[7])
		if err != nil {
			return nil, err
		}
		crossed, _ := strconv.Atoi(f[2])
		scheme, _ := strconv.Atoi(f[5])
		port, _ := strconv.Atoi(f[6])
		if port < 0 {
			port = 0
		}
		createdMS, _ := strconv.ParseInt(f[8], 10, 64)
		expiresMS, _ := strconv.ParseInt(f[9], 10, 64)
		lastAccessMS, _ := strconv.ParseInt(f[10], 10, 64)
		lastUpdateMS, _ := strconv.ParseInt(f[11], 10, 64)
		secure, _ := strconv.Atoi(f[12])
		httpOnly, _ := strconv.Atoi(f[13])
		sameSite, _ := strconv.Atoi(f[14])
		priorityCol, _ := strconv.Atoi(f[15])
		sourceType, _ := strconv.Atoi(f[16])

		partKey := topKey
		if crossed != 0 && partKey != "" {
			partKey += " cross-site"
		}
		prio := settings.CookieMedium
		switch priorityCol {
		case 0:
			prio = settings.CookieLow
		case 2:
			prio = settings.CookieHigh
		}
		cookies = append(cookies, settings.WebCookie{
			Domain:       domain,
			Path:         path,
			Name:         name,
			Value:        val,
			HostOnly:     hostOnly,
			Secure:       secure != 0,
			HttpOnly:     httpOnly != 0,
			SameSite:     sameSite,
			ExpiresMS:    expiresMS,
			CreatedMS:    createdMS,
			PartitionKey: partKey,
			Priority:     prio,
			LastAccessMS: lastAccessMS,
			LastUpdateMS: lastUpdateMS,
			SourceScheme: scheme,
			SourcePort:   port,
			SourceType:   sourceType,
		})
	}
	sort.Slice(cookies, func(i, j int) bool {
		a, b := cookies[i], cookies[j]
		if a.Domain != b.Domain {
			return a.Domain < b.Domain
		}
		if a.Name != b.Name {
			return a.Name < b.Name
		}
		if a.Path != b.Path {
			return a.Path < b.Path
		}
		return a.PartitionKey < b.PartitionKey
	})
	return cookies, nil
}

func parsePulledStorage(out string) ([]webStorageEntry, error) {
	rows, err := parseSQLRows(out, 3)
	if err != nil {
		return nil, err
	}
	unhex := func(s string) (string, error) {
		if s == "-" {
			return "", nil
		}
		return decodeHexText(s)
	}
	var entries []webStorageEntry
	for _, f := range rows {
		origin, err := unhex(f[0])
		if err != nil {
			return nil, err
		}
		if !isGoogleWebOrigin(origin) {
			continue
		}
		key, err := unhex(f[1])
		if err != nil {
			return nil, err
		}
		val, err := unhex(f[2])
		if err != nil {
			return nil, err
		}
		entries = append(entries, webStorageEntry{Origin: origin, Key: key, Value: val})
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].Origin != entries[j].Origin {
			return entries[i].Origin < entries[j].Origin
		}
		return entries[i].Key < entries[j].Key
	})
	return entries, nil
}

func (r *Run) webAccountPull(args []string) error {
	addr := "192.168.4.200:5640"
	if len(args) >= 1 && strings.TrimSpace(args[0]) != "" {
		addr = normalizeRemoteGoOutsideAddr(args[0])
	}
	email := ""
	if len(args) >= 2 {
		email = strings.TrimSpace(args[1])
	}
	if email == "" {
		return errors.New("usage: godev web-account-pull [HOST:PORT] EMAIL")
	}
	privateDir := strings.TrimSpace(r.V("PRIVATE_DIR"))
	if privateDir == "" {
		return errors.New("web-account-pull: PRIVATE_DIR is not set")
	}

	cl, cleanup, err := dialRemoteGoOutside(r.ctx, addr)
	if err != nil {
		return fmt.Errorf("web-account-pull: dial %s: %w", addr, err)
	}
	defer cleanup()

	cookieSQL := `settings sql 'SELECT CASE WHEN length(host_key)=0 THEN char(45) ELSE hex(host_key) END, CASE WHEN length(top_frame_site_key)=0 THEN char(45) ELSE hex(top_frame_site_key) END, has_cross_site_ancestor, CASE WHEN length(name)=0 THEN char(45) ELSE hex(name) END, CASE WHEN length(path)=0 THEN char(45) ELSE hex(path) END, source_scheme, source_port, CASE WHEN length(value)=0 THEN char(45) ELSE hex(value) END, created_ms, expires_ms, last_access_ms, last_update_ms, is_secure, is_httponly, samesite, priority, source_type FROM web_cookie_jar'`
	rawCookies, err := cl.Exec(r.ctx, cookieSQL)
	if err != nil {
		return fmt.Errorf("web-account-pull: query cookies: %w", err)
	}
	cookies, err := parsePulledCookies(string(rawCookies))
	if err != nil {
		return fmt.Errorf("web-account-pull: parse cookies: %w", err)
	}

	storageSQL := `settings sql 'SELECT CASE WHEN length(origin)=0 THEN char(45) ELSE hex(origin) END, CASE WHEN length(key)=0 THEN char(45) ELSE hex(key) END, CASE WHEN length(value)=0 THEN char(45) ELSE hex(value) END FROM web_local_storage'`
	rawStorage, err := cl.Exec(r.ctx, storageSQL)
	if err != nil {
		return fmt.Errorf("web-account-pull: query localStorage: %w", err)
	}
	storage, err := parsePulledStorage(string(rawStorage))
	if err != nil {
		return fmt.Errorf("web-account-pull: parse localStorage: %w", err)
	}

	bundle := webAccountBundle{
		Account:      email,
		Provider:     "google",
		Domains:      append([]string(nil), defaultGoogleDomains...),
		UpdatedMS:    time.Now().UnixMilli(),
		Cookies:      cookies,
		LocalStorage: storage,
	}
	b, err := json.MarshalIndent(bundle, "", "  ")
	if err != nil {
		return err
	}
	outPath := filepath.Join(privateDir, "web", "google.json")
	if err := writeIfChanged(outPath, append(b, '\n'), 0o600); err != nil {
		return err
	}
	fmt.Printf("web-account-pull: %s -> %s (%d cookies, %d localStorage entries)\n", email, outPath, len(cookies), len(storage))

	// Also sync into host godeep.db, GODEEPDATA (if mounted), and apps/sh/secrets/web_accounts.json.
	if st := r.vars.store; st != nil {
		data, done := r.godeepDataStore()
		defer done()
		if err := r.syncWebAccounts(st, data, privateDir); err != nil {
			return err
		}
	}
	return nil
}

type webCookieKey struct {
	domain       string
	hostOnly     bool
	path         string
	name         string
	partitionKey string
}

func cookieKeyOf(c settings.WebCookie) webCookieKey {
	return webCookieKey{domain: c.Domain, hostOnly: c.HostOnly, path: c.Path, name: c.Name, partitionKey: c.PartitionKey}
}

func cookieStamp(c settings.WebCookie) int64 {
	if c.LastUpdateMS > 0 {
		return c.LastUpdateMS
	}
	return c.CreatedMS
}

// syncWebAccounts loads PRIVATE_DIR/web/*.json, merges newer cookies and
// missing localStorage entries + default Google account into host and
// GODEEPDATA godeep.db, and writes apps/sh/secrets/web_accounts.json.
func (r *Run) syncWebAccounts(st, data *settings.Store, privateDir string) error {
	var bundles []webAccountBundle
	if privateDir != "" {
		webDir := filepath.Join(privateDir, "web")
		entries, err := os.ReadDir(webDir)
		if err == nil {
			for _, ent := range entries {
				if ent.IsDir() || !strings.HasSuffix(strings.ToLower(ent.Name()), ".json") {
					continue
				}
				raw, rerr := os.ReadFile(filepath.Join(webDir, ent.Name()))
				if rerr != nil {
					return rerr
				}
				var b webAccountBundle
				if jerr := json.Unmarshal(raw, &b); jerr != nil {
					fmt.Fprintf(os.Stderr, "secrets: %s: %v\n", filepath.Join(webDir, ent.Name()), jerr)
					continue
				}
				if b.Account == "" {
					continue
				}
				bundles = append(bundles, b)
			}
		}
	}
	sort.Slice(bundles, func(i, j int) bool { return bundles[i].Provider < bundles[j].Provider })

	for _, b := range bundles {
		cN, sN, err := mergeWebAccountBundle(r.ctx, st, b)
		if err != nil {
			return err
		}
		if cN > 0 || sN > 0 {
			fmt.Fprintf(os.Stderr, "secrets: %s web account (%s): %d cookies, %d localStorage into %s\n", b.Provider, b.Account, cN, sN, st.Path())
		}
		if data != nil {
			dcN, dsN, err := mergeWebAccountBundle(r.ctx, data, b)
			if err != nil {
				return err
			}
			if dcN > 0 || dsN > 0 {
				fmt.Fprintf(os.Stderr, "secrets: %s web account (%s): %d cookies, %d localStorage into %s\n", b.Provider, b.Account, dcN, dsN, data.Path())
			}
		}
	}

	out := []byte("[]\n")
	if len(bundles) > 0 {
		b, err := json.MarshalIndent(bundles, "", "  ")
		if err != nil {
			return err
		}
		out = append(b, '\n')
	}
	if err := writeIfChanged(r.Path(imageWebAccountsFile), out, 0o600); err != nil {
		return err
	}
	if len(bundles) > 0 {
		var names []string
		for _, b := range bundles {
			names = append(names, fmt.Sprintf("%s (%s: %d cookies)", b.Provider, b.Account, len(b.Cookies)))
		}
		fmt.Fprintf(os.Stderr, "secrets: web accounts: %s\n", strings.Join(names, ", "))
	}
	return nil
}

func mergeWebAccountBundle(ctx context.Context, st *settings.Store, b webAccountBundle) (cookiesAdded, storageAdded int, err error) {
	if st == nil {
		return 0, 0, nil
	}
	if b.Provider == "google" && b.Account != "" {
		var cur googleAccountPref
		ok, gerr := st.Get(ctx, gomiumSettingsNS, googleAccountKey, &cur)
		if gerr != nil {
			return 0, 0, gerr
		}
		if !ok || cur.Email == "" || b.UpdatedMS > cur.UpdatedMS {
			if err := st.Put(ctx, gomiumSettingsNS, googleAccountKey, googleAccountPref{Email: b.Account, UpdatedMS: b.UpdatedMS}); err != nil {
				return 0, 0, err
			}
		}
	}
	nowMS := time.Now().UnixMilli()
	if len(b.Cookies) > 0 {
		existing, lerr := st.WebCookiesLoad(ctx, nowMS)
		if lerr != nil {
			return 0, 0, lerr
		}
		byKey := make(map[webCookieKey]settings.WebCookie, len(existing))
		for _, c := range existing {
			byKey[cookieKeyOf(c)] = c
		}
		for _, cand := range b.Cookies {
			if cand.ExpiresMS > 0 && cand.ExpiresMS <= nowMS {
				continue
			}
			if cur, ok := byKey[cookieKeyOf(cand)]; ok && cookieStamp(cur) >= cookieStamp(cand) {
				continue
			}
			if err := st.WebCookiePut(ctx, cand); err != nil {
				return cookiesAdded, storageAdded, err
			}
			byKey[cookieKeyOf(cand)] = cand
			cookiesAdded++
		}
	}
	for _, e := range b.LocalStorage {
		if _, ok, gerr := st.WebStorageGet(ctx, e.Origin, e.Key); gerr != nil {
			return cookiesAdded, storageAdded, gerr
		} else if ok {
			continue
		}
		if err := st.WebStorageSet(ctx, e.Origin, e.Key, e.Value); err != nil {
			return cookiesAdded, storageAdded, err
		}
		storageAdded++
	}
	return cookiesAdded, storageAdded, nil
}
