package template

import (
	"strings"
	"testing"
)

const page = `<StackPanel xmlns="http://schemas.microsoft.com/winfx/2006/xaml/presentation" xmlns:x="http://schemas.microsoft.com/winfx/2006/xaml" x:Name="root">
  <TextBlock x:Name="title" Text="{{.Title}}" ToolTip="see {{.Title}}"/>
  <TextBlock x:Name="body">{{.Body}}</TextBlock>
  <ItemsControl x:Name="list">{{range .Items}}<TextBlock Text="{{.}}"/>{{end}}</ItemsControl>
</StackPanel>`

type data struct {
	Title, Body string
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

// Data can't change the document's structure: quotes, tags and markup
// extensions come out as text.
func TestEscaping(t *testing.T) {
	out := render(t, data{Title: `{Binding Evil}" Foo="x`, Body: "<Button/>&", Items: []string{"a'b"}})
	for _, want := range []string{
		`Text="{}{Binding Evil}&quot; Foo=&quot;x"`,
		`ToolTip="see {Binding Evil}&quot; Foo=&quot;x"`,
		`>&lt;Button/&gt;&amp;<`,
		`Text="a&apos;b"`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %s in\n%s", want, out)
		}
	}
	root, err := ParseDoc(out)
	if err != nil {
		t.Fatal(err)
	}
	if v, _ := root.Find("title").Prop("Text"); v != `{}{Binding Evil}" Foo="x` {
		t.Errorf("title Text = %q", v)
	}
}

func TestTrustedXAML(t *testing.T) {
	var b strings.Builder
	Must(New("t").Parse(`<Grid>{{.}}</Grid>`)).Execute(&b, XAML(`<Button/>`))
	if b.String() != `<Grid><Button/></Grid>` {
		t.Fatal(b.String())
	}
	b.Reset()
	Must(New("t").Parse(`<Grid Tag="{{.}}"/>`)).Execute(&b, XAML(`<x>`))
	if b.String() != `<Grid Tag="&lt;x&gt;"/>` {
		t.Fatal("XAML in an attribute must still be escaped: " + b.String())
	}
}

func TestBadContexts(t *testing.T) {
	for name, src := range map[string]string{
		"tag":      `<Grid {{.}}="x"/>`,
		"tagname":  `<{{.}}/>`,
		"comment":  `<!-- {{.}} -->`,
		"unclosed": `<Grid Tag="{{.}}`,
		"branches": `{{if .}}<Grid Tag="{{end}}`,
	} {
		var b strings.Builder
		if err := Must(New(name).Parse(src)).Execute(&b, "v"); err == nil {
			t.Errorf("%s: no error, got %s", name, b.String())
		}
	}
}

// After an Execute the set is fixed, as in html/template.
func TestNoParseAfterExecute(t *testing.T) {
	tm := Must(New("t").Parse(`<A/>`))
	tm.Execute(new(strings.Builder), nil)
	if _, err := tm.Parse(`<B/>`); err == nil {
		t.Fatal("Parse after Execute succeeded")
	}
	if _, err := tm.Clone(); err == nil {
		t.Fatal("Clone after Execute succeeded")
	}
}

func TestDocDiff(t *testing.T) {
	a := render(t, data{Title: "Focus", Body: "off", Items: []string{"x.com"}})
	b := render(t, data{Title: "Focus", Body: "on", Items: []string{"x.com", "y.com"}})
	ta, err := ParseDoc(a)
	if err != nil {
		t.Fatal(err)
	}
	tb, _ := ParseDoc(b)
	if got := strings.Join(ta.IDs(), ","); got != "root,title,body,list" {
		t.Fatalf("ids %s", got)
	}
	ps, full := diff(ta, tb, b)
	if full || len(ps) != 2 || ps[0].ID != "body" || ps[0].Value != "on" || ps[1].Op != "replace" || ps[1].ID != "list" ||
		!strings.HasPrefix(ps[1].Markup, `<ItemsControl x:Name="list">`) || !strings.HasSuffix(ps[1].Markup, `</ItemsControl>`) {
		t.Fatalf("%v %+v", full, ps)
	}
}
