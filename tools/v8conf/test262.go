package main

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"time"

	"godeep/pkg/web/v8"
	"godeep/pkg/web/v8/ast"
	"godeep/pkg/web/v8/ignition"
	"godeep/pkg/web/v8/value"
)

// test262 is the test suite of ECMA-262 and ECMA-402. It isn't part of a V8
// checkout made without its dependencies, so -test262 names one, best at the
// revision in V8's DEPS. Tests run as V8 runs them, with the harness-*.js of
// V8's test/test262, and are held against test262.status there: a test that
// Chrome's V8 fails too is counted apart.

const t262 = "test262/" // prefix of the names of tests; "#strict" follows if in strict mode

// Features of tests that Chrome does not ship: V8 has them behind a flag
// (src/flags/feature-flags.h).
var unshipped = map[string]bool{
	"ShadowRealm": true, "decorators": true, "source-phase-imports": true, "source-phase-imports-module-source": true,
	"immutable-arraybuffer": true, "import-defer": true, "import-bytes": true, "iterator-chunking": true, "await-dictionary": true,
}

// openDir opens a folder, or a zip file of one.
func openDir(name string) (fs.FS, error) {
	if !strings.HasSuffix(name, ".zip") {
		_, err := os.Stat(name)
		return os.DirFS(name), err
	}
	z, err := zip.OpenReader(name)
	if err != nil {
		return nil, err
	}
	// All may be in one folder in there.
	if l, err := fs.ReadDir(z, "."); err == nil && len(l) == 1 && l[0].IsDir() {
		return fs.Sub(z, l[0].Name())
	}
	return z, nil
}

// open262 opens the suite and the folder of V8 that adapts it.
func open262(v8, dir string) (own, suite fs.FS, err error) {
	if !strings.HasSuffix(v8, ".zip") {
		v8 = filepath.Join(v8, "test", "test262")
	}
	if own, err = openDir(v8); err == nil {
		suite, err = openDir(dir)
	}
	return own, suite, err
}

// record is the YAML at the start of a test.
type record struct {
	flags, features, includes map[string]bool
	files                     []string // the includes, in order
	phase, throws             string   // of a negative test
}

var (
	frontmatter = regexp.MustCompile(`(?s)/\*---\r?\n?(.*?)---\*/`)
	yamlKey     = regexp.MustCompile(`^(\w+):\s*(.*)$`)
)

func parseRecord(src string) record {
	r := record{flags: map[string]bool{}, features: map[string]bool{}, includes: map[string]bool{}}
	m := frontmatter.FindStringSubmatch(src)
	if m == nil {
		return r
	}
	key, open := "", ""
	add := func(list string) {
		for _, s := range strings.Split(list, ",") {
			if s = strings.TrimSpace(s); s == "" {
				continue
			}
			switch key {
			case "flags":
				r.flags[s] = true
			case "features":
				r.features[s] = true
			case "includes":
				r.includes[s] = true
				r.files = append(r.files, s)
			}
		}
	}
	for _, line := range strings.FieldsFunc(m[1], func(c rune) bool { return c == '\n' || c == '\r' }) {
		if i := strings.Index(line, " #"); i >= 0 && key != "info" && key != "description" {
			line = line[:i]
		}
		t := strings.TrimSpace(line)
		if open != "" { // a list in brackets over several lines
			list, _, closed := strings.Cut(t, "]")
			add(list)
			if closed {
				open = ""
			}
			continue
		}
		if k := yamlKey.FindStringSubmatch(line); k != nil {
			key, t = k[1], k[2]
			if l, ok := strings.CutPrefix(t, "["); ok {
				list, _, closed := strings.Cut(l, "]")
				add(list)
				if !closed {
					open = key
				}
			}
			continue
		}
		if s, ok := strings.CutPrefix(t, "- "); ok {
			add(s)
		} else if key == "negative" {
			if s, ok := strings.CutPrefix(t, "phase:"); ok {
				r.phase = strings.TrimSpace(s)
			} else if s, ok := strings.CutPrefix(t, "type:"); ok {
				r.throws = strings.TrimSpace(s)
			}
		}
	}
	return r
}

