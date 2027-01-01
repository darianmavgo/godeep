//go:build !godeep

// Command godeep runs the godeep kernel as an ordinary host process, or
// dispatches one of its built-in subcommands (gooutside, godev, gomium, sqliter,
// and the host tools under tools/*).
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"godeep/apps/focus"
	"godeep/apps/keybind"
	"godeep/apps/winshell"
	"godeep/board/hosted"
	"godeep/cmd/godev"
	"godeep/cmd/gomium"
	"godeep/cmd/sqliter"
	"godeep/kernel"
	"godeep/pkg/gooutside"
	"godeep/tools/agxlayout"
	"godeep/tools/anylinuxfs"
	"godeep/tools/btbond"
	"godeep/tools/clipd"
	"godeep/tools/efiboot/mkdtb"
	"godeep/tools/fsckpart"
	"godeep/tools/goboot"
	"godeep/tools/gorootzip"
	"godeep/tools/linuxref"
	"godeep/tools/logrecv"
	"godeep/tools/m1n1boot"
	"godeep/tools/mkdisk"
	"godeep/tools/mkimage"
	"godeep/tools/mkkeybindings"
	"godeep/tools/mklogo"
	"godeep/tools/ninepd"
	"godeep/tools/nofakes"
	"godeep/tools/omarchystyle"
	"godeep/tools/pdlook"
	"godeep/tools/pngpix"
	"godeep/tools/uictl"
	"godeep/tools/wifinet"
)

var subcommands = map[string]func(){
	"godev":         godev.Main,
	"focus-root":    focus.RootMain, // a focus block's administrator side (apps/focus root.go)
	"keybind":       keybind.Main,
	"winshell":      winshell.Main,
	"gomium":        gomium.Main,
	"gofar":         gomium.Main, // its name until 2026-12-24
	"webterm":       gomium.WebTermMain,
	"gotable":       sqliter.Main, // GoTable, until 2026-12-24
	"sqliter":       sqliter.Main,
	"agxlayout":     agxlayout.Main,
	"anylinuxfs":    anylinuxfs.Main,
	"btbond":        btbond.Main,
	"clipd":         clipd.Main,
	"mkdtb":         mkdtb.Main,
	"fsckpart":      fsckpart.Main,
	"goboot":        goboot.Main,
	"gorootzip":     gorootzip.Main,
	"linuxref":      linuxref.Main,
	"logrecv":       logrecv.Main,
	"m1n1boot":      m1n1boot.Main,
	"mkdisk":        mkdisk.Main,
	"mkimage":       mkimage.Main,
	"mkkeybindings": mkkeybindings.Main,
	"mklogo":        mklogo.Main,
	"ninepd":        ninepd.Main,
	"nofakes":       nofakes.Main,
	"omarchystyle":  omarchystyle.Main,
	"pdlook":        pdlook.Main,
	"pngpix":        pngpix.Main,
	"uictl":         uictl.Main,
	"wifinet":       wifinet.Main,
}

func main() {
	// Dispatch subcommands before flag.Parse so `godeep <subcmd> ...` does not boot the kernel.
	if len(os.Args) > 1 {
		sub := os.Args[1]
		if sub == "gooutside" {
			os.Exit(gooutside.CLI(os.Args[2:]))
		}
		if fn, ok := subcommands[sub]; ok {
			os.Args = append([]string{os.Args[0] + " " + sub}, os.Args[2:]...)
			fn()
			return
		}
	}

	// A copy or link named gomium is the browser alone: programs that start one, such as Puppeteer,
	// give it Chromium's switches and nothing before them.
	if name := strings.ToLower(filepath.Base(os.Args[0])); strings.TrimSuffix(name, ".exe") == "gomium" {
		gomium.Main()
		return
	}

	headless := flag.Bool("headless", false, "run without opening a GUI window")
	tray := flag.Bool("tray", false, "run in the background: the native UI's control channel (Windows named pipe, Linux $XDG_RUNTIME_DIR/godeep/control.sock, macOS $TMPDIR/godeep/control.sock) and, on Windows and Linux, a tray icon (on macOS GoDeep.app owns the menu bar icon)")
	uiFD := flag.Int("ui-fd", 0, "inherited AF_UNIX socket to a native UI (docs/os/UILink.md); the UI closing it powers godeep off")
	flag.Parse()
	if *uiFD != 0 {
		os.Setenv("GODEEP_UI_FD", strconv.Itoa(*uiFD))
	}

	if *tray {
		if err := hosted.RunTray(context.Background(), kernel.Boot); err != nil {
			fmt.Fprintln(os.Stderr, "godeep:", err)
			os.Exit(1)
		}
		return
	}

	if err := hosted.Run(context.Background(), *headless, kernel.Boot); err != nil {
		fmt.Fprintln(os.Stderr, "godeep:", err)
		os.Exit(1)
	}
}
