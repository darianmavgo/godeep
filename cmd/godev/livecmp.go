package godev

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"godeep/pkg/gooutside"
	"godeep/tools/webref"
)

func init() {
	addArgs("livecmp", "compare Win11 Chromium vs live GoDeep Gomium with synced cookies, localStorage, IndexedDB, and HTTP cache: livecmp URL [--target HOST:PORT] [--profile DIR] [--width 1280] [--height 800] [--settle 3s] [--wait 10s] [--out bin/livecmp/latest] [--no-cache] [--no-sync] [--json]", livecmpCmd)
}

type livecmpFlags struct {
	url     string
	target  string
	profile string
	width   int
	height  int
	settle  time.Duration
	wait    time.Duration
	outDir  string
	noCache bool
	noSync  bool
	asJSON  bool
}

func parseLivecmpArgs(args []string) (livecmpFlags, error) {
	f := livecmpFlags{
		target: "192.168.4.200:5640",
		width:  1280,
		height: 800,
		settle: 3 * time.Second,
		wait:   10 * time.Second,
		outDir: "bin/livecmp/latest",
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
			return f, fmt.Errorf("livecmp: unexpected argument %q", a)
		}
		name, val, hasEq := strings.Cut(strings.TrimLeft(a, "-"), "=")
		needVal := func() (string, error) {
			if hasEq {
				return val, nil
			}
			if i+1 >= len(args) {
				return "", fmt.Errorf("livecmp: --%s needs a value", name)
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
				return f, fmt.Errorf("livecmp: invalid --width %q", v)
			}
			f.width = n
		case "height":
			v, err := needVal()
			if err != nil {
				return f, err
			}
			n, err := strconv.Atoi(v)
			if err != nil || n <= 0 {
				return f, fmt.Errorf("livecmp: invalid --height %q", v)
			}
			f.height = n
		case "settle":
			v, err := needVal()
			if err != nil {
				return f, err
			}
			d, err := time.ParseDuration(v)
			if err != nil || d < 0 {
				return f, fmt.Errorf("livecmp: invalid --settle %q", v)
			}
			f.settle = d
		case "wait":
			v, err := needVal()
			if err != nil {
				return f, err
			}
			d, err := time.ParseDuration(v)
			if err != nil || d < 0 {
				return f, fmt.Errorf("livecmp: invalid --wait %q", v)
			}
			f.wait = d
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
		default:
			return f, fmt.Errorf("livecmp: unknown flag --%s", name)
		}
	}
	if f.url == "" {
		return f, errors.New("usage: godev livecmp URL [--target 192.168.4.200:5640] [--profile DIR] [--wait 10s] [--out bin/livecmp/latest]")
	}
	if !strings.Contains(f.url, "://") {
		f.url = "https://" + f.url
	}
	return f, nil
}

type livecmpReport struct {
	URL           string                `json:"url"`
	Target        string                `json:"target"`
	Origin        string                `json:"origin"`
	SyncedCookies int                   `json:"synced_cookies"`
	SyncedLS      int                   `json:"synced_local_storage"`
	SyncedIDB     int                   `json:"synced_idb_records"`
	SyncedCache   int                   `json:"synced_cache_entries"`
	ChromeSize    string                `json:"chrome_size"`
	GoDeepSize    string                `json:"godeep_size"`
	PixDiff       *webref.PixDiffReport `json:"pix_diff,omitempty"`
	OutDir        string                `json:"out_dir"`
}

