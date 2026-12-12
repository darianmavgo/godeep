package godev

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
)

// board is a bare-metal board's link addresses (board/*/mem.go).
type board struct {
	textStart, ramBase, tags string
}

var boards = map[string]board{
	// board/virt (Parallels): TEXT_START = RAM base (0x40000000) + 0x10000
	"virt": {"0x40010000", "0x40000000", ""},
	// board/applem1: RAM at DRAM base (1 TB) + 4 GB, kernel 1 MB in
	// (entry_arm64.s IMAGE_BASE = TEXT_START - 0x1000)
	"applem1": {"0x10100100000", "0x10100000000", "applem1"},
}

func boardOf(r *Run) board {
	if b, ok := boards[r.V("BOARD")]; ok {
		return b
	}
	return boards["virt"]
}

// hostBin is bin/GOOS-GOARCH for this host.
func hostBin() string { return "bin/" + runtime.GOOS + "-" + runtime.GOARCH }

func exe(goos string) string {
	if goos == "windows" {
		return ".exe"
	}
	return ""
}

func (r *Run) kernelPath(boardName string) string {
	return "bin/godeep-arm64/godeep-" + boardName + ".elf"
}

func (r *Run) imagePath(boardName string) string {
	return "bin/godeep-arm64/godeep-" + boardName + ".img"
}

// godeepEnv is the environment for the GOOS=godeep toolchain. GOROOT:
// mise (Omarchy) exports the host Go's. preemptibleloops: a preemption
// check on every loop back-edge, so stop-the-world and the 10 ms timeslice
// reach a busy core without an interrupt (the Mac has none yet).
func (r *Run) godeepEnv() []string {
	return []string{
		"GOROOT=" + filepath.Dir(filepath.Dir(r.V("GODEEP_GO"))),
		"GOOS=godeep", "GOARCH=arm64", "GOEXPERIMENT=simd,preemptibleloops",
	}
}

// gitShortCommit reads the checked-out HEAD short SHA from .git without spawning git.
func gitShortCommit(root string) string {
	headBytes, err := os.ReadFile(filepath.Join(root, ".git", "HEAD"))
	if err != nil {
		return ""
	}
	head := strings.TrimSpace(string(headBytes))
	sha := head
	if strings.HasPrefix(head, "ref:") {
		ref := strings.TrimSpace(strings.TrimPrefix(head, "ref:"))
		if b, err := os.ReadFile(filepath.Join(root, ".git", filepath.FromSlash(ref))); err == nil {
			sha = strings.TrimSpace(string(b))
		} else if packed, err := os.ReadFile(filepath.Join(root, ".git", "packed-refs")); err == nil {
			for _, line := range strings.Split(string(packed), "\n") {
				line = strings.TrimSpace(line)
				if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "^") {
					continue
				}
				fields := strings.Fields(line)
				if len(fields) >= 2 && fields[1] == ref {
					sha = fields[0]
					break
				}
			}
		}
	}
	if len(sha) >= 7 && !strings.HasPrefix(sha, "ref:") {
		return sha[:7]
	}
	return ""
}

// tsnetOverlay generates a Go -overlay JSON mapping tailscale.com/net/tstun's
// wrap_injection_errno.go (whose !tamago tag collides with tamago) to our
// GOOS=godeep stub so tailscale.com/tsnet compiles natively on bare metal.
func (r *Run) tsnetOverlay() (path string, cleanup func(), err error) {
	stub := r.Path("tools/godeep-overlay/tstun_errno.go")
	if _, err := os.Stat(stub); err != nil {
		return "", nil, nil
	}
	goBin, err := goPath()
	if err != nil {
		goBin = r.V("GODEEP_GO")
	}
	modPkgDir := func(pkg string) (string, error) {
		cmd := exec.CommandContext(r.ctx, goBin, "list", "-f", "{{.Dir}}", pkg)
		cmd.Dir = r.root
		out, err := cmd.Output()
		if err != nil {
			return "", fmt.Errorf("locate %s for overlay: %w", pkg, err)
		}
		return strings.TrimSpace(string(out)), nil
	}
	tstunDir, err := modPkgDir("tailscale.com/net/tstun")
	if err != nil {
		return "", nil, err
	}
	neterrDir, err := modPkgDir("tailscale.com/net/neterror")
	if err != nil {
		return "", nil, err
	}
	// go-git (the shell's git): billy's osfs and go-git's worktree have
	// per-GOOS files with no GOOS=godeep case.
	osfsDir, err := modPkgDir("github.com/go-git/go-billy/v5/osfs")
	if err != nil {
		return "", nil, err
	}
	gitDir, err := modPkgDir("github.com/go-git/go-git/v5")
	if err != nil {
		return "", nil, err
	}
	overlay := struct {
		Replace map[string]string
	}{
		Replace: map[string]string{
			filepath.Join(tstunDir, "wrap_injection_errno.go"): stub,
			filepath.Join(neterrDir, "neterror_godeep.go"):     r.Path("tools/godeep-overlay/neterror_godeep.go"),
			filepath.Join(osfsDir, "os_posix.go"):              r.Path("tools/godeep-overlay/osfs_godeep.go"),
			filepath.Join(gitDir, "worktree_godeep.go"):        r.Path("tools/godeep-overlay/worktree_godeep.go"),
		},
	}
	bs, err := json.Marshal(overlay)
	if err != nil {
		return "", nil, err
	}
	f, err := os.CreateTemp("", "godeep-overlay-*.json")
	if err != nil {
		return "", nil, err
	}
	if _, err := f.Write(bs); err != nil {
		f.Close()
		os.Remove(f.Name())
		return "", nil, err
	}
	f.Close()
	return f.Name(), func() { os.Remove(f.Name()) }, nil
}

