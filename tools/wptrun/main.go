// Command wptrun runs a sample of the shared web-platform-tests in Gomium and
// in a headless Chrome, and reports how much of what Chrome passes Gomium
// passes too.
//
//	go run ./tools/wptrun -list MANIFEST.json -out DIR -in chrome
//	go run ./tools/wptrun -list MANIFEST.json -out DIR -in gomium
//	go run ./tools/wptrun -list MANIFEST.json -out DIR -in report
//
// The suite and its server (wpt serve, on its usual ports) are not part of
// this repository. A run goes on where an earlier one with the same -out
// stopped.

//go:debug x509usefallbackroots=1
package main

import (
	"bufio"
	"crypto/x509"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sync"
	"time"
)

func main() {
	list := flag.String("list", "", "the suite's MANIFEST.json")
	out := flag.String("out", "", "directory for the results")
	in := flag.String("in", "gomium", "chrome, gomium or report")
	size := flag.Int("n", 2400, "about how many tests to take")
	least := flag.Int("least", 8, "of each area at least")
	jobs := flag.Int("j", 3, "how many tests run at once")
	only := flag.String("run", "", "only the tests of the sample whose address matches")
	program := flag.String("chrome", `C:\Program Files\Google\Chrome\Application\chrome.exe`, "the Chrome to compare with")
	work := flag.Bool("worker", false, "internal: run the tests on the input")
	flag.Parse()
	if *work {
		trust(os.Getenv("WPTRUN_CA"))
		worker()
		return
	}
	all, left, err := readManifest(*list)
	check(err)
	tests, sizes := pick(all, *size, *least)
	suite := filepath.Dir(*list)
	if in, err := os.Stat(filepath.Join(suite, "wpt")); err == nil && in.IsDir() {
		suite = filepath.Join(suite, "wpt") // Chromium keeps the manifest next to it
	}
	tests, devices, err := withoutDevices(tests, suite)
	check(err)
	if *only != "" {
		re := regexp.MustCompile(*only)
		tests = slices.DeleteFunc(tests, func(t test) bool { return !re.MatchString(t.URL) })
	}
	fmt.Printf("%d of %d tests in %d areas; not among them: %v\n", len(tests), len(all), len(sizes), left)
	reportDevices(os.Stdout, devices)
	if *in == "report" {
		report(os.Stdout, *out, tests, sizes)
		return
	}
	if *in != "chrome" && *in != "gomium" {
		check(fmt.Errorf("there is no browser %q here: chrome or gomium", *in))
	}
	file := filepath.Join(*out, *in+".jsonl")
	had := readResults(file)
	todo := slices.DeleteFunc(slices.Clone(tests), func(t test) bool { _, ok := had[t.URL]; return ok })
	slices.SortFunc(todo, func(a, b test) int { return slices.Compare([]byte(hash("order"+a.URL)), []byte(hash("order"+b.URL))) })
	f, err := os.OpenFile(file, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	check(err)
	defer f.Close()
	var mu sync.Mutex
	n, begun := 0, time.Now()
	done := func(r result) {
		b, err := json.Marshal(r)
		check(err)
		mu.Lock()
		defer mu.Unlock()
		_, err = f.Write(append(b, '\n'))
		check(err)
		if n++; n%50 == 0 || n == len(todo) {
			fmt.Printf("%d of %d in %v\n", n, len(todo), time.Since(begun).Round(time.Second))
		}
	}
	if *in == "gomium" {
		gomiumAll(todo, *jobs, done)
		return
	}
	profile, err := os.MkdirTemp(*out, "profile")
	check(err)
	c, err := startChrome(*program, profile)
	check(err)
	defer os.RemoveAll(profile)
	defer c.stop()
	chromeAll(c, todo, *jobs, done)
}

func check(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "wptrun:", err)
		os.Exit(1)
	}
}

// trust has this process trust only the certificate of the suite's server.
func trust(file string) {
	b, err := os.ReadFile(file)
	check(err)
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(b)
	x509.SetFallbackRoots(pool)
}

func readResults(file string) map[string]result {
	out := map[string]result{}
	f, err := os.Open(file)
	if err != nil {
		return out
	}
	defer f.Close()
	s := bufio.NewScanner(f)
	s.Buffer(nil, 64<<20)
	for s.Scan() {
		var r result
		if json.Unmarshal(s.Bytes(), &r) == nil {
			out[r.URL] = r
		}
	}
	return out
}
