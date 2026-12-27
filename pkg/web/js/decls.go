package js

import (
	"strings"

	"godeep/pkg/web/css"
)

// Declarations as CSSStyleDeclaration has them, for the developer tools.

// Declared is a property and its value as scripts read them.
type Declared struct {
	Name, Value string
	Important   bool
	Shorthand   string // that it was written in, if its value waits for variables

	whole string
}

// Declarations are the longhands that the text of a declaration block sets.
func Declarations(text string) []Declared {
	l := cssomParse(css.WithoutComments(text))
	out := make([]Declared, len(l))
	for i, d := range l {
		out[i] = Declared{d.name, d.value, d.prio != "", d.of, d.whole}
	}
	return out
}

// Longhands is what a shorthand with a value sets. It is nil if name is none, if the
// value is wrong, or while that depends on variables.
func Longhands(name, value string) []Declared {
	if name = cssomCanon(name); name == "" || cssomParts[name] == nil {
		return nil
	}
	v, ok := cssomValue(name, value)
	if !ok {
		return nil
	}
	var out []Declared
	for _, p := range cssomTakeApart(name, v) {
		if p.of != "" {
			return nil
		}
		out = append(out, Declared{Name: p.name, Value: p.value})
	}
	return out
}

// ShorthandOf is the value of a shorthand in a block, or "".
func ShorthandOf(name string, in []Declared) string {
	var parts []cssomPart
	var prios []bool
	for _, want := range cssomParts[name] {
		for _, d := range in {
			if d.Name == want {
				parts, prios = append(parts, cssomPart{d.Name, d.Value, d.Shorthand, d.whole}), append(prios, d.Important)
			}
		}
	}
	if len(parts) != len(cssomParts[name]) {
		return ""
	}
	return cssomTogether(name, parts, prios)
}

// ShorthandParts are the longhands of a shorthand, or nil.
func ShorthandParts(name string) []string { return cssomParts[name] }

// CanonicalProperty is the name of the property that name is for, or "" if there is none.
func CanonicalProperty(name string) string { return cssomCanon(strings.TrimSpace(name)) }

// PropertyValue is a value as scripts read it, if the property takes it.
func PropertyValue(name, value string) (string, bool) { return cssomValue(name, value) }

// StyleNames are the names of the CSS properties as scripts read them from a style,
// such as marginTop, in Chromium's order. They are not to be changed.
func StyleNames() []string { return cssomCamel }
