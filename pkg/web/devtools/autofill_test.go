package devtools

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestAutofill(t *testing.T) {
	b := newTab(t, site(t, map[string]string{"/": `<!doctype html><title>One</title>
<form id=said><input id=a autocomplete=given-name><input id=b autocomplete="family-name"><input id=c autocomplete=postal-code value=1>
<input id=d autocomplete=email style="display:none"><select id=e autocomplete=country><option value="">-<option value=DE>Germany<option value=US>USA</select>
<input id=f autocomplete=tel-area-code><textarea id=g autocomplete=street-address></textarea></form>
<form id=guessed><label>Full name <input id=h></label><input id=i name=email><input id=j placeholder="Zip code"><input id=k name=user_name><input id=l name=address1></form>
<form><input id=m name=email></form>
<form id=card><input id=n autocomplete=cc-number><input id=o autocomplete=cc-exp placeholder=MM/YY><select id=p autocomplete=cc-exp-month><option value=1>1<option value=7>7</select><input id=q name=cvc></form>
<script>const said = []; for (const e of ["input", "change"]) addEventListener(e, (x) => { if (x.isTrusted) said.push(e + x.target.id); });
const values = (f) => [...document.getElementById(f).elements].map((e) => e.value).join("|");</script>`})+"/")
	c := newTalker(t, b)
	c.ask("Autofill.enable", "{}")
	id := func(name string) int { return c.s.Nodes().Backend(b.page.Doc.ByID(name)) }
	const address = `{"fields":[{"name":"ADDRESS_HOME_COUNTRY","value":"US"},{"name":"NAME_FULL","value":"Jon Stewart Doe"},{"name":"ADDRESS_HOME_LINE1","value":"1600 Fake Street"},
{"name":"ADDRESS_HOME_LINE2","value":"Apartment 1"},{"name":"ADDRESS_HOME_ZIP","value":"94043"},{"name":"ADDRESS_HOME_CITY","value":"Mountain View"},
{"name":"EMAIL_ADDRESS","value":"test@example.us"},{"name":"PHONE_HOME_WHOLE_NUMBER","value":"+16019521325"}]}`
	const card = `{"number":"4111111111111111","name":"Jon Doe","expiryMonth":"07","expiryYear":"2030","cvc":"123"}`
	c.eval("0")
	if got := c.ask("Autofill.setAddresses", `{"addresses":[`+address+`]}`); got != "{}" {
		t.Error(got)
	}
	for params, want := range map[string]string{
		`{"fieldId":99999,"address":` + address + `}`:                                                 "Field not found",
		fmt.Sprintf(`{"fieldId":%d}`, id("a")):                                                        "Either card or address",
		fmt.Sprintf(`{"fieldId":%d,"card":%s,"address":%s}`, id("a"), card, address):                  "cannot both",
		fmt.Sprintf(`{"fieldId":%d,"address":{"fields":[{"name":"PASSWORD","value":"x"}]}}`, id("a")): "Unsupported field type: PASSWORD",
	} {
		if got := c.ask("Autofill.trigger", params); !strings.Contains(got, want) {
			t.Errorf("%s: %s", params, got)
		}
	}
	c.events = nil
	for _, f := range []struct{ form, at, with, want string }{
		{"said", "a", `"address":` + address, "||1||US|601|1600 Fake Street\nApartment 1"},
		{"guessed", "h", `"address":` + address, "Jon Stewart Doe|test@example.us|94043||1600 Fake Street"},
		{"card", "n", `"card":` + card, "4111111111111111|07/30|1|"},
	} {
		if got := c.ask("Autofill.trigger", fmt.Sprintf(`{"fieldId":%d,%s}`, id(f.at), f.with)); got != "{}" {
			t.Error(got)
		}
		if got := c.eval("values('" + f.form + "')"); got != f.want {
			t.Errorf("%s: %q, want %q", f.form, got, f.want)
		}
	}
	if got := c.eval("said.slice(0, 6).join()"); got != "inpute,changee,inputf,changef,inputg,changeg" {
		t.Error(got)
	}
	all := strings.Join(c.events, "\n")
	for _, want := range []string{`"autofillType":"First name"`, `"fillingStrategy":"autocompleteAttribute"`, `"fillingStrategy":"autofillInferred"`,
		`"htmlType":"select-one"`, `{"name":"ADDRESS_HOME_COUNTRY","value":"United States"}`} {
		if !strings.Contains(all, want) {
			t.Errorf("no %s in the events", want)
		}
	}
	if n := strings.Count(all, "Autofill.addressFormFilled"); n != 2 {
		t.Errorf("%d events", n)
	}
}

// TestAutofillList: with the panel's test addresses, a click on a field for an address
// opens a list of them.
func TestAutofillList(t *testing.T) {
	o := newOwn(t, site(t, map[string]string{"/": `<!doctype html><style>input { display: block; margin: 0; height: 20px; border: 0; padding: 0 } body { margin: 0 }</style>
<form><input id=a autocomplete=name><input id=b autocomplete=postal-code><input id=c autocomplete=cc-number></form>`})+"/")
	o.do("Autofill.enable", "")
	click := func(y int) {
		for _, kind := range []string{"mousePressed", "mouseReleased"} {
			o.do("Input.dispatchMouseEvent", fmt.Sprintf(`{"type":%q,"x":20,"y":%d,"button":"left","clickCount":1}`, kind, y))
		}
		o.b.tick()
	}
	key := func(name string) {
		o.do("Input.dispatchKeyEvent", fmt.Sprintf(`{"type":"keyDown","key":%q,"code":%q}`, name, name))
		o.do("Input.dispatchKeyEvent", fmt.Sprintf(`{"type":"keyUp","key":%q,"code":%q}`, name, name))
	}
	set := `{"addresses":[` + fillUS + `,` + fillDE + `,` + fillBR + `]}`
	click(10)
	if o.b.page.MenuOpen() {
		t.Error("a list without test addresses")
	}
	o.do("Autofill.setAddresses", set)
	click(50)
	if o.b.page.MenuOpen() {
		t.Error("a list at a field for a card")
	}
	click(10)
	if !o.b.page.MenuOpen() {
		t.Fatal("no list")
	}
	time.Sleep(600 * time.Millisecond) // a click on its way doesn't count
	key("ArrowDown")
	key("ArrowDown")
	o.take()
	o.do("Input.dispatchKeyEvent", `{"type":"keyDown","key":"Enter","code":"Enter","text":"\r"}`)
	if got := o.value("a.value + '|' + b.value + '|' + c.value"); got != "João Souza Silva|30260-080|" {
		t.Error(got)
	}
	o.do("Autofill.setAddresses", `{"addresses":[]}`)
	click(30)
	if o.b.page.MenuOpen() {
		t.Error("a list after the addresses were taken back")
	}
}
