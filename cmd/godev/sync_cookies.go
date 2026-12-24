package godev

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"godeep/fs/hostdir"
	"godeep/pkg/settings"
	"godeep/tools/webref"
)

func init() {
	addArgs("sync-cookies", "sync Chrome cookies via CDP into Gomium's godeep.db (local and/or live Mac via gooutside): sync-cookies [--url URL] [--domains LIST] [--cdp-port 9222] [--profile DIR] [--db PATH] [--target HOST:PORT] [--wait=true|false] [--auto-wait]", syncCookiesCmd)
}

type syncCookiesFlags struct {
	url      string
	domains  []string
	cdpPort  int
	profile  string
	dbPath   string
	target   string
	wait     bool
	autoWait bool
}

func parseSyncCookiesArgs(args []string) (syncCookiesFlags, error) {
	f := syncCookiesFlags{
		url:     webref.DefaultCookieSyncURL,
		domains: append([]string(nil), webref.DefaultCookieSyncDomains...),
		cdpPort: webref.DefaultCookieSyncPort,
		wait:    true,
	}
	for i := 0; i < len(args); i++ {
		a := args[i]
		if !strings.HasPrefix(a, "--") {
			return f, fmt.Errorf("sync-cookies: unexpected argument %q", a)
		}
		name, val, hasVal := strings.Cut(strings.TrimPrefix(a, "--"), "=")
		switch name {
		case "wait":
			if !hasVal {
				f.wait = true
			} else {
				b, err := parseBoolFlag(val)
				if err != nil {
					return f, fmt.Errorf("sync-cookies: invalid --wait %q", val)
				}
				f.wait = b
			}
			continue
		case "no-wait":
			f.wait = false
			continue
		case "auto-wait":
			if !hasVal {
				f.autoWait = true
			} else {
				b, err := parseBoolFlag(val)
				if err != nil {
					return f, fmt.Errorf("sync-cookies: invalid --auto-wait %q", val)
				}
				f.autoWait = b
			}
			continue
		}
		if !hasVal {
			if i+1 >= len(args) {
				return f, fmt.Errorf("sync-cookies: %s needs a value", a)
			}
			i++
			val = args[i]
		}
		switch name {
		case "url":
			if strings.TrimSpace(val) == "" {
				return f, errors.New("sync-cookies: --url must not be empty")
			}
			f.url = strings.TrimSpace(val)
		case "domains":
			doms := webref.ParseDomainList(val)
			if len(doms) == 0 {
				return f, errors.New("sync-cookies: --domains must specify at least one domain")
			}
			f.domains = doms
		case "cdp-port":
			p, err := strconv.Atoi(val)
			if err != nil || p < 1 || p > 65535 {
				return f, fmt.Errorf("sync-cookies: invalid --cdp-port %q", val)
			}
			f.cdpPort = p
		case "profile":
			f.profile = strings.TrimSpace(val)
		case "db":
			f.dbPath = strings.TrimSpace(val)
		case "target":
			f.target = strings.TrimSpace(val)
		default:
			return f, fmt.Errorf("sync-cookies: unknown flag --%s", name)
		}
	}
	return f, nil
}

func parseBoolFlag(val string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(val)) {
	case "1", "true", "yes", "on":
		return true, nil
	case "0", "false", "no", "off":
		return false, nil
	default:
		return false, fmt.Errorf("invalid boolean %q", val)
	}
}

