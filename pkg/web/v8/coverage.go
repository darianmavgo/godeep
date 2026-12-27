package v8

import (
	"cmp"
	"slices"
	"strings"

	"godeep/pkg/web/v8/ignition"
	"godeep/pkg/web/v8/value"
)

// Which functions have run, for tools (V8's debug::Coverage, by function).

// Covered are the functions of a script that ran, and those right in them.
type Covered struct {
	Script    *Script
	Functions []CoveredFunction // in the order they begin
}

// CoveredFunction is from Start to End, in UTF-16 units. The script itself is one too.
type CoveredFunction struct {
	Name              string
	Start, End, Count int
}

// Cover counts calls from now on, or no longer. Functions aren't optimized meanwhile,
// since that puts some into others.
func (iso *Isolate) Cover(on bool) {
	iso.frames.Calls, iso.reported = nil, nil
	if on {
		iso.frames.Calls = map[*ignition.BytecodeArray]int{}
	}
}

// Covering reports whether calls are counted.
func (iso *Isolate) Covering() bool { return iso.frames.Calls != nil }

// TakeCovered returns what ran since the last time. Without counts a function that ran has
// 1, and has that only once.
func (iso *Isolate) TakeCovered(counts bool) (l []Covered) {
	if iso.frames.Calls == nil {
		return nil
	}
	calls := iso.frames.Calls
	iso.frames.Calls = map[*ignition.BytecodeArray]int{}
	if !counts {
		if iso.reported == nil {
			iso.reported = map[*ignition.BytecodeArray]bool{}
		}
		for ba := range calls {
			if calls[ba] = 1; iso.reported[ba] {
				delete(calls, ba)
			}
			iso.reported[ba] = true
		}
	}
	all := map[*ignition.BytecodeArray]int{}
	for ba, n := range calls {
		if ba.Src() == nil || ba.Src().Internal {
			continue
		}
		all[ba] = n
		for _, f := range ba.SubFuncs {
			all[f] = calls[f]
		}
	}
	at := map[*Script]int{}
	for ba, n := range all {
		s := ba.Src()
		i, ok := at[s]
		f := CoveredFunction{Name: ba.Name, Count: n}
		f.Start, f.End = ba.Extent()
		switch {
		case f.Start < f.End && f.End <= len(s.Text):
			f.Name = coveredName(ba)
		case !ba.IsClass && ba.Source == "":
			f.Name, f.Start, f.End = "", 0, len(s.Text)
		default:
			continue
		}
		if !ok {
			iso.numbered(s)
			i = len(l)
			at[s], l = i, append(l, Covered{Script: s})
		}
		l[i].Functions = append(l[i].Functions, f)
	}
	for _, c := range l {
		slices.SortFunc(c.Functions, func(a, b CoveredFunction) int { return cmp.Or(a.Start-b.Start, b.End-a.End, b.Count-a.Count) })
		units(c.Script.Text, c.Functions)
	}
	slices.SortFunc(l, func(a, b Covered) int { return a.Script.ID - b.Script.ID })
	return l
}

func coveredName(ba *ignition.BytecodeArray) string {
	if ba.IsMethod {
		for _, kind := range []string{"get ", "set "} {
			if strings.HasPrefix(ba.Source, kind) && !strings.HasPrefix(strings.TrimLeft(ba.Source[len(kind):], " "), "(") {
				return kind + ba.Name
			}
		}
	}
	if ba.Name == "anonymous" && ba.Src().FromEval && ba.Start() == 1 {
		return "" // of new Function
	}
	return cmp.Or(ba.Name, inferredName(ba))
}

// units turns places in text from bytes to UTF-16 units.
func units(text string, l []CoveredFunction) {
	var at []*int
	for i := range l {
		at = append(at, &l[i].Start, &l[i].End)
	}
	slices.SortFunc(at, func(a, b *int) int { return *a - *b })
	was, n := 0, 0
	for _, p := range at {
		n += value.UTF16Len(text[was:*p])
		was, *p = *p, n
	}
}
