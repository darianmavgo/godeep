package gocmd

import (
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/build/constraint"
	"go/parser"
	"go/token"
	"io/fs"
	"path"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"godeep/kernel/vfs"
	"godeep/programs/wasm"
)

var tmpSeq atomic.Uint64

type buildOpts struct {
	out     string // VOLUME:PATH
	verbose bool
	gcflags []string
	ldflags []string
}

func parseBuildFlags(args []string) (buildOpts, []string, error) {
	var opts buildOpts
	var rest []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			rest = append(rest, args[i+1:]...)
			break
		}
		switch {
		case a == "-v":
			opts.verbose = true
		case a == "-o":
			if i+1 >= len(args) {
				return opts, nil, errors.New("flag -o needs a value")
			}
			i++
			opts.out = args[i]
		case strings.HasPrefix(a, "-o="):
			opts.out = strings.TrimPrefix(a, "-o=")
		case a == "-gcflags":
			if i+1 >= len(args) {
				return opts, nil, errors.New("flag -gcflags needs a value")
			}
			i++
			opts.gcflags = append(opts.gcflags, strings.Fields(args[i])...)
		case strings.HasPrefix(a, "-gcflags="):
			opts.gcflags = append(opts.gcflags, strings.Fields(strings.TrimPrefix(a, "-gcflags="))...)
		case a == "-ldflags":
			if i+1 >= len(args) {
				return opts, nil, errors.New("flag -ldflags needs a value")
			}
			i++
			opts.ldflags = append(opts.ldflags, strings.Fields(args[i])...)
		case strings.HasPrefix(a, "-ldflags="):
			opts.ldflags = append(opts.ldflags, strings.Fields(strings.TrimPrefix(a, "-ldflags="))...)
		case strings.HasPrefix(a, "-"):
			return opts, nil, fmt.Errorf("unknown build flag %q", a)
		default:
			rest = append(rest, args[i:]...)
			return opts, rest, nil
		}
	}
	return opts, rest, nil
}

// buildTarget describes a package or set of .go files to compile.
type buildTarget struct {
	pkgPath   string   // import path ("main" for main packages)
	pkgName   string   // declared package name
	vol       string   // volume containing the files
	dir       string   // directory rel path on vol ("." for root)
	goFiles   []string // rel paths on vol
	asmFiles  []string // rel paths on vol (.s files)
	imports   []string // direct imports
	modPath   string   // module path from go.mod, if found
	modRoot   string   // directory rel path of go.mod on vol
	isExplicitFiles bool
}

// buildCtx holds shared state for one build/run/test invocation.
type buildCtx struct {
	cfg       Config
	g         goroot
	goos      string
	goarch    string
	manifest  *TargetManifest
	ram       vfs.Writable
	workRel   string // e.g. ".gotmp-1" on ram:
	opts      buildOpts
	langFlag  string // e.g. "go1.27"

	// Loaded tool binaries (raw bytes, shared across phases).
	compileCode []byte
	linkCode    []byte
	asmCode     []byte

	// Per-build compiled package outputs: import path -> WASI path to .a file.
	builtMu sync.Mutex
	built   map[string]string
	pkgSeq  int
}

func newBuildCtx(ctx context.Context, cfg Config, opts buildOpts) (*buildCtx, func(), error) {
	g, err := findGOROOT(ctx, cfg)
	if err != nil {
		return nil, nil, err
	}
	goos, goarch := cfg.targetOSArch()
	m, err := loadManifest(ctx, cfg, g, goos, goarch)
	if err != nil {
		return nil, nil, err
	}
	ramVol, err := cfg.FS.Open(ctx, "ram")
	if err != nil {
		return nil, nil, fmt.Errorf("go build needs writable ram: volume: %w", err)
	}
	if !vfs.IsWritable(ramVol) {
		return nil, nil, errors.New("go build needs writable ram: volume")
	}
	ram := ramVol.(vfs.Writable)
	workRel := fmt.Sprintf(".gotmp-%d", tmpSeq.Add(1))
	if err := ram.Mkdir(workRel); err != nil {
		return nil, nil, fmt.Errorf("mkdir ram:/%s: %w", workRel, err)
	}
	cleanup := func() {
		removeAll(ram, workRel)
	}
	bc := &buildCtx{
		cfg:      cfg,
		g:        g,
		goos:     goos,
		goarch:   goarch,
		manifest: m,
		ram:      ram,
		workRel:  workRel,
		opts:     opts,
		langFlag: langFromVersion(m.GoVersion),
		built:    map[string]string{},
	}
	return bc, cleanup, nil
}

func langFromVersion(ver string) string {
	// "go1.27.4" -> "go1.27"
	ver = strings.TrimSpace(ver)
	if !strings.HasPrefix(ver, "go") {
		return ""
	}
	parts := strings.Split(ver[2:], ".")
	if len(parts) >= 2 {
		return "go" + parts[0] + "." + parts[1]
	}
	return ver
}

