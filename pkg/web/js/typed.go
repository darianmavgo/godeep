package js

import (
	_ "embed"
	"strings"
	"sync"
)

// typedText is what CSS Typed OM takes for each property, a line each, from
// Chromium 162's css_properties.json5: the name; letters for the types (Keyword
// Length Percentage Number Time Angle Resolution Flex Image X: transform O: position),
// "," for a list, i for any name and S for a shorthand; the keywords.
//
//go:embed typed.txt
var typedText string

var typedProps = sync.OnceValue(func() map[string]string {
	m := map[string]string{}
	for line := range strings.Lines(typedText) {
		name, rest, _ := strings.Cut(strings.TrimSpace(line), " ")
		m[name] = rest
	}
	return m
})