func syncCookiesCmd(r *Run, args []string) error {
	f, err := parseSyncCookiesArgs(args)
	if err != nil {
		return err
	}
	if f.dbPath == "" && f.target == "" && r.vars.store == nil {
		return errors.New("sync-cookies: no default local godeep.db found; pass --db PATH or --target HOST:PORT")
	}

	cookies, err := webref.PullCookiesCDP(r.ctx, webref.CookieSyncOptions{
		URL:        f.url,
		Domains:    f.domains,
		CDPPort:    f.cdpPort,
		ProfileDir: f.profile,
		Wait:       f.wait,
		AutoWait:   f.autoWait,
		PromptIn:   os.Stdin,
		Log:        os.Stderr,
	})
	if err != nil {
		return err
	}
	if len(cookies) == 0 {
		fmt.Println("sync-cookies: no matching cookies found")
		return nil
	}

	summary := webref.SummarizeCookies(cookies)

	// Local DB sync: either explicit --db PATH, or default host godeep.db when --target is not set.
	if f.dbPath != "" {
		st, closeDB, err := openLocalSettingsDB(f.dbPath)
		if err != nil {
			return fmt.Errorf("sync-cookies: open db %s: %w", f.dbPath, err)
		}
		defer closeDB()
		if err := upsertCookiesLocal(r.ctx, st, cookies); err != nil {
			return fmt.Errorf("sync-cookies: write db %s: %w", f.dbPath, err)
		}
		fmt.Printf("sync-cookies: local (%s): %s\n", f.dbPath, summary)
	} else if f.target == "" {
		if err := upsertCookiesLocal(r.ctx, r.vars.store, cookies); err != nil {
			return fmt.Errorf("sync-cookies: write local store: %w", err)
		}
		fmt.Printf("sync-cookies: local (%s): %s\n", r.vars.store.Path(), summary)
	}

	// Remote live Mac sync via GoOutside.
	if f.target != "" {
		addr := normalizeRemoteGoOutsideAddr(f.target)
		if err := pushCookiesRemote(r.ctx, addr, cookies); err != nil {
			return fmt.Errorf("sync-cookies: target %s: %w", addr, err)
		}
		fmt.Printf("sync-cookies: remote (%s): %s\n", addr, summary)
	}

	return nil
}

func openLocalSettingsDB(dbPath string) (*settings.Store, func(), error) {
	abs, err := filepath.Abs(dbPath)
	if err != nil {
		return nil, nil, err
	}
	dir := filepath.Dir(abs)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, nil, err
	}
	vol, err := hostdir.Open(dir)
	if err != nil {
		return nil, nil, err
	}
	cleanup := func() { _ = vol.Close() }
	return settings.OpenFile(vol, filepath.Base(abs)), cleanup, nil
}

func upsertCookiesLocal(ctx context.Context, st *settings.Store, cookies []settings.WebCookie) error {
	for _, c := range cookies {
		if err := st.WebCookiePut(ctx, c); err != nil {
			return err
		}
	}
	return nil
}

func randomCookieSyncTempPath() (string, error) {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return "ram:sync_cookies_" + hex.EncodeToString(b[:]) + ".sql", nil
}

func pushCookiesRemote(ctx context.Context, addr string, cookies []settings.WebCookie) error {
	cl, cleanup, err := dialRemoteGoOutside(ctx, addr)
	if err != nil {
		return fmt.Errorf("dial: %w", err)
	}
	defer cleanup()

	tmpPath, err := randomCookieSyncTempPath()
	if err != nil {
		return err
	}
	sqlText := webref.FormatCookieUpsertSQL(cookies)

	if err := cl.Put(ctx, tmpPath, strings.NewReader(sqlText), int64(len(sqlText))); err != nil {
		return fmt.Errorf("upload temp sql: %w", err)
	}
	defer func() {
		rmCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _ = cl.Exec(rmCtx, "rm "+tmpPath)
	}()

	const okMarker = "__GODEEP_COOKIE_SYNC_OK__"
	cmd := fmt.Sprintf(`settings sql -w "$(cat %s)" && echo %s`, tmpPath, okMarker)
	out, err := cl.Exec(ctx, cmd)
	if err != nil {
		return fmt.Errorf("remote sql exec: %w", err)
	}
	if !strings.Contains(string(out), okMarker) {
		return errors.New("remote settings sql import did not complete cleanly")
	}
	return nil
}
