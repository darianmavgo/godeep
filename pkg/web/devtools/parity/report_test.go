package parity

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"
)

// changing are the values that differ from run to run, of which only the kind counts:
// those of Chromium's harness (TestRunner.stabilizeNames).
var changing = strings.Fields(`id nodeId objectId scriptId timestamp backendNodeId parentId frameId loaderId baseURL
	documentURL styleSheetId executionContextId executionContextUniqueId openerId targetId browserContextId sessionId
	receivedBytes ownerNode guid requestId openerFrameId parentFrameId issueId initiatingFrameId pipelineId debuggerId uniqueId
	backendDOMNodeId backendNodeIds nodeIds registrationId versionId connectionId networkId childIds`)

func steady(v any) any {
	switch v := v.(type) {
	case map[string]any:
		m := map[string]any{}
		for k, x := range v {
			if slices.Contains(changing, k) {
				m[k] = fmt.Sprintf("<%T>", x)
			} else {
				m[k] = steady(x)
			}
			if l, ok := m[k].([]any); ok && k == "classNames" { // Chromium keeps them in a hash set
				slices.SortFunc(l, func(a, b any) int { return strings.Compare(fmt.Sprint(a), fmt.Sprint(b)) })
			}
		}
		return m
	case []any:
		l := make([]any, len(v))
		for i := range v {
			l[i] = steady(v[i])
		}
		return l
	case string: // without a window it has another name
		return strings.ReplaceAll(v, "HeadlessChrome/", "Chrome/")
	}
	return v
}

// alike says whether got is as a, where a and b, both of Chromium, agree. A place where
// they don't isn't compared. where is the first difference.
func alike(a, b, got any, at string) (ok bool, where string) {
	switch x := a.(type) {
	case map[string]any:
		y, same := b.(map[string]any)
		if !same {
			return true, ""
		}
		g, same := got.(map[string]any)
		if !same {
			return false, at
		}
		keys := map[string]bool{}
		for k := range x {
			keys[k] = true
		}
		for k := range g {
			keys[k] = true
		}
		l := make([]string, 0, len(keys))
		for k := range keys {
			l = append(l, k)
		}
		sort.Strings(l)
		for _, k := range l {
			xv, inX := x[k]
			yv, inY := y[k]
			gv, inG := g[k]
			if inX != inY {
				continue
			}
			if inX != inG {
				return false, at + "." + k
			}
			if ok, w := alike(xv, yv, gv, at+"."+k); !ok {
				return false, w
			}
		}
		return true, ""
	case []any:
		y, same := b.([]any)
		if !same || len(x) != len(y) {
			return true, ""
		}
		g, same := got.([]any)
		if !same || len(g) != len(x) {
			return false, at + "[]"
		}
		for i := range x {
			if ok, w := alike(x[i], y[i], g[i], at+"[]"); !ok {
				return false, w
			}
		}
		return true, ""
	}
	return !reflect.DeepEqual(a, b) || reflect.DeepEqual(a, got), at
}

func steadied(m json.RawMessage) any {
	var v any
	_ = json.Unmarshal(m, &v)
	return steady(v)
}

func TestAlike(t *testing.T) {
	v := func(s string) any { return steadied(json.RawMessage(s)) }
	for _, c := range []struct {
		a, b, got string
		ok        bool
		where     string
	}{
		{`{"x":1}`, `{"x":1}`, `{"x":1}`, true, ""},
		{`{"x":1}`, `{"x":2}`, `{"x":3}`, true, ""},
		{`{"x":1}`, `{"x":1}`, `{"x":3}`, false, ".x"},
		{`{"nodeId":1}`, `{"nodeId":2}`, `{"nodeId":3}`, true, ""},
		{`{"nodeId":1}`, `{"nodeId":2}`, `{"nodeId":"3"}`, false, ".nodeId"},
		{`{"l":[1,{"y":2}]}`, `{"l":[1,{"y":2}]}`, `{"l":[1,{"y":2,"z":3}]}`, false, ".l[].z"},
		{`{"l":[1]}`, `{"l":[1]}`, `{"l":[]}`, false, ".l[]"},
		{`{"l":[1]}`, `{"l":[1,2]}`, `{"l":[]}`, true, ""},
		{`{"x":1}`, `{"x":1}`, `{}`, false, ".x"},
		{`{"classNames":["b","a"]}`, `{"classNames":["b","a"]}`, `{"classNames":["a","b"]}`, true, ""},
	} {
		if ok, where := alike(v(c.a), v(c.b), v(c.got), ""); ok != c.ok || !ok && where != c.where {
			t.Errorf("%s, %s, %s: %t %q", c.a, c.b, c.got, ok, where)
		}
	}
}

type tally struct {
	all, same, missing, silent int
	why                        map[string]int
}

func (l *tally) share() float64 { return 100 * float64(l.same) / float64(max(l.all, 1)) }

// nth has what was said by its name and its number.
func nth(l []said) map[string]said {
	m, n := map[string]said{}, map[string]int{}
	for _, s := range l {
		k := s.Method
		if s.Event {
			k = "event " + k
		}
		n[k]++
		m[fmt.Sprint(k, " ", n[k])] = s
	}
	return m
}

func domainOf(test string) string {
	_, rest, _ := strings.Cut(test, "inspector-protocol/")
	if d, _, ok := strings.Cut(rest, "/"); ok {
		return d
	}
	return "(others)"
}

