package css

import (
	"strings"
	"sync"
)

// varShorthands are shorthands that can only be taken apart when their
// variables are known, with the properties that they set.
var varShorthands = func() map[string][]string {
	m := map[string][]string{
		"margin-block":          {"margin-top", "margin-bottom"},
		"margin-inline":         {"margin-left", "margin-right"},
		"padding-block":         {"padding-top", "padding-bottom"},
		"padding-inline":        {"padding-left", "padding-right"},
		"inset-block":           {"top", "bottom"},
		"scroll-margin-block":   {"scroll-margin-top", "scroll-margin-bottom"},
		"scroll-margin-inline":  {"scroll-margin-left", "scroll-margin-right"},
		"scroll-padding-block":  {"scroll-padding-top", "scroll-padding-bottom"},
		"scroll-padding-inline": {"scroll-padding-left", "scroll-padding-right"},
		"inset-inline":          {"left", "right"},
		"border-color":          {"border-top-color", "border-right-color", "border-bottom-color", "border-left-color"},
		"border-style":          borderStyles[:],
		"flex":                  {"flex-grow", "flex-shrink", "flex-basis"},
		"flex-flow":             {"flex-direction", "flex-wrap"},
		"font":                  wideShorthands["font"],
		"grid-template":         {"grid-template-columns", "grid-template-rows", "grid-template-areas"},
		"grid": {"grid-template-columns", "grid-template-rows", "grid-template-areas",
			"grid-auto-flow", "grid-auto-columns", "grid-auto-rows"},
		"place-content": {"align-content", "justify-content"},
		"place-items":   {"align-items", "justify-items"},
		"place-self":    {"align-self", "justify-self"},
		"text-wrap":     {"text-wrap-mode", "text-wrap-style"},
	}
	for _, s := range []string{"border", "border-top", "border-right", "border-bottom", "border-left"} {
		m[s] = wideShorthands[s]
	}
	for name, all := range motionLonghands {
		m[name], m["-webkit-"+name] = all, all
	}
	for name, all := range gridSides {
		m[name] = all
	}
	m["border-inline-start"], m["border-inline-end"] = m["border-left"], m["border-right"]
	m["border-block-start"], m["border-block-end"] = m["border-top"], m["border-bottom"]
	m["border-inline"] = append(append([]string{}, m["border-left"]...), m["border-right"]...)
	m["border-block"] = append(append([]string{}, m["border-top"]...), m["border-bottom"]...)
	return m
}()

// gridSides are the lines of an item that a shorthand sets, in its order.
var gridSides = map[string][]string{
	"grid-row":    {"grid-row-start", "grid-row-end"},
	"grid-column": {"grid-column-start", "grid-column-end"},
	"grid-area":   {"grid-row-start", "grid-column-start", "grid-row-end", "grid-column-end"},
}

// isGridName reports whether a grid line is only a name.
func isGridName(s string) bool {
	return s != "" && !strings.ContainsAny(s, " \t\n(") && !strings.EqualFold(s, "auto") && !strings.EqualFold(s, "span") &&
		s[0] != '+' && s[0] != '.' && (s[0] < '0' || s[0] > '9') && (s[0] != '-' || len(s) > 1 && (s[1] < '0' || s[1] > '9'))
}

// emitWhole gives each property of a shorthand the whole value.
func emitWhole(shorthand string, names []string, val string, imp bool, order *int, out *[]Decl) {
	for _, name := range names {
		emit(name, val, imp, order, out)
		(*out)[len(*out)-1].parsed.whole = shorthand
	}
}

// partsOf keeps what shorthands are made of, by their values without variables.
var partsOf struct {
	sync.Mutex
	m map[[2]string][]Decl
}

// partOf is what a shorthand with the value val gives the property id, or nil.
func partOf(shorthand, val string, id propID) *Decl {
	key := [2]string{shorthand, val}
	partsOf.Lock()
	all, ok := partsOf.m[key]
	partsOf.Unlock()
	if !ok {
		order := 0
		if !strings.Contains(val, "var(") {
			expand(shorthand, val, false, &order, &all)
		}
		partsOf.Lock()
		if partsOf.m == nil || len(partsOf.m) > 4096 {
			partsOf.m = map[[2]string][]Decl{}
		}
		partsOf.m[key] = all
		partsOf.Unlock()
	}
	for i := len(all) - 1; i >= 0; i-- {
		if all[i].parsed.id == id {
			return &all[i]
		}
	}
	return nil
}
