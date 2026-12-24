package main

import (
	"fmt"
	"io"
	"sort"
)

// misses is what Gomium makes of the checks that Chrome doesn't pass.
type misses struct {
	name                 string
	tests, alike         int // tests in which Chrome fails a check, and those where Gomium fails all of these as Chrome does
	checks               int // that Chrome fails with the same status in both of its runs
	passed, silent       int // of these: Gomium passes, Gomium never came to
	same, other, unknown int // fails too: with Chrome's status and message, with others, where that can't be told
	ends, ended          int // tests that end early or badly in both of Chrome's runs, and those of them in Gomium

	// The same result as Chrome: a check passes in both or in neither. A test
	// without checks that Chrome ends badly is one check that fails.
	judged, whole int     // tests with checks that Chrome does the same with twice, and those where Gomium does the same with all
	parts, agreed int     // these checks, and those of them Gomium does the same with
	share         float64 // the sum over the tests of agreed/parts
}

func (m misses) failed() int { return m.same + m.other + m.unknown }

// add counts a test. Checks go by their names, those of the same name in their
// order. A picture's message counts pixels, and some messages differ between
// Chrome's own runs: with these only that both fail is known.
func (m *misses) add(t test, a, b, g result) {
	if a.Status != 0 && a.Status == b.Status {
		m.ends++
		if g.Status != 0 || g.Crash != "" {
			m.ended++
		}
	}
	type key struct {
		name string
		n    int
	}
	index := func(r result) map[key]subtest {
		seen, out := map[string]int{}, map[key]subtest{}
		for _, s := range r.Tests {
			out[key{s.Name, seen[s.Name]}] = s
			seen[s.Name]++
		}
		return out
	}
	as, gs := index(a), index(g)
	seen, checks, alike := map[string]int{}, 0, 0
	parts, agreed := 0, 0
	blank := showsNothing(t, b, g)
	for _, s := range b.Tests {
		k := key{s.Name, seen[s.Name]}
		seen[s.Name]++
		first, ok := as[k]
		if !ok || first.Status != s.Status {
			continue
		}
		parts++
		mine, ok := gs[k]
		passes := ok && mine.Status == 0 && !blank
		if ok && passes == (s.Status == 0) {
			agreed++
		}
		if s.Status == 0 {
			continue
		}
		checks++
		switch {
		case !ok:
			m.silent++
		case mine.Status == 0:
			m.passed++
		case t.Ref != "" || first.Message != s.Message:
			m.unknown++
			alike++
		case mine.Status == s.Status && mine.Message == s.Message:
			m.same++
			alike++
		default:
			m.other++
		}
	}
	if len(a.Tests)+len(b.Tests) == 0 && a.Status != 0 && a.Status == b.Status {
		parts = 1
		if g.Status != 0 || g.Crash != "" {
			agreed = 1
		}
	}
	if parts > 0 {
		m.judged++
		m.parts, m.agreed = m.parts+parts, m.agreed+agreed
		m.share += float64(agreed) / float64(parts)
		if agreed == parts {
			m.whole++
		}
	}
	m.checks += checks
	if checks > 0 {
		m.tests++
		if alike == checks {
			m.alike++
		}
	}
}

func reportMisses(w io.Writer, tests []test, first, second, gomium map[string]result, sizes map[string]int) {
	areas, total := map[string]*misses{}, &misses{name: "all"}
	for _, t := range tests {
		a, ok1 := first[t.URL]
		b, ok2 := second[t.URL]
		g, ok3 := gomium[t.URL]
		if !ok1 || !ok2 || !ok3 {
			continue
		}
		if areas[t.Area] == nil {
			areas[t.Area] = &misses{name: t.Area}
		}
		areas[t.Area].add(t, a, b, g)
		total.add(t, a, b, g)
	}
	var list []*misses
	weighted, sized := 0.0, 0
	for name, m := range areas {
		if m.judged > 0 {
			list = append(list, m)
			weighted += float64(sizes[name]) * m.share / float64(m.judged)
			sized += sizes[name]
		}
	}
	sort.Slice(list, func(i, j int) bool {
		a, b := sizes[list[i].name], sizes[list[j].name]
		return a > b || a == b && list[i].name < list[j].name
	})
	each := append([]*misses{total}, list...)
	fmt.Fprintf(w, "\nthe same result as Chrome, passes and failures together: %.1f%%, by the size of the areas %.1f%%\n\n| Area | Tests | All the same as Chrome | Checks | The same as Chrome | Share |\n|---|---:|---:|---:|---:|---:|\n", 100*total.share/float64(max(1, total.judged)), 100*weighted/float64(max(1, sized)))
	for _, m := range each {
		fmt.Fprintf(w, "| %s | %d | %d | %d | %d | %.0f%% |\n", m.name, m.judged, m.whole, m.parts, m.agreed, 100*m.share/float64(max(1, m.judged)))
	}
	fmt.Fprintln(w, "\nwhat Chrome fails in both of its runs\n\n| Area | Tests with such checks | Gomium fails them all alike | Checks Chrome fails | Gomium fails too | same status and message | other status or message | can't be told | Gomium passes | Gomium never got to | Tests Chrome ends badly | Gomium too |\n|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|")
	for _, m := range each {
		if m.checks+m.ends == 0 {
			continue
		}
		fmt.Fprintf(w, "| %s | %d | %d | %d | %d | %d | %d | %d | %d | %d | %d | %d |\n", m.name, m.tests, m.alike, m.checks, m.failed(), m.same, m.other, m.unknown, m.passed, m.silent, m.ends, m.ended)
	}
}