// forkTests are packages godeep wrote inside its forks of other modules
// (third_party), which go test ./... doesn't reach.
var forkTests = []string{"gioui.org/cpurender"}

func init() {
	add("test", "host tests: nofakes, go vet ./..., go test ./... and godeep's packages in its forks", func(r *Run, _ []string) error {
		if err := r.Go(nil, "run", "./cmd/godeep", "nofakes"); err != nil {
			return err
		}
		if err := r.Go(nil, "vet", "./..."); err != nil {
			return err
		}
		if err := r.Go(nil, "test", "./..."); err != nil {
			return err
		}
		// ./... stops at third_party's modules: test what godeep added there.
		return r.Go(nil, append([]string{"test"}, forkTests...)...)
	})

	add("goroot.zip", "the in-kernel go command's GOROOT (apps/gocmd/goroot.zip), when missing or of an older layout", func(r *Run, _ []string) error {
		if gorootZipCurrent(r.Path("apps/gocmd/goroot.zip")) {
			return nil
		}
		return r.Go(nil, "run", "./cmd/godeep", "gorootzip", "-go", r.V("GODEEP_GO"), "-o", "apps/gocmd/goroot.zip")
	})

	add("kernel", "bin/godeep-arm64/godeep-$BOARD.elf (GOOS=godeep GOARCH=arm64)", func(r *Run, _ []string) error {
		if err := r.Need("keys", "secrets", "goroot.zip"); err != nil {
			return err
		}
		if r.V("BOARD") == "applem1" && !r.On("NOFW") {
			missing := missingMacFirmware(r.root)
			if len(missing) > 0 {
				// godeep.db keeps a copy (make firmware).
				if _, err := restoreFirmware(r); err != nil {
					fmt.Fprintln(os.Stderr, err)
				}
				missing = missingMacFirmware(r.root)
			}
			if len(missing) > 0 && runtime.GOOS == "darwin" && strings.Contains(strings.Join(missing, ","), "btbcm") {
				// macOS has this Mac's Bluetooth firmware: copy it in (make btfw).
				if err := copyMacBTFirmware(r.root); err != nil {
					fmt.Fprintln(os.Stderr, err)
				}
				missing = missingMacFirmware(r.root)
			}
			if len(missing) == 0 {
				if _, err := saveFirmware(r); err != nil {
					fmt.Fprintln(os.Stderr, err)
				}
			}
			if len(missing) > 0 {
				return fmt.Errorf("kernel: the Mac's image would have no %s firmware (gitignored, so a fresh checkout has none): godeep.db has no copy (make firmware): run make native on Omarchy (it copies it from /lib/firmware/brcm), on macOS make wififw and make btfw copy them from macOS, or copy drivers/broadcom/{brcmfmac,btbcm}/fw/ from a checkout that has it; NOFW=1 builds without it", strings.Join(missing, " or "))
			}
		}
		b := boardOf(r)
		ld := r.V("GODEEP_LDFLAGS")
		if ld == "" {
			ld = "-s -w -T " + b.textStart + " -R 0x1000"
		}
		if sha := gitShortCommit(r.root); sha != "" {
			ld += " -X godeep/kernel.Commit=" + sha
		}
		// The go command and its tools run in the kernel (apps/gocmd), each
		// run with its packages as a new process has them.
		ld += " -fresh=" + goFresh
		if r.On("NOGC") {
			ld += " -X main.noGC=1"
		}
		tags := "tamago"
		if extra := r.V("GODEEP_TAGS"); extra != "" {
			tags = extra + ",tamago"
		}
		overlay, cleanup, err := r.tsnetOverlay()
		if err != nil {
			return err
		}
		if cleanup != nil {
			defer cleanup()
		}
		args := []string{"build", "-tags", tags}
		if overlay != "" {
			args = append(args, "-overlay", overlay)
		}
		args = append(args, "-trimpath", "-ldflags", ld, "-o", r.kernelPath(r.V("BOARD")), "./cmd/godeep")
		return r.Cmd(r.godeepEnv(), r.V("GODEEP_GO"), args...)
	})

	add("image", "bin/godeep-arm64/godeep-$BOARD.img: the arm64 Linux-style Image (Parallels efiboot, m1n1)", func(r *Run, _ []string) error {
		if err := r.Need("kernel"); err != nil {
			return err
		}
		n := r.V("BOARD")
		return r.Go(nil, "run", "./cmd/godeep", "mkimage", "-ram", boardOf(r).ramBase, "-o", r.imagePath(n), r.kernelPath(n))
	})

	add("hosted", "bin/GOOS-GOARCH/godeep for this host", func(r *Run, _ []string) error {
		args := []string{"build"}
		if sha := gitShortCommit(r.root); sha != "" {
			args = append(args, "-ldflags", "-X godeep/kernel.Commit="+sha)
		}
		args = append(args, "-o", hostBin()+"/godeep"+exe(runtime.GOOS), "./cmd/godeep")
		return r.Go(nil, args...)
	})

	add("macapp", "run godeep as an ordinary program here (sshd on 127.0.0.1:$SSH_PORT); on macOS also bin/darwin-*/GoDeep.app and godeep.dmg", func(r *Run, _ []string) error {
		if err := r.Need("keys", "hosted"); err != nil {
			return err
		}
		bin := hostBin() + "/godeep" + exe(runtime.GOOS)
		if runtime.GOOS == "darwin" {
			if err := macApp(r, bin); err != nil {
				return err
			}
			if err := macDMG(r); err != nil {
				return err
			}
		}
		return r.Cmd(nil, r.Path(bin))
	})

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

	add("everywhere64", "godeep for every 64-bit GOOS/GOARCH Go supports, then both bare-metal images", everywhere64)

	add("logo", "every logo and icon from godeep_logo.png (tools/mklogo)", func(r *Run, _ []string) error {
		return r.Go(nil, "run", "./cmd/godeep", "mklogo")
	})
	add("clipd", "macOS clipboard bridge for godeep (:5641)", func(r *Run, _ []string) error {
		return r.Go(nil, "run", "./cmd/godeep", "clipd")
	})
	add("logrecv", "receive godeep's real-time logs, stacks and MJPEG", func(r *Run, _ []string) error {
		return r.Go(nil, "run", "./cmd/godeep", "logrecv")
	})
	gooutside := func(sub string) func(r *Run, _ []string) error {
		return func(r *Run, _ []string) error {
			if sub == "" {
				sub = r.V("GOOUTSIDE_SUB")
			}
			args := []string{"run", "./cmd/godeep", "gooutside", r.V("GOOUTSIDE_ADDR"), sub}
			if sub == "exec" {
				cmd := r.V("CMD")
				if cmd == "" {
					cmd = "ps"
				}
				args = append(args, cmd)
			}
			return r.Go(nil, args...)
		}
	}
	add("gooutside", "godeep-hosted gooutside $GOOUTSIDE_SUB on $GOOUTSIDE_ADDR (exec: CMD, default ps)", gooutside(""))
	add("gooutside-view", "godeep-hosted gooutside view", gooutside("view"))
	add("gooutside-demo", "godeep-hosted gooutside demo", gooutside("demo"))

	add("linuxref", "import an Omarchy capture into testdata/linuxref and regenerate docs/mac/LinuxCoverage.md", func(r *Run, _ []string) error {
		return r.Go(nil, "run", "./cmd/godeep", "linuxref", "all", "-from", filepath.Join(r.V("GODEEPDATA_MNT"), "omarchy"))
	})

	add("omarchy-kit", "copy tools/omarchy/*.sh onto GODEEPDATA, to run from Omarchy", func(r *Run, _ []string) error {
		mnt := r.V("GODEEPDATA_MNT")
		if fi, err := os.Stat(mnt); err != nil || !fi.IsDir() {
			return fmt.Errorf("%s isn't mounted", mnt)
		}
		dst := filepath.Join(mnt, "godeep-omarchy")
		if err := os.MkdirAll(dst, 0o755); err != nil {
			return err
		}
		files, _ := filepath.Glob(r.Path("tools/omarchy/*.sh"))
		for _, f := range files {
			if err := copyFile(f, filepath.Join(dst, filepath.Base(f)), 0o755); err != nil {
				return err
			}
		}
		fmt.Println("omarchy-kit: in Omarchy: sudo sh /mnt/godeepdata/godeep-omarchy/setup.sh --boot-trace (docs/mac/UseOmarchy.md)")
		return nil
	})

	add("adt", "this Mac's Apple Device Tree from macOS (ADT_DEPTH, ADT_NAME, ADT_VERBOSE)", func(r *Run, _ []string) error {
		args := []string{"-p", "IODeviceTree"}
		if d := r.V("ADT_DEPTH"); d != "" {
			args = append(args, "-d", d)
		}
		if n := r.V("ADT_NAME"); n != "" {
			args = append(args, "-n", n)
		}
		if r.On("ADT_VERBOSE") {
			args = append(args, "-l")
		}
		return r.Quiet(nil, "ioreg", args...)
	})

	add("goos-godeep-goarch-arm64", "build (or rebuild) the GOOS=godeep toolchain in $GODEEP_GO_SRC", func(r *Run, _ []string) error {
		src := filepath.Join(r.V("GODEEP_GO_SRC"), "src")
		if _, err := os.Stat(src); err != nil {
			return fmt.Errorf("%s not found: the toolchain source is part of the godeep repo (goos-godeep-goarch-arm64/); is GODEEP_GO_SRC right?", src)
		}
		name, args := "./make.bash", []string(nil)
		if runtime.GOOS == "windows" {
			name, args = "cmd", []string{"/c", "make.bat"}
		}
		fmt.Fprintln(os.Stderr, "cd", src, "&&", name, strings.Join(args, " "))
		c := r.cmdIn(src, name, args...)
		c.Stdout, c.Stderr = io.Discard, os.Stderr
		if err := c.Run(); err != nil {
			return err
		}
		fmt.Println(filepath.Join(r.V("GODEEP_GO_SRC"), "bin/go"+exe(runtime.GOOS)) + ": GOOS=godeep GOARCH=arm64 toolchain ready")
		return nil
	})

	add("check", "the Parallels tests (boots the VM; REUSE=1, LOOK=0)", func(r *Run, _ []string) error { return r.Do("check-parallels") })
	add("check-parallels", "same as check", func(r *Run, _ []string) error {
		args := []string{"test", "-tags", "parallels", "-v", "-count=1", "-timeout", "30m", "./tests/parallels/", "-args",
			"-look=" + fmt.Sprint(r.V("LOOK") != "0")}
		if r.On("REUSE") {
			args = append(args, "-reuse")
		}
		return r.Go(nil, args...)
	})
	add("check-omarchy", "on Omarchy: the capture kit and the Linux reference tests (sudo)", func(r *Run, _ []string) error {
		gobin, err := goPath()
		if err != nil {
			return err
		}
		return r.Cmd(nil, "sudo", "-E", "env", "PATH="+os.Getenv("PATH"), gobin, "test", "-tags", "omarchy", "-v", "-count=1", "-timeout", "15m", "./tests/omarchy/")
	})
	add("check-native", "after a native boot: its selftest report and driver failures (LOG=FILE)", func(r *Run, _ []string) error {
		args := []string{"test", "-tags", "native", "-v", "-count=1", "./tests/native/"}
		if l := r.V("LOG"); l != "" {
			args = append(args, "-args", "-log="+l)
		}
		return r.Go(nil, args...)
	})

	add("check-focus", "this computer: is focus's site block really in force now (real godeep.db, hosts file, system resolver)", func(r *Run, _ []string) error {
		return r.Go(nil, "test", "-tags", "focus", "-v", "-count=1", "./tests/focus/")
	})

	add("check-web", "this computer, live internet: GoFar against real sites (mavgo.com, darianhickman.com, google.com/gmail), and flag localhost listeners for review", func(r *Run, _ []string) error {
		return r.Go(nil, "test", "-tags", "web", "-v", "-count=1", "./tests/web/")
	})

	add("clean", "remove bin/", func(r *Run, _ []string) error {
		fmt.Fprintln(os.Stderr, "rm -rf bin")
		return os.RemoveAll(r.Path("bin"))
	})
}

