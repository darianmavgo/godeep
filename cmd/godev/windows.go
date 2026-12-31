package godev

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

func init() {
	add("win11", "Windows 2-binary build: bin/windows-GOARCH/godeep.exe (Go tray daemon) + GoDeepUI.exe (C# native UI)", buildWinApp)
	add("win11-install", "build and install GoDeep to %LOCALAPPDATA%\\Programs\\GoDeep + Windows Start Menu / Search shortcut", installWinApp)
	add("win11-run", "install and launch GoDeep native Windows UI (starts godeep.exe --tray in background)", func(r *Run, _ []string) error {
		if err := r.Need("win11-install"); err != nil {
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
	add("win11-hot", "the Windows 11 app under air: same as launch win11", func(r *Run, _ []string) error {
		if _, err := appOS([]string{"win11"}); err != nil {
			return err
		}
		return launchAir(r, "win11")
	})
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
		return fmt.Errorf("win11 builds the Windows WPF app and requires a Windows host (current GOOS=%s)", runtime.GOOS)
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

	stopExistingWinApp()
	outUI := r.Path(hostBin() + "/GoDeepUI.exe")
	if err := copyFile(filepath.Join(stageDir, "GoDeepUI.exe"), outUI, 0o755); err != nil {
		return err
	}
	fmt.Printf("%s: built alongside %s/godeep.exe\n", hostBin()+"/GoDeepUI.exe", hostBin())
	return nil
}

func installWinApp(r *Run, _ []string) error {
	if runtime.GOOS != "windows" {
		return fmt.Errorf("win11-install requires Windows")
	}
	if err := r.Need("win11"); err != nil {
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
