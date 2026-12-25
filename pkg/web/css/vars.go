package css

import (
	"hash/maphash"
	"maps"
	"slices"
	"strconv"
	"strings"
)

// Vars is an element's custom properties: its own over the ones it inherits.
// The layers are shared, so an element that sets one property doesn't copy
// the hundreds a site declares on its root.
type Vars struct {
	parent *Vars
	own    map[string]string
	local  bool                // own isn't inherited
	props  map[string]Property // the ones the page has registered
	// over is what declare made of large sets over this, by varsKey: a site
	// may give every element the same hundreds.
	over map[uint64]*Vars
}

const (
	manyVars = 16 // a set of so many is worth remembering
	maxOver  = 64
)

// varsKey is a hash of the properties that an element declares.
func varsKey(own map[string]string) (h uint64) {
	for name, val := range own {
		x := maphash.String(nameSeed, name)*0x9e3779b97f4a7c15 ^ maphash.String(nameSeed, val)
		x ^= x >> 29
		h += x * 0xbf58476d1ce4e5b9
	}
	return h
}

// Get returns the value of the custom property name ("--x"), or "".
func (v *Vars) Get(name string) string {
	for ; v != nil; v = v.parent {
		if val, ok := v.own[name]; ok {
			return val
		}
	}
	return ""
}

// Names are the custom properties that have a value, sorted.
func (v *Vars) Names() []string {
	seen := map[string]bool{}
	var out []string
	for ; v != nil; v = v.parent {
		for name, val := range v.own {
			if !seen[name] {
				if seen[name] = true; val != "" {
					out = append(out, name)
				}
			}
		}
	}
	slices.Sort(out)
	return out
}

// With returns v with own on top. It returns v itself when own changes
// nothing. own must not be modified afterwards.
func (v *Vars) With(own map[string]string) *Vars {
	for name, val := range own {
		if v.Get(name) != val {
			nv := &Vars{parent: v, own: own}
			if v != nil {
				nv.props = v.props
			}
			return nv
		}
	}
	return v
}

// expand puts values in place of the var() of the properties an element
// declares over v. Those that need themselves, or something that isn't there,
// become "", so that var() takes its fallback. settle, if there is one, makes of
// each value what others see.
func (v *Vars) expand(own map[string]string, settle func(name, val string) string) {
	const (
		busy = iota + 1
		done
	)
	var state map[string]int
	var stack []string
	var visit func(name string)
	visit = func(name string) {
		state[name] = busy
		stack = append(stack, name)
		val, ok := substVars(own[name], 0, func(of string, _ int) string {
			if _, mine := own[of]; !mine {
				return v.Get(of)
			}
			if state[of] == 0 && strings.Contains(own[of], "var(") {
				visit(of)
			}
			if state[of] == busy { // all of the loop is lost
				for i := len(stack) - 1; i >= 0; i-- {
					if state[stack[i]] = -busy; stack[i] == of {
						break
					}
				}
			}
			if state[of] == -busy {
				return ""
			}
			return own[of]
		})
		loops := state[name] == -busy
		if stack = stack[:len(stack)-1]; loops || !ok {
			val = ""
		} else if val == "" {
			val = " "
		}
		if settle != nil {
			val = settle(name, val)
		}
		own[name], state[name] = val, done
	}
	if settle != nil {
		for name, val := range own {
			if !strings.Contains(val, "var(") {
				own[name] = settle(name, val)
			}
		}
	}
	for name, val := range own {
		if strings.Contains(val, "var(") {
			if state == nil {
				state = map[string]int{}
			}
			if state[name] == 0 {
				visit(name)
			}
		}
	}
}

func (v *Vars) equal(w *Vars) bool {
	for v != w {
		if v == nil || w == nil || v.local != w.local || !maps.Equal(v.own, w.own) {
			return false
		}
		v, w = v.parent, w.parent
	}
	return true
}

// remDecl is a declaration rewritten for one root font size.
type remDecl struct {
	val    string
	parsed *declParsed
}

// hasRemUnit reports whether s holds a number with the rem unit.
func hasRemUnit(s string) bool {
	_, _, ok := nextRem(s, 0)
	return ok
}

// nextRem finds the next <number>rem at or after from: s[start:end] is the
// number and the unit follows it.
func nextRem(s string, from int) (start, end int, ok bool) {
	for i := from; i+3 <= len(s); i++ {
		if s[i]|0x20 != 'r' || !strings.EqualFold(s[i:i+3], "rem") {
			continue
		}
		if i+3 < len(s) && isNameByte(s[i+3]) {
			continue
		}
		j := i
		for j > from && (s[j-1] >= '0' && s[j-1] <= '9' || s[j-1] == '.') {
			j--
		}
		if j == i || j > 0 && isNameByte(s[j-1]) && s[j-1] != '-' {
			continue // no number, or part of a name such as "a1rem"
		}
		if j > 1 && s[j-1] == '-' && isNameByte(s[j-2]) {
			continue // a name such as "gap-1rem"
		}
		return j, i, true
	}
	return 0, 0, false
}

func isNameByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c >= 0x80
}

// remToPx rewrites every rem length in s to px for the given root font size.
func remToPx(s string, rootFont float64) string {
	start, end, ok := nextRem(s, 0)
	if !ok {
		return s
	}
	var b strings.Builder
	at := 0
	for ok {
		b.WriteString(s[at:start])
		v, err := strconv.ParseFloat(s[start:end], 64)
		if err != nil {
			b.WriteString(s[start : end+3])
		} else {
			b.WriteString(strconv.FormatFloat(v*rootFont, 'f', -1, 64))
			b.WriteString("px")
		}
		at = end + 3
		start, end, ok = nextRem(s, at)
	}
	b.WriteString(s[at:])
	return b.String()
}
