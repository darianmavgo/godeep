package main

import (
	"cmp"
	"fmt"
	"io"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/darianmavgo/gomium/web/debuglog"
)

// difference is one way in which Gomium's log isn't as Chrome's.
type difference struct {
	rank         int     // 0 matters most
	at           float64 // when Chrome does it, or Gomium if Chrome doesn't
	what         string
	where        string
	chrome, ours string
}

var ranks = []string{"What the page or the site can tell at once", "What can lead to that", "How requests look", "How much work, and in which order"}

type key struct{ what, where string }

// counted are compared by their number alone.
var counted = map[string]bool{debuglog.Style: true, debuglog.Layout: true, debuglog.Connection: true}

func byKey(l []debuglog.Event) map[key][]debuglog.Event {
	m := map[key][]debuglog.Event{}
	for _, e := range l {
		if e.What == debuglog.Version || e.Facts["by"] == "script" && e.Facts["result"] == "refused" { // Chrome tells nobody of it
			continue
		}
		k := key{e.What, e.Where}
		if strings.HasPrefix(e.Where, unnamed) && e.Facts["why"] != "" {
			k.where += " refused: " + e.Facts["why"]
		}
		m[k] = append(m[k], e)
	}
	return m
}

// compare lists what ours has otherwise than Chrome, whose logs are of one or
// more runs with the same page: what they don't agree on is chance.
func compare(chrome [][]debuglog.Event, ours []debuglog.Event) []difference {
	ours = unnamedAs(chrome[0], said(ours))
	chrome = slices.Clone(chrome)
	for i, l := range chrome {
		chrome[i] = said(l)
	}
	var runs []map[key][]debuglog.Event
	keys := map[key]bool{}
	for _, l := range chrome {
		m := byKey(l)
		runs = append(runs, m)
		for k := range m {
			keys[k] = true
		}
	}
	got := byKey(ours)
	for k := range got {
		keys[k] = true
	}
	var out []difference
	for k := range keys {
		g := got[k]
		least, most := len(runs[0][k]), len(runs[0][k])
		var c []debuglog.Event // the run with the most of it
		for _, m := range runs {
			n := len(m[k])
			least, most = min(least, n), max(most, n)
			if n > len(c) {
				c = m[k]
			}
		}
		at := 0.0
		if len(c) > 0 {
			at = c[0].MS
		} else if len(g) > 0 {
			at = g[0].MS
		}
		if len(g) < least || len(g) > most {
			out = append(out, difference{rankOf(k.what, pick(ofBrowser(k), "why", ""), c, g), at, k.what, k.where, times(least, most, c), times(len(g), len(g), g)})
		}
		if counted[k.what] {
			continue
		}
		for i := range min(least, len(g)) {
			for _, name := range factNames(c[i], g[i]) {
				want, ok := c[i].Facts[name], true
				for _, m := range runs {
					ok = ok && m[k][i].Facts[name] == want
				}
				if have := g[i].Facts[name]; ok && have != want {
					out = append(out, difference{rankOf(k.what, name, nil, nil), c[i].MS, k.what + ", " + name, k.where, cmp.Or(want, "(none)"), cmp.Or(have, "(none)")})
				}
			}
		}
	}
	// One log at a time: Chrome's don't agree on the time to the last millisecond.
	out = append(out, disorder(chrome, ours, "scripts and loading", 1, debuglog.Load, debuglog.Script)...)
	out = append(out, disorder(chrome, ours, "the console", 1, debuglog.Console)...)
	out = append(out, disorder(chrome, ours, "storage", 1, debuglog.Storage)...)
	out = append(out, disorder(chrome, ours, "the requests", 3, debuglog.Request)...)
	slices.SortFunc(out, func(a, b difference) int {
		return cmp.Or(cmp.Compare(a.rank, b.rank), cmp.Compare(a.at, b.at), cmp.Compare(a.what, b.what), cmp.Compare(a.where, b.where))
	})
	return out
}

var clock = regexp.MustCompile(`\d{1,2}:\d\d:\d\d(\.\d+)?( [AP]M)?`)

