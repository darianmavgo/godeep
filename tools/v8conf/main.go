// Command v8conf runs V8's own JavaScript test suite (test/mjsunit and
// friends, from a Chromium or V8 checkout on this machine) against godeep's
// engine in pkg/web/v8 and reports what passes.
//
//	go run ./tools/v8conf                      # default suites
//	go run ./tools/v8conf -suite mjsunit/es6   # one directory
//	go run ./tools/v8conf -run array-splice -v # some tests, with messages
//	go run ./tools/v8conf -base old.json       # what changed since old.json
//	go run ./tools/v8conf -test262 DIR         # test262 instead, see test262.go
//
// The checkout comes from -v8, then $V8_SRC, then the usual Chromium
// locations under the home directory. No test is copied into this repo.
// Each worker is a child process: a test that hangs or exhausts memory costs
// only itself.
package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"godeep/pkg/web/v8"
	jit "godeep/pkg/web/v8/native"
)

const defaultSuites = "mjsunit,mjsunit/es6,mjsunit/es7,mjsunit/es8,mjsunit/es9,mjsunit/harmony,mjsunit/regexp,mjsunit/iterator-helpers,mjsunit/regress"

// result is one test's outcome, passed from worker to parent as a JSON line.
type result struct {
	Test   string `json:"test"`
	Status string `json:"status"` // pass, fail, skip, timeout, crash
	Msg    string `json:"msg,omitempty"`
}

func main() {
	src := flag.String("v8", "", "V8 checkout (the directory that holds test/)")
	suites := flag.String("suite", defaultSuites, "comma-separated directories under test/")
	run := flag.String("run", "", "only tests whose path matches this regexp")
	workers := flag.Int("j", 6, "worker processes")
	limit := flag.Duration("timeout", 4*time.Second, "time per test")
	verbose := flag.Bool("v", false, "print every failure")
	out := flag.String("o", "", "write results as JSON")
	base := flag.String("base", "", "compare with an earlier -o file")
	worker := flag.Bool("worker", false, "internal: run tests named on stdin")
	big := flag.Bool("big", false, "run tests that need more memory or time again, with V8's own limits")
	heap := flag.Int("heap", 900, "internal: MB of heap a worker may use")
	dir262 := flag.String("test262", "", "run test262 from this checkout instead; -suite then names directories under its test/")
	flag.IntVar(&nativeAfter, "native", jit.Hot, "times around a loop on numbers before it gets machine code; 0: never")
	depth := flag.Int("depth", 2, "with -test262: how many directories make an area")
	flag.Parse()

	root, err := *src, error(nil)
	if !strings.HasSuffix(root, ".zip") { // of test/test262, for -test262
		root, err = findV8(root)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "v8conf:", err)
		os.Exit(1)
	}
	if *worker {
		runWorker(root, *dir262, *limit, *heap)
		return
	}
	if *dir262 != "" {
		main262(root, *dir262, *suites, *run, *workers, *limit, *heap, *depth, *verbose, *out, *base)
		return
	}
	tests, err := listTests(root, strings.Split(*suites, ","), *run)
	if err != nil {
		fmt.Fprintln(os.Stderr, "v8conf:", err)
		os.Exit(1)
	}
	results := runAll(root, tests, *workers, *limit, *heap)
	if *big {
		results = rerun(root, results, *workers)
	}
	report(results, *verbose)
	if *base != "" {
		if err := compare(*base, results); err != nil {
			fmt.Fprintln(os.Stderr, "v8conf:", err)
		}
	}
	save(*out, results)
}

func save(file string, results []result) {
	if file == "" {
		return
	}
	b, _ := json.MarshalIndent(results, "", " ")
	if err := os.WriteFile(file, b, 0o644); err != nil {
		fmt.Fprintln(os.Stderr, "v8conf:", err)
		os.Exit(1)
	}
}

func main262(root, dir, suites, run string, workers int, limit time.Duration, heap, depth int, verbose bool, out, base string) {
	if suites == defaultSuites {
		suites = "annexB,built-ins,intl402,language,staging"
	}
	own, suite, err := open262(root, dir)
	var x expectations
	if err == nil {
		x, err = readStatus(own)
	}
	var tests []string
	var skipped []result
	if err == nil {
		tests, skipped, err = list262(suite, strings.Split(suites, ","), run)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "v8conf:", err)
		os.Exit(1)
	}
	test262 = dir
	kept := tests[:0]
	for _, t := range tests {
		if x.of(t) == "SKIP" {
			skipped = append(skipped, result{Test: t, Status: "skip", Msg: "V8 skips it"})
		} else {
			kept = append(kept, t)
		}
	}
	results := append(runAll(root, kept, workers, limit, heap), skipped...)
	if verbose {
		for _, r := range results {
			if r.Status != "pass" && r.Status != "skip" && x.of(r.Test) == "" {
				fmt.Printf("%-8s %s: %s\n", r.Status, r.Test, r.Msg)
			}
		}
	}
	report262(results, x, depth)
	if base != "" {
		if err := compare(base, results); err != nil {
			fmt.Fprintln(os.Stderr, "v8conf:", err)
		}
	}
	save(out, results)
}

