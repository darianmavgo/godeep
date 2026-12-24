// Modecheck has Chrome and Gomium load the same pages from a server on this
// computer, and lists where they differ: the requests with their headers in
// the order they came in, how TLS and HTTP/2 start, cookies, cache, and what
// scripts are told. Neither reaches another computer, and nothing makes sound.
//
//	go run ./tools/modecheck                 # Chromium mode; the differences
//	go run ./tools/modecheck -all            # what is the same too
//	go run ./tools/modecheck -mode native    # another mode of Gomium
//	go run ./tools/modecheck -write          # into pkg/web/mode/measured.txt
//	go run ./tools/modecheck -logs           # the insides: what each does, in order (docs/os/BrowserLogs.md)
//
//go:debug x509usefallbackroots=1
package main

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"flag"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"godeep/apps/gomium"
	"godeep/tools/webref"
)

func main() {
	all := flag.Bool("all", false, "what is the same too")
	inMode := flag.String("mode", "chromium", "Gomium's mode")
	write := flag.Bool("write", false, "write the differences to pkg/web/mode/measured.txt, for the table")
	chromePath := flag.String("chrome", "", "Chrome's program (default: Chromium of the version that comparisons are made with)")
	logs := flag.Bool("logs", false, "compare what both browsers log of their work: with the names of made-up pages, addresses on this computer or folders of saved pages (default: all made-up pages)")
	out := flag.String("out", "bin/logs", "with -logs: the folder for the logs")
	anyVersion := flag.Bool("any-version", false, "with -logs: take a Chromium that isn't the version of the mode")
	private := flag.Bool("private", false, "with -logs: have Chromium leave the names of cookies out, as for sites that aren't made up")
	inWindow := flag.String("session", "", "open Chromium in a window for a person to use, and log into this folder, cookies and all, until it is closed")
	behind := flag.Bool("minimized", false, "with -session, on Windows: don't take the focus")
	asFile := flag.String("compare", "", "with -logs: compare two logs that are there: CHROMIUM.jsonl,GOMIUM.jsonl")
	flag.Parse()
	if *logs || *inWindow != "" || *asFile != "" {
		if *asFile != "" {
			check(compareFiles(*asFile))
			return
		}
		check(compareLogs(logOptions{session: *inWindow, behind: *behind, chrome: *chromePath, mode: *inMode, out: *out, anyVersion: *anyVersion, private: *private}, flag.Args()))
		return
	}
	if *chromePath == "" {
		var err error
		*chromePath, err = webref.FindChrome()
		check(err)
	}
	if err := webref.CheckChrome(*chromePath); err != nil {
		if *write {
			check(fmt.Errorf("the table is of one version: %w", err))
		}
		fmt.Fprintln(os.Stderr, "note:", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	want := map[string]string{}
	got := map[string]string{}
	cert, err := theCert()
	check(err)
	pool := x509.NewCertPool() // what Gomium trusts here
	pool.AddCert(cert.Leaf)
	x509.SetFallbackRoots(pool)
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, secure := range []bool{true, false} {
		wg.Go(func() {
			m := measure(ctx, secure, func(url string, done <-chan struct{}) { chrome(ctx, *chromePath, url, done) })
			mu.Lock()
			defer mu.Unlock()
			maps.Copy(want, m)
		})
		wg.Go(func() {
			m := measure(ctx, secure, func(url string, done <-chan struct{}) { ours(ctx, url, *inMode, done) })
			mu.Lock()
			defer mu.Unlock()
			maps.Copy(got, m)
		})
	}
	wg.Wait()
	keys := slices.Sorted(maps.Keys(want))
	for k := range got {
		if _, ok := want[k]; !ok {
			keys = append(keys, k)
		}
	}
	slices.Sort(keys)
	same := 0
	type pair struct{ what, want, got string }
	where := map[pair][]string{} // the same difference in many requests is told once
	var order []pair
	for _, k := range keys {
		w, wok := want[k]
		g, gok := got[k]
		if strings.HasSuffix(k, "(order)") && wok && gok {
			w, g = common(w, g), common(g, w)
		}
		if w == g && wok == gok {
			if same++; *all {
				fmt.Printf("=\t%s\t%s\n", k, w)
			}
			continue
		}
		if !wok {
			w = "(none)"
		}
		if !gok {
			g = "(none)"
		}
		p, at := pair{k, w, g}, ""
		if proto, rest, ok := strings.Cut(k, " request "); ok {
			i := strings.LastIndex(rest, " ")
			p.what, at = proto+" header "+rest[i+1:], rest[:i]
		}
		if where[p] == nil {
			order = append(order, p)
		}
		where[p] = append(where[p], at)
	}
	slices.SortStableFunc(order, func(a, b pair) int { return strings.Compare(a.what, b.what) })
	for _, p := range order {
		fmt.Printf("≠\t%s\n\tChrome  %s\n\tGomium  %s\n", p.what, p.want, p.got)
		if at := where[p]; at[0] != "" {
			fmt.Printf("\tin %d: %s\n", len(at), strings.Join(at[:min(4, len(at))], ", "))
		}
	}
	fmt.Printf("%d the same, %d different, in %d ways\n", same, len(keys)-same, len(order))
	if *write {
		var b strings.Builder
		fmt.Fprintf(&b, "# Written by go run ./tools/modecheck -write: what differs, Chrome, Gomium, where.\n# reference: %s\n", version(want))
		for _, p := range order {
			if aboutHere.MatchString(p.what) {
				continue
			}
			at := where[p]
			fmt.Fprintln(&b, strings.Join([]string{p.what, flat(p.want), flat(p.got), strings.Join(at[:min(4, len(at))], ", ")}, "\t"))
		}
		check(os.WriteFile("pkg/web/mode/measured.txt", []byte(b.String()), 0o644))
	}
}

func check(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "modecheck:", err)
		os.Exit(1)
	}
}

