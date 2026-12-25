package main

import (
	"bytes"
	"cmp"
	_ "embed"
	"fmt"
	"io/fs"
	"maps"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// The suite blink runs the tests that Chromium keeps for itself: those of
// web_tests, and the Web Platform Tests in external/wpt. They are read where
// Chromium's source is and never copied. Only what Chromium passes when
// opened like any page counts.

// blinkReport takes the place of testharnessreport.js, blinkJSTest follows
// js-test.js: they leave the results as the other suites' pages do.
//
//go:embed blinkreport.js
var blinkReport string

//go:embed blinkjstest.js
var blinkJSTest string

const wpt = "external/wpt/"

// blinkFolders are the folders to take tests from, with how many of a
// thousand. Those that need a server of their own, a second host or a person
// are left out.
var blinkFolders = []struct {
	dir   string
	share int
}{
	{"fast/css", 50}, {"fast/dom", 80}, {"fast/js", 15}, {"fast/events", 20}, {"fast/forms", 40}, {"fast/", 60}, {"css3", 10}, {"dom", 15},
	{wpt + "css", 230}, {wpt + "dom", 90}, {wpt + "html", 190}, {wpt + "domparsing", 15}, {wpt + "sanitizer-api", 5}, {wpt + "trusted-types", 10}, {wpt + "selection", 10}, {wpt + "uievents", 10},
	{wpt + "shadow-dom", 25}, {wpt + "custom-elements", 25}, {wpt + "url", 10}, {wpt + "encoding", 10}, {wpt + "xhr", 10}, {wpt + "fetch/api", 10},
	{wpt + "streams", 10}, {wpt + "webstorage", 5}, {wpt + "resize-observer", 5}, {wpt + "intersection-observer", 10}, {wpt + "performance-timeline", 5},
	{wpt + "IndexedDB", 10}, {wpt + "web-animations", 10}, {wpt + "svg", 10}, {wpt + "editing", 5}, {wpt + "webmessaging", 5},
}

var (
	isBlinkTest = regexp.MustCompile(`(?:\.html|\.any\.js|\.window\.js)$`)
	notAlone    = regexp.MustCompile(`https|\.sub\.|manual|-ref\.|-expected\.|/(?:support|resources|tools|script-tests)/|crashtest`)
	harness     = regexp.MustCompile(`testharness\.js|js-test\.js`)
	// What only Chromium's test program has, what asks WPT's server to do
	// something, and what would load from the web.
	needsMore = regexp.MustCompile(`testRunner|\binternals\b|eventSender|testdriver|test_driver|get-host-info|\{\{|\?pipe=|\.py\b|window\.open|print\(\)|\bsrc\s*=\s*["']?(?:https?:)?//|url\(["']?https?://|fetch\(["']https?://`)
)

// blinkPages is count tests, the same ones each time, or all if that is 0.
func blinkPages(root string, count int) ([]page, error) {
	var out []page
	seen := map[string]bool{}
	for _, f := range blinkFolders {
		type file struct{ name, order string }
		var files []file
		err := filepath.WalkDir(filepath.Join(root, filepath.FromSlash(f.dir)), func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			rel, err := filepath.Rel(root, p)
			if name := filepath.ToSlash(rel); err == nil && isBlinkTest.MatchString(name) && !notAlone.MatchString(name) && !seen[name] {
				files = append(files, file{name, hash(name)})
			}
			return err
		})
		if err != nil {
			return nil, err
		}
		slices.SortFunc(files, func(a, b file) int { return strings.Compare(a.order, b.order) })
		left := (count*f.share + 999) / 1000
		for _, f := range files {
			if count > 0 && left == 0 {
				break
			}
			b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(f.name)))
			if err != nil {
				return nil, err
			}
			script := strings.HasSuffix(f.name, ".js")
			if seen[f.name] = true; needsMore.Match(b) || !script && !harness.Match(b) || script && !forWindow(b) {
				continue
			}
			id := "blink/" + f.name
			if rest, ok := strings.CutPrefix(f.name, wpt); ok {
				id = rest // these name each other from the root of the server
			}
			if script {
				id = strings.TrimSuffix(id, ".js") + ".html"
			}
			// It isn't served from here, but Chromium's answers hold as long as this is the same.
			limit := 8 * time.Second
			if longTest.Match(b) { // Chromium's own runner gives these six times as long, too
				limit *= 6
			}
			out = append(out, page{ID: id, HTML: blinkReport + blinkJSTest + string(b), Limit: limit, File: true})
			left--
		}
	}
	return out, nil
}

