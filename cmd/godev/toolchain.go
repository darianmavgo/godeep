package godev

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"time"

	"godeep/internal/kernelbuild"
)

// make toolchain-sync: what the go command in the kernel needs to build godeep
// itself, written as a directory tree onto GODEEPDATA (docs/tooling/Toolchain.md):
//
//	go/root    GOROOT: the godeep Go fork's src (no tests, no testdata),
//	           pkg/include, VERSION, go.env
//	go/godeep  the godeep module: every file go build reads for either
//	           kernel (virt, applem1), its modules in vendor/ with
//	           vendor/modules.txt, and the overlay files (tsnetOverlay)
//	           written in place, so it builds offline with -mod=vendor
//
// Only files that changed are written, and files no longer part of the
// tree are removed.

func init() {
	add("toolchain-sync", "the Go source tree and godeep's own source, with its modules, onto GODEEPDATA (go/root, go/godeep; TOOLCHAIN_DIR): what the go command in the kernel builds godeep from", func(r *Run, _ []string) error {
		return r.writeToolchain(r.V("TOOLCHAIN_DIR"))
	})
	add("toolchain-push", "write the source archive (toolchain-sync) and send it to GODEEPDATA:/go/src.zip on the godeep at ADDR (host:5640), for its build command", func(r *Run, _ []string) error {
		addr := r.V("ADDR")
		if addr == "" {
			return errors.New("toolchain-push: ADDR=host:5640 says where to")
		}
		dir, err := os.MkdirTemp("", "godeep-src-*")
		if err != nil {
			return err
		}
		defer os.RemoveAll(dir)
		src := filepath.Join(dir, "src.zip")
		if err := r.writeToolchain(src); err != nil {
			return err
		}
		f, err := os.Open(src)
		if err != nil {
			return err
		}
		defer f.Close()
		st, err := f.Stat()
		if err != nil {
			return err
		}
		cl, cleanup, err := dialRemoteGoOutside(r.ctx, addr)
		if err != nil {
			return fmt.Errorf("toolchain-push: %s: %w", addr, err)
		}
		defer cleanup()
		if err := cl.Put(r.ctx, "GODEEPDATA:/go/src.zip", f, st.Size()); err != nil {
			return fmt.Errorf("toolchain-push: %s: %w", addr, err)
		}
		fmt.Fprintf(os.Stderr, "toolchain: %s has it as GODEEPDATA:/go/src.zip\n", addr)
		return nil
	})
	alias("toolchain", "toolchain-sync")
	add("toolchain-godeep", "build (or rebuild) the GOOS=godeep toolchain in $GODEEP_GO_SRC", buildGodeepToolchain)
	alias("goos-godeep-goarch-arm64", "toolchain-godeep")
}

