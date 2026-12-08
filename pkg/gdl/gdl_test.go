package gdl

import (
	"reflect"
	"strings"
	"testing"
)

const bar = `/* the top bar */
@doc "bar";
bar: row { height: 32px; padding: 0 8px; background: var(--bar-bg); align: center; gap: 6px;
  logo: icon { src: "gopher"; size: 20px; }
  ws: list { bind: signal(workspaces); item: "pill";
    pill: box { radius: 6px; width: 24px; on-click: "workspace {n}"; }
  }
  spacer {}
  wifi: text { bind: signal(wifi).ssid; color: #c0caf5; }
  procs: text { bind: sql("SELECT count(*) FROM procs WHERE state = 'running'"); format: "{} running"; }
  clock: text { bind: signal(clock); format: "Mon 15:04"; weight: bold; on-click: "cal"; }
  spacer { width: 4px; }
}
`

func TestParseBar(t *testing.T) {
	d, err := Parse(bar)
	if err != nil {
		t.Fatal(err)
	}
	if d.Name != "bar" || d.Root.ID != "bar" || d.Root.Kind != "row" {
		t.Fatalf("doc %q root %s %s", d.Name, d.Root.ID, d.Root.Kind)
	}
	var ids []string
	d.Root.Walk(func(n, _ *Node) { ids = append(ids, n.ID) })
	want := []string{"bar", "logo", "ws", "pill", "spacer-1", "wifi", "procs", "clock", "spacer-2"}
	if !reflect.DeepEqual(ids, want) {
		t.Fatalf("ids %v, want %v", ids, want)
	}
	if got := d.Root.Value("padding"); got != "0 8px" {
		t.Errorf("padding %q", got)
	}
	if got := d.Root.Value("background"); got != "var(--bar-bg)" {
		t.Errorf("background %q", got)
	}
	c := d.Root.Find("clock")
	if c.Bind != "signal(clock)" || c.Actions["click"] != "cal" || c.Value("format") != `"Mon 15:04"` {
		t.Errorf("clock %+v", c)
	}
	if p := d.Root.Find("procs"); p.Bind != `sql("SELECT count(*) FROM procs WHERE state = 'running'")` {
		t.Errorf("procs bind %q", p.Bind)
	}
	if d.Root.Find("pill").Actions["click"] != "workspace {n}" {
		t.Error("pill action")
	}
	if c.Line != 11 {
		t.Errorf("clock on line %d, want 11", c.Line)
	}
}

func TestFormatRoundTrip(t *testing.T) {
	d, err := Parse(bar)
	if err != nil {
		t.Fatal(err)
	}
	text := Format(d)
	d2, err := Parse(text)
	if err != nil {
		t.Fatalf("%v\n%s", err, text)
	}
	if Format(d2) != text {
		t.Fatalf("not stable:\n%s\n---\n%s", text, Format(d2))
	}
	if !sameTree(d.Root, d2.Root) {
		t.Fatal("tree changed through Format")
	}
}

func TestRowsRoundTrip(t *testing.T) {
	d, err := Parse(bar)
	if err != nil {
		t.Fatal(err)
	}
	r := ToRows(d)
	if len(r.Nodes) != 9 || len(r.Binds) != 4 || len(r.Actions) != 2 {
		t.Fatalf("%d nodes %d binds %d actions", len(r.Nodes), len(r.Binds), len(r.Actions))
	}
	// Rows of another document are ignored, and order in the table doesn't matter.
	r.Nodes = append([]NodeRow{{Doc: "other", ID: "x", Kind: "row"}}, reverse(r.Nodes)...)
	d2, err := FromRows("bar", r)
	if err != nil {
		t.Fatal(err)
	}
	if !sameTree(d.Root, d2.Root) {
		t.Fatalf("tree changed through rows:\n%s\n---\n%s", Format(d), Format(d2))
	}
}

func TestErrors(t *testing.T) {
	cases := []struct{ src, want string }{
		{`bar: row {}`, `starts with @doc`},
		{`@doc "b"; x: blob {}`, `unknown kind "blob"`},
		{`@doc "b"; row { hieght: 3px; }`, `row has no property hieght`},
		{`@doc "b"; row { height: 3; }`, `height: "3" isn't a length`},
		{`@doc "b"; row { background: red; }`, `isn't a color`},
		{`@doc "b"; row { align: middle; }`, `"middle" isn't one of start, center, end, stretch`},
		{`@doc "b"; text { text: hello; }`, `wants a quoted string`},
		{`@doc "b"; text { bind: signal(wifi).name; }`, `signal wifi has no field name`},
		{`@doc "b"; text { bind: signal(weather); }`, `unknown signal weather`},
		{`@doc "b"; text { bind: sql("DELETE FROM settings"); }`, `only reads`},
		{`@doc "b"; text { on-tap: "x"; }`, `unknown event on-tap`},
		{`@doc "b"; text { text: "a"; text { } }`, `a text holds no nodes`},
		{`@doc "b"; row { a: text {} a: box {} }`, `id used twice`},
		{`@doc "b"; list { item: "nope"; box {} }`, `item "nope" is not one of`},
		{`@doc "b"; row { } row { }`, `one root node`},
		{`@doc "b"; row {`, `unclosed {`},
		{`@doc "b"; text { text: "abc }`, `unterminated string`},
		{`@doc "b"; text { bind: sql("x"; }`, `unclosed (`},
		{`@doc "b"; row { transition: 20s; }`, `isn't a duration`},
	}
	for _, c := range cases {
		_, err := Parse(c.src)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("Parse(%q) = %v, want an error containing %q", c.src, err, c.want)
		}
	}
}