func removeAll(w vfs.Writable, rel string) {
	fi, err := fs.Stat(w, rel)
	if err != nil {
		return
	}
	if fi.IsDir() {
		ents, _ := fs.ReadDir(w, rel)
		for _, e := range ents {
			child := e.Name()
			if rel != "." && rel != "" {
				child = path.Join(rel, e.Name())
			}
			removeAll(w, child)
		}
	}
	_ = w.Remove(rel)
}

func runBuild(ctx context.Context, cfg Config, args []string) error {
	opts, rest, err := parseBuildFlags(args)
	if err != nil {
		return err
	}
	if len(rest) == 0 {
		return errors.New("usage: go build [-o VOL:OUT] [-v] [VOL:FILE.go... | VOL:DIR]")
	}
	bc, cleanup, err := newBuildCtx(ctx, cfg, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	tgt, err := bc.inspectInputs(ctx, rest, false)
	if err != nil {
		return err
	}
	mainArchive, allStd, err := bc.compileGraph(ctx, tgt, nil)
	if err != nil {
		return err
	}
	if tgt.pkgName != "main" {
		// Non-main package: compile-only check (matching `go build` behavior).
		if opts.out != "" {
			data, err := fs.ReadFile(bc.ram, strings.TrimPrefix(mainArchive, "/ram/"))
			if err != nil {
				return err
			}
			return writeOutput(ctx, cfg.FS, opts.out, data)
		}
		return nil
	}

	outSpec := opts.out
	if outSpec == "" {
		outSpec = defaultOutputSpec(ctx, cfg.FS, tgt, bc.goos, bc.goarch)
	}
	// Link into ram workdir first, then write to target output (supports any writable volume).
	tmpOutRel := path.Join(bc.workRel, "a.out")
	if err := bc.linkExe(ctx, mainArchive, allStd, volToWASI("ram", tmpOutRel)); err != nil {
		return err
	}
	bin, err := fs.ReadFile(bc.ram, tmpOutRel)
	if err != nil {
		return err
	}
	return writeOutput(ctx, cfg.FS, outSpec, bin)
}

func runRun(ctx context.Context, cfg Config, args []string) error {
	var opts buildOpts
	var inputs []string
	var progArgs []string

	// Parse flags before target, then collect .go files or a single dir, then program args.
	i := 0
	for i < len(args) {
		a := args[i]
		if a == "--" {
			i++
			progArgs = args[i:]
			break
		}
		if a == "-v" {
			opts.verbose = true
			i++
			continue
		}
		if a == "-gcflags" && i+1 < len(args) {
			opts.gcflags = append(opts.gcflags, strings.Fields(args[i+1])...)
			i += 2
			continue
		}
		if strings.HasPrefix(a, "-gcflags=") {
			opts.gcflags = append(opts.gcflags, strings.Fields(strings.TrimPrefix(a, "-gcflags="))...)
			i++
			continue
		}
		if a == "-ldflags" && i+1 < len(args) {
			opts.ldflags = append(opts.ldflags, strings.Fields(args[i+1])...)
			i += 2
			continue
		}
		if strings.HasPrefix(a, "-ldflags=") {
			opts.ldflags = append(opts.ldflags, strings.Fields(strings.TrimPrefix(a, "-ldflags="))...)
			i++
			continue
		}
		if strings.HasPrefix(a, "-") {
			return fmt.Errorf("unknown run flag %q", a)
		}
		if strings.HasSuffix(a, ".go") {
			for i < len(args) && strings.HasSuffix(args[i], ".go") {
				inputs = append(inputs, args[i])
				i++
			}
			if i < len(args) && args[i] == "--" {
				i++
			}
			progArgs = args[i:]
			break
		}
		// Package directory
		inputs = append(inputs, a)
		i++
		if i < len(args) && args[i] == "--" {
			i++
		}
		progArgs = args[i:]
		break
	}
	if len(inputs) == 0 {
		return errors.New("usage: go run [-v] [VOL:FILE.go... | VOL:DIR] [ARGS...]")
	}

	bc, cleanup, err := newBuildCtx(ctx, cfg, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	if bc.goos != "wasip1" || bc.goarch != "wasm" {
		return fmt.Errorf("go run requires GOOS=wasip1 GOARCH=wasm (got %s/%s)", bc.goos, bc.goarch)
	}

	tgt, err := bc.inspectInputs(ctx, inputs, false)
	if err != nil {
		return err
	}
	if tgt.pkgName != "main" {
		return fmt.Errorf("go run: cannot run non-main package %q", tgt.pkgName)
	}
	mainArchive, allStd, err := bc.compileGraph(ctx, tgt, nil)
	if err != nil {
		return err
	}
	tmpOutRel := path.Join(bc.workRel, "run.wasm")
	if err := bc.linkExe(ctx, mainArchive, allStd, volToWASI("ram", tmpOutRel)); err != nil {
		return err
	}
	bin, err := fs.ReadFile(bc.ram, tmpOutRel)
	if err != nil {
		return err
	}
	cleanup() // free temp build artifacts before running user binary

	return wasm.Run(ctx, wasm.Program{
		Name:   path.Base(inputs[0]),
		Code:   bin,
		Args:   progArgs,
		Stdin:  cfg.Stdin,
		Stdout: cfg.Stdout,
		Stderr: cfg.Stderr,
		Mounts: wasiMounts(ctx, cfg.FS),
		Cache:  cfg.WASM,
	})
}

func runTest(ctx context.Context, cfg Config, args []string) error {
	var opts buildOpts
	var testFlags []string
	var inputs []string

	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "-v":
			testFlags = append(testFlags, "-test.v=true")
		case a == "-x":
			opts.verbose = true
		case a == "-run" && i+1 < len(args):
			i++
			testFlags = append(testFlags, "-test.run="+args[i])
		case strings.HasPrefix(a, "-run="):
			testFlags = append(testFlags, "-test.run="+strings.TrimPrefix(a, "-run="))
		case a == "-count" && i+1 < len(args):
			i++
			testFlags = append(testFlags, "-test.count="+args[i])
		case strings.HasPrefix(a, "-count="):
			testFlags = append(testFlags, "-test.count="+strings.TrimPrefix(a, "-count="))
		case strings.HasPrefix(a, "-"):
			return fmt.Errorf("unknown test flag %q", a)
		default:
			inputs = append(inputs, args[i:]...)
			i = len(args)
		}
	}
	if len(inputs) == 0 {
		return errors.New("usage: go test [-v] [-run RE] [VOL:DIR | VOL:FILE.go...]")
	}

	bc, cleanup, err := newBuildCtx(ctx, cfg, opts)
	if err != nil {
		return err
	}
	defer cleanup()

	if bc.goos != "wasip1" || bc.goarch != "wasm" {
		return fmt.Errorf("go test requires GOOS=wasip1 GOARCH=wasm (got %s/%s)", bc.goos, bc.goarch)
	}

	// Collect package files + *_test.go files.
	tgt, extTestFiles, tests, extTests, hasTestMain, extHasTestMain, err := bc.inspectTestInputs(ctx, inputs)
	if err != nil {
		return err
	}
	if len(tests) == 0 && len(extTests) == 0 && !hasTestMain && !extHasTestMain {
		fmt.Fprintf(cfg.Stdout, "?   \t%s\t[no test files]\n", tgt.pkgPath)
		return nil
	}

	// Build internal package (code + internal *_test.go) under import path tgt.pkgPath.
	// If the package was "main", give it a non-main internal import path for _testmain.go.
	testPkgImport := tgt.pkgPath
	if testPkgImport == "main" {
		testPkgImport = "godeep_test_pkg"
	}
	tgt.pkgPath = testPkgImport

	// Compile the package (with internal tests) and its dependencies.
	allStd := map[string]bool{
		"testing":                   true,
		"testing/internal/testdeps": true,
		"os":                        true,
		"runtime":                   true,
	}
	pkgArchive, pkgStd, err := bc.compileGraph(ctx, tgt, allStd)
	if err != nil {
		return err
	}
	for k := range pkgStd {
		allStd[k] = true
	}

	extraPkgs := map[string]string{
		testPkgImport: pkgArchive,
	}

	// If there are external test files (`package foo_test`), compile them too.
	extPkgImport := testPkgImport + "_test"
	if len(extTestFiles) > 0 {
		extTgt := &buildTarget{
			pkgPath:  extPkgImport,
			pkgName:  tgt.pkgName + "_test",
			vol:      tgt.vol,
			dir:      tgt.dir,
			goFiles:  extTestFiles,
			modPath:  tgt.modPath,
			modRoot:  tgt.modRoot,
		}
		if err := bc.parseImports(ctx, extTgt); err != nil {
			return err
		}
		extArchive, extStd, err := bc.compileGraph(ctx, extTgt, allStd)
		if err != nil {
			return err
		}
		for k := range extStd {
			allStd[k] = true
		}
		extraPkgs[extPkgImport] = extArchive
	}

	// Generate _testmain.go in ram workdir.
	testMainSrc := generateTestMain(testPkgImport, extPkgImport, tests, extTests, hasTestMain, extHasTestMain)
	testMainRel := path.Join(bc.workRel, "_testmain.go")
	if err := bc.ram.WriteFile(testMainRel, []byte(testMainSrc)); err != nil {
		return err
	}
	testMainTgt := &buildTarget{
		pkgPath: "main",
		pkgName: "main",
		vol:     "ram",
		dir:     bc.workRel,
		goFiles: []string{testMainRel},
		imports: []string{"os", "testing", "testing/internal/testdeps"},
	}
	if len(tests) > 0 || hasTestMain {
		testMainTgt.imports = append(testMainTgt.imports, testPkgImport)
	}
	if len(extTests) > 0 || extHasTestMain {
		testMainTgt.imports = append(testMainTgt.imports, extPkgImport)
	}

	// Compile _testmain.go with extraPkgs mapped in importcfg.
	bc.builtMu.Lock()
	for k, v := range extraPkgs {
		bc.built[k] = v
	}
	bc.builtMu.Unlock()

	if bc.compileCode == nil {
		bc.compileCode, err = readTool(ctx, cfg, bc.g, "compile")
		if err != nil {
			return err
		}
	}
	mainArchive := volToWASI("ram", path.Join(bc.workRel, "testmain.a"))
	if err := bc.compileOne(ctx, testMainTgt, mainArchive, allStd, nil); err != nil {
		return err
	}
	runtime.GC()

	tmpOutRel := path.Join(bc.workRel, "test.wasm")
	if err := bc.linkExe(ctx, mainArchive, allStd, volToWASI("ram", tmpOutRel)); err != nil {
		return err
	}
	bin, err := fs.ReadFile(bc.ram, tmpOutRel)
	if err != nil {
		return err
	}
	cleanup()

	t0 := time.Now()
	err = wasm.Run(ctx, wasm.Program{
		Name:   "test.wasm",
		Code:   bin,
		Args:   testFlags,
		Stdin:  cfg.Stdin,
		Stdout: cfg.Stdout,
		Stderr: cfg.Stderr,
		Mounts: wasiMounts(ctx, cfg.FS),
		Cache:  cfg.WASM,
	})
	dur := time.Since(t0).Round(time.Millisecond)
	if err != nil {
		fmt.Fprintf(cfg.Stdout, "FAIL\t%s\t%s\n", testPkgImport, dur)
		return err
	}
	fmt.Fprintf(cfg.Stdout, "ok  \t%s\t%s\n", testPkgImport, dur)
	return nil
}

