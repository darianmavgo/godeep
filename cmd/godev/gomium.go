package godev

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

func init() {
	targetGroup["gomium-install"] = "apps"
	targetGroup["gomium-uninstall"] = "apps"
	targetGroup["gomium-dist"] = "build"

	add("gomium-install", "build and install Gomium as a desktop browser on this OS (Start Menu/Applications/.desktop + browser registration)", installGomium)
	add("gomium-uninstall", "uninstall Gomium and remove its desktop shortcuts and browser registration", uninstallGomium)
	add("gomium-dist", "cross-build Gomium release binaries for Windows, macOS, and Linux in bin/dist with SHA256SUMS.txt", distGomium)
}

func installGomium(r *Run, _ []string) error {
	switch runtime.GOOS {
	case "windows":
		return installGomiumWindows(r)
	case "darwin":
		return installGomiumDarwin(r)
	default:
		return installGomiumLinux(r)
	}
}

func installGomiumWindows(r *Run) error {
	localApp := os.Getenv("LOCALAPPDATA")
	if localApp == "" {
		return fmt.Errorf("LOCALAPPDATA is unset")
	}
	installDir := filepath.Join(localApp, "Gomium")
	if err := os.MkdirAll(installDir, 0o755); err != nil {
		return err
	}
	exePath := filepath.Join(installDir, "gomium.exe")
	icoPath := filepath.Join(installDir, "gomium.ico")

	// Stop running installed gomium.exe if updating in place.
	_ = exec.Command("powershell", "-NoProfile", "-Command",
		fmt.Sprintf(`Get-Process gomium -ErrorAction SilentlyContinue | Where-Object { $_.Path -eq '%s' } | Stop-Process -Force`, exePath),
	).Run()

	if err := r.Go([]string{"CGO_ENABLED=0"}, "build", "-trimpath", "-ldflags", "-s -w -H windowsgui", "-o", exePath, "./cmd/godeep"); err != nil {
		return err
	}
	if err := copyFile(r.Path("assets/logo/gomium.ico"), icoPath, 0o644); err != nil {
		if err := copyFile(r.Path("assets/logo/godeep.ico"), icoPath, 0o644); err != nil {
			icoPath = exePath
		}
	}
	uninstScript := fmt.Sprintf(`$ErrorActionPreference = 'SilentlyContinue'
Get-Process gomium | Where-Object { $_.Path -eq '%s' } | Stop-Process -Force
Remove-Item -Force (Join-Path ([Environment]::GetFolderPath('Desktop')) 'Gomium.lnk')
Remove-Item -Force (Join-Path ([Environment]::GetFolderPath('Programs')) 'Gomium.lnk')
Remove-Item -Recurse -Force 'HKCU:\Software\Classes\GomiumHTML'
Remove-Item -Recurse -Force 'HKCU:\Software\Clients\StartMenuInternet\Gomium'
Remove-ItemProperty -Path 'HKCU:\Software\RegisteredApplications' -Name 'Gomium'
Remove-Item -Recurse -Force 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Uninstall\Gomium'
$uPath = [Environment]::GetEnvironmentVariable('Path', 'User')
if ($uPath) {
    $kept = ($uPath -split ';') | Where-Object { $_ -and $_ -ne '%s' }
    [Environment]::SetEnvironmentVariable('Path', ($kept -join ';'), 'User')
}
Remove-Item -Recurse -Force '%s'
`, exePath, installDir, installDir)
	if err := os.WriteFile(filepath.Join(installDir, "uninstall.ps1"), []byte(uninstScript), 0o644); err != nil {
		return err
	}

	// Register Gomium as a Windows web browser, Start Menu & Desktop shortcuts, Add/Remove Programs, and User PATH.
	ps := fmt.Sprintf(`
$ErrorActionPreference = "Stop"
$ExePath = '%s'
$IconPath = '%s'
$InstallDir = '%s'
$UninstPath = Join-Path $InstallDir 'uninstall.ps1'

$progId = 'GomiumHTML'
$clsRoot = "HKCU:\Software\Classes\$progId"
New-Item -Path "$clsRoot\DefaultIcon" -Force | Out-Null
New-Item -Path "$clsRoot\shell\open\command" -Force | Out-Null
Set-ItemProperty -Path $clsRoot -Name '(Default)' -Value 'Gomium HTML Document'
Set-ItemProperty -Path $clsRoot -Name 'AppUserModelId' -Value 'GoDeep.Gomium'
Set-ItemProperty -Path "$clsRoot\DefaultIcon" -Name '(Default)' -Value "$IconPath,0"
Set-ItemProperty -Path "$clsRoot\shell\open\command" -Name '(Default)' -Value ('"' + $ExePath + '" "%%1"')

$clientRoot = 'HKCU:\Software\Clients\StartMenuInternet\Gomium'
New-Item -Path "$clientRoot\Capabilities\FileAssociations" -Force | Out-Null
New-Item -Path "$clientRoot\Capabilities\Startmenu" -Force | Out-Null
New-Item -Path "$clientRoot\Capabilities\URLAssociations" -Force | Out-Null
New-Item -Path "$clientRoot\DefaultIcon" -Force | Out-Null
New-Item -Path "$clientRoot\shell\open\command" -Force | Out-Null
Set-ItemProperty -Path $clientRoot -Name '(Default)' -Value 'Gomium'
Set-ItemProperty -Path "$clientRoot\DefaultIcon" -Name '(Default)' -Value "$IconPath,0"
Set-ItemProperty -Path "$clientRoot\shell\open\command" -Name '(Default)' -Value ('"' + $ExePath + '"')
Set-ItemProperty -Path "$clientRoot\Capabilities" -Name 'ApplicationDescription' -Value 'Gomium — Pure-Go web browser by GoDeep'
Set-ItemProperty -Path "$clientRoot\Capabilities" -Name 'ApplicationIcon' -Value "$IconPath,0"
Set-ItemProperty -Path "$clientRoot\Capabilities" -Name 'ApplicationName' -Value 'Gomium'
Set-ItemProperty -Path "$clientRoot\Capabilities\Startmenu" -Name 'StartMenuInternet' -Value 'Gomium'
Set-ItemProperty -Path "$clientRoot\Capabilities\URLAssociations" -Name 'http' -Value $progId
Set-ItemProperty -Path "$clientRoot\Capabilities\URLAssociations" -Name 'https' -Value $progId
Set-ItemProperty -Path "$clientRoot\Capabilities\FileAssociations" -Name '.htm' -Value $progId
Set-ItemProperty -Path "$clientRoot\Capabilities\FileAssociations" -Name '.html' -Value $progId
Set-ItemProperty -Path "$clientRoot\Capabilities\FileAssociations" -Name '.shtml' -Value $progId
Set-ItemProperty -Path "$clientRoot\Capabilities\FileAssociations" -Name '.svg' -Value $progId

New-Item -Path 'HKCU:\Software\RegisteredApplications' -Force | Out-Null
Set-ItemProperty -Path 'HKCU:\Software\RegisteredApplications' -Name 'Gomium' -Value 'Software\Clients\StartMenuInternet\Gomium\Capabilities'

$uninstKey = 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Uninstall\Gomium'
New-Item -Path $uninstKey -Force | Out-Null
Set-ItemProperty -Path $uninstKey -Name 'DisplayName' -Value 'Gomium'
Set-ItemProperty -Path $uninstKey -Name 'Publisher' -Value 'GoDeep'
Set-ItemProperty -Path $uninstKey -Name 'DisplayIcon' -Value "$IconPath,0"
Set-ItemProperty -Path $uninstKey -Name 'InstallLocation' -Value $InstallDir
Set-ItemProperty -Path $uninstKey -Name 'UninstallString' -Value ('powershell.exe -NoProfile -ExecutionPolicy Bypass -File "' + $UninstPath + '"')
Set-ItemProperty -Path $uninstKey -Name 'NoModify' -Value 1 -Type DWord
Set-ItemProperty -Path $uninstKey -Name 'NoRepair' -Value 1 -Type DWord

$ws = New-Object -ComObject WScript.Shell
foreach ($dir in @([Environment]::GetFolderPath('Programs'), [Environment]::GetFolderPath('Desktop'))) {
    if ($dir -and (Test-Path $dir)) {
        $lnk = $ws.CreateShortcut((Join-Path $dir 'Gomium.lnk'))
        $lnk.TargetPath = $ExePath
        $lnk.WorkingDirectory = $InstallDir
        $lnk.Description = 'Gomium Web Browser'
        $lnk.IconLocation = "$IconPath,0"
        $lnk.Save()
    }
}

$uPath = [Environment]::GetEnvironmentVariable('Path', 'User')
if (-not $uPath) { $uPath = '' }
if (($uPath -split ';') -notcontains $InstallDir) {
    $next = if ($uPath) { "$uPath;$InstallDir" } else { $InstallDir }
    [Environment]::SetEnvironmentVariable('Path', $next, 'User')
}
`, exePath, icoPath, installDir)

	if err := r.Quiet(nil, "powershell", "-NoProfile", "-Command", ps); err != nil {
		return fmt.Errorf("register Gomium on Windows: %w", err)
	}
	fmt.Printf("installed Gomium:\n  %s\n  Start Menu & Desktop shortcuts + Windows Default Apps registration\n  Import settings: gomium --import  or  chrome://settings/importData\n", exePath)
	return nil
}