// macApp builds GoDeep.app next to the binary: opening it runs godeep in
// a Terminal window.
func macApp(r *Run, bin string) error {
	app := r.Path(hostBin() + "/GoDeep.app")
	if err := os.RemoveAll(app); err != nil {
		return err
	}
	for _, c := range []struct {
		src, dst string
		mode     os.FileMode
	}{
		{"tools/macapp/Info.plist", "Contents/Info.plist", 0o644},
		{"tools/macapp/GoDeep", "Contents/MacOS/GoDeep", 0o755},
		{bin, "Contents/MacOS/godeep", 0o755},
		{"assets/logo/godeep.icns", "Contents/Resources/godeep.icns", 0o644},
	} {
		if err := copyFile(r.Path(c.src), filepath.Join(app, c.dst), c.mode); err != nil {
			return err
		}
	}
	now := time.Now()
	os.Chtimes(app, now, now)
	fmt.Println(hostBin() + "/GoDeep.app: built (drag it to /Applications or the Dock)")
	return nil
}

// copyFile copies src to dst, making dst's directory.
func copyFile(src, dst string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// writeIfChanged writes b to path unless it already holds exactly b, so
// a go:embed of it doesn't rebuild for nothing.
func writeIfChanged(path string, b []byte, mode os.FileMode) error {
	if old, err := os.ReadFile(path); err == nil && string(old) == string(b) {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, b, mode)
}

// result is one cross build's outcome.
type result struct {
	target, out, note string
	err               error
}

// crossBuild builds pkg for each GOOS/GOARCH in parallel (one go build per
// core) and prints a line for each. skip says why a target isn't built ("": build it).
func crossBuild(r *Run, pkg string, list []string, out func(goos, goarch string) string, skip func(goos, goarch string) string, flags ...string) error {
	results := make([]result, len(list))
	sem := make(chan struct{}, runtime.NumCPU())
	var wg sync.WaitGroup
	for i, t := range list {
		goos, goarch, _ := strings.Cut(t, "/")
		results[i].target = t
		if skip != nil {
			if why := skip(goos, goarch); why != "" {
				results[i].note = why
				continue
			}
		}
		o := out(goos, goarch)
		results[i].out = o
		wg.Go(func() {
			sem <- struct{}{}
			defer func() { <-sem }()
			cgo := os.Getenv("CGO_ENABLED")
			if v := r.V("CGO_ENABLED"); v != "" {
				cgo = v
			}
			if cgo == "" {
				cgo = "0"
			}
			args := append([]string{"build", "-trimpath"}, flags...)
			args = append(args, "-o", o, pkg)
			c := r.cmdIn(r.root, "go", args...)
			c.Env = append(c.Env, "GOOS="+goos, "GOARCH="+goarch, "CGO_ENABLED="+cgo)
			b, err := c.CombinedOutput()
			if err != nil {
				results[i].err = fmt.Errorf("%v\n%s", err, indent(string(b)))
			}
		})
	}
	wg.Wait()
	failed := 0
	for _, res := range results {
		switch {
		case res.note != "":
			fmt.Printf("  skip %-18s %s\n", res.target, res.note)
		case res.err != nil:
			failed++
			fmt.Printf("  FAIL %-18s %v\n", res.target, res.err)
		default:
			fmt.Printf("  ok   %-18s %s\n", res.target, res.out)
		}
	}
	if failed > 0 {
		return fmt.Errorf("%d of %d builds failed", failed, len(list))
	}
	return nil
}

func indent(s string) string {
	s = strings.TrimSpace(s)
	return "       " + strings.ReplaceAll(s, "\n", "\n       ")
}

// distTargets are the release platforms of bin/dist.
var distTargets = []string{"windows/amd64", "windows/arm64", "darwin/arm64", "darwin/amd64", "linux/amd64", "linux/arm64"}

// distItem is one program published into bin/dist.
type distItem struct {
	name string // file name before -GOOS-GOARCH
	pkg  string // package to build
}

// dist builds each item for distTargets into bin/dist (flat names), adds
// extra files, and writes SHA256SUMS.txt (shasum -a 256's format).
func dist(r *Run, apps []distItem, extra []string) error {
	var names []string
	for _, app := range apps {
		err := crossBuild(r, app.pkg, distTargets, func(goos, goarch string) string {
			return "bin/dist/" + app.name + "-" + goos + "-" + goarch + exe(goos)
		}, nil, "-ldflags", "-s -w")
		if err != nil {
			return err
		}
		for _, t := range distTargets {
			goos, goarch, _ := strings.Cut(t, "/")
			names = append(names, app.name+"-"+goos+"-"+goarch+exe(goos))
		}
	}
	for _, e := range extra {
		if err := copyFile(r.Path(e), r.Path("bin/dist/"+filepath.Base(e)), 0o644); err != nil {
			return err
		}
		names = append(names, filepath.Base(e))
	}
	sort.Strings(names)
	var sums strings.Builder
	for _, n := range names {
		f, err := os.Open(r.Path("bin/dist/" + n))
		if err != nil {
			return err
		}
		h := sha256.New()
		_, err = io.Copy(h, f)
		f.Close()
		if err != nil {
			return err
		}
		fmt.Fprintf(&sums, "%s  %s\n", hex.EncodeToString(h.Sum(nil)), n)
	}
	if err := os.WriteFile(r.Path("bin/dist/SHA256SUMS.txt"), []byte(sums.String()), 0o644); err != nil {
		return err
	}
	fmt.Println("bin/dist/SHA256SUMS.txt")
	return nil
}

// arches64 are the 64-bit architectures everywhere64 builds for.
var arches64 = map[string]bool{"amd64": true, "arm64": true, "loong64": true, "mips64": true, "mips64le": true,
	"ppc64": true, "ppc64le": true, "riscv64": true, "s390x": true, "wasm": true}

// needsCgo: these link only with cgo (an Android NDK or Xcode's iOS SDK as CC).
var needsCgo = map[string]bool{"android/amd64": true, "ios/amd64": true, "ios/arm64": true}

// everywhere64: godeep-hosted for every 64-bit platform this Go supports
// (go tool dist list), each in bin/GOOS-GOARCH/ (.exe on Windows, .wasm
// for wasm), then both bare-metal images. js/wasm runs under Node with
// wasm_exec.js; wasip1/wasm under a WASI runtime (wasmtime, wazero).
func everywhere64(r *Run, _ []string) error {
	if err := r.Need("keys"); err != nil {
		return err
	}
	out, err := r.Output("go", "tool", "dist", "list")
	if err != nil {
		return err
	}
	var list []string
	for _, t := range strings.Fields(out) {
		if _, arch, ok := strings.Cut(t, "/"); ok && arches64[arch] {
			list = append(list, t)
		}
	}
	cgo := r.V("CGO_ENABLED") == "1" || os.Getenv("CGO_ENABLED") == "1"
	err = crossBuild(r, "./cmd/godeep", list, func(goos, goarch string) string {
		ext := exe(goos)
		if goarch == "wasm" {
			ext = ".wasm"
		}
		return "bin/" + goos + "-" + goarch + "/godeep" + ext
	}, func(goos, goarch string) string {
		if needsCgo[goos+"/"+goarch] && !cgo {
			return "links only with cgo (CGO_ENABLED=1 and a CC for it)"
		}
		return ""
	})
	if err != nil {
		return err
	}
	for _, b := range []string{"virt", "applem1"} {
		if err := r.With("BOARD", b).Do("image"); err != nil {
			return err
		}
	}
	fmt.Println("everywhere64: built, plus bin/godeep-arm64/godeep-{virt,applem1}.img")
	return nil
}

// goFresh is the kernel's -fresh link flag: the go command's packages are
// reset for each go command, and its tools' for each run of a tool
// (cmd/internal/fresh.GoCommand in the toolchain; cmd/go/inproc).
const goFresh = "cmd/go/invoke;cmd/compile/invoke,cmd/asm/invoke,cmd/link/invoke"

// gorootZipCurrent reports whether the zip exists with entries relative to
// GOROOT (src/..., pkg/include/...); older ones were relative to src.
func gorootZipCurrent(path string) bool {
	zr, err := zip.OpenReader(path)
	if err != nil {
		return false
	}
	defer zr.Close()
	for _, f := range zr.File {
		if strings.HasPrefix(f.Name, "pkg/include/") {
			return true
		}
	}
	return false
}