func generateTestMain(pkgImport, extImport string, tests, extTests []string, hasMain, extHasMain bool) string {
	var b strings.Builder
	b.WriteString("package main\n\nimport (\n")
	b.WriteString("\t\"os\"\n")
	b.WriteString("\t\"testing\"\n")
	b.WriteString("\t\"testing/internal/testdeps\"\n")
	if len(tests) > 0 || hasMain {
		fmt.Fprintf(&b, "\t_test %q\n", pkgImport)
	}
	if len(extTests) > 0 || extHasMain {
		fmt.Fprintf(&b, "\t_xtest %q\n", extImport)
	}
	b.WriteString(")\n\nvar tests = []testing.InternalTest{\n")
	for _, fn := range tests {
		fmt.Fprintf(&b, "\t{%q, _test.%s},\n", fn, fn)
	}
	for _, fn := range extTests {
		fmt.Fprintf(&b, "\t{%q, _xtest.%s},\n", fn, fn)
	}
	b.WriteString("}\n\nfunc main() {\n")
	b.WriteString("\tm := testing.MainStart(testdeps.TestDeps{}, tests, nil, nil, nil)\n")
	switch {
	case hasMain:
		b.WriteString("\t_test.TestMain(m)\n\tos.Exit(0)\n")
	case extHasMain:
		b.WriteString("\t_xtest.TestMain(m)\n\tos.Exit(0)\n")
	default:
		b.WriteString("\tos.Exit(m.Run())\n")
	}
	b.WriteString("}\n")
	return b.String()
}