func installGomiumDarwin(r *Run) error {
	appDir := "/Applications/Gomium.app"
	if f, err := os.CreateTemp("/Applications", ".gomium-perm-*"); err != nil {
		home, herr := os.UserHomeDir()
		if herr != nil {
			return herr
		}
		appDir = filepath.Join(home, "Applications", "Gomium.app")
	} else {
		f.Close()
		_ = os.Remove(f.Name())
	}
	binDir := filepath.Join(appDir, "Contents", "MacOS")
	resDir := filepath.Join(appDir, "Contents", "Resources")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		return err
	}
	if err := os.MkdirAll(resDir, 0o755); err != nil {
		return err
	}
	exePath := filepath.Join(binDir, "gomium")
	if err := r.Go([]string{"CGO_ENABLED=0"}, "build", "-trimpath", "-ldflags", "-s -w", "-o", exePath, "./cmd/godeep"); err != nil {
		return err
	}
	_ = copyFile(r.Path("assets/logo/godeep.icns"), filepath.Join(resDir, "gomium.icns"), 0o644)

	const plist = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>CFBundleDevelopmentRegion</key><string>en</string>
  <key>CFBundleExecutable</key><string>gomium</string>
  <key>CFBundleIconFile</key><string>gomium.icns</string>
  <key>CFBundleIdentifier</key><string>dev.godeep.gomium</string>
  <key>CFBundleInfoDictionaryVersion</key><string>6.0</string>
  <key>CFBundleName</key><string>Gomium</string>
  <key>CFBundlePackageType</key><string>APPL</string>
  <key>CFBundleShortVersionString</key><string>1.0</string>
  <key>CFBundleVersion</key><string>1</string>
  <key>LSMinimumSystemVersion</key><string>13.0</string>
  <key>NSHighResolutionCapable</key><true/>
  <key>CFBundleURLTypes</key>
  <array>
    <dict>
      <key>CFBundleURLName</key><string>Web site URL</string>
      <key>CFBundleURLSchemes</key>
      <array><string>http</string><string>https</string></array>
    </dict>
  </array>
