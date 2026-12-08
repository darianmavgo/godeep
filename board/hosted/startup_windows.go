//go:build windows && !godeep

package hosted

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"golang.org/x/sys/windows/registry"

	"godeep/fs/hostdir"
	"godeep/kernel/vfs"
	"godeep/pkg/settings"
)

const (
	runRegPath = `Software\Microsoft\Windows\CurrentVersion\Run`
	runRegName = "GoDeep"
)

func isAutoStartEnabled() bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, runRegPath, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	val, _, err := k.GetStringValue(runRegName)
	return err == nil && val != ""
}

func setAutoStart(enable bool) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, runRegPath, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	if !enable {
		err := k.DeleteValue(runRegName)
		if err == registry.ErrNotExist {
			return nil
		}
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	return k.SetStringValue(runRegName, fmt.Sprintf(`"%s" --tray`, exe))
}

// runWindowsStartupScripts ensures the `startup_scripts` SQLite table exists in
// GODEEPDATA:godeep/godeep.db, seeds the default taskbar-pinning script once,
// and executes all enabled startup scripts.
func runWindowsStartupScripts(ctx context.Context, vol vfs.Volume) {
	if vol == nil {
		var err error
		vol, err = hostdir.OpenUserData()
		if err != nil {
			return
		}
	}
	st := settings.Open(vol)

	const createSQL = `
CREATE TABLE IF NOT EXISTS startup_scripts (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	name TEXT UNIQUE NOT NULL,
	command TEXT NOT NULL,
	enabled INTEGER NOT NULL DEFAULT 1,
	run_once INTEGER NOT NULL DEFAULT 0,
	last_run TEXT DEFAULT ''
);`
	if _, err := st.Query(ctx, createSQL, true); err != nil {
		return
	}

	// Seed the default taskbar-pinning script (run_once = 1) if not already present.
	pinScriptPath := writeTaskbarPinScript()
	if pinScriptPath != "" {
		seedSQL := fmt.Sprintf(
			`INSERT OR IGNORE INTO startup_scripts (name, command, enabled, run_once) VALUES ('pin-taskbar', 'powershell -NoProfile -ExecutionPolicy Bypass -File "%s"', 1, 1);`,
			pinScriptPath,
		)
		_, _ = st.Query(ctx, seedSQL, true)
	}

	res, err := st.Query(ctx, `SELECT id, name, command, run_once FROM startup_scripts WHERE enabled = 1 ORDER BY id;`, false)
	if err != nil {
		return
	}

	for _, row := range res.Rows {
		if len(row) < 4 {
			continue
		}
		id, name, cmdStr, runOnce := row[0], row[1], row[2], row[3]
		c := exec.CommandContext(ctx, "cmd.exe", "/C", cmdStr)
		_ = c.Run()

		now := time.Now().UTC().Format(time.RFC3339)
		if runOnce == "1" {
			_, _ = st.Query(ctx, fmt.Sprintf(`UPDATE startup_scripts SET enabled = 0, last_run = '%s' WHERE id = %s;`, now, id), true)
		} else {
			_, _ = st.Query(ctx, fmt.Sprintf(`UPDATE startup_scripts SET last_run = '%s' WHERE id = %s;`, now, id), true)
		}
		_ = name
	}
}

func writeTaskbarPinScript() string {
	localApp := os.Getenv("LOCALAPPDATA")
	if localApp == "" {
		return ""
	}
	dir := filepath.Join(localApp, "GoDeep", "User Data", "godeep")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return ""
	}
	scriptPath := filepath.Join(dir, "pin-taskbar.ps1")
	const ps = `$ErrorActionPreference = 'SilentlyContinue'
$shell = New-Object -ComObject Shell.Application
$ws = New-Object -ComObject WScript.Shell

$searchRoots = @(
    "$env:APPDATA\Microsoft\Windows\Start Menu\Programs",
    "$env:ProgramData\Microsoft\Windows\Start Menu\Programs",
    "$env:USERPROFILE\Desktop",
    "$env:PUBLIC\Desktop"
)

function Pin-Shortcut($lnkPath) {
    if (-not (Test-Path $lnkPath)) { return }
    $dir = Split-Path $lnkPath
    $file = Split-Path $lnkPath -Leaf
    $folder = $shell.Namespace($dir)
    $item = $folder.ParseName($file)
    if ($null -eq $item) { return }
    foreach ($verb in $item.Verbs()) {
        $name = ($verb.Name -replace '&', '').Trim()
        if ($name -match 'Pin to taskbar') {
            $verb.DoIt()
            break
        }
    }
}

$targets = @(
    @{ Name = 'Google Chrome'; Patterns = @('*Chrome*.lnk') },
    @{ Name = 'Zed'; Patterns = @('*Zed*.lnk') },
    @{ Name = 'GitHub'; Patterns = @('*GitHub*.lnk') },
    @{ Name = 'Antigravity'; Patterns = @('*Antigravity*.lnk') },
    @{ Name = 'Grok Build'; Patterns = @('*Grok*.lnk') },
    @{ Name = 'Rocket League'; Patterns = @('*Rocket League*.lnk', '*RocketLeague*.lnk') }
)

foreach ($t in $targets) {
    $found = $null
    foreach ($root in $searchRoots) {
        if (-not (Test-Path $root)) { continue }
        foreach ($pat in $t.Patterns) {
            $match = Get-ChildItem -Path $root -Filter $pat -Recurse -ErrorAction SilentlyContinue | Select-Object -First 1
            if ($match) { $found = $match.FullName; break }
        }
        if ($found) { break }
    }
    if ($found) {
        Pin-Shortcut $found
    }
}
`
	if err := os.WriteFile(scriptPath, []byte(ps), 0o644); err != nil {
		return ""
	}
	return scriptPath
}