// list262 names the tests under dir/test/suites that Chrome could run, one
// name per mode, and those that are skipped.
func list262(dir fs.FS, suites []string, run string) (tests []string, skipped []result, err error) {
	var re *regexp.Regexp
	if run != "" {
		if re, err = regexp.Compile(run); err != nil {
			return nil, nil, err
		}
	}
	for _, s := range suites {
		err := fs.WalkDir(dir, "test/"+s, func(p string, e fs.DirEntry, err error) error {
			if err != nil || e.IsDir() || !strings.HasSuffix(p, ".js") || strings.HasSuffix(p, "_FIXTURE.js") {
				return err
			}
			name := t262 + strings.TrimSuffix(strings.TrimPrefix(p, "test/"), ".js")
			if re != nil && !re.MatchString(name) {
				return nil
			}
			b, err := fs.ReadFile(dir, p)
			if err != nil {
				return err
			}
			r := parseRecord(string(b))
			for f := range r.features {
				if unshipped[f] {
					skipped = append(skipped, result{Test: name, Status: "skip", Msg: "not in Chrome: " + f})
					return nil
				}
			}
			if !r.flags["onlyStrict"] {
				tests = append(tests, name)
			}
			if !r.flags["noStrict"] && !r.flags["module"] && !r.flags["raw"] {
				tests = append(tests, name+"#strict")
			}
			return nil
		})
		if err != nil {
			return nil, nil, err
		}
	}
	return tests, skipped, nil
}

// expectations are the lines of test262.status that hold for Chrome on a
// desktop: what V8 is known to fail ("FAIL") or does not run ("SKIP").
type expectations struct {
	exact map[string]string
	globs [][2]string
}

var (
	statusLine    = regexp.MustCompile(`^\s*'([^']+)':\s*\[([^\]]*)\]`)
	statusSection = regexp.MustCompile(`^\s*\[(.+), \{`)
)

func readStatus(own fs.FS) (expectations, error) {
	x := expectations{exact: map[string]string{}}
	b, err := fs.ReadFile(own, "test262.status")
	if err != nil {
		return x, err
	}
	always := false
	for _, l := range strings.Split(string(b), "\n") {
		if m := statusSection.FindStringSubmatch(l); m != nil {
			always = m[1] == "ALWAYS"
			continue
		}
		m := statusLine.FindStringSubmatch(l)
		if m == nil || !always {
			continue
		}
		what := ""
		switch {
		case strings.Contains(m[2], "SKIP"):
			what = "SKIP"
		case strings.Contains(m[2], "FAIL"):
			what = "FAIL"
		default:
			continue
		}
		if strings.Contains(m[1], "*") {
			x.globs = append(x.globs, [2]string{m[1], what})
		} else {
			x.exact[m[1]] = what
		}
	}
	return x, nil
}

func (x expectations) of(test string) string {
	test, _, _ = strings.Cut(strings.TrimPrefix(test, t262), "#")
	if w := x.exact[test]; w != "" {
		return w
	}
	for _, g := range x.globs {
		pre, _, _ := strings.Cut(g[0], "*")
		if strings.HasPrefix(test, pre) {
			return g[1]
		}
	}
	return ""
}

// report262 prints how many tests pass by area, and of the failures how many
// Chrome's V8 has too. A test counts as one, whatever modes it runs in.
func report262(rs []result, x expectations, depth int) {
	type tally struct{ pass, both, fail, skip int }
	worst := map[string]result{}
	for _, r := range rs {
		n, _, _ := strings.Cut(r.Test, "#")
		if old, ok := worst[n]; !ok || old.Status == "pass" {
			worst[n] = r
		}
	}
	areas, total := map[string]*tally{}, &tally{}
	for n, r := range worst {
		p := strings.Split(strings.TrimPrefix(path.Dir(n), t262), "/")
		a := strings.Join(p[:min(depth, len(p))], "/")
		if areas[a] == nil {
			areas[a] = &tally{}
		}
		for _, t := range []*tally{areas[a], total} {
			switch {
			case r.Status == "skip" || x.of(n) == "SKIP":
				t.skip++
			case r.Status == "pass":
				t.pass++
			case x.of(n) == "FAIL":
				t.both++
			default:
				t.fail++
			}
		}
	}
	var names []string
	for a := range areas {
		names = append(names, a)
	}
	sort.Slice(names, func(i, j int) bool {
		if areas[names[i]].fail != areas[names[j]].fail {
			return areas[names[i]].fail > areas[names[j]].fail
		}
		return names[i] < names[j]
	})
	fmt.Printf("%-48s %7s %7s %14s %8s\n", "area", "pass", "fail", "Chrome fails", "skipped")
	for _, a := range names {
		if t := areas[a]; t.fail > 0 {
			fmt.Printf("%-48s %7d %7d %14d %8d\n", a, t.pass, t.fail, t.both, t.skip)
		}
	}
	ran := total.pass + total.fail + total.both
	fmt.Printf("%-48s %7d %7d %14d %8d   %.1f%% of %d\n", "test262", total.pass, total.fail, total.both, total.skip, 100*float64(total.pass)/float64(max(1, ran)), ran)
}