</dict>
</plist>
`
	if err := os.WriteFile(filepath.Join(appDir, "Contents", "Info.plist"), []byte(plist), 0o644); err != nil {
		return err
	}
	if home, err := os.UserHomeDir(); err == nil {
		localBin := filepath.Join(home, ".local", "bin")
		if os.MkdirAll(localBin, 0o755) == nil {
			_ = os.Remove(filepath.Join(localBin, "gomium"))
			_ = os.Symlink(exePath, filepath.Join(localBin, "gomium"))
		}
	}
	fmt.Printf("installed Gomium:\n  %s\n  Import settings: gomium --import  or  chrome://settings/importData\n", appDir)
	return nil
}

func installGomiumLinux(r *Run) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	binDir := filepath.Join(home, ".local", "bin")
	appDir := filepath.Join(home, ".local", "share", "applications")
	iconDir := filepath.Join(home, ".local", "share", "icons", "hicolor", "512x512", "apps")
	for _, d := range []string{binDir, appDir, iconDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return err
		}
	}
	exePath := filepath.Join(binDir, "gomium")
	if err := r.Go([]string{"CGO_ENABLED=0"}, "build", "-trimpath", "-ldflags", "-s -w", "-o", exePath, "./cmd/godeep"); err != nil {
		return err
	}
	if err := copyFile(r.Path("assets/logo/gomium.png"), filepath.Join(iconDir, "gomium.png"), 0o644); err != nil {
		_ = copyFile(r.Path("assets/logo/icon-512.png"), filepath.Join(iconDir, "gomium.png"), 0o644)
	}

	desktop := fmt.Sprintf(`[Desktop Entry]
