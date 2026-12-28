// Modecheck has Chrome and Gomium load the same pages from a server on this
// computer, and lists where they differ: the requests with their headers in
// the order they came in, how TLS and HTTP/2 start, cookies, cache, and what
// scripts are told. Neither reaches another computer, and nothing makes sound.
//
//	go run ./tools/modecheck                 # the default mode; the differences
//	go run ./tools/modecheck -all            # what is the same too
//	go run ./tools/modecheck -mode native    # another mode of Gomium
//	go run ./tools/modecheck -write          # into pkg/web/mode/measured
//	go run ./tools/modecheck -logs           # the insides: what each does, in order (docs/os/BrowserLogs.md)
//	go run ./tools/modecheck -speed SITE...   # how long saved sites take to load (the same file)
//
//go:debug x509usefallbackroots=1
package main

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"godeep/apps/gomium"
	"github.com/darianmavgo/gomium/web/mode"
	"godeep/tools/webref"
)

func main() {
	all := flag.Bool("all", false, "what is the same too")
	inMode := flag.String("mode", mode.Default, "Gomium's mode, which also says what it is compared with")
	write := flag.Bool("write", false, "write the differences to pkg/web/mode/measured, for the table")
	chromePath := flag.String("chrome", "", "Chrome's program (default: the browser that the mode is named after)")
	logs := flag.Bool("logs", false, "compare what both browsers log of their work: with the names of made-up pages, addresses on this computer or folders of saved pages (default: all made-up pages)")
	out := flag.String("out", "bin/logs", "with -logs: the folder for the logs")
	anyVersion := flag.Bool("any-version", false, "with -logs: take a Chromium that isn't the version of the mode")
	private := flag.Bool("private", false, "with -logs: have Chromium leave the names of cookies out, as for sites that aren't made up")
	inWindow := flag.String("session", "", "open Chromium in a window for a person to use, and log into this folder, cookies and all, until it is closed")
	behind := flag.Bool("minimized", false, "with -session, on Windows: don't take the focus")
	asFile := flag.String("compare", "", "with -logs: compare two logs that are there: CHROMIUM.jsonl,GOMIUM.jsonl")
	account := flag.String("account", "", "ask for the user name and password of this site (https://HOST) and keep them in godeep.db, for go test -tags signin")
	fast := flag.Bool("speed", false, "how long folders of saved sites take to load in both browsers (docs/os/BrowserLogs.md)")
	runs := flag.Int("runs", 3, "with -speed: how often each browser loads a site")
	prof := flag.Bool("profile", false, "with -speed: write what Gomium's time goes to into the folder of -out, as SITE.pprof")
	flag.Parse()
	if at := os.Getenv(speedAt); at != "" && *fast {
		check(speedOfGomium(logOptions{mode: *inMode, out: *out, profile: *prof}, flag.Arg(0)))
		return
	}
	if *account != "" {
		check(keepAccount(*account))
		return
	}
	as, err := mode.Builtin().Mode(*inMode, mode.Platform())
	check(err)
	if *fast {
		o := logOptions{chrome: *chromePath, mode: as.Name, out: *out, profile: *prof}
		if o.chrome == "" {
			o.chrome, err = webref.FindFor(as)
			check(err)
		}
		check(speed(o, flag.Args(), *runs))
		return
	}
	if *logs || *inWindow != "" || *asFile != "" {
		if *asFile != "" {
			check(compareFiles(*asFile))
			return
		}
		check(compareLogs(as, logOptions{session: *inWindow, behind: *behind, chrome: *chromePath, mode: as.Name, out: *out, anyVersion: *anyVersion, private: *private}, flag.Args()))
		return
	}
	if *chromePath == "" {
		*chromePath, err = webref.FindFor(as)
		check(err)
	} else if *write {
		check(errors.New("the table is of the mode's own browser: -write goes without -chrome"))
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
			m := measure(ctx, secure, here, nil, func(url string, done <-chan struct{}) { chrome(ctx, *chromePath, url, done) })
			mu.Lock()
			defer mu.Unlock()
			maps.Copy(want, m)
		})
		wg.Go(func() {
			m := measure(ctx, secure, here, nil, func(url string, done <-chan struct{}) { ours(ctx, url, *inMode, gomium.WebTermEnv{}, done) })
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
		fmt.Fprintf(&b, "# Written by go run ./tools/modecheck -write: what differs, Chrome, Gomium, where.\n# reference: %s\n", as.Get("compared_with.binary"))
		for _, p := range order {
			if aboutHere.MatchString(p.what) {
				continue
			}
			at := where[p]
			fmt.Fprintln(&b, strings.Join([]string{p.what, flat(p.want), flat(p.got), strings.Join(at[:min(4, len(at))], ", ")}, "\t"))
		}
		check(os.WriteFile("pkg/web/mode/measured/"+as.Name+".txt", []byte(b.String()), 0o644))
	}
}

func check(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "modecheck:", err)
		os.Exit(1)
	}
}

// names are those of the server: of its pages, and of the other site.
type names struct{ site, other string }

var here = names{"localhost", "127.0.0.1"}

// measure has browse open the pages and returns what the server and the scripts
// saw. More, if it isn't nil, answers first.
func measure(ctx context.Context, secure bool, at names, more func(*Seen) (Answer, bool), browse func(url string, done <-chan struct{})) map[string]string {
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
	pages := site(rec, func(secure bool) string { return base(at.other, secure) })
	s.answer = func(q *Seen) Answer {
		if more != nil {
			if a, ok := more(q); ok {
				rec.add(q)
				return a
			}
		}
		return pages(q)
	}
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
	browse(base(at.site, secure)+"/start", done)
	<-done
	prefix := "http"
	if secure {
		prefix = "https"
	}
	clean := strings.NewReplacer(at.site, "localhost", at.other, "127.0.0.1", port(s.TLS.Addr().String()), "PORT", port(s.Plain.Addr().String()), "PORT", "HeadlessChrome", "Chrome")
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
	pin, err := thePin() // with --ignore-certificate-errors nothing is cached
	check(err)
	cmd := exec.CommandContext(ctx, program, "--headless=new", "--mute-audio", "--user-data-dir="+dir, "--no-first-run",
		"--no-default-browser-check", "--ignore-certificate-errors-spki-list="+pin, "--window-size=1280,800",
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

func ours(ctx context.Context, url, inMode string, env gomium.WebTermEnv, done <-chan struct{}) {
	s, err := gomium.NewWebSession(ctx, &gomium.WebTermOptions{Width: 1262, Height: 800, Dark: true, Scale: 1, Settle: time.Second, AsyncImages: true, Mode: inMode, NoFreeSound: true}, env)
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
