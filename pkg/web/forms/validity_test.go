package forms

import (
	"testing"

	"godeep/pkg/web/dom"
)

func TestMessages(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{`<input>`, ""},
		{`<input required>`, "Please fill out this field."},
		{`<input required readonly>`, "-"},
		{`<input required disabled>`, "-"},
		{`<input type=hidden required>`, "-"},
		{`<input type=checkbox required>`, "Please check this box if you want to proceed."},
		{`<input type=checkbox required checked>`, ""},
		{`<input type=radio name=r required><input type=radio name=r>`, "Please select one of these options."},
		{`<input type=radio name=r required><input type=radio name=r checked>`, ""},
		{`<select required><option value="">Pick<option>a</select>`, "Please select an item in the list."},
		{`<select required><option value="">Pick<option selected>a</select>`, ""},
		{`<textarea required></textarea>`, "Please fill out this field."},
		{`<textarea required>x</textarea>`, ""},
		{`<input type=email value=joe>`, "Please include an '@' in the email address. 'joe' is missing an '@'."},
		{`<input type=email value="joe@">`, "Please enter a part following '@'. 'joe@' is incomplete."},
		{`<input type=email value="@x.org">`, "Please enter a part followed by '@'. '@x.org' is incomplete."},
		{`<input type=email value="a b@x.org">`, "A part followed by '@' should not contain the symbol ' '."},
		{`<input type=email value="a@x,org">`, "A part following '@' should not contain the symbol ','."},
		{`<input type=email value="a@x..org">`, "'.' is used at a wrong position in 'x..org'."},
		{`<input type=email value="a.b+c@x.org">`, ""},
		{`<input type=email multiple value="a@x.org, b@x.org">`, ""},
		{`<input type=url value="x.org">`, "Please enter a URL."},
		{`<input type=url value="https://x.org/a">`, ""},
		{`<input pattern="[a-z]{3}" value=ab>`, "Please match the requested format."},
		{`<input pattern="[a-z]{3}" value=abc>`, ""},
		{`<input pattern="(" value=abc>`, ""},
		{`<input type=number min=3 value=2>`, "Value must be greater than or equal to 3."},
		{`<input type=number max=9.5 value=12>`, "Value must be less than or equal to 9.5."},
		{`<input type=number min=0 value=1.5>`, "Please enter a valid value. The two nearest valid values are 1 and 2."},
		{`<input type=number min=0 step=5 max=12 value=11>`, "Please enter a valid value. The nearest valid value is 10."},
		{`<input type=number step=0.1 value=0.3>`, ""},
		{`<input type=number step=any value=0.33>`, ""},
		{`<input type=date min=2026-01-02 value=2026-01-01>`, "Value must be 01/02/2026 or later."},
		{`<fieldset disabled><input required></fieldset>`, "-"},
		{`<button type=button></button>`, "-"},
	} {
		doc, err := dom.ParseString("<body><form>" + c.in + "</form>")
		if err != nil {
			t.Fatal(err)
		}
		var n *dom.Node
		doc.Walk(func(e *dom.Node) {
			if n == nil && isControl(e) {
				n = e
			}
		})
		got := "-"
		if Checked(n) {
			got, _ = Message(n, Flaws(n))
		}
		if got != c.want {
			t.Errorf("%s: %q, want %q", c.in, got, c.want)
		}
		if l := Controls(Form(n)); (len(l) > 0) != Checked(n) {
			t.Errorf("%s: %d controls", c.in, len(l))
		}
	}
	// Lengths only count for what a person has typed.
	doc, _ := dom.ParseString(`<input id=n minlength=3 value=ab>`)
	n := doc.ByID("n")
	if Flaws(n) != 0 {
		t.Error("a short value that the page has set is refused")
	}
	n.State |= dom.Typed
	if got, _ := Message(n, Flaws(n)); got != "Please lengthen this text to 3 characters or more (you are currently using 2 characters)." {
		t.Error(got)
	}
}