Version=1.0
Name=Gomium
GenericName=Web Browser
Comment=Pure-Go web browser by GoDeep
Exec=%s %%U
Icon=gomium
Terminal=false
Type=Application
Categories=Network;WebBrowser;
MimeType=text/html;text/xml;application/xhtml+xml;x-scheme-handler/http;x-scheme-handler/https;
StartupNotify=true
`, exePath)
	if err := os.WriteFile(filepath.Join(appDir, "gomium.desktop"), []byte(desktop), 0o644); err != nil {
		return err
	}
	_ = exec.Command("update-desktop-database", appDir).Run()
	fmt.Printf("installed Gomium:\n  %s\n  %s\n  Import settings: gomium --import  or  chrome://settings/importData\n", exePath, filepath.Join(appDir, "gomium.desktop"))
	return nil
}

func uninstallGomium(r *Run, _ []string) error {
	switch runtime.GOOS {
	case "windows":
		localApp := os.Getenv("LOCALAPPDATA")
		installDir := filepath.Join(localApp, "Gomium")
		ps := fmt.Sprintf(`
$ErrorActionPreference = 'SilentlyContinue'
Get-Process gomium | Where-Object { $_.Path -eq '%s' } | Stop-Process -Force
Remove-Item -Force (Join-Path ([Environment]::GetFolderPath('Desktop')) 'Gomium.lnk')
Remove-Item -Force (Join-Path ([Environment]::GetFolderPath('Programs')) 'Gomium.lnk')
Remove-Item -Recurse -Force 'HKCU:\Software\Classes\GomiumHTML'
Remove-Item -Recurse -Force 'HKCU:\Software\Clients\StartMenuInternet\Gomium'
Remove-ItemProperty -Path 'HKCU:\Software\RegisteredApplications' -Name 'Gomium'
Remove-Item -Recurse -Force 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Uninstall\Gomium'
$uPath = [Environment]::GetEnvironmentVariable('Path', 'User')
if ($uPath) {
    $kept = ($uPath -split ';') | Where-Object { $_ -and $_ -ne '%s' }
    [Environment]::SetEnvironmentVariable('Path', ($kept -join ';'), 'User')
}
Remove-Item -Recurse -Force '%s'
`, filepath.Join(installDir, "gomium.exe"), installDir, installDir)
		return r.Quiet(nil, "powershell", "-NoProfile", "-Command", ps)
	case "darwin":
		home, _ := os.UserHomeDir()
		_ = os.RemoveAll("/Applications/Gomium.app")
		if home != "" {
			_ = os.RemoveAll(filepath.Join(home, "Applications", "Gomium.app"))
			_ = os.Remove(filepath.Join(home, ".local", "bin", "gomium"))
		}
		fmt.Println("uninstalled Gomium")
		return nil
	default:
		home, _ := os.UserHomeDir()
		if home != "" {
			_ = os.Remove(filepath.Join(home, ".local", "bin", "gomium"))
			_ = os.Remove(filepath.Join(home, ".local", "share", "applications", "gomium.desktop"))
			_ = os.Remove(filepath.Join(home, ".local", "share", "icons", "hicolor", "512x512", "apps", "gomium.png"))
		}
		fmt.Println("uninstalled Gomium")
		return nil
	}
}

func distGomium(r *Run, _ []string) error {
	return dist(r, []distItem{{name: "gomium", pkg: "./cmd/godeep"}}, []string{
		"tools/install-gomium.ps1",
		"tools/install-gomium.sh",
	})
}