var test262 string // the checkout that workers are told of

var nativeAfter int // -native, which workers are told too

func tiers() v8.TierConfig {
	c := v8.DefaultTierConfig()
	c.NativeThreshold = nativeAfter
	return c
}

func findV8(arg string) (string, error) {
	var tries []string
	if arg != "" {
		tries = []string{arg}
	} else {
		if e := os.Getenv("V8_SRC"); e != "" {
			tries = append(tries, e)
		}
		if home, err := os.UserHomeDir(); err == nil {
			for _, d := range []string{"Documents/chromium_project/chromium/src/v8", "chromium/src/v8", "v8/v8", "v8"} {
				tries = append(tries, filepath.Join(home, filepath.FromSlash(d)))
			}
		}
	}
	for _, d := range tries {
		if _, err := os.Stat(filepath.Join(d, "test", "mjsunit", "mjsunit.js")); err == nil {
			return d, nil
		}
	}
	return "", fmt.Errorf("no V8 checkout found (tried %s); pass -v8 or set V8_SRC", strings.Join(tries, ", "))
}

func listTests(root string, suites []string, run string) ([]string, error) {
	var re *regexp.Regexp
	if run != "" {
		var err error
		if re, err = regexp.Compile(run); err != nil {
			return nil, err
		}
	}
	var out []string
	for _, s := range suites {
		files, err := filepath.Glob(filepath.Join(root, "test", filepath.FromSlash(s), "*.js"))
		if err != nil {
			return nil, err
		}
		for _, f := range files {
			name := strings.TrimSuffix(filepath.ToSlash(strings.TrimPrefix(f, filepath.Join(root, "test")+string(filepath.Separator))), ".js")
			if name == "mjsunit/mjsunit" || strings.HasPrefix(name, "message/") && !hasOut(f) || name == "intl/assert" || name == "intl/utils" || name == "mjsunit/mjsunit_numfuzz" || imported.MatchString(name) || (re != nil && !re.MatchString(name)) {
				continue
			}
			out = append(out, name)
		}
		// Module tests; those named skip are only imported by others.
		files, err = filepath.Glob(filepath.Join(root, "test", filepath.FromSlash(s), "*.mjs"))
		if err != nil {
			return nil, err
		}
		for _, f := range files {
			name := filepath.ToSlash(strings.TrimPrefix(f, filepath.Join(root, "test")+string(filepath.Separator)))
			if !imported.MatchString(name) && (re == nil || re.MatchString(name)) {
				out = append(out, name)
			}
		}
	}
	return out, nil
}

// hasOut says whether a test of the message suite says what it prints.
func hasOut(f string) bool {
	_, err := os.Stat(strings.TrimSuffix(f, filepath.Ext(f)) + ".out")
	return err == nil
}

// bigHeap is V8's own heap limit on a 64-bit machine, in MB.
const bigHeap = 4096

// rerun gives the tests that ran out of memory or time what V8 would give
// them. Only two big ones run at once, so the machine keeps enough memory.
func rerun(root string, results []result, workers int) []result {
	var mem, slow []string
	for _, r := range results {
		switch {
		case r.Status == "crash" && strings.Contains(r.Msg, "memory"):
			mem = append(mem, r.Test)
		case r.Status == "timeout":
			slow = append(slow, r.Test)
		}
	}
	var again [2][]result
	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); again[0] = runAll(root, mem, 2, 20*time.Second, bigHeap) }()
	go func() { defer wg.Done(); again[1] = runAll(root, slow, max(1, workers-4), 10*time.Second, 900) }()
	wg.Wait()
	byName := map[string]result{}
	for _, r := range append(again[0], again[1]...) {
		byName[r.Test] = r
	}
	for i, r := range results {
		if n, ok := byName[r.Test]; ok {
			results[i] = n
		}
	}
	return results
}

// runAll hands tests to worker processes and collects one result each.
func runAll(root string, tests []string, workers int, limit time.Duration, heap int) []result {
	exe, err := os.Executable()
	if err != nil {
		fmt.Fprintln(os.Stderr, "v8conf:", err)
		os.Exit(1)
	}
	jobs := make(chan string)
	results := make(chan result)
	var wg sync.WaitGroup
	for range min(workers, max(1, len(tests))) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var w *proc
			for t := range jobs {
				if w == nil {
					if w, err = startWorker(exe, root, limit, heap); err != nil {
						results <- result{Test: t, Status: "crash", Msg: err.Error()}
						w = nil
						continue
					}
				}
				r, alive := w.do(t, limit+2*time.Second)
				if !alive {
					w = nil
				}
				results <- r
			}
			if w != nil {
				w.stop()
			}
		}()
	}
	go func() {
		for _, t := range tests {
			jobs <- t
		}
		close(jobs)
		wg.Wait()
		close(results)
	}()
	var all []result
	for r := range results {
		all = append(all, r)
	}
	sort.Slice(all, func(i, j int) bool { return all[i].Test < all[j].Test })
	return all
}