func livecmpCmd(r *Run, args []string) error {
	f, err := parseLivecmpArgs(args)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(f.outDir, 0o755); err != nil {
		return err
	}

	fmt.Fprintf(os.Stderr, "livecmp: [1/4] capturing Win11 Chromium on %s (%dx%d)...\n", f.url, f.width, f.height)
	chromeRes, err := webref.CaptureChromeWithState(r.ctx, f.url, webref.LiveChromeOptions{
		ProfileDir:   f.profile,
		Width:        f.width,
		Height:       f.height,
		Settle:       f.settle,
		CaptureCache: !f.noCache && !f.noSync,
	})
	if err != nil {
		return fmt.Errorf("livecmp: chrome capture: %w", err)
	}

	addr := normalizeRemoteGoOutsideAddr(f.target)
	cl, cleanup, err := dialRemoteGoOutside(r.ctx, addr)
	if err != nil {
		return fmt.Errorf("livecmp: dial godeep %s: %w", addr, err)
	}
	defer cleanup()

	if !f.noSync {
		fmt.Fprintf(os.Stderr, "livecmp: [2/4] syncing state to godeep (%s): %d cookies, %d localStorage, %d IDB stores (%d records), %d cache entries...\n",
			addr, len(chromeRes.State.Cookies), len(chromeRes.State.LocalStorage),
			len(chromeRes.State.IDBStores), len(chromeRes.State.IDBRecords), len(chromeRes.State.CacheEntries))
		if err := pushBrowserStateRemote(r.ctx, cl, chromeRes.State); err != nil {
			return fmt.Errorf("livecmp: sync state to %s: %w", addr, err)
		}
	} else {
		fmt.Fprintf(os.Stderr, "livecmp: [2/4] skipping state sync (--no-sync)\n")
	}

	fmt.Fprintf(os.Stderr, "livecmp: [3/4] launching Gomium on godeep (%s) and waiting %s...\n", addr, f.wait)
	stateOut, err := cl.Exec(r.ctx, "look state")
	if err != nil {
		return fmt.Errorf("livecmp: look state: %w", err)
	}
	// If Gomium is already open, close it cleanly so the terminal regains focus
	// and the new Gomium instance loads the freshly synced godeep.db state.
	for tries := 0; tries < 3 && strings.Contains(strings.ToLower(string(stateOut)), "gomium"); tries++ {
		_, _ = cl.Exec(r.ctx, "look key super+q")
		_, _ = cl.Exec(r.ctx, "look key super+w")
		time.Sleep(500 * time.Millisecond)
		if out, err := cl.Exec(r.ctx, "look state"); err == nil {
			stateOut = out
		}
	}
	if !strings.Contains(string(stateOut), "term") {
		if _, err := cl.Exec(r.ctx, "look key super+enter"); err != nil {
			return fmt.Errorf("livecmp: open terminal: %w", err)
		}
		time.Sleep(1 * time.Second)
	}
	safeURL := strings.ReplaceAll(f.url, "'", "'\\''")
	launchCmd := fmt.Sprintf(`look type "gomium '%s'\n"`, safeURL)
	if _, err := cl.Exec(r.ctx, launchCmd); err != nil {
		return fmt.Errorf("livecmp: launch gomium: %w", err)
	}
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		out, err := cl.Exec(r.ctx, "look state")
		if err == nil && strings.Contains(strings.ToLower(string(out)), "gomium") {
			_, _ = cl.Exec(r.ctx, "look key super+ctrl+f")
			break
		}
		time.Sleep(500 * time.Millisecond)
	}
	time.Sleep(f.wait)

	frameBytes, err := cl.Frame(r.ctx)
	if err != nil {
		return fmt.Errorf("livecmp: capture godeep frame: %w", err)
	}
	godeepImg, err := jpeg.Decode(bytes.NewReader(frameBytes))
	if err != nil {
		return fmt.Errorf("livecmp: decode godeep jpeg: %w", err)
	}

	fmt.Fprintf(os.Stderr, "livecmp: [4/4] writing comparison artifacts to %s...\n", f.outDir)
	_ = os.WriteFile(filepath.Join(f.outDir, "godeep.jpg"), frameBytes, 0o644)
	if err := savePNG(filepath.Join(f.outDir, "chrome.png"), chromeRes.Image); err != nil {
		return err
	}
	if err := savePNG(filepath.Join(f.outDir, "godeep.png"), godeepImg); err != nil {
		return err
	}
	sbs := webref.RenderSideBySide(chromeRes.Image, godeepImg)
	if err := savePNG(filepath.Join(f.outDir, "sidebyside.png"), sbs); err != nil {
		return err
	}

	pixRep, heatmap, err := webref.DiffImages(chromeRes.Image, godeepImg, nil)
	if err == nil && heatmap != nil {
		_ = savePNG(filepath.Join(f.outDir, "diff.png"), heatmap)
	}
	if sb, err := json.MarshalIndent(chromeRes.State, "", "  "); err == nil {
		_ = os.WriteFile(filepath.Join(f.outDir, "state.json"), sb, 0o644)
	}

	absOut, _ := filepath.Abs(f.outDir)
	rep := livecmpReport{
		URL:           f.url,
		Target:        addr,
		Origin:        chromeRes.State.Origin,
		SyncedCookies: len(chromeRes.State.Cookies),
		SyncedLS:      len(chromeRes.State.LocalStorage),
		SyncedIDB:     len(chromeRes.State.IDBRecords),
		SyncedCache:   len(chromeRes.State.CacheEntries),
		ChromeSize:    fmt.Sprintf("%dx%d", chromeRes.Image.Bounds().Dx(), chromeRes.Image.Bounds().Dy()),
		GoDeepSize:    fmt.Sprintf("%dx%d", godeepImg.Bounds().Dx(), godeepImg.Bounds().Dy()),
		PixDiff:       pixRep,
		OutDir:        absOut,
	}
	if rb, err := json.MarshalIndent(rep, "", "  "); err == nil {
		_ = os.WriteFile(filepath.Join(f.outDir, "report.json"), rb, 0o644)
	}

	if f.asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(rep)
	}
	fmt.Printf("livecmp %s (Win11 Chromium %s vs GoDeep %s at %s)\n", rep.URL, rep.ChromeSize, rep.GoDeepSize, rep.Target)
	fmt.Printf("  synced state: %d cookies, %d localStorage, %d IDB records, %d HTTP cache entries\n",
		rep.SyncedCookies, rep.SyncedLS, rep.SyncedIDB, rep.SyncedCache)
	if rep.PixDiff != nil {
		fmt.Printf("  pixdiff:      %.2f%% mismatch (%d / %d px)\n",
			rep.PixDiff.MismatchPct, rep.PixDiff.ChangedPixels, rep.PixDiff.TotalPixels)
	}
	fmt.Printf("  artifacts:    %s (sidebyside.png, chrome.png, godeep.png, diff.png, state.json, report.json)\n", rep.OutDir)
	return nil
}

