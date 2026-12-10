package template

import (
	"strings"
	"testing"

	"godeep/pkg/uitree"
)

const page = `import QtQuick
import QtQuick.Controls

Column {
    objectName: "root"
    spacing: 8
    Label { objectName: "title"; text: {{.Title}}; color: "#{{.Color}}" }
    Label {
        objectName: "body"
        text: {{.Body}}
        visible: {{.Show}}
    }
    // the list
    Column {
        objectName: "list"
        {{range .Items}}Label { text: {{.}} }
        {{end}}
    }
    Button {
        objectName: "start"
        text: "Start"
        onClicked: godeep.input(objectName, "click", "")
        function f(a) {
            return a + 1
        }
    }
}
`

type data struct {
	Title, Body, Color string
	Show               bool
	Items              []string
}

func render(t *testing.T, d data) string {
	t.Helper()
	var b strings.Builder
	if err := Must(New("p").Parse(page)).Execute(&b, d); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// Data is always a value: a string with quotes, code or a newline can't
// end the literal it is in.
func TestEscaping(t *testing.T) {
	out := render(t, data{Title: `x"; Qt.quit(); "`, Body: "a\nb'c", Color: `f00"; evil()`, Show: true, Items: []string{"</x>"}})
	for _, want := range []string{
		`text: "x\"; Qt.quit(); \""`,
		`text: "a\nb\u0027c"`,
		`color: "#f00\"; evil()"`,
		`visible: true`,
		`Label { text: "\u003c/x\u003e" }`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %s in\n%s", want, out)
		}
	}
	if _, err := ParseDoc(out); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
}

func TestBadContexts(t *testing.T) {
	for name, src := range map[string]string{
		"comment":  `Item { // {{.}}` + "\n}",
		"block":    `Item { /* {{.}} */ }`,
		"backtick": "Item { text: `{{.}}` }",
		"open":     `Item { text: "{{.}}`,
	} {
		if err := Must(New(name).Parse(src)).Execute(new(strings.Builder), "v"); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

func TestTrustedQML(t *testing.T) {
	var b strings.Builder
	Must(New("t").Parse(`Item { width: {{.}} }`)).Execute(&b, QML("parent.width / 2"))
	if b.String() != `Item { width: parent.width / 2 }` {
		t.Fatal(b.String())
	}
}

func TestDoc(t *testing.T) {
	out := render(t, data{Title: "Focus", Body: "off", Color: "fff", Items: []string{"x.com"}})
	root, err := ParseDoc(out)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(root.IDs(), ","); got != "root,title,body,list,start" {
		t.Fatalf("ids %s\n%s", got, root)
	}
	start := root.Find("start")
	if v, _ := start.Prop("onClicked"); v != `godeep.input(objectName, "click", "")` {
		t.Fatalf("onClicked %q", v)
	}
	if len(start.Props) != 3 || !strings.HasPrefix(start.Props[2].Name, "function f") {
		t.Fatalf("start props %+v", start.Props)
	}
	b := render(t, data{Title: "Focus ON", Body: "off", Color: "fff", Items: []string{"x.com", "y.com"}})
	nb, _ := ParseDoc(b)
	ps, full := uitree.Diff(root, nb, b)
	if full || len(ps) != 2 || ps[0] != (uitree.Patch{Op: "set", ID: "title", Prop: "text", Value: `"Focus ON"`}) ||
		ps[1].Op != "replace" || ps[1].ID != "list" || !strings.HasPrefix(ps[1].Markup, "Column {") || !strings.HasSuffix(ps[1].Markup, "}") {
		t.Fatalf("%v %+v", full, ps)
	}
}