// inspectInputs resolves explicit .go file arguments or a package directory.
func (bc *buildCtx) inspectInputs(ctx context.Context, inputs []string, includeTests bool) (*buildTarget, error) {
	if len(inputs) == 1 {
		v, rel, err := bc.cfg.FS.Resolve(ctx, inputs[0])
		if err != nil {
			return nil, err
		}
		st, err := fs.Stat(v, rel)
		if err != nil {
			return nil, err
		}
		if st.IsDir() {
			vol, _, _ := vfs.Split(inputs[0])
			return bc.inspectDir(ctx, vol, rel, includeTests)
		}
	}

	// Explicit list of .go files (must share one volume).
	var vol, dir string
	var goFiles []string
	for i, arg := range inputs {
		v, rel, err := vfs.Split(arg)
		if err != nil {
			return nil, err
		}
		if i == 0 {
			vol = v
			dir = path.Dir(rel)
		} else if v != vol {
			return nil, errors.New("all input .go files must be on the same volume")
		}
		goFiles = append(goFiles, rel)
	}
	modPath, modRoot := bc.findGoMod(ctx, vol, dir)
	t := &buildTarget{
		vol:             vol,
		dir:             dir,
		goFiles:         goFiles,
		modPath:         modPath,
		modRoot:         modRoot,
		isExplicitFiles: true,
	}
	if err := bc.parseImports(ctx, t); err != nil {
		return nil, err
	}
	if t.pkgName == "main" {
		t.pkgPath = "main"
	} else {
		t.pkgPath = t.pkgName
	}
	return t, nil
}