// d8 stands for the parts of d8 that the harness needs.
const d8for262 = `
function gc(o) { if (o && typeof o == "object" && o.execution === "async") return Promise.resolve(); }
var v8GC = gc;
globalThis.performance = {now() { return __perfNow(); }};
`

func run262(own, dir fs.FS, name string, limit time.Duration) (r result) {
	r = result{Test: name, Status: "fail"}
	defer func() {
		if p := recover(); p != nil {
			stack := make([]byte, 4096)
			stack = stack[:runtime.Stack(stack, false)]
			r.Msg = fmt.Sprintf("go panic: %v at %s", p, panicPlace(string(stack)))
		}
	}()
	rel, strict := strings.CutSuffix(strings.TrimPrefix(name, t262), "#strict")
	file := "test/" + rel + ".js"
	b, err := fs.ReadFile(dir, file)
	if err != nil {
		r.Msg = err.Error()
		return r
	}
	src := string(b)
	rec := parseRecord(src)
	if strict {
		src = "\"use strict\";\n" + src
	}

	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	iso := v8.NewIsolate(v8.DefaultTierConfig())
	started := time.Now()
	var printed []string
	prepare := func(iso *v8.Isolate) {
		iso.RegisterHostFunc("__perfNow", func(context.Context, value.Value, []value.Value) (value.Value, error) {
			return value.FromNumber(float64(time.Since(started).Microseconds()) / 1000), nil
		})
		iso.InstallD8Realm()
	}
	iso.PrepareWorker = func(w *v8.Isolate) {
		prepare(w)
		_, _ = w.EvalNamed(ctx, d8for262, "d8.js")
	}
	prepare(iso)
	iso.ModuleHost = files262{dir: dir}
	type timer struct {
		fn value.Value
	}
	var timers []timer
	iso.RegisterHostFunc("print", func(ctx context.Context, _ value.Value, a []value.Value) (value.Value, error) {
		if len(a) > 0 {
			s, err := ignition.ToStr(ctx, iso, a[0])
			if err != nil {
				return value.Undefined(), err
			}
			printed = append(printed, s)
		}
		return value.Undefined(), nil
	})
	iso.RegisterHostFunc("quit", func(context.Context, value.Value, []value.Value) (value.Value, error) {
		return value.Undefined(), nil
	})
	iso.RegisterHostFunc("setTimeout", func(_ context.Context, _ value.Value, a []value.Value) (value.Value, error) {
		if len(a) > 0 {
			timers = append(timers, timer{a[0]})
		}
		return value.Smi(int32(len(timers))), nil
	})
	iso.RegisterHostFunc("__detach", func(_ context.Context, _ value.Value, a []value.Value) (value.Value, error) {
		if len(a) > 0 && a[0].Obj() != nil && a[0].Obj().ArrayBufferData() != nil {
			a[0].Obj().ArrayBufferData().Data = nil
			a[0].Obj().ArrayBufferData().Detached = true
		}
		return value.Undefined(), nil
	})

	type script struct {
		from fs.FS
		name string
	}
	var pre []script
	if rec.flags["CanBlockIsFalse"] {
		iso.SetCanBlock(false)
	}
	if !rec.flags["raw"] {
		pre = append(pre, script{dir, "harness/sta.js"}, script{dir, "harness/assert.js"}, script{own, "harness-adapt.js"})
		if strings.HasPrefix(rel, "built-ins/Atomics/") {
			pre = append(pre, script{own, "harness-agent.js"})
		}
		if rec.features["IsHTMLDDA"] {
			pre = append(pre, script{own, "harness-ishtmldda.js"})
		}
		if rec.flags["async"] {
			pre = append(pre, script{own, "harness-done.js"})
		}
		for _, f := range rec.files {
			if f == "detachArrayBuffer.js" {
				pre = append(pre, script{own, f})
			} else {
				pre = append(pre, script{dir, "harness/" + f})
			}
		}
	}
	if _, err := iso.EvalNamed(ctx, d8for262, "d8.js"); err != nil {
		r.Msg = "harness: " + firstLines(err.Error())
		return r
	}
	for _, f := range pre {
		b, err := fs.ReadFile(f.from, f.name)
		if err != nil {
			r.Msg = err.Error()
			return r
		}
		s := strings.ReplaceAll(string(b), "%ArrayBufferDetach(", "__detach(")
		if f.from == own && strings.Contains(s, "%") {
			return result{Test: name, Status: "skip", Msg: "needs " + native.FindString(s) + ")"}
		}
		if _, err := iso.EvalNamed(ctx, s, "file:///"+f.name); err != nil {
			r.Msg = "harness " + f.name + ": " + firstLines(describe(ctx, iso, err))
			return r
		}
	}
	var module value.Value
	if rec.flags["module"] {
		module, err = iso.EvalModule(ctx, src, "file:///"+file)
	} else {
		_, err = iso.EvalNamed(ctx, src, "file:///"+file)
	}
	if err == nil {
		err = iso.DrainMicrotasks(ctx)
	}
	finished := func() bool {
		return !rec.flags["async"] || len(printed) > 0 && strings.HasPrefix(printed[len(printed)-1], "Test262:Async")
	}
	for n := 0; err == nil && (n < 100000 || len(timers) > 0) && !finished(); n++ {
		switch {
		case n%2 == 0 && iso.DeliverWorkerMessages(ctx) > 0:
			err = iso.DrainMicrotasks(ctx) // some may only be read by getMessage
		case len(timers) > 0:
			if n > 1000 {
				time.Sleep(100 * time.Microsecond) // it polls; let the agents run
			}
			t := timers[0]
			timers = timers[1:]
			if _, err = iso.Call(ctx, t.fn, value.Undefined(), nil); err == nil {
				err = iso.DrainMicrotasks(ctx)
			}
		case iso.WorkersWaiting():
			time.Sleep(time.Millisecond)
			err = ctx.Err()
		default:
			// An Atomics.waitAsync may still time out.
			time.Sleep(time.Millisecond)
			if err = ctx.Err(); err == nil {
				err = iso.DrainMicrotasks(ctx)
			}
		}
	}
	if ctx.Err() != nil {
		r.Status = "timeout"
		return r
	}
	if err == nil && module.Kind() == value.KindObject {
		if s, v := v8.PromiseResult(module); s == value.PromiseRejected {
			err = &ignition.JSException{Val: v}
		}
	}
	if rec.phase != "" {
		if got := errorName(ctx, iso, err); got == rec.throws {
			r.Status = "pass"
		} else if err == nil {
			r.Msg = "did not throw " + rec.throws
		} else {
			r.Msg = "threw " + got + ", not " + rec.throws + ": " + firstLines(describe(ctx, iso, err))
		}
		return r
	}
	if err != nil {
		r.Msg = firstLines(describe(ctx, iso, err))
		return r
	}
	if rec.flags["async"] && (len(printed) == 0 || printed[len(printed)-1] != "Test262:AsyncTestComplete") {
		if r.Msg = "async test never finished"; len(printed) > 0 {
			r.Msg = firstLines(printed[len(printed)-1])
		}
		return r
	}
	r.Status = "pass"
	return r
}