// buildGodeepToolchain runs the fork's make.bash (make.bat on Windows).
// If the goos-godeep-goarch-arm64 submodule has not been initialized yet, it
// initializes it on demand.
func buildGodeepToolchain(r *Run, _ []string) error {
	goSrc := r.V("GODEEP_GO_SRC")
	src := filepath.Join(goSrc, "src")
	if _, err := os.Stat(src); err != nil {
		if filepath.Clean(goSrc) == filepath.Clean(r.Path("goos-godeep-goarch-arm64")) {
			fmt.Fprintln(os.Stderr, "git submodule update --init goos-godeep-goarch-arm64")
			if subErr := r.Cmd(nil, "git", "submodule", "update", "--init", "goos-godeep-goarch-arm64"); subErr != nil {
				return fmt.Errorf("init toolchain submodule: %w", subErr)
			}
		}
		if _, err := os.Stat(src); err != nil {
			return fmt.Errorf("%s not found: initialize the goos-godeep-goarch-arm64 submodule (git submodule update --init goos-godeep-goarch-arm64) or check GODEEP_GO_SRC", src)
		}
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
}

// writeToolchain writes the source to dest, a directory or a .zip.
func (r *Run) writeToolchain(dest string) error {
	if err := r.Need("keys", "goroot.zip"); err != nil {
		return err
	}
	if dest == "" {
		return errors.New("toolchain: GODEEPDATA is not mounted here; set TOOLCHAIN_DIR (or GODEEPDATA_MNT)")
	}
	root, err := r.gorootTree()
	if err != nil {
		return err
	}
	mod, err := r.moduleTree()
	if err != nil {
		return err
	}
	if strings.HasSuffix(dest, ".zip") {
		all := map[string]treeFile{}
		for rel, f := range root {
			all["root/"+rel] = f
		}
		for rel, f := range mod {
			all["godeep/"+rel] = f
		}
		extras, err := r.extras(all)
		if err != nil {
			return err
		}
		all[kernelbuild.ExtrasFile] = treeFile{data: extras}
		n, err := zipTree(dest, all)
		if err != nil {
			return fmt.Errorf("toolchain: %s: %w", dest, err)
		}
		fmt.Fprintf(os.Stderr, "toolchain: %s: %d files, %d MB\n", dest, len(all), (n+1<<20-1)>>20)
		return nil
	}
	for _, t := range []struct {
		name  string
		files map[string]treeFile
	}{{"root", root}, {"godeep", mod}} {
		dir := filepath.Join(dest, t.name)
		st, err := syncTree(dir, t.files)
		if err != nil {
			return fmt.Errorf("toolchain: %s: %w", dir, err)
		}
		fmt.Fprintf(os.Stderr, "toolchain: %s: %d files, %d MB; %d written, %d removed\n",
			dir, len(t.files), (st.bytes+1<<20-1)>>20, st.written, st.removed)
	}
	return nil
}

// toolchainDir is TOOLCHAIN_DIR's default: go/ on GODEEPDATA when it is
// mounted here (at GODEEPDATA_MNT, or Omarchy's /mnt/godeepdata).
func toolchainDir(r *Run) string {
	mnt, from := r.vars.lookup(r, "GODEEPDATA_MNT")
	places := []string{mnt}
	if from == "default" {
		places = append(places, "/mnt/godeepdata")
	}
	for _, m := range places {
		if fi, err := os.Stat(filepath.Join(m, "godeep")); m != "" && err == nil && fi.IsDir() {
			return filepath.Join(m, "go")
		}
	}
	return ""
}

// A treeFile is one file of a tree: a file on this host, or data.
type treeFile struct {
	src  string
	data []byte
}

// gorootTree is GOROOT for the kernel's go command.
func (r *Run) gorootTree() (map[string]treeFile, error) {
	// This checkout's own library, whatever toolchain GODEEP_GO_SRC names: the
	// board code and the runtime change together, so one from another commit
	// may not build this kernel.
	goroot := r.Path("goos-godeep-goarch-arm64")
	if _, err := os.Stat(filepath.Join(goroot, "src/internal/buildcfg/zbootstrap.go")); err != nil {
		return nil, fmt.Errorf("toolchain: %s is not built, and the kernel's source needs its own (make toolchain-godeep): %w", goroot, err)
	}
	files := map[string]treeFile{}
	for _, f := range []string{"VERSION", "go.env"} {
		files[f] = treeFile{src: filepath.Join(goroot, f)}
	}
	for _, sub := range []string{"src", "pkg/include"} {
		base := filepath.Join(goroot, filepath.FromSlash(sub))
		err := filepath.WalkDir(base, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			name := d.Name()
			if d.IsDir() {
				if name == "testdata" || p != base && (strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_")) {
					return filepath.SkipDir
				}
				return nil
			}
			if !d.Type().IsRegular() || strings.HasSuffix(name, "_test.go") || strings.HasPrefix(name, ".") {
				return nil
			}
			rel, _ := filepath.Rel(goroot, p)
			files[filepath.ToSlash(rel)] = treeFile{src: p}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return files, nil
}

// listPkg is what moduleTree reads of go list -json.
type listPkg struct {
	Dir, ImportPath string
	Standard        bool
	Module          *struct {
		Path string
		Main bool
	}
	GoFiles, CgoFiles, SFiles, HFiles, EmbedFiles []string
	IgnoredGoFiles, IgnoredOtherFiles             []string
	TestGoFiles, XTestGoFiles                     []string
	TestEmbedFiles, XTestEmbedFiles               []string
	Error                                         *struct{ Err string }
}

// moduleTree is the godeep module as the kernel builds read it.
func (r *Run) moduleTree() (map[string]treeFile, error) {
	overlay, cleanup, err := r.tsnetOverlay()
	if err != nil {
		return nil, err
	}
	if cleanup != nil {
		defer cleanup()
	}
	replace := map[string]string{} // file as go list names it -> its stand-in
	if overlay != "" {
		b, err := os.ReadFile(overlay)
		if err != nil {
			return nil, err
		}
		var o struct{ Replace map[string]string }
		if err := json.Unmarshal(b, &o); err != nil {
			return nil, err
		}
		replace = o.Replace
	}
	files := map[string]treeFile{}
	for _, tags := range []string{kernelbuild.BuildTags(""), kernelbuild.BuildTags(boards["applem1"].Tags)} {
		args := []string{"list", "-deps", "-json", "-tags", tags}
		if overlay != "" {
			args = append(args, "-overlay", overlay)
		}
		args = append(args, "./cmd/godeep")
		pkgs, err := r.goList(args)
		if err != nil {
			return nil, err
		}
		for _, p := range pkgs {
			if p.Standard {
				continue
			}
			if p.Error != nil {
				return nil, fmt.Errorf("go list %s: %s", p.ImportPath, p.Error.Err)
			}
			if p.Module == nil {
				return nil, fmt.Errorf("go list: %s has no module", p.ImportPath)
			}
			var dir string // in the tree
			if p.Module.Main {
				rel, err := filepath.Rel(r.root, p.Dir)
				if err != nil || strings.HasPrefix(rel, "..") {
					return nil, fmt.Errorf("go list: %s is outside the module (%s)", p.ImportPath, p.Dir)
				}
				dir = filepath.ToSlash(rel)
			} else {
				dir = "vendor/" + p.ImportPath
			}
			for _, name := range pkgFiles(p) {
				src := filepath.Join(p.Dir, filepath.FromSlash(name))
				f := treeFile{src: src}
				if s, ok := replace[src]; ok {
					f.src = s
				}
				files[path.Join(dir, name)] = f
			}
		}
	}
	if err := r.testFiles(files); err != nil {
		return nil, err
	}
	for _, f := range []string{"go.mod", "go.sum"} {
		files[f] = treeFile{src: r.Path(f)}
	}
	// The tree has no .git: the commit it was made from (build image in godeep).
	if sha := gitShortCommit(r.root); sha != "" {
		files[kernelbuild.CommitFile] = treeFile{data: []byte(sha + "\n")}
	}
	// API keys and AI credentials stay in godeep.db: a kernel built from this tree seeds none.
	for _, f := range []string{imageSecretsFile, imageAIAuthFile} {
		if _, ok := files[f]; ok {
			files[f] = treeFile{data: []byte("{}\n")}
		}
	}
	mt, err := r.modulesTxt()
	if err != nil {
		return nil, err
	}
	files["vendor/modules.txt"] = treeFile{data: mt}
	for rel, f := range files {
		if f.data == nil {
			if _, err := os.Stat(f.src); err != nil {
				return nil, fmt.Errorf("%s: %w", rel, err)
			}
		}
	}
	return files, nil
}

// testFiles adds what go test reads: every package's tests and testdata, and
// the modules the tests import. godeep runs tests as WebAssembly (apps/gocmd).
func (r *Run) testFiles(files map[string]treeFile) error {
	var out bytes.Buffer
	env := append(r.godeepEnv(), "GOOS=wasip1", "GOARCH=wasm", "GOEXPERIMENT=")
	// -e: some packages don't build for wasip1, and the rest still count.
	if err := r.capture(env, &out, r.V("GODEEP_GO"), "list", "-e", "-deps", "-test", "-json", "./..."); err != nil {
		return err
	}
	pkgs, err := decodePkgs(&out)
	if err != nil {
		return err
	}
	for _, p := range pkgs {
		if p.Standard || p.Module == nil || p.Dir == "" || strings.Contains(p.ImportPath, " ") || strings.HasSuffix(p.ImportPath, ".test") {
			continue
		}
		dir := "vendor/" + p.ImportPath
		names := pkgFiles(p)
		if p.Module.Main {
			rel, err := filepath.Rel(r.root, p.Dir)
			if err != nil || strings.HasPrefix(rel, "..") || strings.HasPrefix(filepath.ToSlash(rel), "bin/") {
				continue
			}
			dir = filepath.ToSlash(rel)
			// Files of tests for other systems are ignored files here.
			for _, l := range [][]string{p.TestGoFiles, p.XTestGoFiles, p.TestEmbedFiles, p.XTestEmbedFiles, p.IgnoredGoFiles} {
				names = append(names, l...)
			}
			err = filepath.WalkDir(filepath.Join(p.Dir, "testdata"), func(f string, d fs.DirEntry, err error) error {
				if err != nil {
					if os.IsNotExist(err) {
						return nil
					}
					return err
				}
				if d.Type().IsRegular() {
					rel, _ := filepath.Rel(p.Dir, f)
					names = append(names, filepath.ToSlash(rel))
				}
				return nil
			})
			if err != nil {
				return err
			}
		}
		for _, name := range names {
			if at := path.Join(dir, name); files[at].src == "" {
				files[at] = treeFile{src: filepath.Join(p.Dir, filepath.FromSlash(name))}
			}
		}
	}
	return nil
}

// extras lists the files of the archive that a checkout lacks
// (kernelbuild.ExtrasFile).
func (r *Run) extras(all map[string]treeFile) ([]byte, error) {
	var out bytes.Buffer
	if err := r.capture(nil, &out, "git", "ls-files", "-z"); err != nil {
		return nil, err
	}
	tracked := map[string]bool{}
	for _, f := range strings.Split(out.String(), "\x00") {
		tracked[f] = true
	}
	var list []string
	for name := range all {
		in, ok := strings.CutPrefix(name, "godeep/")
		if !ok {
			if in, ok = strings.CutPrefix(name, "root/src/"); !ok {
				continue
			}
			in = "goos-godeep-goarch-arm64/src/" + in
		}
		if !tracked[in] && !strings.HasPrefix(name, "godeep/vendor/") && name != "godeep/"+kernelbuild.CommitFile {
			list = append(list, name)
		}
	}
	slices.Sort(list)
	return []byte(strings.Join(list, "\n") + "\n"), nil
}

// pkgFiles are the files of p's directory that a build reads with any tags.
func pkgFiles(p listPkg) []string {
	var out []string
	for _, l := range [][]string{p.GoFiles, p.CgoFiles, p.SFiles, p.HFiles, p.EmbedFiles, p.IgnoredGoFiles, p.IgnoredOtherFiles} {
		for _, f := range l {
			if strings.HasSuffix(f, "_test.go") {
				continue
			}
			out = append(out, f)
		}
	}
	return out
}

// capture runs a program in the repository, its standard output to out.
func (r *Run) capture(env []string, out io.Writer, name string, args ...string) error {
	c := exec.CommandContext(r.ctx, name, args...)
	c.Dir = r.root
	c.Stdout, c.Stderr = out, os.Stderr
	c.Env = append(os.Environ(), env...)
	return c.Run()
}

func (r *Run) goList(args []string) ([]listPkg, error) {
	var out bytes.Buffer
	if err := r.capture(r.godeepEnv(), &out, r.V("GODEEP_GO"), args...); err != nil {
		return nil, err
	}
	return decodePkgs(&out)
}

func decodePkgs(out io.Reader) ([]listPkg, error) {
	var pkgs []listPkg
	dec := json.NewDecoder(out)
	for {
		var p listPkg
		if err := dec.Decode(&p); err == io.EOF {
			break
		} else if err != nil {
			return nil, err
		}
		pkgs = append(pkgs, p)
	}
	return pkgs, nil
}

// modulesTxt is vendor/modules.txt as go mod vendor writes it.
func (r *Run) modulesTxt() ([]byte, error) {
	tmp, err := os.MkdirTemp("", "godeep-vendor-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	dir := filepath.Join(tmp, "vendor")
	if err := r.capture(append(r.godeepEnv(), "GOFLAGS=-mod=mod"), io.Discard, r.V("GODEEP_GO"), "mod", "vendor", "-o", dir); err != nil {
		return nil, err
	}
	return os.ReadFile(filepath.Join(dir, "modules.txt"))
}

// fatName reports why name can't be a FAT file name, or "".
func fatName(name string) string {
	if name == "" || name == "." || name == ".." || len(name) > 255 {
		return "length"
	}
	if strings.ContainsAny(name, `"*:<>?\|`) {
		return "a character FAT can't hold"
	}
	for _, c := range name {
		if c < 0x20 {
			return "a control character"
		}
	}
	if strings.HasSuffix(name, ".") || strings.HasSuffix(name, " ") {
		return "a trailing dot or space"
	}
	return ""
}

// checkTree refuses a tree FAT can't hold: bad names, and names that are
// the same when case is ignored (FAT keeps one of them).
func checkTree(files map[string]treeFile) error {
	seen := map[string]string{}
	var errs []string
	for rel := range files {
		for _, el := range strings.Split(rel, "/") {
			if why := fatName(el); why != "" {
				errs = append(errs, fmt.Sprintf("%s: %s", rel, why))
				break
			}
		}
		k := strings.ToLower(rel)
		if other, ok := seen[k]; ok {
			errs = append(errs, fmt.Sprintf("%s and %s differ only in case", other, rel))
		}
		seen[k] = rel
	}
	// Directories too: a/B/x and a/b/y would share a directory on FAT.
	dirs := map[string]string{}
	for rel := range files {
		for d := path.Dir(rel); d != "."; d = path.Dir(d) {
			k := strings.ToLower(d)
			if other, ok := dirs[k]; ok && other != d {
				errs = append(errs, fmt.Sprintf("directories %s and %s differ only in case", other, d))
			}
			dirs[k] = d
		}
	}
	if len(errs) > 0 {
		sort.Strings(errs)
		if len(errs) > 10 {
			errs = append(errs[:10], fmt.Sprintf("and %d more", len(errs)-10))
		}
		return errors.New(strings.Join(errs, "; "))
	}
	return nil
}

// zipTree writes files as one archive, uncompressed so that godeep reads
// them in place (fs/zipfs), and returns its size. The same tree gives the
// same archive.
func zipTree(dst string, files map[string]treeFile) (int64, error) {
	out, err := os.Create(dst + ".part")
	if err != nil {
		return 0, err
	}
	defer os.Remove(out.Name())
	defer out.Close()
	zw := zip.NewWriter(out)
	for _, rel := range slices.Sorted(maps.Keys(files)) {
		data := files[rel].data
		if data == nil {
			if data, err = os.ReadFile(files[rel].src); err != nil {
				return 0, err
			}
		}
		w, err := zw.CreateHeader(&zip.FileHeader{Name: rel, Method: zip.Store, Modified: time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)})
		if err != nil {
			return 0, err
		}
		if _, err := w.Write(data); err != nil {
			return 0, err
		}
	}
	if err := zw.Close(); err != nil {
		return 0, err
	}
	st, err := out.Stat()
	if err != nil {
		return 0, err
	}
	if err := out.Close(); err != nil {
		return 0, err
	}
	return st.Size(), os.Rename(out.Name(), dst)
}

type syncStats struct {
	written, removed int
	bytes            int64
}

// syncTree makes dir hold exactly files: it writes those that differ and
// removes the rest.
func syncTree(dir string, files map[string]treeFile) (syncStats, error) {
	var st syncStats
	if err := checkTree(files); err != nil {
		return st, err
	}
	for rel, f := range files {
		data := f.data
		if data == nil {
			b, err := os.ReadFile(f.src)
			if err != nil {
				return st, err
			}
			data = b
		}
		st.bytes += int64(len(data))
		dst := filepath.Join(dir, filepath.FromSlash(rel))
		if old, err := os.ReadFile(dst); err == nil && bytes.Equal(old, data) {
			continue
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return st, err
		}
		if err := os.WriteFile(dst, data, 0o644); err != nil {
			return st, err
		}
		st.written++
	}
	var dirs []string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if rel != "." {
				dirs = append(dirs, p)
			}
			return nil
		}
		if _, ok := files[rel]; ok {
			return nil
		}
		st.removed++
		return os.Remove(p)
	})
	if err != nil {
		return st, err
	}
	// Deepest first, so a directory is empty when its turn comes.
	sort.Slice(dirs, func(i, j int) bool { return len(dirs[i]) > len(dirs[j]) })
	for _, d := range dirs {
		_ = os.Remove(d) // fails while it has files: kept
	}
	return st, nil
}