func (bc *buildCtx) inspectDir(ctx context.Context, vol, dir string, includeTests bool) (*buildTarget, error) {
	v, err := bc.cfg.FS.Open(ctx, vol)
	if err != nil {
		return nil, err
	}
	ents, err := fs.ReadDir(v, dir)
	if err != nil {
		return nil, err
	}
	var goFiles, asmFiles []string
	for _, e := range ents {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") {
			continue
		}
		rel := name
		if dir != "." && dir != "" {
			rel = path.Join(dir, name)
		}
		switch {
		case strings.HasSuffix(name, ".go"):
			if !includeTests && strings.HasSuffix(name, "_test.go") {
				continue
			}
			if !bc.matchFilename(name) {
				continue
			}
			data, err := fs.ReadFile(v, rel)
			if err != nil {
				return nil, err
			}
			if !bc.matchBuildTags(data) {
				continue
			}
			goFiles = append(goFiles, rel)
		case strings.HasSuffix(name, ".s"):
			if !bc.matchFilename(name) {
				continue
			}
			data, err := fs.ReadFile(v, rel)
			if err != nil {
				return nil, err
			}
			if !bc.matchBuildTags(data) {
				continue
			}
			asmFiles = append(asmFiles, rel)
		}
	}
	if len(goFiles) == 0 {
		return nil, fmt.Errorf("%s:/%s: no buildable Go source files", vol, dir)
	}
	sort.Strings(goFiles)
	sort.Strings(asmFiles)
	modPath, modRoot := bc.findGoMod(ctx, vol, dir)
	t := &buildTarget{
		vol:      vol,
		dir:      dir,
		goFiles:  goFiles,
		asmFiles: asmFiles,
		modPath:  modPath,
		modRoot:  modRoot,
	}
	if err := bc.parseImports(ctx, t); err != nil {
		return nil, err
	}
	if t.pkgName == "main" {
		t.pkgPath = "main"
	} else if modPath != "" {
		t.pkgPath = derivePkgPath(modPath, modRoot, dir)
	} else {
		t.pkgPath = t.pkgName
	}
	return t, nil
}

func (bc *buildCtx) inspectTestInputs(ctx context.Context, inputs []string) (
	tgt *buildTarget,
	extFiles []string,
	tests []string,
	extTests []string,
	hasTestMain bool,
	extHasTestMain bool,
	err error,
) {
	all, err := bc.inspectInputs(ctx, inputs, true)
	if err != nil {
		return nil, nil, nil, nil, false, false, err
	}
	v, err := bc.cfg.FS.Open(ctx, all.vol)
	if err != nil {
		return nil, nil, nil, nil, false, false, err
	}
	var basePkg string
	var pkgFiles []string
	fset := token.NewFileSet()
	for _, rel := range all.goFiles {
		src, rerr := fs.ReadFile(v, rel)
		if rerr != nil {
			return nil, nil, nil, nil, false, false, rerr
		}
		f, perr := parser.ParseFile(fset, rel, src, 0)
		if perr != nil {
			return nil, nil, nil, nil, false, false, perr
		}
		name := f.Name.Name
		isTestFile := strings.HasSuffix(rel, "_test.go")
		if !isTestFile {
			if basePkg == "" {
				basePkg = name
			}
			pkgFiles = append(pkgFiles, rel)
			continue
		}
		if strings.HasSuffix(name, "_test") && (basePkg == "" || name == basePkg+"_test") {
			extFiles = append(extFiles, rel)
			fns, tm := discoverTests(f)
			extTests = append(extTests, fns...)
			extHasTestMain = extHasTestMain || tm
		} else {
			if basePkg == "" {
				basePkg = name
			}
			pkgFiles = append(pkgFiles, rel)
			fns, tm := discoverTests(f)
			tests = append(tests, fns...)
			hasTestMain = hasTestMain || tm
		}
	}
	if basePkg == "" && len(extFiles) > 0 {
		basePkg = strings.TrimSuffix(all.pkgName, "_test")
	}
	tgt = &buildTarget{
		pkgName:  basePkg,
		pkgPath:  all.pkgPath,
		vol:      all.vol,
		dir:      all.dir,
		goFiles:  pkgFiles,
		asmFiles: all.asmFiles,
		modPath:  all.modPath,
		modRoot:  all.modRoot,
	}
	if len(tgt.goFiles) > 0 {
		if err := bc.parseImports(ctx, tgt); err != nil {
			return nil, nil, nil, nil, false, false, err
		}
	}
	if tgt.pkgPath == "" {
		tgt.pkgPath = basePkg
	}
	return tgt, extFiles, tests, extTests, hasTestMain, extHasTestMain, nil
}

func discoverTests(f *ast.File) (tests []string, hasMain bool) {
	for _, decl := range f.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Recv != nil {
			continue
		}
		name := fn.Name.Name
		if name == "TestMain" {
			hasMain = true
			continue
		}
		if strings.HasPrefix(name, "Test") && len(name) > 4 {
			r := name[4]
			if r >= 'a' && r <= 'z' {
				continue // Go rule: Test followed by lowercase is not a test
			}
			tests = append(tests, name)
		}
	}
	return tests, hasMain
}

func (bc *buildCtx) parseImports(ctx context.Context, t *buildTarget) error {
	v, err := bc.cfg.FS.Open(ctx, t.vol)
	if err != nil {
		return err
	}
	fset := token.NewFileSet()
	seen := map[string]bool{}
	for _, rel := range t.goFiles {
		src, err := fs.ReadFile(v, rel)
		if err != nil {
			return err
		}
		f, err := parser.ParseFile(fset, rel, src, parser.ImportsOnly)
		if err != nil {
			return fmt.Errorf("%s:/%s: %w", t.vol, rel, err)
		}
		if t.pkgName == "" {
			t.pkgName = f.Name.Name
		} else if !strings.HasSuffix(rel, "_test.go") && f.Name.Name != t.pkgName {
			return fmt.Errorf("found packages %s and %s in %s:/%s", t.pkgName, f.Name.Name, t.vol, t.dir)
		}
		for _, imp := range f.Imports {
			p, err := strconv.Unquote(imp.Path.Value)
			if err != nil {
				continue
			}
			if !seen[p] {
				seen[p] = true
				t.imports = append(t.imports, p)
			}
		}
	}
	sort.Strings(t.imports)
	return nil
}

