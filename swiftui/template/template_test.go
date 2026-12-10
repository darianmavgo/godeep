package template

import (
	"strings"
	"testing"

	"godeep/pkg/uitree"
)

const page = `VStack(alignment: .leading, spacing: {{.Spacing}}) {
    Text({{.Title}}).font(.title).id("title")
    Text("Blocked: {{.Body}}")
        .id("body")
    // the list
    VStack {
        {{range .Items}}Text({{.}})
        {{end}}
    }.id("list")
    HStack { Button("Start").id("start"); Spacer() }
    Toggle("Whole computer", isOn: {{.On}}).id("apply")
}.id("root")
`

type data struct {
	Title, Body string
	Spacing     int
	On          bool
	Items       []string
}

func render(t *testing.T, d data) string {
	t.Helper()
	var b strings.Builder
	if err := Must(New("p").Parse(page)).Execute(&b, d); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func TestEscaping(t *testing.T) {
	out := render(t, data{Title: `x") ; Evil("`, Body: `\(secret) "q"` + "\n", Spacing: 8, On: true, Items: []string{"a\\b"}})
	for _, want := range []string{
		`Text("x\") ; Evil(\"").font(.title)`,
		`Text("Blocked: \\(secret) \"q\"\n")`,
		`spacing: 8)`,
		`isOn: true)`,
		`Text("a\\b")`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %s in\n%s", want, out)
		}
	}
	root, err := ParseDoc(out)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	v, _ := root.Find("title").Prop("_0")
	if s, ok := SwiftUnquote(v); !ok || s != `x") ; Evil("` {
		t.Fatalf("title %q -> %q %v", v, s, ok)
	}
}

func TestBadContexts(t *testing.T) {
	for name, src := range map[string]string{
		"comment": "Text(\"x\") // {{.}}\n",
		"block":   `Text("x") /* {{.}} */`,
		"multi":   `Text("""{{.}}""")`,
		"open":    `Text("{{.}}`,
	} {
		if err := Must(New(name).Parse(src)).Execute(new(strings.Builder), "v"); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

func TestUnquote(t *testing.T) {
	for _, s := range []string{"", "plain", `q"uote`, "back\\slash", "nl\n\ttab", "\x01 ", `\(x)`} {
		got, ok := SwiftUnquote(`"` + SwiftEscapeString(s) + `"`)
		if !ok || got != s {
			t.Errorf("%q: %q %v", s, got, ok)
		}
	}
	if _, ok := SwiftUnquote(`"\(x)"`); ok {
		t.Error("interpolation accepted")
	}
}

func TestDoc(t *testing.T) {
	a := render(t, data{Title: "Focus", Body: "1", Spacing: 8, Items: []string{"x.com"}})
	ta, err := ParseDoc(a)
	if err != nil {
		t.Fatalf("%v\n%s", err, a)
	}
	if got := strings.Join(ta.IDs(), ","); got != "root,title,body,list,start,apply" {
		t.Fatalf("ids %s\n%s", got, ta)
	}
	if v, _ := ta.Find("title").Prop(".font"); v != ".title" {
		t.Fatalf(".font %q", v)
	}
	b := render(t, data{Title: "Focus", Body: "2", Spacing: 8, On: true, Items: []string{"x.com", "y.com"}})
	tb, _ := ParseDoc(b)
	ps, full := uitree.Diff(ta, tb, b)
	if full || len(ps) != 3 {
		t.Fatalf("%v %+v", full, ps)
	}
	if ps[0] != (uitree.Patch{Op: "set", ID: "body", Prop: "_0", Value: `"Blocked: 2"`}) ||
		ps[1].Op != "replace" || ps[1].ID != "list" || !strings.HasSuffix(ps[1].Markup, `.id("list")`) ||
		ps[2] != (uitree.Patch{Op: "set", ID: "apply", Prop: "isOn", Value: "true"}) {
		t.Fatalf("%+v", ps)
	}
}