// longTest is what a file says that needs more time.
var longTest = regexp.MustCompile(`(?i)<meta\s+name=["']?timeout["']?\s+content=["']?long|(?m)^// META: timeout=long`)

var metaLine = regexp.MustCompile(`(?m)^// META: (\w+)=(.*?)\r?$`)

// forWindow reports whether a script of WPT runs in a page too.
func forWindow(b []byte) bool {
	for _, m := range metaLine.FindAllSubmatch(b, -1) {
		if string(m[1]) == "global" {
			return bytes.Contains(m[2], []byte("window"))
		}
	}
	return true
}

// scriptPage is the page that WPT's server makes around a script.
func scriptPage(name string, b []byte) string {
	var s strings.Builder
	s.WriteString("<!DOCTYPE html><meta charset=utf-8>")
	for _, m := range metaLine.FindAllSubmatch(b, -1) {
		if string(m[1]) == "title" {
			fmt.Fprintf(&s, "<title>%s</title>", m[2])
		}
	}
	s.WriteString(`<script>self.GLOBAL={isWindow:()=>true,isWorker:()=>false,isShadowRealm:()=>false}</script><script src="/resources/testharness.js"></script><script src="/resources/testharnessreport.js"></script>`)
	for _, m := range metaLine.FindAllSubmatch(b, -1) {
		if string(m[1]) == "script" {
			fmt.Fprintf(&s, `<script src="%s"></script>`, m[2])
		}
	}
	fmt.Fprintf(&s, `<div id=log></div><script src="%s"></script>`, path.Base(name))
	return s.String()
}

// types are written out, since Windows says what it likes of an extension.
var types = map[string]string{
	".html": "text/html", ".htm": "text/html", ".js": "text/javascript", ".mjs": "text/javascript", ".css": "text/css", ".json": "application/json",
	".svg": "image/svg+xml", ".xhtml": "application/xhtml+xml", ".xml": "text/xml", ".txt": "text/plain", ".png": "image/png", ".jpg": "image/jpeg", ".gif": "image/gif",
	".webp": "image/webp", ".ttf": "font/ttf", ".otf": "font/otf", ".woff": "font/woff", ".woff2": "font/woff2", ".webm": "video/webm", ".mp4": "video/mp4",
}

// serveBlink answers with a file of Chromium's web_tests.
func (s *server) serveBlink(w http.ResponseWriter, r *http.Request, name string) {
	if strings.Contains(name, "..") || strings.Contains(name, ":") {
		http.NotFound(w, r)
		return
	}
	switch name {
	case wpt + "resources/testharnessreport.js", "resources/testharnessreport.js":
		w.Header().Set("Content-Type", "text/javascript")
		_, _ = w.Write([]byte(blinkReport))
		return
	case "resources/testharness.js":
		name = wpt + name
	}
	file := filepath.Join(s.blink, filepath.FromSlash(name))
	b, err := os.ReadFile(file)
	if err != nil {
		if base, ok := strings.CutSuffix(name, ".html"); ok && (strings.HasSuffix(base, ".any") || strings.HasSuffix(base, ".window")) {
			if b, err = os.ReadFile(filepath.Join(s.blink, filepath.FromSlash(base+".js"))); err == nil {
				b = []byte(scriptPage(base+".js", b))
			}
		}
		if err != nil {
			http.NotFound(w, r)
			return
		}
	}
	if name == "resources/js-test.js" {
		b = append(b, "\n"+blinkJSTest...)
	}
	if t := types[path.Ext(name)]; t != "" {
		w.Header().Set("Content-Type", t)
	}
	if own, err := os.ReadFile(file + ".headers"); err == nil {
		for l := range strings.Lines(string(own)) {
			if k, v, ok := strings.Cut(strings.TrimSpace(l), ":"); ok {
				if strings.EqualFold(k, "Content-Security-Policy") || strings.EqualFold(k, "Content-Security-Policy-Report-Only") { // each counts
					w.Header().Add(k, strings.TrimSpace(v))
				} else {
					w.Header().Set(k, strings.TrimSpace(v))
				}
			}
		}
	}
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(b))
}