func (bc *buildCtx) findGoMod(ctx context.Context, vol, dir string) (modPath, modRoot string) {
	v, err := bc.cfg.FS.Open(ctx, vol)
	if err != nil {
		return "", ""
	}
	cur := dir
	for {
		p := "go.mod"
		if cur != "." && cur != "" {
			p = path.Join(cur, "go.mod")
		}
		if data, err := fs.ReadFile(v, p); err == nil {
			for _, line := range strings.Split(string(data), "\n") {
				line = strings.TrimSpace(line)
				if strings.HasPrefix(line, "module ") {
					f := strings.Fields(line)
					if len(f) >= 2 {
						return strings.Trim(f[1], `"`), cur
					}
				}
			}
		}
		if cur == "." || cur == "" || cur == "/" {
			return "", ""
		}
		parent := path.Dir(cur)
		if parent == cur {
			return "", ""
		}
		cur = parent
	}
}

func derivePkgPath(modPath, modRoot, dir string) string {
	if dir == modRoot {
		return modPath
	}
	if modRoot == "." || modRoot == "" {
		return path.Join(modPath, dir)
	}
	rel := strings.TrimPrefix(dir, modRoot+"/")
	return path.Join(modPath, rel)
}

// compileGraph resolves all local & stdlib dependencies of root, compiles all
// local packages in topological order (reusing one compile.wasm CompiledModule
// across all packages in this build, then freeing it immediately before linking).
func (bc *buildCtx) compileGraph(ctx context.Context, root *buildTarget, seedStd map[string]bool) (string, map[string]bool, error) {
	allStd := map[string]bool{"runtime": true}
	for k := range seedStd {
		allStd[k] = true
	}

	// Discover local package DAG in post-order (dependencies before dependents).
	var order []*buildTarget
	visiting := map[string]bool{}
	visited := map[string]bool{}

	var walk func(t *buildTarget) error
	walk = func(t *buildTarget) error {
		if visiting[t.pkgPath] {
			return fmt.Errorf("import cycle involving %s", t.pkgPath)
		}
		if visited[t.pkgPath] {
			return nil
		}
		visiting[t.pkgPath] = true
		for _, imp := range t.imports {
			if imp == "unsafe" {
				continue
			}
			if imp == "C" {
				return errors.New("cgo (import \"C\") is not supported in godeep")
			}
			// Already compiled (e.g. test package under test)?
			bc.builtMu.Lock()
			_, alreadyBuilt := bc.built[imp]
			bc.builtMu.Unlock()
			if alreadyBuilt {
				continue
			}
			// Stdlib package in manifest?
			if _, ok := bc.manifest.Packages[imp]; ok {
				allStd[imp] = true
				continue
			}
			// Local package inside the module?
			if t.modPath != "" && (imp == t.modPath || strings.HasPrefix(imp, t.modPath+"/")) {
				sub := strings.TrimPrefix(imp, t.modPath)
				sub = strings.TrimPrefix(sub, "/")
				subDir := sub
				if t.modRoot != "" && t.modRoot != "." {
					subDir = path.Join(t.modRoot, sub)
				}
				if subDir == "" {
					subDir = "."
				}
				dep, err := bc.inspectDir(ctx, t.vol, subDir, false)
				if err != nil {
					return fmt.Errorf("import %q: %w", imp, err)
				}
				dep.pkgPath = imp
				if err := walk(dep); err != nil {
					return err
				}
				continue
			}
			return fmt.Errorf("cannot find package %q in GOROOT (%s) or local module (%q)", imp, bc.g.spec, t.modPath)
		}
		delete(visiting, t.pkgPath)
		visited[t.pkgPath] = true
		order = append(order, t)
		return nil
	}
	if err := walk(root); err != nil {
		return "", nil, err
	}

	// Expand transitive stdlib dependencies for every referenced stdlib package.
	expanded := bc.expandStd(allStd)

	// Load compile.wasm once for the whole compile phase.
	if bc.compileCode == nil {
		var err error
		bc.compileCode, err = readTool(ctx, bc.cfg, bc.g, "compile")
		if err != nil {
			return "", nil, err
		}
	}

	// Single-build cache shares compile.wasm's interpreter IR across every
	// package in this build, and closes before link.wasm runs so peak RAM
	// stays ~1.15 GiB instead of stacking compile + link IR.
	compileCache := wasm.NewCache(1)
	defer func() {
		compileCache.Close()
		runtime.GC()
	}()

	for _, pkg := range order {
		if err := ctx.Err(); err != nil {
			return "", nil, err
		}
		bc.pkgSeq++
		outRel := path.Join(bc.workRel, fmt.Sprintf("pkg%d.a", bc.pkgSeq))
		outWASI := volToWASI("ram", outRel)
		if err := bc.compileOne(ctx, pkg, outWASI, expanded, compileCache); err != nil {
			return "", nil, err
		}
		bc.builtMu.Lock()
		bc.built[pkg.pkgPath] = outWASI
		bc.builtMu.Unlock()
	}

	bc.builtMu.Lock()
	rootOut := bc.built[root.pkgPath]
	bc.builtMu.Unlock()
	return rootOut, expanded, nil
}

