package godev

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/darianmavgo/gomium/web/content"
	"godeep/tools/webref"
)

func init() {
	addArgs("livenet", "compare Win11 Chromium vs live GoDeep Gomium Network I/O with synced cookies, localStorage, IndexedDB, and HTTP cache: livenet URL [--target HOST:PORT] [--profile DIR] [--width 1280] [--height 800] [--settle 3s] [--out bin/livenet/latest] [--no-cache] [--no-sync] [--json]", livenetCmd)
}

type livenetFlags struct {
	url     string
	target  string
	profile string
	width   int
	height  int
	settle  time.Duration
	outDir  string
	noCache bool
	noSync  bool
	asJSON  bool
}

func parseLivenetArgs(args []string) (livenetFlags, error) {
	f := livenetFlags{
		target: "192.168.4.200:5640",
		width:  1280,
		height: 800,
		settle: 3 * time.Second,
		outDir: "bin/livenet/latest",
	}
	if env := strings.TrimSpace(os.Getenv("GOOUTSIDE_TARGET")); env != "" {
		f.target = env
	} else if env := strings.TrimSpace(os.Getenv("TARGET")); env != "" {
		f.target = env
	}
	for i := 0; i < len(args); i++ {
		a := args[i]
		if !strings.HasPrefix(a, "-") {
			if f.url == "" {
				f.url = a
				continue
			}
			return f, fmt.Errorf("livenet: unexpected argument %q", a)
		}
		name, val, hasEq := strings.Cut(strings.TrimLeft(a, "-"), "=")
		needVal := func() (string, error) {
			if hasEq {
				return val, nil
			}
			if i+1 >= len(args) {
				return "", fmt.Errorf("livenet: --%s needs a value", name)
			}
			i++
			return args[i], nil
		}
		switch name {
		case "target":
			v, err := needVal()
			if err != nil {
				return f, err
			}
			f.target = v
		case "profile":
			v, err := needVal()
			if err != nil {
				return f, err
			}
			f.profile = v
		case "width":
			v, err := needVal()
			if err != nil {
				return f, err
			}
			n, err := strconv.Atoi(v)
			if err != nil || n <= 0 {
				return f, fmt.Errorf("livenet: invalid --width %q", v)
			}
			f.width = n
		case "height":
			v, err := needVal()
			if err != nil {
				return f, err
			}
			n, err := strconv.Atoi(v)
			if err != nil || n <= 0 {
				return f, fmt.Errorf("livenet: invalid --height %q", v)
			}
			f.height = n
		case "settle":
			v, err := needVal()
			if err != nil {
				return f, err
			}
			d, err := time.ParseDuration(v)
			if err != nil || d < 0 {
				return f, fmt.Errorf("livenet: invalid --settle %q", v)
			}
			f.settle = d
		case "out":
			v, err := needVal()
			if err != nil {
				return f, err
			}
			f.outDir = v
		case "no-cache":
			f.noCache = true
		case "no-sync":
			f.noSync = true
		case "json":
			f.asJSON = true
		case "h", "help":
			return f, errors.New("usage: godev livenet URL [--target HOST:PORT] [--profile DIR] [--width 1280] [--height 800] [--settle 3s] [--out bin/livenet/latest] [--no-cache] [--no-sync] [--json]")
		default:
			return f, fmt.Errorf("livenet: unknown flag %q", a)
		}
	}
	if f.url == "" {
		return f, errors.New("usage: godev livenet URL [--target HOST:PORT] [--settle 3s] [--out bin/livenet/latest]")
	}
	if !strings.Contains(f.url, "://") {
		f.url = "https://" + f.url
	}
	return f, nil
}

type livenetReport struct {
	URL           string                   `json:"url"`
	Target        string                   `json:"target"`
	Origin        string                   `json:"origin"`
	SyncedCookies int                      `json:"synced_cookies"`
	SyncedLS      int                      `json:"synced_local_storage"`
	SyncedIDB     int                      `json:"synced_idb_records"`
	SyncedCache   int                      `json:"synced_cache_entries"`
	GoDeepLoadMS  int64                    `json:"godeep_load_ms"`
	GoDeepScripts int                      `json:"godeep_scripts_run"`
	GoDeepJSErrs  int                      `json:"godeep_console_errors"`
	Diff          webref.LiveNetDiffReport `json:"diff"`
	OutDir        string                   `json:"out_dir"`
}

type remoteWebTermNetReport struct {
	URL           string                 `json:"url"`
	LoadMS        int64                  `json:"load_ms"`
	ScriptsRun    int                    `json:"scripts_run"`
	ConsoleErrors int                    `json:"console_errors"`
	NetworkErrors int                    `json:"network_errors"`
	Network       []content.NetworkEntry `json:"network"`
}

