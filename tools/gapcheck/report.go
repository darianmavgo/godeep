package main

import (
	"cmp"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
)

// gap is one question with two answers.
type gap struct{ Q, Want, Got string }

type result struct {
	asked, same int
	gaps        []gap
	questions   []string
	broken      map[string]string // pages without an answer of Gomium, and why

	group func(q string) (name string, sites int) // what a question is about, and how many sites have just this
	weigh func(group string) int                  // how many sites have to do with a group
	kind  func(g gap) string                      // how bad a difference is: a word, first a digit to sort by
}

type group struct {
	name, kind  string
	gaps        []gap
	exact, near int // sites
}

// groups are the gaps by what they are about, those that the most sites have first.
func (r *result) groups() []*group {
	by := map[string]*group{}
	exact := map[string]int{}
	for _, g := range r.gaps {
		name, sites := r.group(g.Q)
		k := r.kind(g)
		a := by[k+name]
		if a == nil {
			a = &group{name: name, kind: k, near: r.weigh(name)}
			by[k+name] = a
		}
		a.gaps = append(a.gaps, g)
		a.exact = max(a.exact, sites)
		exact[g.Q] = sites
	}
	out := make([]*group, 0, len(by))
	for _, g := range by {
		slices.SortStableFunc(g.gaps, func(a, b gap) int { return cmp.Compare(exact[b.Q], exact[a.Q]) })
		out = append(out, g)
	}
	slices.SortFunc(out, func(a, b *group) int {
		return cmp.Or(strings.Compare(a.kind, b.kind), cmp.Compare(b.exact, a.exact), cmp.Compare(b.near, a.near), cmp.Compare(len(b.gaps), len(a.gaps)), strings.Compare(a.name, b.name))
	})
	return out
}

func (r *result) write(file string) error {
	var b strings.Builder
	fmt.Fprintf(&b, "%d of %d answers are Chromium's\n", r.same, r.asked)
	for id, why := range r.broken {
		fmt.Fprintf(&b, "broken: %s: %s\n", id, why)
	}
	kinds := map[string]int{}
	for _, g := range r.gaps {
		kinds[r.kind(g)]++
	}
	for _, k := range slices.Sorted(maps.Keys(kinds)) {
		fmt.Fprintf(&b, "%6d %s\n", kinds[k], k[1:])
	}
	fmt.Fprintln(&b, "\nsites: how many of the saved sites have just this, and how many have to do with it")
	last := ""
	for _, g := range r.groups() {
		if g.kind != last {
			last = g.kind
			fmt.Fprintf(&b, "\n== %s ==\n", last[1:])
		}
		fmt.Fprintf(&b, "\n%s\t(sites %d, %d; %d differences)\n", g.name, g.exact, g.near, len(g.gaps))
		for _, x := range g.gaps[:min(8, len(g.gaps))] {
			_, n := r.group(x.Q)
			fmt.Fprintf(&b, "  %s\t[%d]\n    Chromium %s\n    Gomium   %s\n", x.Q, n, flat(x.Want), flat(x.Got))
		}
	}
	return os.WriteFile(file, []byte(b.String()), 0o644)
}

func flat(s string) string {
	r := []rune(strings.ReplaceAll(s, "\n", " | "))
	if len(r) > 300 {
		return string(r[:300]) + "…"
	}
	return string(r)
}
