package godev

import (
	"fmt"
	"runtime"
)

// Release builds: the macOS disk image, the Omarchy package, and the static
// binaries published in bin/dist. crossBuild and dist live with the kernel
// image helpers; these targets are the commands that call them.

func init() {
	add("dmg", "bin/darwin-GOARCH/godeep.dmg installer image (macOS host)", func(r *Run, _ []string) error {
		if runtime.GOOS != "darwin" {
			return fmt.Errorf("dmg: creating godeep.dmg requires macOS (hdiutil)")
		}
		if err := r.Need("keys", "hosted"); err != nil {
			return err
		}
		if err := macApp(r, hostBin()+"/godeep"); err != nil {
			return err
		}
		return macDMG(r)
	})
	add("omarchy-pkg", "Arch/Omarchy pacman package (bin/linux-GOARCH/godeep-*.pkg.tar.gz)", func(r *Run, _ []string) error {
		arch := r.V("ARCH")
		if arch == "" {
			arch = "arm64"
		}
		return buildArchPkg(r, arch)
	})
	add("gooutside-dist", "static godeep binaries (with gooutside subcommand) in bin/dist with SHA256SUMS.txt", func(r *Run, _ []string) error {
		return dist(r, []distItem{{name: "godeep", pkg: "./cmd/godeep"}}, nil)
	})
	add("debug-dist", "static godeep binaries (with logrecv and gooutside subcommands) and the Windows installer in bin/dist", func(r *Run, _ []string) error {
		return dist(r, []distItem{
			{name: "godeep", pkg: "./cmd/godeep"},
		}, []string{"tools/install-windows-debug.ps1"})
	})
}
