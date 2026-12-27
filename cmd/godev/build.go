package godev

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/base64"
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

	"godeep/internal/kernelbuild"
)

// board is a bare-metal board's link addresses; the shell's build command
// on GoDeep uses the same table (internal/kernelbuild).
type board = kernelbuild.Board

var boards = kernelbuild.Boards

func boardOf(r *Run) board {
	if b, ok := boards[r.V("BOARD")]; ok {
		return b
	}
	return boards["virt"]
}

// hostBin is bin/GOOS-GOARCH for this host.
func hostBin() string { return "bin/" + runtime.GOOS + "-" + runtime.GOARCH }

// hostedLDFlags stamps kernel.Commit and kernel.CommitNote into a host godeep binary.
func hostedLDFlags(r *Run) []string {
	var parts []string
	if sha := gitShortCommit(r.root); sha != "" {
		parts = append(parts, "-X godeep/kernel.Commit="+sha)
	}
	if note := gitCommitNoteB64(r.root); note != "" {
		parts = append(parts, "-X godeep/kernel.CommitNote="+note)
	}
	if len(parts) == 0 {
		return nil
	}
	return []string{"-ldflags", strings.Join(parts, " ")}
}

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
// mise (Omarchy) exports the host Go's.
func (r *Run) godeepEnv() []string {
	return append([]string{"GOROOT=" + filepath.Dir(filepath.Dir(r.V("GODEEP_GO")))}, kernelbuild.Env()...)
}