type proc struct {
	cmd   *exec.Cmd
	in    *bufio.Writer
	lines chan string
	errb  *tail
}

// tail keeps the first part of a worker's stderr, for crash messages.
type tail struct {
	mu sync.Mutex
	b  []byte
}

func (t *tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if room := 600 - len(t.b); room > 0 {
		t.b = append(t.b, p[:min(room, len(p))]...)
	}
	return len(p), nil
}

func startWorker(exe, root string, limit time.Duration, heap int) (*proc, error) {
	cmd := exec.Command(exe, "-worker", "-v8", root, "-test262", test262, "-timeout", limit.String(), "-heap", strconv.Itoa(heap), "-native", strconv.Itoa(nativeAfter))
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	w := &proc{cmd: cmd, in: bufio.NewWriter(stdin), lines: make(chan string), errb: &tail{}}
	cmd.Stderr = w.errb
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	go func() {
		sc := bufio.NewScanner(stdout)
		sc.Buffer(make([]byte, 1<<16), 1<<22)
		for sc.Scan() {
			w.lines <- sc.Text()
		}
		close(w.lines)
	}()
	return w, nil
}

func (w *proc) do(test string, limit time.Duration) (result, bool) {
	fmt.Fprintln(w.in, test)
	_ = w.in.Flush()
	select {
	case line, ok := <-w.lines:
		if !ok {
			_ = w.cmd.Wait()
			msg, _, _ := strings.Cut(string(w.errb.b), "\n\n")
			return result{Test: test, Status: "crash", Msg: msg}, false
		}
		var r result
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			return result{Test: test, Status: "crash", Msg: line}, true
		}
		return r, true
	case <-time.After(limit):
		w.stop()
		return result{Test: test, Status: "timeout"}, false
	}
}

func (w *proc) stop() {
	_ = w.cmd.Process.Kill()
	go func() {
		for range w.lines {
		}
	}()
	_ = w.cmd.Wait()
}

func runWorker(root, dir262 string, limit time.Duration, heap int) {
	if err := limitMemory(uintptr(heap+heap/3) << 20); err != nil {
		fmt.Fprintln(os.Stderr, "v8conf: memory limit:", err)
		os.Exit(1)
	}
	debug.SetMemoryLimit(int64(heap) << 20 * 2 / 3)
	debug.SetGCPercent(200)
	var harness []byte
	var err error
	if dir262 == "" {
		harness, err = os.ReadFile(filepath.Join(root, "test", "mjsunit", "mjsunit.js"))
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	go watchMemory(uint64(heap) << 20)
	// Optimizer status is the engine's own business: answer "a function, maybe
	// deoptimized", the state V8's stress modes report, for which mjsunit.js skips
	// its is-it-optimized assertions.
	harness = bytes.ReplaceAll(harness, []byte("return %GetOptimizationStatus(fun);"), []byte("return 5;"))
	var own, suite fs.FS
	if dir262 != "" {
		if own, suite, err = open262(root, dir262); err != nil {
			fmt.Fprintln(os.Stderr, "v8conf:", err)
			os.Exit(1)
		}
	}
	enc := json.NewEncoder(os.Stdout)
	sc := bufio.NewScanner(os.Stdin)
	for sc.Scan() {
		if name := sc.Text(); strings.HasPrefix(name, t262) {
			_ = enc.Encode(run262(own, suite, name, limit))
		} else {
			_ = enc.Encode(runTest(root, string(harness), name, limit))
		}
	}
}

// Flags and constructs that ask for something other than the shipped
// language: unshipped proposals, d8's own API, or the state of V8's
// optimizer and heap.
var (
	skipFlags = regexp.MustCompile(`--(js-staging|harmony|js-(?:decorators|sum|upsert|source-phase|immutable|joint|error-is)|experimental|cppgc|fuzzing|trace|print|expose-(?:cputracemark|externalize|trigger|statistics|async-hooks|serialize)|shared|sandbox|wasm|liftoff|validate-asm|stress-wasm|prof|log|omit-quit|correctness)[\w-]*`)
	skipUses  = regexp.MustCompile(`\b(WebAssembly|quit\(|readline\(|os\.system|testRunner|serializer|%(?:GetOptimizationStatus|HasOwnConstDataProperty|WasmCompile|Is[A-Z]\w*Wasm|SystemBreak))`)
	marker    = regexp.MustCompile(`(?m)^// JS_BUNDLE_(SCRIPT|MODULE_ENTRYPOINT|MODULE)(?::(\S+))?.*$`)
	imported  = regexp.MustCompile(`(modules|shadowrealm)-skip`) // by tests
	native    = regexp.MustCompile(`%([A-Z_]\w*)\(`)
	loads     = regexp.MustCompile(`(?:d8\.file\.execute|\bload)\(\s*['"]([^'"]+)['"]\s*\)`)
)