func pushBrowserStateRemote(ctx context.Context, cl *gooutside.Client, state webref.BrowserState) error {
	sqlText := webref.FormatBrowserStateSQL(state)
	if len(state.Cookies) == 0 && len(state.LocalStorage) == 0 && len(state.IDBStores) == 0 && len(state.IDBRecords) == 0 && len(state.CacheEntries) == 0 {
		return nil
	}
	tmpPath := randomLivecmpSQLPath()
	if err := cl.Put(ctx, tmpPath, strings.NewReader(sqlText), int64(len(sqlText))); err != nil {
		return fmt.Errorf("upload temp sql: %w", err)
	}
	defer func() {
		rmCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _ = cl.Exec(rmCtx, "rm "+tmpPath)
	}()

	const okMarker = "__GODEEP_LIVECMP_SYNC_OK__"
	cmd := fmt.Sprintf(`settings sql -w "$(cat %s)" && echo %s`, tmpPath, okMarker)
	out, err := cl.Exec(ctx, cmd)
	if err != nil {
		return fmt.Errorf("remote sql exec: %w", err)
	}
	if !strings.Contains(string(out), okMarker) {
		return fmt.Errorf("remote sql did not complete cleanly: %s", strings.TrimSpace(string(out)))
	}
	return nil
}

func savePNG(path string, img image.Image) error {
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return err
	}
	return os.WriteFile(path, buf.Bytes(), 0o644)
}

func randomLivecmpSQLPath() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return "ram:livecmp_state_" + hex.EncodeToString(b[:]) + ".sql"
}
