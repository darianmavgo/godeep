package godev

import (
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

func init() {
	add("winapp", "Windows 2-binary build: bin/windows-GOARCH/godeep.exe (Go tray daemon) + GoDeepUI.exe (C# native UI)", buildWinApp)
	add("winapp-install", "build and install GoDeep to %LOCALAPPDATA%\\Programs\\GoDeep + Windows Start Menu / Search shortcut", installWinApp)
	add("winapp-run", "install and launch GoDeep native Windows UI (starts godeep.exe --tray in background)", func(r *Run, _ []string) error {
		if err := r.Need("winapp-install"); err != nil {
			return err
		}
		localApp := os.Getenv("LOCALAPPDATA")
		uiExe := filepath.Join(localApp, "Programs", "GoDeep", "GoDeepUI.exe")
		c := exec.Command(uiExe)
		c.Dir = filepath.Dir(uiExe)
		if err := c.Start(); err != nil {
			return err
		}
		fmt.Printf("launched %s (pid %d)\n", uiExe, c.Process.Pid)
		return nil
	})
	addArgs("winapp-hot", "hot-reload Windows 11 native app: watches Go (.go/.s) and windows-app (.cs/.xaml/.csproj), rebuilds & restarts godeep.exe --tray and GoDeepUI.exe", hotWinApp)
}

func findDotnet() (string, error) {
	if p, err := exec.LookPath("dotnet"); err == nil {
		return p, nil
	}
	if local := os.Getenv("LOCALAPPDATA"); local != "" {
		cand := filepath.Join(local, "Microsoft", "dotnet", "dotnet.exe")
		if _, err := os.Stat(cand); err == nil {
			return cand, nil
		}
	}
	for _, cand := range []string{
		`C:\Program Files\dotnet\dotnet.exe`,
		`C:\Program Files (x86)\dotnet\dotnet.exe`,
	} {
		if _, err := os.Stat(cand); err == nil {
			return cand, nil
		}
	}
	return "", fmt.Errorf("dotnet SDK not found (install .NET 9 SDK with: irm https://dot.net/v1/dotnet-install.ps1 | iex)")
}

func winRID(goarch string) string {
	if goarch == "arm64" {
		return "win-arm64"
	}
	return "win-x64"
}

func buildWinApp(r *Run, _ []string) error {
	if runtime.GOOS != "windows" {
		return fmt.Errorf("winapp builds the Windows WPF app and requires a Windows host (current GOOS=%s)", runtime.GOOS)
	}
	if err := r.Need("keys", "hosted"); err != nil {
		return err
	}
	dotnet, err := findDotnet()
	if err != nil {
		return err
	}

	stageDir, err := os.MkdirTemp("", "godeep-winui-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stageDir)

	rid := winRID(runtime.GOARCH)
	proj := r.Path("windows-app/src/GoDeep.UI/GoDeep.UI.csproj")
	env := []string{"DOTNET_CLI_TELEMETRY_OPTOUT=1", "DOTNET_NOLOGO=1"}
	if err := r.Cmd(env, dotnet, "publish", proj,
		"-c", "Release",
		"-r", rid,
		"--self-contained", "true",
		"-p:PublishSingleFile=true",
		"-p:IncludeNativeLibrariesForSelfExtract=true",
		"-p:EnableCompressionInSingleFile=true",
		"-p:DebugType=none",
		"-p:DebugSymbols=false",
		"-o", stageDir,
	); err != nil {
		return err
	}

	outUI := r.Path(hostBin() + "/GoDeepUI.exe")
	if err := copyFile(filepath.Join(stageDir, "GoDeepUI.exe"), outUI, 0o755); err != nil {
		return err
	}
	fmt.Printf("%s: built alongside %s/godeep.exe\n", hostBin()+"/GoDeepUI.exe", hostBin())
	return nil
}

func installWinApp(r *Run, _ []string) error {
	if runtime.GOOS != "windows" {
		return fmt.Errorf("winapp-install requires Windows")
	}
	if err := r.Need("winapp"); err != nil {
		return err
	}

	localApp := os.Getenv("LOCALAPPDATA")
	appData := os.Getenv("APPDATA")
	if localApp == "" || appData == "" {
		return fmt.Errorf("LOCALAPPDATA or APPDATA environment variable is unset")
	}

	installDir := filepath.Join(localApp, "Programs", "GoDeep")
	if err := os.MkdirAll(installDir, 0o755); err != nil {
		return err
	}

	// Stop any running GoDeepUI.exe / installed godeep.exe so binaries can be updated cleanly.
	stopScript := fmt.Sprintf(
		`Get-Process GoDeepUI -ErrorAction SilentlyContinue | Stop-Process -Force; `+
			`Get-Process godeep -ErrorAction SilentlyContinue | Where-Object { $_.Path -eq '%s' } | Stop-Process -Force`,
		filepath.Join(installDir, "godeep.exe"),
	)
	_ = exec.Command("powershell", "-NoProfile", "-Command", stopScript).Run()

	for _, item := range []struct{ src, dst string }{
		{hostBin() + "/godeep.exe", filepath.Join(installDir, "godeep.exe")},
		{hostBin() + "/GoDeepUI.exe", filepath.Join(installDir, "GoDeepUI.exe")},
		{"assets/logo/godeep.ico", filepath.Join(installDir, "godeep.ico")},
	} {
		if err := copyFile(r.Path(item.src), item.dst, 0o755); err != nil {
			return fmt.Errorf("install %s: %w", filepath.Base(item.dst), err)
		}
	}

	startMenuDir := filepath.Join(appData, "Microsoft", "Windows", "Start Menu", "Programs")
	if err := os.MkdirAll(startMenuDir, 0o755); err != nil {
		return err
	}
	lnkPath := filepath.Join(startMenuDir, "GoDeep.lnk")
	uiPath := filepath.Join(installDir, "GoDeepUI.exe")
	icoPath := filepath.Join(installDir, "godeep.ico")

	daemonPath := filepath.Join(installDir, "godeep.exe")
	psShortcut := fmt.Sprintf(
		`$ws = New-Object -ComObject WScript.Shell; `+
			`$s = $ws.CreateShortcut('%s'); `+
			`$s.TargetPath = '%s'; `+
			`$s.WorkingDirectory = '%s'; `+
			`$s.IconLocation = '%s,0'; `+
			`$s.Description = 'GoDeep OS — Native Windows UI + Background System Tray Daemon'; `+
			`$s.Save(); `+
			`$runKey = 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Run'; `+
			`New-Item -Path $runKey -Force | Out-Null; `+
			`Set-ItemProperty -Path $runKey -Name 'GoDeep' -Value ('"%s" --tray'); `+
			`$uPath = [Environment]::GetEnvironmentVariable('Path', 'User'); `+
			`if (-not $uPath) { $uPath = '' }; `+
			`if (($uPath -split ';') -notcontains '%s') { `+
			`  $next = if ($uPath) { "$uPath;%s" } else { '%s' }; `+
			`  [Environment]::SetEnvironmentVariable('Path', $next, 'User') `+
			`}`,
		lnkPath, uiPath, installDir, icoPath, daemonPath, installDir, installDir, installDir,
	)
	if err := r.Quiet(nil, "powershell", "-NoProfile", "-Command", psShortcut); err != nil {
		return fmt.Errorf("create Start Menu shortcut: %w", err)
	}

	fmt.Printf("installed:\n  %s\n  %s\n  %s (indexed in Windows Search as 'GoDeep')\n",
		filepath.Join(installDir, "godeep.exe"),
		uiPath,
		lnkPath,
	)
	return nil
}

func hotWinApp(r *Run, uiArgs []string) error {
	if runtime.GOOS != "windows" {
		return fmt.Errorf("winapp-hot watches and builds the Windows WPF app and requires a Windows host (current GOOS=%s)", runtime.GOOS)
	}
	if err := r.Need("keys"); err != nil {
		return err
	}
	dotnet, err := findDotnet()
	if err != nil {
		return err
	}

	hotDir := r.Path("bin/hot-winapp")
	if err := os.MkdirAll(hotDir, 0o755); err != nil {
		return err
	}
	stagedGo := filepath.Join(hotDir, "godeep.new.exe")
	activeGo := filepath.Join(hotDir, "godeep.exe")
	debugOut := r.Path("windows-app/src/GoDeep.UI/bin/Debug/net9.0-windows")
	uiRunDir := filepath.Join(hotDir, "ui")
	uiExe := filepath.Join(uiRunDir, "GoDeepUI.exe")

	goWatch := watch{
		dirs: []string{"."},
		exts: []string{".go", ".s"},
		skip: []string{"bin", "docs", "examples", "goos-godeep-goarch-arm64", ".git", "windows-app", "mac-app", "linux-app"},
	}
	uiWatch := watch{
		dirs: []string{"windows-app/src/GoDeep.UI"},
		exts: []string{".cs", ".xaml", ".csproj", ".ico", ".png"},
		skip: []string{"bin", "obj", ".vs"},
	}

	var daemonCmd, uiCmd *exec.Cmd
	defer func() {
		stopWinHotProc(&uiCmd)
		stopWinHotProc(&daemonCmd)
	}()

	lastGo := snapshot(r, goWatch)
	lastUI := snapshot(r, uiWatch)
	needGo, needUI := true, true
	firstStart := true

	for {
		stamp := time.Now().Format("15:04:05")
		goBuilt := false
		uiBuilt := false

		if needGo {
			fmt.Fprintf(os.Stderr, "[%s] winapp-hot: building godeep.exe...\n", stamp)
			if err := r.Go(nil, "build", "-o", stagedGo, "./cmd/godeep"); err != nil {
				fmt.Fprintf(os.Stderr, "[%s] winapp-hot: go build failed: %v (waiting for next change)\n", stamp, err)
			} else {
				goBuilt = true
			}
		}
		if needUI {
			fmt.Fprintf(os.Stderr, "[%s] winapp-hot: building GoDeep.UI (Debug)...\n", stamp)
			if err := buildWinHotUI(r, dotnet); err != nil {
				fmt.Fprintf(os.Stderr, "[%s] winapp-hot: dotnet build failed: %v (waiting for next change)\n", stamp, err)
			} else {
				uiBuilt = true
			}
		}

		if goBuilt {
			stopWinHotProc(&uiCmd)
			stopWinHotProc(&daemonCmd)
			if firstStart {
				stopExistingWinApp()
				firstStart = false
			}
			if err := replaceFileRetry(stagedGo, activeGo); err != nil {
				fmt.Fprintf(os.Stderr, "[%s] winapp-hot: stage godeep.exe: %v\n", stamp, err)
			} else {
				if d, derr := startWinHotDaemon(r, activeGo); derr != nil {
					fmt.Fprintf(os.Stderr, "[%s] winapp-hot: start godeep.exe: %v\n", stamp, derr)
				} else {
					daemonCmd = d
					fmt.Fprintf(os.Stderr, "[%s] winapp-hot: running godeep.exe --tray (pid %d)\n", stamp, daemonCmd.Process.Pid)
				}
				if uiBuilt {
					if serr := syncDir(debugOut, uiRunDir); serr != nil {
						fmt.Fprintf(os.Stderr, "[%s] winapp-hot: sync UI output: %v\n", stamp, serr)
					}
				}
				if _, serr := os.Stat(uiExe); serr == nil {
					if u, uerr := startWinHotUI(r, uiExe, activeGo, uiArgs); uerr != nil {
						fmt.Fprintf(os.Stderr, "[%s] winapp-hot: start GoDeepUI.exe: %v\n", stamp, uerr)
					} else {
						uiCmd = u
						fmt.Fprintf(os.Stderr, "[%s] winapp-hot: running GoDeepUI.exe (pid %d)\n", stamp, uiCmd.Process.Pid)
					}
				}
			}
		} else if uiBuilt {
			stopWinHotProc(&uiCmd)
			if serr := syncDir(debugOut, uiRunDir); serr != nil {
				fmt.Fprintf(os.Stderr, "[%s] winapp-hot: sync UI output: %v\n", stamp, serr)
			} else if u, uerr := startWinHotUI(r, uiExe, activeGo, uiArgs); uerr != nil {
				fmt.Fprintf(os.Stderr, "[%s] winapp-hot: start GoDeepUI.exe: %v\n", stamp, uerr)
			} else {
				uiCmd = u
				fmt.Fprintf(os.Stderr, "[%s] winapp-hot: reloaded GoDeepUI.exe (pid %d; tray daemon kept running)\n", stamp, uiCmd.Process.Pid)
			}
		}

		needGo, needUI = false, false
		fmt.Fprintf(os.Stderr, "[%s] winapp-hot: watching Go + windows-app (^C stops)\n", time.Now().Format("15:04:05"))

	wait:
		for {
			select {
			case <-r.ctx.Done():
				return nil
			case <-time.After(500 * time.Millisecond):
			}
			curGo := snapshot(r, goWatch)
			curUI := snapshot(r, uiWatch)
			if curGo == lastGo && curUI == lastUI {
				continue
			}
			time.Sleep(300 * time.Millisecond) // let editor finish saving
			curGo = snapshot(r, goWatch)
			curUI = snapshot(r, uiWatch)
			needGo = curGo != lastGo
			needUI = curUI != lastUI
			lastGo, lastUI = curGo, curUI
			break wait
		}
	}
}

func buildWinHotUI(r *Run, dotnet string) error {
	proj := r.Path("windows-app/src/GoDeep.UI/GoDeep.UI.csproj")
	env := []string{"DOTNET_CLI_TELEMETRY_OPTOUT=1", "DOTNET_NOLOGO=1"}
	return r.Cmd(env, dotnet, "build", proj, "-c", "Debug", "--no-self-contained")
}

func stopWinHotProc(cmdp **exec.Cmd) {
	c := *cmdp
	if c == nil {
		return
	}
	if c.Process != nil {
		_ = c.Process.Kill()
	}
	_ = c.Wait()
	*cmdp = nil
}

func stopExistingWinApp() {
	ps := fmt.Sprintf(
		`Get-Process GoDeepUI -ErrorAction SilentlyContinue | Stop-Process -Force; `+
			`Get-CimInstance Win32_Process -Filter "Name='godeep.exe'" -ErrorAction SilentlyContinue | `+
			`Where-Object { $_.ProcessId -ne %d -and $_.CommandLine -like '*--tray*' } | `+
			`ForEach-Object { Stop-Process -Id $_.ProcessId -Force -ErrorAction SilentlyContinue }`,
		os.Getpid(),
	)
	_ = exec.Command("powershell", "-NoProfile", "-Command", ps).Run()
}

func startWinHotDaemon(r *Run, binPath string) (*exec.Cmd, error) {
	c := r.cmdIn(r.root, binPath, "--tray")
	c.Stdout, c.Stderr = os.Stdout, os.Stderr
	if err := c.Start(); err != nil {
		return nil, err
	}
	time.Sleep(350 * time.Millisecond)
	return c, nil
}

func startWinHotUI(r *Run, uiExe, daemonExe string, uiArgs []string) (*exec.Cmd, error) {
	c := r.cmdIn(filepath.Dir(uiExe), uiExe, uiArgs...)
	c.Stdout, c.Stderr = os.Stdout, os.Stderr
	c.Env = withEnv(os.Environ(), "GODEEP_BIN", daemonExe)
	if err := c.Start(); err != nil {
		return nil, err
	}
	return c, nil
}

func withEnv(env []string, key, val string) []string {
	prefix := strings.ToLower(key) + "="
	out := make([]string, 0, len(env)+1)
	for _, entry := range env {
		if len(entry) >= len(prefix) && strings.EqualFold(entry[:len(prefix)], prefix) {
			continue
		}
		out = append(out, entry)
	}
	return append(out, key+"="+val)
}

func replaceFileRetry(src, dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	var lastErr error
	for attempt := 0; attempt < 10; attempt++ {
		if err := os.Remove(dst); err != nil && !os.IsNotExist(err) {
			lastErr = err
			time.Sleep(100 * time.Millisecond)
			continue
		}
		if err := os.Rename(src, dst); err != nil {
			lastErr = err
			time.Sleep(100 * time.Millisecond)
			continue
		}
		return nil
	}
	return lastErr
}

func syncDir(src, dst string) error {
	var rmErr error
	for attempt := 0; attempt < 10; attempt++ {
		if err := os.RemoveAll(dst); err != nil {
			rmErr = err
			time.Sleep(100 * time.Millisecond)
			continue
		}
		rmErr = nil
		break
	}
	if rmErr != nil {
		return rmErr
	}
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		return copyFile(p, target, info.Mode().Perm())
	})
}
