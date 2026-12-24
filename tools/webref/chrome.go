package webref

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

const (
	defaultViewportWidth  = 1280
	defaultViewportHeight = 720
)

// ErrChromeNotFound is returned by FindChrome when no real Chrome or Chromium
// executable is installed on the host.
var ErrChromeNotFound = errors.New("webref: chrome or chromium binary not found")

// FindChrome locates the Chromium that comparisons are made with, of
// ChromiumVersion and no other; Google Chrome isn't looked for. GODEEP_CHROME or
// CHROME_BIN name another program, whatever its version is.
func FindChrome() (string, error) { return findOf(nil, ChromiumVersion) }

// findOf finds the first of the programs in places (nil: those of Chromium) that
// is of version.
func findOf(places []string, version string) (string, error) {
	if places == nil {
		places = chromeCandidates(runtime.GOOS)
	}
	for _, env := range []string{"GODEEP_CHROME", "CHROME_BIN"} {
		if p := strings.TrimSpace(os.Getenv(env)); p != "" && isExecutableFile(p) {
			return p, nil
		}
	}
	var other error
	for _, bin := range places {
		p := bin
		if !filepath.IsAbs(bin) {
			var err error
			if p, err = exec.LookPath(bin); err != nil {
				continue
			}
		}
		if !isExecutableFile(p) {
			continue
		}
		if err := checkVersion(p, version); err != nil {
			other = err
			continue
		}
		return p, nil
	}
	if other != nil {
		return "", fmt.Errorf("%w of version %s (GODEEP_CHROME names another): %v", ErrChromeNotFound, version, other)
	}
	return "", ErrChromeNotFound
}

func chromeCandidates(goos string) []string {
	var candidates []string
	if goos == "windows" {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			candidates = append(candidates,
				filepath.Join(home, `Documents\chromium_project\chromium\src\out\Default\chrome.exe`),
				filepath.Join(home, `Documents\chromium_project\chromium\src\out\Release\chrome.exe`),
			)
		}
	}
	candidates = append(candidates,
		"chromium",
		"chromium-browser",
	)

	switch goos {
	case "darwin":
		candidates = append(candidates,
			"/Applications/Chromium.app/Contents/MacOS/Chromium",
		)
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			candidates = append(candidates,
				filepath.Join(home, "Applications/Chromium.app/Contents/MacOS/Chromium"),
			)
		}
	case "linux":
		candidates = append(candidates,
			"/usr/bin/chromium",
			"/usr/bin/chromium-browser",
			"/snap/bin/chromium",
		)
	case "windows":
		for _, env := range []string{"PROGRAMFILES", "PROGRAMFILES(X86)", "LOCALAPPDATA"} {
			if root := os.Getenv(env); root != "" {
				candidates = append(candidates,
					filepath.Join(root, `Chromium\Application\chrome.exe`),
				)
			}
		}
	}
	return candidates
}

func isExecutableFile(path string) bool {
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return false
	}
	if runtime.GOOS == "windows" {
		return true
	}
	return info.Mode()&0o111 != 0
}

// CaptureScreenshot runs real Headless Chrome to render targetURL at width x
// height into outPNG using an isolated temporary browser profile so concurrent
// callers never share profile state. If chromePath is empty, FindChrome is used.
func CaptureScreenshot(ctx context.Context, chromePath, targetURL, outPNG string, width, height int) error {
	if targetURL == "" {
		return errors.New("webref: targetURL must not be empty")
	}
	if outPNG == "" {
		return errors.New("webref: outPNG must not be empty")
	}
	if chromePath == "" {
		var err error
		chromePath, err = FindChrome()
		if err != nil {
			return err
		}
	}
	if width <= 0 {
		width = defaultViewportWidth
	}
	if height <= 0 {
		height = defaultViewportHeight
	}

	absOut, err := filepath.Abs(outPNG)
	if err != nil {
		return fmt.Errorf("webref: resolve output path %q: %w", outPNG, err)
	}
	if err := os.MkdirAll(filepath.Dir(absOut), 0o755); err != nil {
		return fmt.Errorf("webref: create output directory: %w", err)
	}

	userDataDir, err := os.MkdirTemp("", "webref-chrome-*")
	if err != nil {
		return fmt.Errorf("webref: create temp chrome profile: %w", err)
	}
	defer os.RemoveAll(userDataDir)

	args := []string{
		"--headless=new", "--mute-audio",
		"--user-data-dir=" + userDataDir,
		"--no-first-run",
		"--no-default-browser-check",
		"--disable-gpu",
		"--disable-dev-shm-usage",
		"--hide-scrollbars",
		"--disable-lcd-text", // gomium has no coloured edges either
		fmt.Sprintf("--window-size=%d,%d", width, height),
		"--screenshot=" + absOut,
		targetURL,
	}

	cmd := exec.CommandContext(ctx, chromePath, args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg != "" {
			return fmt.Errorf("webref: chrome screenshot failed: %w: %s", err, msg)
		}
		return fmt.Errorf("webref: chrome screenshot failed: %w", err)
	}

	info, err := os.Stat(absOut)
	if err != nil {
		return fmt.Errorf("webref: chrome exited without writing %s: %w", absOut, err)
	}
	if info.Size() == 0 {
		return fmt.Errorf("webref: chrome wrote empty screenshot at %s", absOut)
	}
	return nil
}