// gitShortCommit reads the checked-out HEAD short SHA from .git without spawning git.
func gitShortCommit(root string) string {
	gitDir := gitDirOf(root)
	if gitDir == "" {
		return ""
	}
	headBytes, err := os.ReadFile(filepath.Join(gitDir, "HEAD"))
	if err != nil {
		return ""
	}
	head := strings.TrimSpace(string(headBytes))
	sha := head
	if strings.HasPrefix(head, "ref:") {
		ref := strings.TrimSpace(strings.TrimPrefix(head, "ref:"))
		common := gitCommonDir(gitDir)
		if b, err := os.ReadFile(filepath.Join(gitDir, filepath.FromSlash(ref))); err == nil {
			sha = strings.TrimSpace(string(b))
		} else if b, err := os.ReadFile(filepath.Join(common, filepath.FromSlash(ref))); err == nil {
			sha = strings.TrimSpace(string(b))
		} else if packed, err := os.ReadFile(filepath.Join(common, "packed-refs")); err == nil {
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
	if len(sha) >= 8 && !strings.HasPrefix(sha, "ref:") {
		return sha[:8]
	}
	return ""
}

// gitCommitNoteB64 returns the HEAD commit message and diffstat encoded with
// base64.RawURLEncoding so it passes safely through Go -ldflags -X without
// shell/whitespace quoting issues. Capped at 8 KiB before encoding.
func gitCommitNoteB64(root string) string {
	const maxBytes = 8192
	out, err := exec.Command("git", "-C", root, "log", "-1", "--stat", "--format=Commit: %H%nAuthor: %an%nDate:   %ad%n%n%B").Output()
	if err != nil {
		return ""
	}
	s := strings.TrimSpace(string(out))
	if s == "" {
		return ""
	}
	if len(s) > maxBytes {
		s = s[:maxBytes] + "\n... (truncated)"
	}
	return base64.RawURLEncoding.EncodeToString([]byte(s))
}

// gitDirOf returns the git directory of a checkout. A worktree's .git is a
// file that names that directory; a normal checkout's .git is the directory.
func gitDirOf(root string) string {
	p := filepath.Join(root, ".git")
	st, err := os.Stat(p)
	if err != nil {
		return ""
	}
	if st.IsDir() {
		return p
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return ""
	}
	dir, ok := strings.CutPrefix(strings.TrimSpace(string(b)), "gitdir:")
	if !ok {
		return ""
	}
	dir = strings.TrimSpace(dir)
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(root, dir)
	}
	return dir
}

// gitCommonDir is where a worktree keeps refs and packed-refs.
func gitCommonDir(gitDir string) string {
	b, err := os.ReadFile(filepath.Join(gitDir, "commondir"))
	if err != nil {
		return gitDir
	}
	dir := strings.TrimSpace(string(b))
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(gitDir, dir)
	}
	return dir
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
	// wazero's compiler (apps/wasm) gets its code pages from the board.
	wazeroDir, err := modPkgDir("github.com/tetratelabs/wazero")
	if err != nil {
		return "", nil, err
	}
	overlay := struct {
		Replace map[string]string
	}{
		Replace: map[string]string{
			filepath.Join(tstunDir, "wrap_injection_errno.go"):                      stub,
			filepath.Join(neterrDir, "neterror_godeep.go"):                          r.Path("tools/godeep-overlay/neterror_godeep.go"),
			filepath.Join(osfsDir, "os_posix.go"):                                   r.Path("tools/godeep-overlay/osfs_godeep.go"),
			filepath.Join(gitDir, "worktree_godeep.go"):                             r.Path("tools/godeep-overlay/worktree_godeep.go"),
			filepath.Join(wazeroDir, "internal", "platform", "mmap_unsupported.go"): r.Path("tools/godeep-overlay/wazero_mmap_godeep.go"),
			filepath.Join(wazeroDir, "internal", "sysfs", "unlink_unsupported.go"):  r.Path("tools/godeep-overlay/wazero_unlink_godeep.go"),
		},
	}
	if err := r.addModerncOverlay(modPkgDir, overlay.Replace); err != nil {
		return "", nil, err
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

// addModerncOverlay maps modernc.org/{memory,libc} OS-specific files
// for GOOS=godeep GOARCH=arm64 so modernc.org/sqlite compiles natively on bare metal.
func (r *Run) addModerncOverlay(modPkgDir func(string) (string, error), replace map[string]string) error {
	memDir, err := modPkgDir("modernc.org/memory")
	if err != nil {
		return nil // modernc not in module graph
	}
	libcDir, err := modPkgDir("modernc.org/libc")
	if err != nil {
		return err
	}

	replace[filepath.Join(memDir, "mmap_godeep.go")] = r.Path("tools/godeep-overlay/memory_godeep.go")
	replace[filepath.Join(libcDir, "libc_godeep.go")] = r.Path("tools/godeep-overlay/libc_godeep.go")
	if isattyDir, err := modPkgDir("github.com/mattn/go-isatty"); err == nil {
		replace[filepath.Join(isattyDir, "isatty_godeep.go")] = r.Path("tools/godeep-overlay/isatty_godeep.go")
	}

	// All 8 modernc.org/libc subpackages have pure-Go constants/types in *_linux_arm64.go
	// with no //go:build directive, so aliasing *_godeep_arm64.go directly compiles them.
	for _, sub := range []string{
		"modernc.org/libc/errno",
		"modernc.org/libc/limits",
		"modernc.org/libc/pthread",
		"modernc.org/libc/signal",
		"modernc.org/libc/stdio",
		"modernc.org/libc/sys/types",
		"modernc.org/libc/time",
		"modernc.org/libc/unistd",
	} {
		dir, err := modPkgDir(sub)
		if err != nil {
			return err
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			return err
		}
		for _, e := range entries {
			name := e.Name()
			if strings.HasSuffix(name, "_linux_arm64.go") && !strings.HasSuffix(name, "_test.go") {
				target := strings.TrimSuffix(name, "_linux_arm64.go") + "_godeep_arm64.go"
				replace[filepath.Join(dir, target)] = filepath.Join(dir, name)
			}
		}
	}
	return nil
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
		if r.On("FULL") {
			if err := r.Go(nil, "test", "./..."); err != nil {
				return err
			}
			return r.Go(nil, append([]string{"test"}, forkTests...)...)
		}
		out, err := r.Output("go", "list", "./...")
		if err != nil {
			return err
		}
		var pkgs []string
		for _, p := range strings.Fields(out) {
			if p != "godeep/apps/gomium/gomiumgio" {
				pkgs = append(pkgs, p)
			}
		}
		if err := r.Go(nil, append([]string{"test", "-short"}, pkgs...)...); err != nil {
			return err
		}
		if err := r.Go(nil, "test", "-short", "-run", "Test(PageWindow|AddressMenu|LoadedAgain|Search|Settings)", "./apps/gomium/gomiumgio"); err != nil {
			return err
		}
		// ./... stops at third_party's modules: test what godeep added there.
		return r.Go(nil, append([]string{"test", "-short"}, forkTests...)...)
	})

	add("goroot.zip", "the in-kernel go command's GOROOT (apps/gocmd/goroot.zip), when missing or older than the toolchain", func(r *Run, _ []string) error {
		if gorootZipCurrent(r.Path("apps/gocmd/goroot.zip"), filepath.Dir(filepath.Dir(r.V("GODEEP_GO")))) {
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
				// macOS has this Mac's Bluetooth firmware: copy it in (make firmware-bt).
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
				return fmt.Errorf("kernel: the Mac's image would have no %s firmware (gitignored, so a fresh checkout has none): godeep.db has no copy (make firmware): run make native on Omarchy (it copies it from /lib/firmware/brcm), on macOS make firmware-wifi and make firmware-bt copy them from macOS, or copy drivers/broadcom/{brcmfmac,btbcm}/fw/ from a checkout that has it; NOFW=1 builds without it", strings.Join(missing, " or "))
			}
		}
		b := boardOf(r)
		// The go command and its tools run in the kernel (apps/gocmd), each
		// run with its packages as a new process has them (-fresh).
		ld := b.LinkFlags(r.V("GODEEP_LDFLAGS"), gitShortCommit(r.root))
		if note := gitCommitNoteB64(r.root); note != "" {
			ld += " -X godeep/kernel.CommitNote=" + note
		}
		if r.On("NOGC") {
			ld += " -X main.noGC=1"
		}
		tags := kernelbuild.BuildTags(r.V("GODEEP_TAGS"))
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
		return r.Go(nil, "run", "./cmd/godeep", "mkimage", "-ram", boardOf(r).RAMBase, "-o", r.imagePath(n), r.kernelPath(n))
	})

	add("hosted", "bin/GOOS-GOARCH/godeep for this host", func(r *Run, _ []string) error {
		args := []string{"build"}
		args = append(args, hostedLDFlags(r)...)
		args = append(args, "-o", hostBin()+"/godeep"+exe(runtime.GOOS), "./cmd/godeep")
		return r.Go(nil, args...)
	})

	add("everywhere64", "godeep for every 64-bit GOOS/GOARCH Go supports, then both bare-metal images", everywhere64)

	add("logo", "every logo and icon from godeep_logo.png (tools/mklogo)", func(r *Run, _ []string) error {
		return r.Go(nil, "run", "./cmd/godeep", "mklogo")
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
	}, hostedLDFlags(r)...)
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

// gorootZipCurrent reports whether the zip exists, has the layout of now
// (entries relative to GOROOT, with runtime/cgo's headers) and is newer
// than the toolchain files in it.
func gorootZipCurrent(path, goroot string) bool {
	st, err := os.Stat(path)
	if err != nil {
		return false
	}
	zr, err := zip.OpenReader(path)
	if err != nil {
		return false
	}
	defer zr.Close()
	include, cgo, gotest := false, false, false
	for _, f := range zr.File {
		include = include || strings.HasPrefix(f.Name, "pkg/include/")
		cgo = cgo || f.Name == "src/runtime/cgo/abi_arm64.h"
		gotest = gotest || f.Name == "src/testing/internal/testdeps/deps.go" // go test in godeep
		src, err := os.Stat(filepath.Join(goroot, filepath.FromSlash(f.Name)))
		if err != nil || src.ModTime().After(st.ModTime()) {
			return false
		}
	}
	return include && cgo && gotest
}
