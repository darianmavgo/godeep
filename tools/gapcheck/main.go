// Command gapcheck finds by itself where Gomium answers otherwise than
// Chromium 162. It makes up pages with thousands of questions, opens them in
// both, and lists the differences, those first that the most saved sites
// could meet. Nobody has to look at it, and no other computer is asked.
//
//	go run ./tools/gapcheck -suite css,members,boxes,blink
//
// docs/tooling/GapCheck.md says what the suites ask and how to read the list.
package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"godeep/tools/webref"
)

var eachFile int

func main() {
	home, _ := os.UserHomeDir()
	suites := flag.String("suite", "css,values,shorthands,motion,members,boxes,blink", "which suites to run")
	src := flag.String("src", filepath.Join(home, "Documents", "chromium_project", "chromium", "src"), "Chromium's source")
	program := flag.String("chrome", "", "the Chromium to compare with (default: the one of version "+webref.ChromiumVersion+")")
	sites := flag.String("sites", "", "folder of saved sites, to weigh the gaps by; needed once, the counts are kept")
	out := flag.String("out", "bin/gapcheck", "folder for the results")
	jobs := flag.Int("j", 3, "pages at once in each browser")
	only := flag.String("only", "", "only the pages whose names match")
	port := flag.Int("port", 8471, "of the server for the pages; the same each time, since answers name it")
	seed := flag.Uint64("seed", 1, "of the small pages that the suite boxes makes up")
	n := flag.Int("n", 2000, "how many of them")
	shrink := flag.Int("shrink", 60, "how many that differ are cut down")
	flag.IntVar(&eachFile, "each", 3, "how many tests of a file that fail the list of blink shows")
	flag.DurationVar(&extra, "extra", 0, "more time for each page, for a busy computer")
	files := flag.Int("files", 1000, "about how many files of Chromium's own tests, 0 for all")
	work := flag.Bool("worker", false, "internal: open the pages on the input in Gomium")
	past := flag.Bool("history", false, "print the counts of all runs and stop")
	flag.Parse()
	if *work {
		worker()
		return
	}
	ctx := context.Background()
	if *past {
		t, err := counts()
		check(err)
		all, err := history(ctx, t)
		check(err)
		fmt.Print(historyText(all))
		return
	}
	own := *program != ""
	keep := func(suite, what string, same, asked, broken int) {
		if *only == "" && !own {
			check(record(ctx, count{Suite: suite, What: what, Same: same, Asked: asked, Broken: broken}))
		}
	}
	var err error
	if *program == "" {
		*program, err = webref.FindChrome()
		check(err)
	}
	check(os.MkdirAll(*out, 0o755))
	u, err := readUsage(*sites, filepath.Join(*out, "usage.json"))
	check(err)
	s, err := newServer(*port, filepath.Join(*src, "third_party/blink/web_tests"))
	check(err)
	c := &checker{s: s, program: *program, jobs: *jobs, had: kept{filepath.Join(*out, "chromium")}, only: regexp.MustCompile(*only)}
	defer c.close()
	for _, name := range strings.Split(*suites, ",") {
		begun := time.Now()
		var r *result
		switch name {
		case "css", "values":
			pages, err := cssPages(*src, u)
			if name == "values" {
				pages, err = valuePages(filepath.Join(*src, "third_party/blink/web_tests/external/wpt/css"))
			}
			check(err)
			r = c.compare(pages)
			r.group = func(q string) (string, int) {
				name, _, _ := strings.Cut(q, ": ")
				return name, max(u["css "+q], 0)
			}
			r.weigh = func(g string) int { return u["prop "+g] }
			r.kind = cssKind
		case "motion", "shorthands":
			pages, err := motionPages(*src, u)
			if name == "shorthands" {
				pages, err = shorthandPages(*src, u)
			}
			check(err)
			r = c.compare(pages)
			r.weigh = func(g string) int { return u["prop "+g] }
			r.group = func(q string) (string, int) {
				name, _, _ := strings.Cut(q, ": ")
				return name, r.weigh(name)
			}
			if r.kind = motionKind; name == "shorthands" {
				r.kind = shorthandKind
			}
		case "boxes":
			r, small := c.boxes(u, *seed, *n, *shrink)
			fmt.Printf("boxes: %d of %d small pages are Chromium's (%.2f%%), %d pages broken, in %v\n", r.same, r.asked, 100*float64(r.same)/float64(r.asked), len(r.broken), time.Since(begun).Round(time.Second))
			check(os.WriteFile(filepath.Join(*out, "boxes.txt"), []byte(writeBoxes(r, small, u)), 0o644))
			keep(name, fmt.Sprintf("%d pages, seed %d", *n, *seed), r.same, r.asked, len(r.broken))
			continue
		case "blink":
			pages, err := blinkPages(s.blink, *files)
			check(err)
			all := c.blink(pages)
			same, passed, broken := 0, 0, 0
			for _, t := range all {
				same, passed = same+t.same, passed+t.passed
				if t.broken != "" {
					broken++
				}
			}
			fmt.Printf("blink: %d of %d tests that Chromium passes (%.2f%%), %d of %d files broken, in %v\n", same, passed, 100*float64(same)/float64(max(1, passed)), broken, len(all), time.Since(begun).Round(time.Second))
			check(os.WriteFile(filepath.Join(*out, "blink.txt"), []byte(writeBlink(all, u)), 0o644))
			keep(name, fmt.Sprintf("%d files", *files), same, passed, broken)
			continue
		case "members":
			r = c.compare(c.memberPages())
			owners := map[string]map[string]bool{} // of a member's name
			for _, q := range r.questions {
				of, member, _ := strings.Cut(memberName.FindString(q), ".")
				if owners[member] == nil {
					owners[member] = map[string]bool{}
				}
				owners[member][of] = true
			}
			r.weigh = func(name string) int {
				_, member, _ := strings.Cut(name, ".")
				return u["name "+member]
			}
			r.group = func(q string) (string, int) {
				name := memberName.FindString(q)
				_, member, _ := strings.Cut(name, ".")
				if len(owners[member]) > 1 || commonNames[member] {
					return name, 0 // a site's script may mean any of them
				}
				return name, r.weigh(name)
			}
			r.kind = memberKind
		default:
			check(fmt.Errorf("there is no suite %q", name))
		}
		fmt.Printf("%s: %d of %d answers are Chromium's (%.2f%%), %d pages broken, in %v\n", name, r.same, r.asked, 100*float64(r.same)/float64(max(1, r.asked)), len(r.broken), time.Since(begun).Round(time.Second))
		check(r.write(filepath.Join(*out, name+".txt")))
		keep(name, "all", r.same, r.asked, len(r.broken))
	}
}

