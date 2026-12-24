package main

import (
	"fmt"
	"io"
	"path/filepath"
	"sort"
	"strings"
)

// score is what came of the tests of an area, or of all.
type score struct {
	name                                 string
	size                                 int     // in the suite
	run, usable                          int     // tests of the sample, and those of them of which Chrome passes something
	chrome, gomium, failed, late, broken int     // tests: passed by Chrome, passed as Chrome does, not, of these those that timed out, that crashed or hung
	parts                                int     // that Chrome passes, in all the tests
	had                                  int     // of these passed by Gomium
	share                                float64 // the sum over the tests of had/parts
}

// compare is what Gomium passes of what Chrome does in a test.
func compare(t test, chrome, gomium result) (parts, had int) {
	passes := map[string]int{}
	for _, s := range gomium.Tests {
		if s.Status == 0 {
			passes[s.Name]++
		}
	}
	for _, s := range chrome.Tests {
		if s.Status != 0 {
			continue
		}
		parts++
		if showsNothing(t, chrome, gomium) {
			continue
		}
		if passes[s.Name] > 0 {
			passes[s.Name]--
			had++
		}
	}
	return parts, had
}

// showsNothing reports whether Gomium shows nothing on both pages of a test
// that compares two, where Chrome shows something.
func showsNothing(t test, chrome, gomium result) bool {
	return t.Ref != "" && t.Same && len(gomium.Tests) > 0 && len(chrome.Tests) > 0 &&
		strings.HasSuffix(gomium.Tests[0].Message, "(one color)") && !strings.HasSuffix(chrome.Tests[0].Message, "(one color)")
}

// steady keeps what Chrome passes in both of its runs.
func steady(a, b result) result {
	passes := map[string]int{}
	for _, s := range b.Tests {
		if s.Status == 0 {
			passes[s.Name]++
		}
	}
	out := a
	out.Tests = nil
	for _, s := range a.Tests {
		if s.Status == 0 && passes[s.Name] > 0 {
			passes[s.Name]--
			out.Tests = append(out.Tests, s)
		}
	}
	return out
}

func report(w io.Writer, dir string, tests []test, sizes map[string]int) {
	first, second := readResults(filepath.Join(dir, "chrome-a.jsonl")), readResults(filepath.Join(dir, "chrome.jsonl"))
	gomium := readResults(filepath.Join(dir, "gomium.jsonl"))
	areas := map[string]*score{}
	total := &score{name: "all"}
	causes := map[string]map[string]bool{}
	for _, t := range tests {
		g, ok := gomium[t.URL]
		if !ok {
			continue
		}
		c := steady(second[t.URL], first[t.URL])
		a := areas[t.Area]
		if a == nil {
			a = &score{name: t.Area, size: sizes[t.Area]}
			areas[t.Area] = a
		}
		parts, had := compare(t, c, g)
		for _, s := range []*score{a, total} {
			s.run++
			if parts == 0 {
				continue
			}
			s.usable++
			s.parts, s.had = s.parts+parts, s.had+had
			s.share += float64(had) / float64(parts)
			if had == parts {
				s.gomium++
				continue
			}
			s.failed++
			switch {
			case g.Crash != "":
				s.broken++
			case g.Status == 2 || g.Status == -1:
				s.late++
			}
		}
		if had < parts {
			why := cause(t, c, g)
			if causes[why] == nil {
				causes[why] = map[string]bool{}
			}
			causes[why][t.URL] = true
		}
	}
	list := make([]*score, 0, len(areas))
	whole, sized := 0.0, 0
	for _, a := range areas {
		list = append(list, a)
		if a.usable > 0 {
			whole += float64(a.size) * a.share / float64(a.usable)
			sized += a.size
		}
	}
	sort.Slice(list, func(i, j int) bool {
		return list[i].size > list[j].size || list[i].size == list[j].size && list[i].name < list[j].name
	})
	fmt.Fprintf(w, "of the whole suite, by the size of its areas: %.1f%%\n\n", 100*whole/float64(max(1, sized)))
	fmt.Fprintln(w, "| Area | In suite | Run | Chrome passes some | Gomium passes the same | Fewer | of these timed out | crashed or hung | Share |\n|---|---:|---:|---:|---:|---:|---:|---:|---:|")
	for _, a := range append([]*score{total}, list...) {
		share := "-"
		if a.usable > 0 {
			share = fmt.Sprintf("%.0f%%", 100*a.share/float64(a.usable))
		}
		fmt.Fprintf(w, "| %s | %d | %d | %d | %d | %d | %d | %d | %s |\n", a.name, a.size, a.run, a.usable, a.gomium, a.failed, a.late, a.broken, share)
	}
	fmt.Fprintf(w, "\nparts of tests: Chrome passes %d, Gomium %d of these (%.1f%%)\n\n", total.parts, total.had, 100*float64(total.had)/float64(max(1, total.parts)))
	reportMisses(w, tests, first, second, gomium, sizes)
	fmt.Fprintln(w)
	names := make([]string, 0, len(causes))
	for c := range causes {
		names = append(names, c)
	}
	sort.Slice(names, func(i, j int) bool {
		a, b := len(causes[names[i]]), len(causes[names[j]])
		return a > b || a == b && names[i] < names[j]
	})
	for _, c := range names[:min(len(names), 70)] {
		some := make([]string, 0, len(causes[c]))
		for u := range causes[c] {
			some = append(some, u)
		}
		sort.Strings(some)
		fmt.Fprintf(w, "%4d  %s\n        %s\n", len(some), c, strings.Join(some[:min(3, len(some))], "  "))
	}
}

// cause is a first word on why Gomium fails a test: what its first failure says,
// without what differs from test to test.
func cause(t test, chrome, gomium result) string {
	if gomium.Crash != "" {
		return "crash or hang: " + short(gomium.Crash)
	}
	if t.Ref != "" {
		area := strings.Split(strings.Trim(t.URL, "/"), "/")
		return "picture: " + strings.Join(area[:min(2, len(area)-1)], "/")
	}
	if gomium.Message != "" {
		return short(gomium.Message)
	}
	status := map[string]subtest{}
	for _, s := range gomium.Tests {
		status[s.Name] = s
	}
	for _, s := range chrome.Tests {
		if g, ok := status[s.Name]; ok && g.Status != 0 {
			if g.Status == 2 || g.Status == 3 {
				return "part timed out"
			}
			return short(g.Message)
		}
	}
	return "parts are missing"
}

func short(s string) string {
	s, _, _ = strings.Cut(s, "\n")
	r := []rune(s)
	return string(r[:min(len(r), 90)])
}