// errorName is the name of the constructor of what was thrown. A script that
// does not parse says so in an error of its own.
func errorName(ctx context.Context, iso *v8.Isolate, err error) string {
	if err == nil {
		return ""
	}
	je, ok := err.(*ignition.JSException)
	if !ok {
		var se *ast.SyntaxError
		if errors.As(err, &se) {
			if se.Kind != "" {
				return se.Kind
			}
			return "SyntaxError"
		}
		return err.Error()
	}
	iso.SetGlobal("__exc", je.Val)
	v, e := iso.Eval(ctx, `(function(e) { try { return typeof e == "object" && e !== null ? String(e.constructor.name) : "a primitive" } catch (_) { return "?" } })(__exc)`)
	if e != nil {
		return "?"
	}
	return v.ToString()
}

func panicPlace(stack string) string {
	for _, l := range strings.Split(stack, "\n") {
		if l = strings.TrimSpace(l); strings.Contains(l, "/pkg/web/v8/") && strings.Contains(l, ".go:") {
			return filepath.Base(strings.Fields(l)[0])
		}
	}
	return ""
}

// files262 loads modules from the suite.
type files262 struct {
	files
	dir fs.FS
}

func (files262) ResolveModule(referrer, spec string) (string, error) {
	return "file:///" + path.Join(path.Dir(strings.TrimPrefix(referrer, "file:///")), spec), nil
}

func (f files262) LoadModule(_ context.Context, url, _ string) (string, error) {
	b, err := fs.ReadFile(f.dir, strings.TrimPrefix(url, "file:///"))
	if err != nil {
		return "", errors.New("Cannot read module " + path.Base(url))
	}
	return string(b), nil
}