// tested is what came of the tests in one file.
type tested struct {
	name         string
	same, passed int // of those Chromium passes, how many Gomium does
	broken       string
	failed       []gap
}

// blink runs pages in both, and says how many of the tests that Chromium
// passes Gomium does.
func (c *checker) blink(pages []page) []tested {
	pages = slices.DeleteFunc(pages, func(p page) bool { return !c.only.MatchString(p.ID) })
	begun := time.Now()
	want := c.chromium(pages)
	fmt.Printf("%d files in Chromium: %v\n", len(pages), time.Since(begun).Round(time.Millisecond))
	pages = slices.DeleteFunc(pages, func(p page) bool { return len(passes(want[p.ID])) == 0 })
	got := inGomium(c.s, pages, c.jobs)
	var out []tested
	for _, p := range pages {
		t := tested{name: p.ID, broken: got[p.ID].Broken}
		for _, q := range passes(want[p.ID]) {
			t.passed++
			w, g := want[p.ID].Answers[q], got[p.ID].Answers[q]
			if w == g {
				t.same++
				continue
			}
			if g == "" {
				g = "(no answer) " + t.broken
			}
			t.failed = append(t.failed, gap{q, w, g})
		}
		out = append(out, t)
	}
	return out
}

// passes are the names of the tests that passed, in order.
func passes(o outcome) (names []string) {
	for _, q := range slices.Sorted(maps.Keys(o.Answers)) {
		if strings.HasPrefix(o.Answers[q], "PASS") {
			names = append(names, q)
		}
	}
	return names
}

var particular = regexp.MustCompile(`"(?:[^"\\]|\\.)*"|'[^']*'|\d+(?:\.\d+)?`)

// cause is a failure without what is particular to the test.
func cause(s string) string {
	s, _, _ = strings.Cut(s, "\n")
	if s = particular.ReplaceAllString(s, "…"); len(s) > 140 {
		s = strings.ToValidUTF8(s[:140], "")
	}
	return s
}

var named = regexp.MustCompile(`[a-z]+(?:-[a-z]+)+|property '?<?([a-z]+)|\.([a-zA-Z]\w+)|\b([a-z]+[A-Z]\w*)`)

// touches is the property or member named in s that most of the saved sites
// use, and how many do. Words that may mean something else don't count.
func touches(s string, u usage) (name string, sites int) {
	for _, m := range named.FindAllStringSubmatch(s, -1) {
		word := m[1] + m[2] + m[3]
		if word == "" {
			word = m[0]
		}
		if word == "prototype" { // of what is tested, not it itself
			continue
		}
		for m[1]+m[2]+m[3] == "" && u["prop "+word] == 0 && strings.Contains(word, "-") {
			word = word[:strings.LastIndex(word, "-")] // the name of a file: border-width-valid
		}
		n := u["prop "+word]
		if m[1] == "" && !commonNames[word] {
			n = max(n, u["name "+word])
		}
		if n > sites {
			name, sites = word, n
		}
	}
	return name, sites
}