func (bc *buildCtx) expandStd(pkgs map[string]bool) map[string]bool {
	out := map[string]bool{}
	for p := range pkgs {
		if deps, ok := bc.manifest.Packages[p]; ok {
			out[p] = true
			for _, d := range deps {
				out[d] = true
			}
		}
	}
	return out
}

func (bc *buildCtx) writeImportCfg(name string, stdPkgs map[string]bool) (string, error) {
	var b strings.Builder
	names := make([]string, 0, len(stdPkgs))
	for p := range stdPkgs {
		names = append(names, p)
	}
	sort.Strings(names)
	for _, p := range names {
		fmt.Fprintf(&b, "packagefile %s=%s\n", p, bc.g.wasiPath("pkg", bc.goos+"_"+bc.goarch, p+".a"))
	}
	bc.builtMu.Lock()
	localNames := make([]string, 0, len(bc.built))
	for p := range bc.built {
		localNames = append(localNames, p)
	}
	sort.Strings(localNames)
	for _, p := range localNames {
		fmt.Fprintf(&b, "packagefile %s=%s\n", p, bc.built[p])
	}
	bc.builtMu.Unlock()

	rel := path.Join(bc.workRel, name)
	if err := bc.ram.WriteFile(rel, []byte(b.String())); err != nil {
		return "", err
	}
	return volToWASI("ram", rel), nil
}

func (bc *buildCtx) compileOne(ctx context.Context, pkg *buildTarget, outWASI string, stdPkgs map[string]bool, cache *wasm.Cache) error {
	t0 := time.Now()
	cfgPath, err := bc.writeImportCfg("compile-"+sanitize(pkg.pkgPath)+".cfg", stdPkgs)
	if err != nil {
		return err
	}

	env := []string{
		"GOOS=" + bc.goos,
		"GOARCH=" + bc.goarch,
		"GOROOT=" + bc.g.wasiPath(),
	}

	// Handle assembly files if present (generates symabis for compile).
	var symabisWASI string
	if len(pkg.asmFiles) > 0 {
		if bc.asmCode == nil {
			bc.asmCode, err = readTool(ctx, bc.cfg, bc.g, "asm")
			if err != nil {
				return err
			}
		}
		symabisRel := path.Join(bc.workRel, "symabis-"+sanitize(pkg.pkgPath))
		symabisWASI = volToWASI("ram", symabisRel)
		asmArgs := []string{"-p", pkg.pkgPath, "-GOOS", bc.goos, "-GOARCH", bc.goarch, "-gensymabis", "-o", symabisWASI}
		for _, f := range pkg.asmFiles {
			asmArgs = append(asmArgs, volToWASI(pkg.vol, f))
		}
		if err := runToolWasm(ctx, bc.cfg, "asm", bc.asmCode, asmArgs, env, nil, bc.cfg.Stderr, bc.cfg.Stderr); err != nil {
			return fmt.Errorf("asm -gensymabis %s: %w", pkg.pkgPath, err)
		}
	}

	args := []string{
		"-o", outWASI,
		"-p", pkg.pkgPath,
		"-importcfg", cfgPath,
		"-pack",
	}
	if bc.langFlag != "" {
		args = append(args, "-lang="+bc.langFlag)
	}
	if len(pkg.asmFiles) == 0 {
		args = append(args, "-complete")
	} else {
		args = append(args, "-symabis", symabisWASI)
	}
	args = append(args, bc.opts.gcflags...)
	for _, f := range pkg.goFiles {
		args = append(args, volToWASI(pkg.vol, f))
	}

	if err := runToolWasm(ctx, bc.cfg, "compile", bc.compileCode, args, env, cache, bc.cfg.Stderr, bc.cfg.Stderr); err != nil {
		return fmt.Errorf("compile %s: %w", pkg.pkgPath, err)
	}
	if bc.opts.verbose {
		fmt.Fprintf(bc.cfg.Stderr, "compile %s (%s)\n", pkg.pkgPath, time.Since(t0).Round(time.Millisecond))
	}
	return nil
}

