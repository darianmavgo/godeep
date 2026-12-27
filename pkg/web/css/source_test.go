package css

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"godeep/pkg/web/dom"
)

func TestSourcePlaces(t *testing.T) {
	text := "/* a { b: c } */\n.a, /* x */ b:hover { color : red; /* top: 1px; */ width:1px!important;; & i { left: 0 } right: 2px }\n" +
		"@media (width > 1px) { @layer x { p { top: 0 } } }\n@import \"x\" screen;\n#a$ { } c { quotes: \"}\"; left: 0"
	var got []string
	s := NewSource(text, OriginAuthor, nil, nil)
	s.Walk(func(r *SourceRule) {
		line := fmt.Sprintf("%s %q", r.Kind, r.Head.Of(text))
		for _, at := range r.Selectors {
			line += fmt.Sprintf(" <%s>", at.Of(text))
		}
		for _, p := range r.Props {
			line += fmt.Sprintf(" [%s=%s off=%v ok=%v %q]", p.Name, p.Value, p.Off, p.OK, p.At.Of(text))
		}
		got = append(got, line)
	})
	want := []string{
		`style ".a, /* x */ b:hover" <.a> <b:hover> [color=red off=false ok=true "color : red;"] [top=1px off=true ok=true "/* top: 1px; */"] [width=1px!important off=false ok=true "width:1px!important;"]`,
		`style "& i" <& i> [left=0 off=false ok=true "left: 0 "]`,
		`style "" [right=2px off=false ok=true "right: 2px "]`,
		`media "(width > 1px)"`,
		`layer "x"`,
		`style "p" <p> [top=0 off=false ok=true "top: 0 "]`,
		`import "screen"`,
		`style "c" <c> [quotes="}" off=false ok=true "quotes: \"}\";"] [left=0 off=false ok=true "left: 0"]`,
	}
	if !slices.Equal(got, want) {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestWithRules(t *testing.T) {
	text := "/* 1 */ a { }\n/* 2 */ b { }\n"
	for _, c := range []struct {
		rules []string
		want  string
	}{
		{[]string{"a { }", "b { }"}, text},
		{[]string{"x { }", "a { }", "b { }"}, "X { }" + text},
		{[]string{"a { }", "x { }", "b { }", "y { }"}, "/* 1 */ a { }X { }\n/* 2 */ b { }Y { }\n"},
		{[]string{"b { }"}, text},
		{[]string{"b { }", "a { }"}, "/* 1 */ a { }\n/* 2 */ b { }A { }\n"},
	} {
		if got, _ := WithRules(text, []string{"a { }", "b { }"}, c.rules, strings.ToUpper); got != c.want {
			t.Errorf("%q: %q, want %q", c.rules, got, c.want)
		}
	}
}

func TestHintsOfAttributes(t *testing.T) {
	doc, err := dom.Parse(strings.NewReader(`<table bgcolor=red border=1 rules=all><tr><td nowrap width=20%><img width=5 height=6>`))
	if err != nil {
		t.Fatal(err)
	}
	for tag, want := range map[string]string{
		"table": "background-color border-top-width border-bottom-width border-left-width border-right-width",
		"td":    "white-space width",
		"img":   "width aspect-ratio height aspect-ratio",
		"tr":    "",
	} {
		var got []string
		for _, h := range Hints(doc.First(tag)) {
			got = append(got, h[0])
		}
		if strings.Join(got, " ") != want {
			t.Errorf("%s: %q, want %q", tag, got, want)
		}
	}
}

// TestWrongRules: only those that count for nothing are told, with their places.
func TestWrongRules(t *testing.T) {
	for _, c := range []struct{ text, want string }{
		{`@import "a"; @property --a { syntax: "*"; inherits: true }`, ``},
		{`@layer a; @import "a"; @import "b"; p {}`, ``},
		{`p {} @import "a";`, `import 13`},
		{`p {`, ``},
		{`@import`, ``},
		{`@layer a {} @import`, `import 19`},
		{`@bogus x; @import "a";`, ``},
		{`@property --a;`, `name 13`},
		{`@property`, `name 9`},
		{`@property --a { inherits: true; syntax: "<length>"`, `initial-value 10`},
		{`@property --a { syntax: "<x>"; inherits: true }`, `syntax 16`},
		{`@property --a { /* syntax: "*"; */ inherits: true }`, `syntax 10`},
	} {
		var l []string
		for _, w := range NewSource(c.text, OriginAuthor, nil, nil).Wrong {
			if w.Import {
				w.Of = "import"
			}
			l = append(l, fmt.Sprint(w.Of, " ", w.At))
		}
		if got := strings.Join(l, ", "); got != c.want {
			t.Errorf("%s: %s, want %s", c.text, got, c.want)
		}
	}
}