// folder is the area that a file is of.
func folder(name string) string {
	dir := strings.SplitN(name, "/", 4)
	return strings.Join(dir[:max(1, min(len(dir)-1, 2+strings.Count("/"+dir[0]+"/", "/blink/")))], "/")
}

// area is what fails in a folder.
type area struct {
	name         string
	files, tests int
	sites        int    // that use what most of them use of what fails
	what         string // that is
	example      string // of it
}

// areas are those with failures, first what most sites use.
func areas(all []tested, u usage) []area {
	in := map[string]*area{}
	for _, t := range all {
		if len(t.failed) == 0 {
			continue
		}
		k := folder(t.name)
		a := in[k]
		if a == nil {
			a = &area{name: k, example: t.name + ": " + t.failed[0].Q}
			in[k] = a
		}
		a.files++
		a.tests += len(t.failed)
		for _, g := range t.failed {
			if what, n := touches(strings.Split(path.Base(t.name), ".")[0]+" "+g.Q, u); n > a.sites {
				a.sites, a.what, a.example = n, what, t.name+": "+g.Q
			}
		}
	}
	var out []area
	for _, a := range in {
		out = append(out, *a)
	}
	slices.SortFunc(out, func(a, b area) int {
		return cmp.Or(b.sites-a.sites, b.files-a.files, strings.Compare(a.name, b.name))
	})
	return out
}

// writeBlink lists the failures by area, by what they say, those of most files
// first, and then by file.
func writeBlink(all []tested, u usage) string {
	type reason struct {
		files, tests int
		example      string
	}
	reasons := map[string]*reason{}
	folders := map[string]*tested{}
	for _, t := range all {
		in := map[string]bool{}
		for _, g := range t.failed {
			k := cause(g.Got)
			if reasons[k] == nil {
				reasons[k] = &reason{example: t.name + ": " + g.Q + ": " + g.Got}
			}
			if reasons[k].tests++; !in[k] {
				in[k] = true
				reasons[k].files++
			}
		}
		k := folder(t.name)
		if folders[k] == nil {
			folders[k] = &tested{}
		}
		folders[k].same += t.same
		folders[k].passed += t.passed
	}
	var b strings.Builder
	b.WriteString("By folder: how many of the tests Chromium passes Gomium does\n\n")
	for _, k := range slices.Sorted(maps.Keys(folders)) {
		fmt.Fprintf(&b, "%6d of %6d  %s\n", folders[k].same, folders[k].passed, k)
	}
	b.WriteString("\nWhat fails, by how many saved sites use it\n\n")
	for _, a := range areas(all, u) {
		fmt.Fprintf(&b, "sites %d  %s: %d files, %d tests  %s\n    %s\n", a.sites, a.name, a.files, a.tests, a.what, strings.ReplaceAll(a.example, "\n", " "))
	}
	b.WriteString("\nBy what they say\n\n")
	keys := slices.Collect(maps.Keys(reasons))
	slices.SortFunc(keys, func(x, y string) int {
		if d := reasons[y].files - reasons[x].files; d != 0 {
			return d
		}
		if d := reasons[y].tests - reasons[x].tests; d != 0 {
			return d
		}
		return strings.Compare(x, y)
	})
	for _, k := range keys {
		fmt.Fprintf(&b, "%d files, %d tests: %s\n    %s\n", reasons[k].files, reasons[k].tests, k, strings.ReplaceAll(reasons[k].example, "\n", " "))
	}
	b.WriteString("\nBy file\n\n")
	for _, t := range all {
		if t.same < t.passed {
			fmt.Fprintf(&b, "%d of %d  %s  %s\n", t.same, t.passed, t.name, t.broken)
			for _, g := range t.failed[:min(eachFile, len(t.failed))] {
				fmt.Fprintf(&b, "    %s: %s\n", g.Q, strings.ReplaceAll(g.Got, "\n", " "))
			}
		}
	}
	return b.String()
}