func livenetCmd(r *Run, args []string) error {
	f, err := parseLivenetArgs(args)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(f.outDir, 0o755); err != nil {
		return err
	}

	fmt.Fprintf(os.Stderr, "livenet: [1/4] capturing Win11 Chromium network I/O on %s (%dx%d)...\n", f.url, f.width, f.height)
	chromeRes, err := webref.CaptureChromeWithState(r.ctx, f.url, webref.LiveChromeOptions{
		ProfileDir:   f.profile,
		Width:        f.width,
		Height:       f.height,
		Settle:       f.settle,
		CaptureCache: !f.noCache && !f.noSync,
	})
	if err != nil {
		return fmt.Errorf("livenet: capture chrome: %w", err)
	}

	addr := normalizeRemoteGoOutsideAddr(f.target)
	cl, cleanup, err := dialRemoteGoOutside(r.ctx, addr)
	if err != nil {
		return fmt.Errorf("livenet: dial godeep %s: %w", addr, err)
	}
	defer cleanup()

	if !f.noSync {
		fmt.Fprintf(os.Stderr, "livenet: [2/4] syncing state to godeep (%s): %d cookies, %d localStorage, %d IDB stores (%d records), %d cache entries...\n",
			addr, len(chromeRes.State.Cookies), len(chromeRes.State.LocalStorage),
			len(chromeRes.State.IDBStores), len(chromeRes.State.IDBRecords), len(chromeRes.State.CacheEntries))
		if err := pushBrowserStateRemote(r.ctx, cl, chromeRes.State); err != nil {
			return fmt.Errorf("livenet: sync state to %s: %w", addr, err)
		}
	} else {
		fmt.Fprintf(os.Stderr, "livenet: [2/4] skipping state sync (--no-sync)\n")
	}

	fmt.Fprintf(os.Stderr, "livenet: [3/4] capturing live GoDeep Gomium network I/O via webterm (%s, settle=%s)...\n", addr, f.settle)
	safeURL := strings.ReplaceAll(f.url, "'", "'\\''")
	wtCmd := fmt.Sprintf("webterm --json --mode chromium162 --width %d --height %d --settle %s '%s'", f.width, f.height, f.settle, safeURL)
	execCtx, cancel := context.WithTimeout(r.ctx, 45*time.Second)
	defer cancel()
	rawOut, err := cl.Exec(execCtx, wtCmd)
	if err != nil {
		return fmt.Errorf("livenet: remote webterm on %s: %w\noutput: %s", addr, err, string(rawOut))
	}

	jsonStart := bytes.IndexByte(rawOut, '{')
	if jsonStart < 0 {
		return fmt.Errorf("livenet: webterm returned non-JSON output: %s", string(rawOut))
	}
	var wtRep remoteWebTermNetReport
	if err := json.Unmarshal(rawOut[jsonStart:], &wtRep); err != nil {
		return fmt.Errorf("livenet: decode webterm json: %w", err)
	}

	godeepNet := make([]webref.LiveNetEntry, 0, len(wtRep.Network))
	for _, ne := range wtRep.Network {
		bytesVal := ne.Bytes
		if ne.WireBytes > 0 {
			bytesVal = ne.WireBytes
		}
		godeepNet = append(godeepNet, webref.LiveNetEntry{
			URL:        ne.URL,
			Method:     ne.Method,
			Kind:       webref.NormalizeNetKind(ne.Kind),
			Status:     ne.Status,
			Protocol:   ne.Protocol,
			FromCache:  ne.FromCache,
			Bytes:      bytesVal,
			DurationMS: ne.DurationMS,
			Origin:     ne.Origin,
			Referer:    ne.Referer,
			Error:      ne.Error,
		})
	}

	diffRep := webref.DiffLiveNetwork(chromeRes.Network, godeepNet)

	fmt.Fprintf(os.Stderr, "livenet: [4/4] writing network I/O comparison artifacts to %s...\n", f.outDir)
	writeJSONFile := func(name string, v any) error {
		b, err := json.MarshalIndent(v, "", "  ")
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(f.outDir, name), b, 0o644)
	}
	_ = writeJSONFile("chrome_net.json", chromeRes.Network)
	_ = writeJSONFile("godeep_net.json", godeepNet)
	_ = writeJSONFile("state.json", chromeRes.State)

	md := webref.FormatLiveNetMarkdown(f.url, addr, diffRep)
	_ = os.WriteFile(filepath.Join(f.outDir, "report.md"), []byte(md), 0o644)

	absOut, _ := filepath.Abs(f.outDir)
	rep := livenetReport{
		URL:           f.url,
		Target:        addr,
		Origin:        chromeRes.State.Origin,
		SyncedCookies: len(chromeRes.State.Cookies),
		SyncedLS:      len(chromeRes.State.LocalStorage),
		SyncedIDB:     len(chromeRes.State.IDBRecords),
		SyncedCache:   len(chromeRes.State.CacheEntries),
		GoDeepLoadMS:  wtRep.LoadMS,
		GoDeepScripts: wtRep.ScriptsRun,
		GoDeepJSErrs:  wtRep.ConsoleErrors,
		Diff:          diffRep,
		OutDir:        absOut,
	}
	_ = writeJSONFile("report.json", rep)

	if f.asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(rep)
	}

	fmt.Printf("livenet %s (Win11 Chromium vs GoDeep Gomium at %s)\n", rep.URL, rep.Target)
	fmt.Printf("  synced state: %d cookies, %d localStorage, %d IDB records, %d HTTP cache entries\n",
		rep.SyncedCookies, rep.SyncedLS, rep.SyncedIDB, rep.SyncedCache)
	fmt.Printf("  chromium:     %d reqs, %d bytes, %d errors, %d cache hits (protos: %v)\n",
		diffRep.Chrome.Requests, diffRep.Chrome.TotalBytes, diffRep.Chrome.Errors, diffRep.Chrome.CacheHits, diffRep.Chrome.ByProtocol)
	fmt.Printf("  godeep:       %d reqs, %d bytes, %d errors, load=%dms, scripts=%d, js_errs=%d\n",
		diffRep.GoDeep.Requests, diffRep.GoDeep.TotalBytes, diffRep.GoDeep.Errors, rep.GoDeepLoadMS, rep.GoDeepScripts, rep.GoDeepJSErrs)
	fmt.Printf("  diff:         %d matched, %d missing in Gomium (%v), %d extra, %d matched divergences\n",
		diffRep.MatchedCount, len(diffRep.MissingInGoDeep), diffRep.MissingByKind, len(diffRep.ExtraInGoDeep), len(diffRep.MatchedDiffs))
	fmt.Printf("  artifacts:    %s (report.md, report.json, chrome_net.json, godeep_net.json, state.json)\n", rep.OutDir)
	return nil
}