// said is l with consoles that can be compared: without the time of day that
// pages put into their messages, and without what Chromium shows only in its
// developer tools and not in its log (FrameConsole::ReportMessageToClient).
func said(l []debuglog.Event) []debuglog.Event {
	out := make([]debuglog.Event, 0, len(l))
	for _, e := range l {
		if e.What == debuglog.Console {
			if strings.HasPrefix(e.Where, "WebSocket connection to '") {
				continue
			}
			e.Where = clock.ReplaceAllString(e.Where, "(time)")
		}
		out = append(out, e)
	}
	return out
}

// unnamedAs takes the names out of l where Chrome's log has none: those of
// cookies that it couldn't read, and of all if it was told to keep secrets.
func unnamedAs(chrome, l []debuglog.Event) []debuglog.Event {
	named, private := map[string]bool{}, false
	for _, e := range chrome {
		if e.What == debuglog.Cookie || e.What == debuglog.CookieSend {
			name, _, _ := strings.Cut(e.Where, "; ")
			named[name] = true
		}
	}
	private = len(named) == 1 && named[unnamed]
	l = slices.Clone(l)
	for i, e := range l {
		switch e.What {
		case debuglog.Cookie, debuglog.CookieSend:
			name, rest, _ := strings.Cut(e.Where, "; ")
			if private || name == debuglog.NoName || !named[name] && e.Facts["result"] == "refused" {
				l[i].Where = unnamed + "; " + rest
			}
		case debuglog.Request:
			if private {
				f := maps.Clone(e.Facts)
				delete(f, "header cookie")
				l[i].Facts = f
			}
		}
	}
	return l
}

// fromFirst counts the time in Gomium's log from its first event, as Chrome's
// does.
func fromFirst(l []debuglog.Event) []debuglog.Event {
	begin := l[min(1, len(l)-1)].MS
	for i, e := range l {
		l[i].MS = max(0, e.MS-begin)
	}
	return l
}

// ofBrowser reports whether k is a word of the browser's in the console, which no
// page can read.
func ofBrowser(k key) bool {
	return k.what == debuglog.Console && (strings.HasPrefix(k.where, "Access to ") || strings.HasPrefix(k.where, "Refused to "))
}

func times(least, most int, l []debuglog.Event) string {
	s := strconv.Itoa(least) + " times"
	switch {
	case most == 0:
		return "never"
	case least != most:
		s = fmt.Sprintf("%d to %d times", least, most)
	case most == 1:
		s = "once"
	}
	var f []string
	for _, k := range slices.Sorted(maps.Keys(l[0].Facts)) {
		if !strings.HasPrefix(k, "header ") && k != "elements" {
			f = append(f, k+" "+l[0].Facts[k])
		}
	}
	if len(f) > 0 {
		s += " (" + strings.Join(f, ", ") + ")"
	}
	return s
}

// factNames are the facts to compare: those that both logs know, and headers,
// where a missing one counts.
func factNames(a, b debuglog.Event) []string {
	var out []string
	for _, k := range slices.Sorted(maps.Keys(a.Facts)) {
		_, both := b.Facts[k]
		if k != "error" && k != "kept" && !strings.HasPrefix(k, "whole ") && (both || strings.HasPrefix(k, "header ")) {
			out = append(out, k)
		}
	}
	for _, k := range slices.Sorted(maps.Keys(b.Facts)) {
		if _, ok := a.Facts[k]; !ok && strings.HasPrefix(k, "header ") {
			out = append(out, k)
		}
	}
	return out
}

func rankOf(what, fact string, c, g []debuglog.Event) int {
	switch {
	case counted[what], what == debuglog.Cookie && len(g) == 0 && len(c) > 0 && strings.HasPrefix(c[0].Where, unnamed) && c[0].Facts["result"] == "refused": // it isn't there either way
		return 3
	case strings.HasPrefix(fact, "header "), fact == "protocol", fact == "for":
		return 2
	case fact == "why", fact == "level", what == debuglog.Cache && fact == "" && len(c) == 0: // Chromium has a cache for each page too, which no log is about
		return 3
	case what == debuglog.Cache, what == debuglog.Storage, what == debuglog.CookieSend:
		return 1
	case what == debuglog.Request, what == debuglog.Response:
		if fact == "" && len(c) > 0 && len(g) > 0 { // it is asked for, but not as often
			return 1
		}
	}
	return 0
}

