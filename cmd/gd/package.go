package main

import (
	"archive/tar"
	"compress/gzip"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// macDMG packages bin/darwin-GOARCH/GoDeep.app into bin/darwin-GOARCH/godeep.dmg
// using macOS's built-in hdiutil, with an /Applications symlink for drag-to-install.
func macDMG(r *Run) error {
	stage, err := os.MkdirTemp("", "godeep-dmg-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)

	appSrc := r.Path(hostBin() + "/GoDeep.app")
	appDst := filepath.Join(stage, "GoDeep.app")
	if err := copyDir(appSrc, appDst); err != nil {
		return fmt.Errorf("stage GoDeep.app: %w", err)
	}
	_ = os.Symlink("/Applications", filepath.Join(stage, "Applications"))

	dmg := r.Path(hostBin() + "/godeep.dmg")
	_ = os.Remove(dmg)
	if err := r.Cmd(nil, "hdiutil", "create",
		"-volname", "GoDeep",
		"-srcfolder", stage,
		"-ov",
		"-format", "UDZO",
		dmg,
	); err != nil {
		return err
	}
	fmt.Println(hostBin() + "/godeep.dmg: built")
	return nil
}

func copyDir(src, dst string) error {
	return filepath.Walk(src, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if info.IsDir() {
			return os.MkdirAll(target, info.Mode())
		}
		return copyFile(path, target, info.Mode())
	})
}

// buildArchPkg cross-builds godeep for linux/<goarch> and writes a pacman-installable
// Arch/Omarchy Linux package (bin/linux-<goarch>/godeep-0.1.0-1-<arch>.pkg.tar.gz)
// in pure Go without requiring makepkg.
func buildArchPkg(r *Run, goarch string) error {
	archName := goarch
	switch goarch {
	case "arm64":
		archName = "aarch64"
	case "amd64":
		archName = "x86_64"
	}

	outDir := "bin/linux-" + goarch
	binRel := outDir + "/godeep"
	if err := r.Go([]string{"CGO_ENABLED=0", "GOOS=linux", "GOARCH=" + goarch},
		"build", "-o", binRel, "./cmd/godeep-hosted"); err != nil {
		return err
	}

	binBytes, err := os.ReadFile(r.Path(binRel))
	if err != nil {
		return err
	}

	desktop := []byte(`[Desktop Entry]
Name=GoDeep
Comment=GoDeep OS & SQLite Studio
Exec=/usr/bin/godeep
Type=Application
Terminal=false
Categories=Development;System;
`)

	const pkgVer = "0.1.0-1"
	totalSize := len(binBytes) + len(desktop)
	pkgInfo := fmt.Sprintf(`pkgname = godeep
pkgbase = godeep
pkgver = %s
pkgdesc = GoDeep OS in pure Go
url = https://github.com/darianmavgo/godeep
builddate = %d
packager = godeep <godeep@localhost>
size = %d
arch = %s
license = MIT
`, pkgVer, time.Now().Unix(), totalSize, archName)

	pkgRel := fmt.Sprintf("%s/godeep-%s-%s.pkg.tar.gz", outDir, pkgVer, archName)
	f, err := os.Create(r.Path(pkgRel))
	if err != nil {
		return err
	}
	defer f.Close()

	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	now := time.Now()

	writeEntry := func(name string, mode int64, data []byte) error {
		hdr := &tar.Header{
			Name:    name,
			Mode:    mode,
			Size:    int64(len(data)),
			ModTime: now,
		}
		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}
		_, err := tw.Write(data)
		return err
	}

	if err := writeEntry(".PKGINFO", 0o644, []byte(pkgInfo)); err != nil {
		return err
	}
	if err := writeEntry("usr/bin/godeep", 0o755, binBytes); err != nil {
		return err
	}
	if err := writeEntry("usr/share/applications/godeep.desktop", 0o644, desktop); err != nil {
		return err
	}

	if err := tw.Close(); err != nil {
		return err
	}
	if err := gz.Close(); err != nil {
		return err
	}

	fmt.Printf("%s: built (install on Omarchy with: sudo pacman -U %s)\n", pkgRel, filepath.Base(pkgRel))
	return nil
}
