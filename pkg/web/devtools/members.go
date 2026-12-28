package devtools

import (
	_ "embed"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/darianmavgo/gomium/web/dom"
	"github.com/darianmavgo/gomium/web/js"
	"github.com/darianmavgo/gomium/web/v8"
	"github.com/darianmavgo/gomium/web/v8/ignition"
	"github.com/darianmavgo/gomium/web/v8/value"
)

// Chromium lists the members of its objects in the order that it makes them in, which
// is what previews and the Properties tab show.

// membersText has a line for each interface with its name and those of the members in
// its prototype, as Object.getOwnPropertyNames gives them in Chromium 162, and one with =
// for the enumerable names of the global object itself.
//
//go:embed members.txt
var membersText string

var membersOf = sync.OnceValue(func() map[string][]string {
	m := map[string][]string{}
	for l := range strings.Lines(membersText) {
		if f := strings.Fields(l); len(f) > 1 {
			m[f[0]] = f[1:]
		}
	}
	return m
})

func members(class string) []string {
	if class == "" {
		return nil
	}
	return membersOf()[class]
}

// unknownStyles are listed by Chromium although styles don't have them.
var unknownStyles = strings.Fields("epubCaptionSide epubTextCombine epubTextEmphasis epubTextEmphasisColor epubTextEmphasisStyle epubTextOrientation epubTextTransform epubWordBreak epubWritingMode")

// named are the properties that are v's own in Chromium, but come from a prototype here:
// those of a style, after the numbers of the ones that it has, the tokens of a list and a
// document's location.
func named(in *v8.Inspector, v value.Value) []v8.Property {
	if v.Kind() != value.KindObject {
		return nil
	}
	if n := js.NodeOf(v); n != nil {
		if n.Type == dom.TypeDocument {
			return []v8.Property{{Name: "location", Enumerable: true}}
		}
		return nil
	}
	class := in.ClassName(v)
	if class != "CSSStyleDeclaration" && class != "DOMTokenList" {
		return nil
	}
	ctx, n := in.Context(), 0
	if x, err := ignition.GetV(ctx, in.Isolate, v, "length"); err == nil && (x.Kind() == value.KindSmi || x.Kind() == value.KindNumber) {
		n = int(x.ToNumber())
	}
	l := make([]v8.Property, 0, n+len(js.StyleNames())+len(unknownStyles))
	for i := range n {
		l = append(l, v8.Property{Name: strconv.Itoa(i), Enumerable: true, Configurable: true})
	}
	if class == "DOMTokenList" {
		return l
	}
	for _, k := range slices.Concat(js.StyleNames(), unknownStyles) {
		l = append(l, v8.Property{Name: k, Writable: true, Enumerable: true, Configurable: true})
	}
	return l
}