var memberName = regexp.MustCompile(`^\w+(?:\.\w+)?`)

// checker has both browsers answer pages.
type checker struct {
	s       *server
	program string
	jobs    int
	had     kept
	tabs    *webref.Tabs
	only    *regexp.Regexp
}

func (c *checker) browser() *webref.Tabs {
	if c.tabs == nil {
		var err error
		c.tabs, err = webref.StartTabs(c.program, viewW, viewH)
		check(err)
	}
	return c.tabs
}

func (c *checker) close() {
	if c.tabs != nil {
		c.tabs.Close()
	}
}

// chromium is Chromium's answers. It is asked twice, and what it doesn't
// answer the same both times is left out: a time, or chance.
func (c *checker) chromium(pages []page) map[string]outcome {
	out := map[string]outcome{}
	var todo []page
	for _, p := range pages {
		if o, ok := c.had.get(p); ok {
			out[p.ID] = o
		} else {
			todo = append(todo, p)
		}
	}
	if len(todo) == 0 {
		return out
	}
	for part := range slices.Chunk(todo, 8*c.jobs) { // a run that is stopped keeps what it has
		a, b := inChromium(c.s, c.browser(), part, c.jobs), inChromium(c.s, c.browser(), part, c.jobs)
		for _, p := range part {
			o := a[p.ID]
			maps.DeleteFunc(o.Answers, func(q, v string) bool { return b[p.ID].Answers[q] != v })
			if o.Broken == "" || p.File { // some tests never end by themselves
				c.had.put(p, o)
			}
			out[p.ID] = o
		}
	}
	return out
}

func (c *checker) compare(pages []page) *result {
	pages = slices.DeleteFunc(pages, func(p page) bool { return !c.only.MatchString(p.ID) })
	c.s.add(pages)
	begun := time.Now()
	want := c.chromium(pages)
	fmt.Printf("%d pages in Chromium: %v\n", len(pages), time.Since(begun).Round(time.Millisecond))
	begun = time.Now()
	got := inGomium(c.s, pages, c.jobs)
	fmt.Printf("in Gomium: %v\n", time.Since(begun).Round(time.Millisecond))
	r := &result{broken: map[string]string{}}
	for _, p := range pages {
		w, g := want[p.ID], got[p.ID]
		if g.Broken != "" && w.Broken == "" {
			r.broken[p.ID] = g.Broken
		}
		if w.Broken != "" {
			fmt.Fprintf(os.Stderr, "gapcheck: Chromium, %s: %s\n", p.ID, w.Broken)
		}
		for _, q := range slices.Sorted(maps.Keys(w.Answers)) {
			w.Answers[q] = strings.ReplaceAll(w.Answers[q], "HeadlessChrome", "Chrome") // it has no window
			r.asked++
			r.questions = append(r.questions, q)
			a, ok := g.Answers[q]
			if a == w.Answers[q] && ok {
				r.same++
				continue
			}
			if !ok {
				a = "(no answer)"
			}
			r.gaps = append(r.gaps, gap{q, w.Answers[q], a})
		}
	}
	return r
}

func check(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "gapcheck:", err)
		os.Exit(1)
	}
}

func hash(s string) string { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:12]) }

func text(v any) string { b, _ := json.Marshal(v); return string(b) }
