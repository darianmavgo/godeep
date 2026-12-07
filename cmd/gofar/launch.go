package gofar

import (
	"os"
	"os/exec"
	"runtime"
)

// openAppWindow launches a standalone desktop app window pointing at url.
// It prefers a chromeless --app= window (Chrome/Chromium/Edge/Brave) so our
// Web Components tab strip is the window's only tab bar, and falls back to the
// OS default browser opener.
func openAppWindow(url string) {
	switch runtime.GOOS {
	case "darwin":
		chromeBins := []string{
			"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
			"/Applications/Brave Browser.app/Contents/MacOS/Brave Browser",
			"/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge",
			"/Applications/Chromium.app/Contents/MacOS/Chromium",
		}
		for _, bin := range chromeBins {
			if _, err := os.Stat(bin); err == nil {
				cmd := exec.Command(bin, "--app="+url, "--window-size=1200,820")
				if cmd.Start() == nil {
					return
				}
			}
		}
		_ = exec.Command("open", url).Start()

	case "windows":
		edgeBins := []string{
			`C:\Program Files (x86)\Microsoft\Edge\Application\msedge.exe`,
			`C:\Program Files\Microsoft\Edge\Application\msedge.exe`,
			`C:\Program Files\Google\Chrome\Application\chrome.exe`,
		}
		for _, bin := range edgeBins {
			if _, err := os.Stat(bin); err == nil {
				cmd := exec.Command(bin, "--app="+url, "--window-size=1200,820")
				if cmd.Start() == nil {
					return
				}
			}
		}
		_ = exec.Command("cmd", "/c", "start", "", url).Start()

	default: // linux, etc.
		for _, bin := range []string{"google-chrome", "chromium", "chromium-browser", "brave-browser", "microsoft-edge"} {
			if path, err := exec.LookPath(bin); err == nil {
				cmd := exec.Command(path, "--app="+url, "--window-size=1200,820")
				if cmd.Start() == nil {
					return
				}
			}
		}
		_ = exec.Command("xdg-open", url).Start()
	}
}