// TestParityReport compares the runs of TestParity and writes report.md beside them.
func TestParityReport(t *testing.T) {
	root, list := tests(t)
	a, b, g := outcomes(t, "a"), outcomes(t, "b"), outcomes(t, "gomium")
	dirs, methods, events := map[string]*tally{}, map[string]*tally{}, map[string]*tally{}
	at := func(m map[string]*tally, k string) *tally {
		if m[k] == nil {
			m[k] = &tally{why: map[string]int{}}
		}
		return m[k]
	}
	var ran, unsteady, unended, unlike int
	var same []string
	for _, name := range list {
		x, inA := a[name]
		y, inB := b[name]
		z, inG := g[name]
		if !inA || !inB || !inG {
			continue
		}
		ran++
		if !x.Done || !y.Done {
			unended++
			continue
		}
		if x.Log != y.Log {
			unsteady++
			continue
		}
		want, err := os.ReadFile(filepath.Join(root, strings.TrimSuffix(name, ".js")+"-expected.txt"))
		if err != nil {
			t.Fatal(err)
		}
		if strings.TrimSpace(strings.ReplaceAll(string(want), "\r", "")) != strings.TrimSpace(x.Log) {
			unlike++ // it needs PHP, features that aren't on, or Chromium's test shell
			continue
		}
		d := at(dirs, domainOf(name))
		if d.all++; z.Done && z.Log == x.Log {
			d.same++
			same = append(same, name)
		}
		ma, mb, mg := nth(x.Said), nth(y.Said), nth(z.Said)
		for k, s := range ma {
			o, ok := mb[k]
			if !ok || s.Answer == nil || o.Answer == nil || s.Failed != o.Failed {
				continue
			}
			to := methods
			if s.Event {
				to = events
			}
			l := at(to, s.Method)
			l.all++
			got, ok := mg[k]
			if !ok || got.Answer == nil {
				l.silent++
				continue
			}
			if got.Failed && strings.Contains(string(got.Answer), "wasn't found") && !s.Failed {
				l.missing++
				continue
			}
			if got.Failed != s.Failed {
				l.why[map[bool]string{true: "an error, not an answer", false: "an answer, not an error"}[got.Failed]]++
				continue
			}
			if ok, where := alike(steadied(s.Answer), steadied(o.Answer), steadied(got.Answer), ""); ok {
				l.same++
			} else {
				l.why[where]++
			}
		}
	}
	var w strings.Builder
	p := func(f string, a ...any) { fmt.Fprintf(&w, f+"\n", a...) }
	total := &tally{}
	for _, d := range dirs {
		total.all, total.same = total.all+d.all, total.same+d.same
	}
	p("# Gomium's developer tools protocol against Chromium 162's\n")
	p("%d of Chromium's tests ran in both. Counted: %d. Not counted: %d don't end in Chromium here, %d change from run to run, %d print something else than Chromium expects.\n",
		ran, total.all, unended, unsteady, unlike)
	names := func(m map[string]*tally) []string {
		l := make([]string, 0, len(m))
		for k := range m {
			l = append(l, k)
		}
		sort.Strings(l)
		return l
	}
	p("## Tests that print the same\n\n%d of %d, %.1f%%\n\n| Folder | Tests | The same | Share |\n|---|---:|---:|---:|", total.same, total.all, total.share())
	for _, k := range names(dirs) {
		p("| %s | %d | %d | %.0f%% |", k, dirs[k].all, dirs[k].same, dirs[k].share())
	}
	for _, part := range []struct {
		title string
		m     map[string]*tally
	}{{"Commands that are answered the same", methods}, {"Events that come the same", events}} {
		type domain struct {
			kinds, some, all, same, missing int
			sum                             float64
		}
		by, sum := map[string]*domain{}, 0.0
		var order []string
		for _, k := range names(part.m) {
			d, _, _ := strings.Cut(k, ".")
			if by[d] == nil {
				by[d] = &domain{}
				order = append(order, d)
			}
			x, l := by[d], part.m[k]
			x.kinds, x.all, x.same, x.missing, x.sum = x.kinds+1, x.all+l.all, x.same+l.same, x.missing+l.missing, x.sum+l.share()
			if l.same > 0 {
				x.some++
			}
			sum += l.share()
		}
		p("\n## %s\n\nThe average over the %d kinds: %.1f%%\n\n| Domain | Kinds | right at least once | All | The same | Not there | Share, over the kinds |\n|---|---:|---:|---:|---:|---:|---:|", part.title, len(part.m), sum/float64(max(len(part.m), 1)))
		for _, d := range order {
			x := by[d]
			p("| %s | %d | %d | %d | %d | %d | %.0f%% |", d, x.kinds, x.some, x.all, x.same, x.missing, x.sum/float64(x.kinds))
		}
	}
	for _, part := range []struct {
		title string
		m     map[string]*tally
	}{{"Commands", methods}, {"Events", events}} {
		p("\n## %s one by one\n\nWhere they differ: the first place, how often.\n", part.title)
		for _, k := range names(part.m) {
			l := part.m[k]
			why := names(map[string]*tally{})
			for x, n := range l.why {
				why = append(why, fmt.Sprintf("%s %d", x, n))
			}
			sort.Strings(why)
			if l.missing > 0 {
				why = append(why, fmt.Sprintf("not there %d", l.missing))
			}
			if l.silent > 0 {
				why = append(why, fmt.Sprintf("never came %d", l.silent))
			}
			p("- %s: %d of %d. %s", k, l.same, l.all, strings.Join(why[:min(len(why), 8)], ", "))
		}
	}
	p("\n## Tests that print the same, by name\n")
	for _, n := range same {
		p("- %s", n)
	}
	if err := os.WriteFile(filepath.Join(os.Getenv("DEVTOOLS_OUT"), "report.md"), []byte(w.String()), 0o644); err != nil {
		t.Fatal(err)
	}
}
