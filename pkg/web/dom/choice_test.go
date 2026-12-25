package dom

import (
	"strings"
	"testing"
)

func parsed(t *testing.T, markup string) *Node {
	t.Helper()
	doc, err := ParseString(markup)
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

// chosenOf is the texts of the options of a select that are chosen.
func chosenOf(sel *Node) string {
	var l []string
	for _, o := range sel.Options() {
		if o.HasAttr("selected") {
			l = append(l, OptionText(o))
		}
	}
	return strings.Join(l, " ")
}

func option(text string) *Node {
	o := &Node{Type: TypeElement, Tag: "option"}
	_ = o.InsertBefore(&Node{Type: TypeText, Text: text}, nil)
	return o
}

func TestChosenOfMarkup(t *testing.T) {
	for _, c := range []struct{ attrs, options, want string }{
		{"", "<option>a<option>b", "a"},
		{"", "<option disabled>a<option>b", "b"},
		{"", "<optgroup disabled><option>a</optgroup><option>b", "b"},
		{"", "<option disabled>a", ""},
		{"", "<option selected>a<option selected>b<option>c", "b"},
		{"size=2", "<option>a<option>b", ""},
		{"size=1", "<option>a<option>b", "a"},
		{"multiple", "<option selected>a<option selected>b<option>c", "a b"},
		{"multiple", "<option>a", ""},
	} {
		sel := parsed(t, "<select id=s "+c.attrs+">"+c.options+"</select>").ByID("s")
		if got := chosenOf(sel); got != c.want {
			t.Errorf("select %s with %s: %q is chosen, want %q", c.attrs, c.options, got, c.want)
		}
	}
}

func TestChosenAfterChanges(t *testing.T) {
	doc := parsed(t, "<select id=s><option id=a>a<option id=b>b<option id=c>c</select>")
	sel, a, b, c := doc.ByID("s"), doc.ByID("a"), doc.ByID("b"), doc.ByID("c")
	is := func(what, want string) {
		t.Helper()
		if got := chosenOf(sel); got != want {
			t.Errorf("%s: %q is chosen, want %q", what, got, want)
		}
	}
	b.SetSelected(true)
	is("b chosen", "b")
	b.SetSelected(false)
	is("b let go", "a")
	sel.Choose(c)
	is("c chosen", "c")
	c.Remove()
	is("c removed", "a")
	sel.Choose(nil)
	is("none chosen", "")
	b.Remove()
	is("b removed", "a")
	d := option("d")
	_ = sel.InsertBefore(d, a)
	is("d inserted", "a")
	e := option("e")
	e.SetAttr("selected", "")
	_ = sel.InsertBefore(e, a)
	is("e inserted, selected", "e")
	sel.Choose(a)
	sel.ResetOptions()
	is("reset", "e")
	sel.Give("multiple", "", true)
	a.Pick(true)
	is("a too", "e a")
	sel.Give("multiple", "", false)
	is("one again", "e")
}

func TestRadioGroups(t *testing.T) {
	doc := parsed(t, `<form id=f><input type=radio name=r id=a checked><input type=radio name=r id=b></form>
<input type=radio name=r id=c checked><input type=radio name=R id=d checked><input type=radio id=e checked><input type=radio id=g checked>`)
	on := func(what, want string) {
		t.Helper()
		got := ""
		for _, id := range strings.Split("abcdeg", "") {
			if doc.ByID(id).HasAttr("checked") {
				got += id
			}
		}
		if got != want {
			t.Errorf("%s: %s are on, want %s", what, got, want)
		}
	}
	on("at first", "acdeg")
	doc.ByID("b").SetChecked(true)
	on("b on", "bcdeg")
	doc.ByID("c").Give("form", "f", true)
	on("c in the form", "cdeg")
	doc.ByID("d").Give("name", "r", true) // alone outside the form
	on("d renamed", "cdeg")
	doc.ByID("c").Give("form", "", false)
	on("c out of the form", "ceg")
}

func TestFormOfFields(t *testing.T) {
	doc := parsed(t, `<form id=f><input id=a><input id=b form=g><input id=c form=none><input id=d type=image></form><form id=g></form><input id=e form=f>`)
	for id, want := range map[string]string{"a": "f", "b": "g", "c": "", "d": "f", "e": "f"} {
		got := ""
		if f := doc.ByID(id).Form(); f != nil {
			got = f.Get("id")
		}
		if got != want {
			t.Errorf("%s belongs to %q, want %q", id, got, want)
		}
	}
	got := ""
	for _, n := range doc.ByID("f").Controls() {
		got += n.Get("id")
	}
	if got != "ae" {
		t.Errorf("the form lists %s, want ae", got)
	}
	// The parser gives the form to what it moves out of a table.
	doc = parsed(t, `<table><form id=f><tr><td><input id=a></table>`)
	a := doc.ByID("a")
	if f := a.Form(); f != doc.ByID("f") {
		t.Errorf("in a table the field belongs to %v", f)
	}
	a.Remove()
	if a.Form() != nil {
		t.Error("a removed field still has its form")
	}
}

func TestLabels(t *testing.T) {
	doc := parsed(t, `<label id=l for=a></label><label id=m><input id=a><input id=b></label><label id=n for=b><input id=c type=hidden></label>`)
	for id, want := range map[string]string{"a": "lm", "b": "n", "c": ""} {
		got := ""
		for _, l := range doc.ByID(id).Labels() {
			got += l.Get("id")
		}
		if got != want {
			t.Errorf("labels of %s: %q, want %q", id, got, want)
		}
	}
}

func TestOptionText(t *testing.T) {
	o := parsed(t, "<select><option id=o> a <!--x--> \n b<script>no</script> </select>").ByID("o")
	if got := OptionText(o); got != "a b" {
		t.Errorf("text %q", got)
	}
	if got := OptionValue(o); got != "a b" {
		t.Errorf("value %q", got)
	}
}