// disorder tells which of the events that all logs have come at another place in
// ours: as few as explain it.
func disorder(chrome [][]debuglog.Event, ours []debuglog.Event, name string, rank int, whats ...string) []difference {
	line := func(l []debuglog.Event) (order []string, at map[string]float64) {
		n := map[key]int{}
		at = map[string]float64{}
		for _, e := range l {
			if slices.Contains(whats, e.What) {
				k := key{e.What, e.Where}
				n[k]++
				s := e.What + " " + e.Where
				if n[k] > 1 {
					s += fmt.Sprintf(" (no. %d)", n[k])
				}
				order, at[s] = append(order, s), e.MS
			}
		}
		return order, at
	}
	got, _ := line(ours)
	place := map[string]int{}
	for i, s := range got {
		place[s] = i
	}
	var refs [][]string
	var at map[string]float64
	for i, l := range chrome {
		o, a := line(l)
		if i == 0 {
			at = a
		}
		refs = append(refs, o)
	}
	first := refs[0][:0:0]
	for _, s := range refs[0] {
		_, ok := place[s]
		for _, o := range refs[1:] {
			ok = ok && slices.Contains(o, s)
		}
		if ok {
			first = append(first, s)
		}
	}
	stay := longestRising(first, place)
	var out []difference
	for i, s := range first {
		if stay[i] {
			continue
		}
		// What is it on the wrong side of? The nearest that stays, in Chrome's order.
		for d := 1; d < len(first); d++ {
			if j := i - d; j >= 0 && stay[j] && place[first[j]] > place[s] && agreed(refs, first[j], s) {
				out = append(out, difference{rank, at[s], "order of " + name, s, "after " + first[j], "before it"})
				break
			}
			if j := i + d; j < len(first) && stay[j] && place[first[j]] < place[s] && agreed(refs, s, first[j]) {
				out = append(out, difference{rank, at[s], "order of " + name, s, "before " + first[j], "after it"})
				break
			}
		}
	}
	return out
}

// agreed reports whether a comes before b in each of refs.
func agreed(refs [][]string, a, b string) bool {
	return !slices.ContainsFunc(refs, func(o []string) bool { return slices.Index(o, a) > slices.Index(o, b) })
}

// longestRising marks the most of l that are in the order of place.
func longestRising(l []string, place map[string]int) []bool {
	best, from := make([]int, len(l)), make([]int, len(l))
	end := -1
	for i := range l {
		best[i], from[i] = 1, -1
		for j := range i {
			if place[l[j]] < place[l[i]] && best[j]+1 > best[i] {
				best[i], from[i] = best[j]+1, j
			}
		}
		if end < 0 || best[i] > best[end] {
			end = i
		}
	}
	stay := make([]bool, len(l))
	for ; end >= 0; end = from[end] {
		stay[end] = true
	}
	return stay
}

// tell writes the differences, the same one in many places once.
func tell(w io.Writer, name string, ds []difference) {
	fmt.Fprintf(w, "\n== %s: ", name)
	if len(ds) == 0 {
		fmt.Fprintln(w, "no difference")
		return
	}
	type same struct {
		rank               int
		what, chrome, ours string
	}
	where := map[same][]string{}
	var order []same
	for _, d := range ds {
		s := same{d.rank, d.what, d.chrome, d.ours}
		if where[s] == nil {
			order = append(order, s)
		}
		where[s] = append(where[s], d.where)
	}
	fmt.Fprintf(w, "%d differences, in %d ways\n", len(ds), len(order))
	early := slices.DeleteFunc(slices.Clone(ds), func(d difference) bool { return d.rank > 1 })
	if len(early) > 0 {
		f := slices.MinFunc(early, func(a, b difference) int { return cmp.Compare(a.at, b.at) })
		fmt.Fprintf(w, "They part first after %.0f ms: %s %s: Chromium %s, Gomium %s\n", f.at, f.what, f.where, f.chrome, f.ours)
	}
	rank := -1
	for _, s := range order {
		if s.rank != rank {
			rank = s.rank
			fmt.Fprintf(w, "\n%s\n", ranks[rank])
		}
		at := where[s]
		fmt.Fprintf(w, "  %s: %s", s.what, strings.Join(at[:min(3, len(at))], " | "))
		if len(at) > 3 {
			fmt.Fprintf(w, " and %d more", len(at)-3)
		}
		fmt.Fprintf(w, "\n      Chromium  %s\n      Gomium    %s\n", s.chrome, s.ours)
	}
}

var headless = regexp.MustCompile(`HeadlessChrome/`)