func TestErrorLine(t *testing.T) {
	_, err := Parse("@doc \"b\";\nrow {\n  x: text {\n    colour: #fff;\n  }\n}\n")
	if err == nil || err.Error() != "b:4 x: text has no property colour (want one of "+strings.Join(PropNames("text"), ", ")+", bind, on-EVENT)" {
		t.Fatalf("%v", err)
	}
}

func TestFromRowsErrors(t *testing.T) {
	ok := NodeRow{Doc: "d", ID: "r", Kind: "row", Props: `{}`}
	cases := []struct {
		r    Rows
		want string
	}{
		{Rows{}, "no root node"},
		{Rows{Nodes: []NodeRow{ok, {Doc: "d", ID: "r2", Kind: "col"}}}, "a second root"},
		{Rows{Nodes: []NodeRow{ok, {Doc: "d", ID: "t", Parent: "zz", Kind: "text"}}}, `parent "zz" doesn't exist`},
		{Rows{Nodes: []NodeRow{{Doc: "d", ID: "r", Kind: "row", Props: `{"height": "big"}`}}}, `isn't a length`},
		{Rows{Nodes: []NodeRow{{Doc: "d", ID: "r", Kind: "row", Props: `[1]`}}}, `isn't a JSON object`},
		{Rows{Nodes: []NodeRow{{Doc: "d", ID: "r", Kind: "row", Props: `{"bind": "signal(clock)"}`}}}, `goes in ui_bind`},
		{Rows{Nodes: []NodeRow{ok, {Doc: "d", ID: "a", Parent: "b", Kind: "row"}, {Doc: "d", ID: "b", Parent: "a", Kind: "row"}}}, "isn't under the root"},
		{Rows{Nodes: []NodeRow{ok}, Binds: []BindRow{{Doc: "d", Node: "r", Source: "signal(nope)"}}}, "unknown signal"},
		{Rows{Nodes: []NodeRow{ok}, Actions: []ActionRow{{Doc: "d", Node: "q", Event: "click", Run: "x"}}}, "doesn't exist"},
	}
	for _, c := range cases {
		_, err := FromRows("d", c.r)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("FromRows(%+v) = %v, want %q", c.r, err, c.want)
		}
	}
}

func TestLimits(t *testing.T) {
	deep := `@doc "d";` + strings.Repeat("row {", MaxDepth+1) + strings.Repeat("}", MaxDepth+1)
	if _, err := Parse(deep); err == nil || !strings.Contains(err.Error(), "deeper") {
		t.Errorf("deep: %v", err)
	}
	wide := `@doc "d"; row {` + strings.Repeat("box {}", MaxNodes) + "}"
	if _, err := Parse(wide); err == nil || !strings.Contains(err.Error(), "more than") {
		t.Errorf("wide: %v", err)
	}
}

func FuzzParse(f *testing.F) {
	f.Add(bar)
	f.Add(`@doc "x"; row { a: text { text: "\"q\""; on-click: "a\nb"; } }`)
	f.Add(`@doc "x"; list { item: "i"; i: box {} }`)
	f.Fuzz(func(t *testing.T, src string) {
		d, err := Parse(src)
		if err != nil {
			return
		}
		text := Format(d)
		d2, err := Parse(text)
		if err != nil {
			t.Fatalf("Format output doesn't parse: %v\n%s", err, text)
		}
		if !sameTree(d.Root, d2.Root) {
			t.Fatalf("Format changed the tree:\n%s", text)
		}
		d3, err := FromRows(d.Name, ToRows(d))
		if err != nil {
			t.Fatalf("rows don't load: %v\n%s", err, text)
		}
		if !sameTree(d.Root, d3.Root) {
			t.Fatalf("rows changed the tree:\n%s", text)
		}
	})
}

func sameTree(a, b *Node) bool {
	if a.ID != b.ID || a.Kind != b.Kind || a.Bind != b.Bind || len(a.Children) != len(b.Children) {
		return false
	}
	if len(a.Props) != len(b.Props) || len(a.Actions) != len(b.Actions) {
		return false
	}
	for k := range a.Props {
		if a.Value(k) != b.Value(k) {
			return false
		}
	}
	for k, v := range a.Actions {
		if b.Actions[k] != v {
			return false
		}
	}
	for i := range a.Children {
		if !sameTree(a.Children[i], b.Children[i]) {
			return false
		}
	}
	return true
}

func reverse[T any](s []T) []T {
	out := make([]T, len(s))
	for i, x := range s {
		out[len(s)-1-i] = x
	}
	return out
}

func TestSet(t *testing.T) {
	d, err := Parse(bar)
	if err != nil {
		t.Fatal(err)
	}
	c := d.Root.Find("clock")
	for _, s := range [][2]string{{"color", "#fff"}, {"color:hover", "#000"}, {"bind", "signal(workspace)"}, {"on-click", `"x y"`}, {"weight", ""}} {
		if err := c.Set(s[0], s[1]); err != nil {
			t.Fatalf("Set(%q, %q): %v", s[0], s[1], err)
		}
	}
	if c.Value("color") != "#fff" || c.Value("color:hover") != "#000" || c.Bind != "signal(workspace)" || c.Actions["click"] != "x y" || c.Value("weight") != "" {
		t.Fatalf("after Set: %+v", c)
	}
	for _, s := range [][2]string{{"color", "red"}, {"colour", "#fff"}, {"color:wobble", "#fff"}, {"bind:hover", "signal(clock)"}, {"height", "1px 2px"}} {
		if err := c.Set(s[0], s[1]); err == nil {
			t.Errorf("Set(%q, %q) accepted", s[0], s[1])
		}
	}
	if _, err := Parse(Format(d)); err != nil {
		t.Fatal(err)
	}
}