func measure(ctx context.Context, secure bool, browse func(url string, done <-chan struct{})) map[string]string {
	rec := newRecord()
	s, err := newServer(rec)
	check(err)
	defer s.Close()
	base := func(host string, secure bool) string {
		if secure {
			return "https://" + host + ":" + port(s.TLS.Addr().String())
		}
		return "http://" + host + ":" + port(s.Plain.Addr().String())
	}
	s.answer = site(rec, func(secure bool) string { return base("127.0.0.1", secure) })
	done := make(chan struct{})
	var report []byte
	go func() {
		defer close(done)
		select {
		case report = <-rec.Report:
			time.Sleep(2 * time.Second) // the form, and what comes after
		case <-ctx.Done():
		case <-time.After(30 * time.Second):
		}
	}()
	browse(base("localhost", secure)+"/start", done)
	<-done
	prefix := "http"
	if secure {
		prefix = "https"
	}
	clean := strings.NewReplacer(port(s.TLS.Addr().String()), "PORT", port(s.Plain.Addr().String()), "PORT", "HeadlessChrome", "Chrome")
	out := map[string]string{}
	var js map[string]string
	if err := json.Unmarshal(report, &js); err != nil {
		fmt.Fprintf(os.Stderr, "modecheck: no answers of scripts (%s): %v %.80s\n", prefix, err, report)
	}
	for k, v := range js {
		out[prefix+" script "+k] = clean.Replace(v)
	}
	rec.mu.Lock()
	defer rec.mu.Unlock()
	count := map[string]int{}
	for _, q := range rec.Requests {
		id := q.Method + " " + q.Path
		if count[id]++; count[id] > 1 {
			id += fmt.Sprintf(" #%d", count[id])
		}
		names := make([]string, 0, len(q.Headers))
		for _, h := range q.Headers {
			names = append(names, h.Name)
			v := h.Value
			if strings.EqualFold(h.Name, "content-length") && q.Path == "/report" {
				v = "N"
			}
			out[prefix+" request "+id+" "+strings.ToLower(h.Name)] = clean.Replace(v)
		}
		out[prefix+" request "+id+" (order)"] = strings.Join(names, " ")
	}
	if secure {
		if len(rec.Hellos) > 0 {
			for k, v := range rec.Hellos[0].Facts() {
				out["tls "+k] = v
			}
		}
		out["http2 start"] = strings.Join(rec.H2, "; ")
	}
	return out
}

var portRE = regexp.MustCompile(`:(\d+)$`)

func port(addr string) string { return portRE.FindStringSubmatch(addr)[1] }

func chrome(ctx context.Context, program, url string, done <-chan struct{}) {
	dir, err := os.MkdirTemp("", "modecheck-chrome-*")
	check(err)
	cmd := exec.CommandContext(ctx, program, "--headless=new", "--mute-audio", "--user-data-dir="+dir, "--no-first-run",
		"--no-default-browser-check", "--ignore-certificate-errors", "--window-size=1280,800",
		"--disable-background-networking", "--disable-component-update", "--disable-sync",
		"--host-resolver-rules=MAP * ~NOTFOUND , EXCLUDE localhost , EXCLUDE 127.0.0.1", url)
	check(cmd.Start())
	<-done
	_ = cmd.Process.Kill()
	_ = cmd.Wait()
	for range 10 { // its children hold the profile for a moment
		if os.RemoveAll(dir) == nil {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func ours(ctx context.Context, url, inMode string, done <-chan struct{}) {
	s, err := gomium.NewWebSession(ctx, &gomium.WebTermOptions{Width: 1280, Height: 800, Scale: 1, Settle: time.Second, Mode: inMode}, gomium.WebTermEnv{})
	check(err)
	defer s.Close()
	if err := s.Open(ctx, url, true); err != nil {
		fmt.Fprintln(os.Stderr, "modecheck: Gomium:", err)
	}
	for {
		select {
		case <-done:
			return
		default:
			s.Tick(ctx, 50*time.Millisecond)
		}
	}
}

// aboutHere is what tells of this computer, and not of the browsers.
var aboutHere = regexp.MustCompile(`(?i)device-?memory|hardwareConcurrency|webgl|script audio|script worker$|prefers-color-scheme`)

func flat(s string) string { return strings.NewReplacer("\t", " ", "\r", "", "\n", " | ").Replace(s) }

// version is the browser that was measured against, by its own words.
func version(facts map[string]string) string {
	var d struct {
		FullVersionList []struct{ Brand, Version string }
	}
	_ = json.Unmarshal([]byte(facts["https script navigator.userAgentData.high"]), &d)
	name := "Chromium"
	v := ""
	for _, b := range d.FullVersionList {
		switch b.Brand {
		case "Google Chrome":
			name, v = b.Brand, b.Version
		case "Chromium":
			v = b.Version
		}
	}
	return name + " " + v + " on " + runtime.GOOS
}

// common is the names of a that b has too, each once: that one browser sends a
// header and the other doesn't is a difference of its own.
func common(a, b string) string {
	theirs, seen := strings.Fields(b), map[string]bool{}
	return strings.Join(slices.DeleteFunc(strings.Fields(a), func(n string) bool {
		drop := seen[n] || !slices.Contains(theirs, n)
		seen[n] = true
		return drop
	}), " ")
}