func (bc *buildCtx) linkExe(ctx context.Context, mainArchiveWASI string, stdPkgs map[string]bool, outWASI string) error {
	t0 := time.Now()
	cfgPath, err := bc.writeImportCfg("link.cfg", stdPkgs)
	if err != nil {
		return err
	}
	if bc.linkCode == nil {
		bc.linkCode, err = readTool(ctx, bc.cfg, bc.g, "link")
		if err != nil {
			return err
		}
	}
	args := []string{
		"-o", outWASI,
		"-importcfg", cfgPath,
		"-buildmode=exe",
	}
	args = append(args, bc.opts.ldflags...)
	args = append(args, mainArchiveWASI)

	env := []string{
		"GOOS=" + bc.goos,
		"GOARCH=" + bc.goarch,
		"GOROOT=" + bc.g.wasiPath(),
	}
	err = runToolWasm(ctx, bc.cfg, "link", bc.linkCode, args, env, nil, bc.cfg.Stderr, bc.cfg.Stderr)
	runtime.GC()
	if err != nil {
		return fmt.Errorf("link: %w", err)
	}
	if bc.opts.verbose {
		fmt.Fprintf(bc.cfg.Stderr, "link %s (%s)\n", path.Base(outWASI), time.Since(t0).Round(time.Millisecond))
	}
	return nil
}

func defaultOutputSpec(ctx context.Context, fsys *vfs.NS, tgt *buildTarget, goos, goarch string) string {
	var base string
	if tgt.isExplicitFiles && len(tgt.goFiles) > 0 {
		base = strings.TrimSuffix(path.Base(tgt.goFiles[0]), ".go")
	} else if tgt.dir != "" && tgt.dir != "." {
		base = path.Base(tgt.dir)
	} else {
		base = "a"
	}
	if goos == "wasip1" && goarch == "wasm" {
		base += ".wasm"
	}
	if v, err := fsys.Open(ctx, tgt.vol); err == nil && vfs.IsWritable(v) {
		if tgt.dir == "" || tgt.dir == "." {
			return tgt.vol + ":/" + base
		}
		return tgt.vol + ":/" + path.Join(tgt.dir, base)
	}
	return "ram:/" + base
}

func writeOutput(ctx context.Context, fsys *vfs.NS, spec string, data []byte) error {
	v, rel, err := fsys.Resolve(ctx, spec)
	if err != nil {
		return err
	}
	if !vfs.IsWritable(v) {
		return fmt.Errorf("%s: %w", spec, vfs.ErrReadOnly)
	}
	return v.(vfs.Writable).WriteFile(rel, data)
}

func sanitize(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') {
			b.WriteByte(c)
		} else {
			b.WriteByte('_')
		}
	}
	return b.String()
}

// matchBuildTags evaluates //go:build or // +build lines at the top of a file.
func (bc *buildCtx) matchBuildTags(src []byte) bool {
	eval := func(tag string) bool {
		switch tag {
		case bc.goos, bc.goarch, "gc", "purego":
			return true
		case "unix":
			return bc.goos == "linux" || bc.goos == "darwin" || bc.goos == "freebsd" || bc.goos == "netbsd" || bc.goos == "openbsd"
		case "cgo":
			return false
		}
		if strings.HasPrefix(tag, "go1.") {
			return true // Go 1.27 satisfies all go1.N <= 1.27
		}
		return false
	}

	var goBuildExpr constraint.Expr
	var plusBuildExprs []constraint.Expr

	for _, line := range strings.Split(string(src), "\n") {
		trim := strings.TrimSpace(line)
		if trim == "" {
			continue
		}
		if strings.HasPrefix(trim, "package ") {
			break
		}
		if constraint.IsGoBuild(trim) {
			if e, err := constraint.Parse(trim); err == nil {
				goBuildExpr = e
			}
		} else if constraint.IsPlusBuild(trim) {
			if e, err := constraint.Parse(trim); err == nil {
				plusBuildExprs = append(plusBuildExprs, e)
			}
		}
	}
	if goBuildExpr != nil {
		return goBuildExpr.Eval(eval)
	}
	for _, e := range plusBuildExprs {
		if !e.Eval(eval) {
			return false
		}
	}
	return true
}

var knownOS = map[string]bool{
	"aix": true, "android": true, "darwin": true, "dragonfly": true, "freebsd": true,
	"hurd": true, "illumos": true, "ios": true, "js": true, "linux": true,
	"netbsd": true, "openbsd": true, "plan9": true, "solaris": true, "godeep": true, "tamago": true,
	"wasip1": true, "windows": true,
}

var knownArch = map[string]bool{
	"386": true, "amd64": true, "arm": true, "arm64": true, "loong64": true,
	"mips": true, "mips64": true, "mips64le": true, "mipsle": true, "ppc64": true,
	"ppc64le": true, "riscv64": true, "s390x": true, "wasm": true,
}

// matchFilename implements Go's *_GOOS.go, *_GOARCH.go, *_GOOS_GOARCH.go rules.
func (bc *buildCtx) matchFilename(name string) bool {
	base := name
	if strings.HasSuffix(base, "_test.go") {
		base = strings.TrimSuffix(base, "_test.go")
	} else if i := strings.LastIndexByte(base, '.'); i >= 0 {
		base = base[:i]
	}
	parts := strings.Split(base, "_")
	if len(parts) < 2 {
		return true
	}
	n := len(parts)
	last := parts[n-1]
	prev := parts[n-2]
	if n >= 3 && knownOS[prev] && knownArch[last] {
		return prev == bc.goos && last == bc.goarch
	}
	if knownOS[last] {
		return last == bc.goos
	}
	if knownArch[last] {
		return last == bc.goarch
	}
	return true
}
