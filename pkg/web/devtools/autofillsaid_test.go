package devtools

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

// fillPage shows one form at a time, and says what fields hold and which events they got.
const fillPage = `<!doctype html><title>Forms</title><body><script>
let heard = [], fields = [];
for (const e of ["keydown", "keypress", "keyup", "beforeinput", "input", "change", "focus", "blur", "focusin", "focusout", "select"])
	addEventListener(e, (x) => heard.push(e + (x.isTrusted ? "" : "(script)") + (x.inputType ? "(" + x.inputType + ")" : "") + " " + (x.target.id || x.target.nodeName)), true);
function show(html) {
	document.body.innerHTML = html;
	fields = [...document.querySelectorAll("input, select, textarea")];
	fields.forEach((f, i) => { f.id ||= f.name || "f" + i; });
	heard = [];
}
const held = () => fields.filter((f) => f.value !== (f.defaultValue ?? "")).map((f) => f.id + "=" + JSON.stringify(f.value) + (f.matches(":autofill") ? "" : " not :autofill")).join("\n   ");
</script>`

const (
	fillUS = `{"fields":[{"name":"ADDRESS_HOME_COUNTRY","value":"US"},{"name":"NAME_FULL","value":"Jon Stewart Doe"},{"name":"NAME_FIRST","value":"Jon"},{"name":"NAME_MIDDLE","value":"Stewart"},{"name":"NAME_LAST","value":"Doe"},{"name":"COMPANY_NAME","value":"Fake Company"},{"name":"ADDRESS_HOME_LINE1","value":"1600 Fake Street"},{"name":"ADDRESS_HOME_LINE2","value":"Apartment 1"},{"name":"ADDRESS_HOME_ZIP","value":"94043"},{"name":"ADDRESS_HOME_CITY","value":"Mountain View"},{"name":"ADDRESS_HOME_STATE","value":"CA"},{"name":"EMAIL_ADDRESS","value":"test@example.us"},{"name":"PHONE_HOME_WHOLE_NUMBER","value":"+16019521325"}]}`
	fillDE = `{"fields":[{"name":"ADDRESS_HOME_COUNTRY","value":"DE"},{"name":"NAME_FULL","value":"Gottfried Wilhelm Leibniz"},{"name":"ADDRESS_HOME_STREET_ADDRESS","value":"Erfundene Straße 33\nWohnung 1"},{"name":"ADDRESS_HOME_ZIP","value":"80732"},{"name":"ADDRESS_HOME_CITY","value":"München"},{"name":"EMAIL_ADDRESS","value":"test@beispiel.de"},{"name":"PHONE_HOME_WHOLE_NUMBER","value":"+4930303986300"}]}`
	fillBR = `{"fields":[{"name":"ADDRESS_HOME_COUNTRY","value":"BR"},{"name":"NAME_FULL","value":"João Souza Silva"},{"name":"NAME_FIRST","value":"João"},{"name":"NAME_LAST","value":"Souza Silva"},{"name":"NAME_LAST_FIRST","value":"Souza"},{"name":"NAME_LAST_SECOND","value":"Silva"},{"name":"COMPANY_NAME","value":"Empresa Falsa"},{"name":"ADDRESS_HOME_STREET_ADDRESS","value":"Rua Inexistente, 2000\nAndar 2, Apartamento 1"},{"name":"ADDRESS_HOME_STREET_LOCATION","value":"Rua Inexistente, 2000"},{"name":"ADDRESS_HOME_STREET_NAME","value":"Rua Inexistente"},{"name":"ADDRESS_HOME_HOUSE_NUMBER","value":"2000"},{"name":"ADDRESS_HOME_SUBPREMISE","value":"Andar 2, Apartamento 1"},{"name":"ADDRESS_HOME_DEPENDENT_LOCALITY","value":"Santa Efigênia"},{"name":"ADDRESS_HOME_ZIP","value":"30260-080"},{"name":"ADDRESS_HOME_CITY","value":"Belo Horizonte"},{"name":"ADDRESS_HOME_STATE","value":"MG"},{"name":"EMAIL_ADDRESS","value":"teste@exemplo.us"},{"name":"PHONE_HOME_WHOLE_NUMBER","value":"+553121286800"}]}`
	fillGB = `{"fields":[{"name":"ADDRESS_HOME_COUNTRY","value":"GB"},{"name":"NAME_FIRST","value":"Ann"},{"name":"NAME_LAST","value":"Lee"},{"name":"ADDRESS_HOME_LINE1","value":"1 Low Road"},{"name":"ADDRESS_HOME_CITY","value":"Leeds"},{"name":"ADDRESS_HOME_ZIP","value":"LS1 1AA"},{"name":"PHONE_HOME_WHOLE_NUMBER","value":"+441132220000"}]}`
	cardA  = `{"number":"4111111111111111","name":"Jon Stewart Doe","expiryMonth":"07","expiryYear":"2030","cvc":"123"}`
	cardB  = `{"number":"378282246310005","name":"Ann Lee","expiryMonth":"7","expiryYear":"2031","cvc":"1234"}`
)

// fillForms are the forms, each with what is filled in from its first field, or from #at.
type fillForm struct {
	name, html string
	with       []string
}

var fillForms = []fillForm{
	{"every value of autocomplete", func() string {
		var b strings.Builder
		b.WriteString("<form>")
		for _, s := range strings.Fields(`name honorific-prefix given-name additional-name additional-name-initial family-name honorific-suffix nickname username organization-title
organization street-address address-line1 address-line2 address-line3 address-level4 address-level3 address-level2 address-level1 country country-name postal-code
email tel tel-country-code tel-national tel-area-code tel-local tel-local-prefix tel-local-suffix tel-extension bday sex url one-time-code`) {
			fmt.Fprintf(&b, "<input id=%s autocomplete=%s>", s, s)
		}
		return b.String() + "</form>"
	}(), []string{fillUS, fillDE, fillBR, fillGB}},
	{"names of an American shop", `<form><input name=firstname><input name=lastname><input name=company><input name=address1><input name=address2><input name=city>
<select name=state><option value="">Choose<option value=CA>California<option value=NY>New York</select><input name=zip><select name=country><option>Canada<option>United States<option>Germany<option>Brazil</select>
<input name=phone type=tel><input name=email type=email></form>`, []string{fillUS, fillDE, fillGB}},
	{"labels", `<form><label>Full name <input></label><label for=b>Street address</label><input id=b><p>Apt, suite <input></p><table><tr><td>City<td><input><tr><td>State / Province<td><input><tr><td>Postal code<td><input></table>
<div><span>Country</span><input></div><dl><dt>Telephone<dd><input></dl><input placeholder="E-mail address"><input aria-label="Company name"></form>`, []string{fillUS, fillBR}},
	{"parts of names and numbers", `<form><input name=first_name><input name=middle_initial maxlength=1><input name=last_name><label>Phone</label><input name=phone1 maxlength=3><input name=phone2 maxlength=3><input name=phone3 maxlength=4><input name=ext>
<input name=house_number><input name=street><input name=zip5 maxlength=5><input name=zip4 maxlength=4></form>`, []string{fillUS, fillBR}},
	{"two fields", `<form><input name=email><input name=zip></form>`, []string{fillUS}},
	{"one field of mail", `<form><input name=email type=email></form>`, []string{fillUS}},
	{"two fields that say what they are", `<form><input autocomplete=postal-code><input autocomplete=country></form>`, []string{fillUS, fillDE}},
	{"fields in no form", `<input name=firstname><input name=lastname><input name=address><input name=city><input name=zipcode>`, []string{fillUS}},
	{"what may not be filled", `<form><input name=firstname value=Has><input name=lastname value=Has><input name=address1 style="display:none"><input name=address2 style="visibility:hidden"><input name=city readonly><input name=zip disabled>
<input name=email placeholder=x style="opacity:0"><input name=phone style="position:absolute;left:-999px"><input name=company hidden><select name=country><option>Canada<option selected>Germany<option>United States</select><input name=state type=password></form>`, []string{fillUS}},
	{"off", `<form autocomplete=off><input name=firstname autocomplete=off><input name=lastname><input name=address1 autocomplete=nope><input name=city autocomplete=off><input name=zip autocomplete="section-a shipping postal-code"><input name=email autocomplete="billing home email"></form>`, []string{fillUS}},
	{"lists to choose from", `<form><input autocomplete=name><select autocomplete=country id=codes><option value="">-<option value=us>U.S.<option value=de>Germania<option value=br>x</select><select autocomplete=country id=names><option value=1>United States of America<option value=2>Deutschland<option value=3>Brasil</select>
<select autocomplete=address-level1 id=states><option value=1>california<option value=2>Minas Gerais</select><select autocomplete=address-level1 id=short><option>AK<option>CA<option>MG</select><select autocomplete=tel-country-code><option value=1>USA (+1)<option value=49>Germany (+49)<option value=55>Brazil (+55)</select>
<select autocomplete=address-level2 id=towns><option>Leeds<option>Mountain View</select></form>`, []string{fillUS, fillDE, fillBR}},
	{"short fields", `<form><input autocomplete=name maxlength=5><input autocomplete=tel maxlength=10><input autocomplete=tel-national maxlength=8 id=n><input autocomplete=address-level1 maxlength=2 id=s><input autocomplete=country maxlength=2><input autocomplete=postal-code maxlength=3><input autocomplete=tel placeholder="+1 (___) ___-____" id=p></form>`, []string{fillUS, fillDE}},
	{"to and from", `<form><input autocomplete="shipping name" id=sn><input autocomplete="shipping street-address" id=ss><input autocomplete="shipping postal-code" id=sz><input autocomplete="billing name" id=bn><input autocomplete="billing street-address" id=bs><input autocomplete="billing postal-code" id=bz></form>`, []string{fillUS}},
	{"twice the same", `<form><input name=firstname id=a><input name=lastname id=b><input name=address1 id=c><input name=city id=d><input name=zip id=e><input name=firstname id=f><input name=lastname id=g><input name=address1 id=h><input name=city id=i><input name=zip id=j></form>`, []string{fillUS}},
	{"German names", `<form><label>Vorname <input></label><label>Nachname <input></label><label>Straße und Hausnummer <input></label><label>PLZ <input></label><label>Ort <input></label><label>Land <input></label><label>Telefon <input></label></form>`, []string{fillDE}},
	{"a sign-in", `<form><input name=username><input name=password type=password></form>`, []string{fillUS}},
	{"a sign-up", `<form><input name=username><input name=name><input name=email><input name=password type=password><input name=confirm type=password></form>`, []string{fillUS}},
	{"text in many lines", `<form><textarea name=address></textarea><input name=name><input name=city><input name=zip><textarea name=message></textarea></form>`, []string{fillUS, fillDE}},
	{"a card that says all", `<form><input autocomplete=cc-name><input autocomplete=cc-given-name><input autocomplete=cc-family-name><input autocomplete=cc-number><input autocomplete=cc-exp><input autocomplete=cc-exp-month><input autocomplete=cc-exp-year><input autocomplete=cc-csc><input autocomplete=cc-type></form>`, []string{cardA, cardB}},
	{"a card by names", `<form><input name=cardname><input name=cardnumber><input name=expdate placeholder=MM/YY><input name=cvv></form>`, []string{cardA, cardB}},
	{"a card by labels", `<form><label>Name on card <input></label><label>Card number <input></label><label>Expiration month <select><option value="">Month<option value=6>June<option value=7>July</select></label><label>Expiration year <select><option>29<option>30<option>31</select></label><label>Security code <input></label></form>`, []string{cardA, cardB}},
	{"dates of cards", `<form><input autocomplete=cc-number><input autocomplete=cc-exp maxlength=4 id=four><input autocomplete=cc-exp maxlength=5 id=five><input autocomplete=cc-exp maxlength=6 id=six><input autocomplete=cc-exp maxlength=7 id=seven><input autocomplete=cc-exp placeholder="MM / YYYY" id=long><input autocomplete=cc-exp placeholder="MM-YY" id=dash><input autocomplete=cc-exp type=month id=m>
<input autocomplete=cc-exp-year maxlength=2 id=y2><input autocomplete=cc-exp-year placeholder=YY id=yy><input autocomplete=cc-exp-month placeholder=M id=mm></form>`, []string{cardA, cardB}},
	{"a month without its year", `<form><input autocomplete=cc-number><input autocomplete=cc-exp><select autocomplete=cc-exp-month><option value=1>1<option value=7>7</select><input name=cvc></form>`, []string{cardA}},
	{"a month and its year apart", `<form><input autocomplete=cc-number><select autocomplete=cc-exp-month><option value=1>1<option value=7>7</select><input autocomplete=cc-csc><input autocomplete=cc-exp-year></form>`, []string{cardA}},
	{"a month after its year", `<form><input name=cardnumber><input name=expyear><input name=expmonth><input name=cvc></form>`, []string{cardA}},
	{"a number in four parts", `<form><label>Card number</label><input name=cc1 maxlength=4><input name=cc2 maxlength=4><input name=cc3 maxlength=4><input name=cc4 maxlength=4><input name=exp placeholder=MM/YY><input name=cvc maxlength=3></form>`, []string{cardA}},
	{"a card with an address", `<form><input name=cardnumber><input name=cardname><input name=expiry><input name=cvc><input name=address1><input name=city><input name=zip></form>`, []string{cardA, fillUS}},
}

// oneField is a form with one field of a kind, and others in a section of their own.
func oneField(kind string, form string) string {
	return fmt.Sprintf(`<form>`+form+`<p>x<input autocomplete="section-x name"><input autocomplete="section-x email"></form>`, kind)
}

// TestAutofillSaid: what forms get from Autofill.trigger, which events their fields hear
// and what the tools hear, recorded from Chromium 162.
func TestAutofillSaid(t *testing.T) {
	address := site(t, map[string]string{"/": fillPage}) + "/"
	numbers := regexp.MustCompile(`"(fieldId|frameId)":("[^"]*"|\d+)`)
	ask := func(c asker) string {
		var l []string
		text := func(expression string) string {
			q, _ := json.Marshal(expression)
			answer := c.do("Runtime.evaluate", fmt.Sprintf(`{"expression":%s,"returnByValue":true}`, q))
			var v struct {
				Result struct{ Result struct{ Value string } }
			}
			if err := json.Unmarshal([]byte(answer[len(answer)-1]), &v); err != nil {
				t.Fatal(err)
			}
			return v.Result.Result.Value
		}
		c.do("Autofill.enable", "")
		all := slices.Clone(fillForms)
		for _, kind := range strings.Fields(`name honorific-prefix given-name additional-name family-name nickname username organization-title organization street-address address-line1 address-line2 address-line3
address-level3 address-level2 address-level1 country country-name postal-code email tel tel-country-code tel-national tel-area-code tel-local tel-local-prefix tel-local-suffix`) {
			all = append(all, fillForm{"only " + kind, oneField(kind, `<input autocomplete=%s>`), []string{fillUS, fillDE, fillBR, fillGB}})
		}
		all = append(all, fillForm{"a street in many lines", oneField("street-address", `<textarea autocomplete=%s></textarea>`), []string{fillUS, fillBR}},
			fillForm{"a telephone number in parts", `<form><input autocomplete=tel-country-code><input autocomplete=tel-area-code><input autocomplete=tel-local-prefix><input autocomplete=tel-local-suffix></form>`, []string{fillUS, fillDE, fillBR, fillGB}},
			fillForm{"a country code to choose", `<form><select autocomplete=tel-country-code><option value="">-<option value=1>USA (+1)<option value=49>Germany (+49)<option value=55>Brazil (+55)<option>+44</select><input autocomplete=tel-national></form>`, []string{fillUS, fillDE, fillBR, fillGB}})
		for _, f := range all {
			for _, with := range f.with {
				kind, who := "address", with[strings.Index(with, `"value":"`)+9:][:2]
				if strings.HasPrefix(with, `{"number`) {
					kind, who = "card", with[11:15]
				}
				l = append(l, "== "+f.name+", "+who)
				q, _ := json.Marshal(f.html)
				text("show(" + string(q) + "); ''")
				var node struct {
					Result struct {
						Result struct{ ObjectID string }
						Node   struct{ BackendNodeID int }
					}
				}
				got := c.do("Runtime.evaluate", `{"expression":"fields[0]"}`)
				_ = json.Unmarshal([]byte(got[len(got)-1]), &node)
				got = c.do("DOM.describeNode", fmt.Sprintf(`{"objectId":%q}`, node.Result.Result.ObjectID))
				_ = json.Unmarshal([]byte(got[len(got)-1]), &node)
				for range 50 { // Chromium looks for forms a little later
					got = c.do("Autofill.trigger", fmt.Sprintf(`{"fieldId":%d,%q:%s}`, node.Result.Node.BackendNodeID, kind, with))
					if _, ok := c.(*own); ok || !strings.Contains(got[len(got)-1], "Field not found") {
						break
					}
					time.Sleep(100 * time.Millisecond)
				}
				_, answer, _ := strings.Cut(got[len(got)-1], ",")
				held := text("held()")
				got = append(got, c.do("Runtime.evaluate", `{"expression":"0"}`)...)
				l = append(l, answer, "   "+held)
				for _, m := range got {
					if _, after, ok := strings.Cut(m, `"method":"Autofill.`); ok {
						var e struct {
							Params struct {
								FilledFields []json.RawMessage
								AddressUI    struct {
									AddressFields []struct {
										Fields []struct{ Name, Value string }
									}
								}
							}
						}
						if err := json.Unmarshal([]byte(`{"method":"`+after), &e); err != nil {
							t.Fatal(err)
						}
						for _, one := range e.Params.FilledFields {
							var v map[string]any
							_ = json.Unmarshal(one, &v)
							b, _ := json.Marshal(v)
							l = append(l, "field "+numbers.ReplaceAllString(string(b), `"$1":"some"`))
						}
						for _, line := range e.Params.AddressUI.AddressFields {
							l = append(l, fmt.Sprint("line ", line.Fields))
						}
					}
				}
				l = append(l, "heard "+text("heard.join(', ')"), "")
			}
		}
		return strings.Join(l, "\n") + "\n"
	}
	file := filepath.Join("testdata", "autofill.txt")
	if chromium := os.Getenv("DEVTOOLS_CHROMIUM"); chromium != "" {
		if err := os.WriteFile(file, []byte(ask(newChromium(t, chromium, address))), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Split(strings.ReplaceAll(string(b), "\r\n", "\n"), "== ")
	got := strings.Split(ask(newOwn(t, address)), "== ")
	if len(want) != len(got) {
		t.Fatalf("%d forms, recorded %d", len(got), len(want))
	}
	for i := range got {
		if got[i] == want[i] {
			continue
		}
		name, _, _ := strings.Cut(want[i], "\n")
		var b strings.Builder
		is, said := strings.Split(got[i], "\n"), strings.Split(want[i], "\n")
		for n := range max(len(is), len(said)) {
			if a, b2 := append(is, make([]string, len(said))...)[n], append(said, make([]string, len(is))...)[n]; a != b2 {
				fmt.Fprintf(&b, "got  %s\nwant %s\n", a, b2)
			}
		}
		t.Errorf("%s\n%s", name, b.String())
	}
}

// TestAutofillFrames: forms with parts in frames, from Chromium 162: which values come to
// which frame, by the frame that has the field asked for.
func TestAutofillFrames(t *testing.T) {
	address := site(t, map[string]string{
		"/":     `<!doctype html><form><input autocomplete=name><iframe src=/in></iframe><input autocomplete=email></form><form><input autocomplete=name></form><iframe src=/in></iframe>`,
		"/in":   `<!doctype html><form><input autocomplete=street-address><input autocomplete=cc-number></form><form><input autocomplete=address-level2></form><input autocomplete=cc-exp><iframe src=/deep></iframe>`,
		"/deep": `<!doctype html><input autocomplete=postal-code><input autocomplete=cc-csc>`,
	}) + "/"
	// The windows of the frames, in order.
	const setup = `var all = [window, frames[0], frames[0].frames[0], frames[1], frames[1].frames[0]];
var held = () => all.map((w) => [...w.document.querySelectorAll("input")].map((e) => e.value).join("|")).join("  ");
var clean = () => { for (const w of all) for (const e of w.document.querySelectorAll("input")) e.value = ""; }; ""`
	ask := func(c asker) (l []string) {
		answer := func(method, params string, to any) string {
			got := c.do(method, params)
			_ = json.Unmarshal([]byte(got[len(got)-1]), to)
			return got[len(got)-1]
		}
		text := func(expression string) string {
			var v struct {
				Result struct {
					Result struct{ Value, ObjectID string }
				}
			}
			q, _ := json.Marshal(expression)
			answer("Runtime.evaluate", fmt.Sprintf(`{"expression":%s}`, q), &v)
			return v.Result.Result.Value + v.Result.Result.ObjectID
		}
		text(setup)
		c.do("Autofill.enable", "")
		type tree struct {
			Frame       struct{ ID string }
			ChildFrames []tree
		}
		var of struct{ Result struct{ FrameTree tree } }
		answer("Page.getFrameTree", "", &of)
		root := of.Result.FrameTree
		ids := []string{root.Frame.ID, root.ChildFrames[0].Frame.ID, root.ChildFrames[0].ChildFrames[0].Frame.ID, root.ChildFrames[1].Frame.ID, root.ChildFrames[1].ChildFrames[0].Frame.ID}
		for _, with := range []string{`"address":` + fillUS, `"card":` + cardA} {
			for _, at := range [][3]int{{0, 0, 0}, {0, 2, 0}, {1, 0, 1}, {1, 1, 1}, {2, 0, 2}, {3, 0, 3}, {4, 1, 4}, {1, 0, 0}, {1, 0, 2}, {1, 0, -1}, {0, 0, -1}} {
				var node struct {
					Result struct{ Node struct{ BackendNodeID int } }
				}
				text("clean()")
				object := text(fmt.Sprintf(`all[%d].document.querySelectorAll("input")[%d]`, at[0], at[1]))
				answer("DOM.describeNode", fmt.Sprintf(`{"objectId":%q}`, object), &node)
				frame := ""
				if at[2] >= 0 {
					frame = fmt.Sprintf(`"frameId":%q,`, ids[at[2]])
				}
				var got []string
				said := ""
				for range 20 {
					got = c.do("Autofill.trigger", fmt.Sprintf(`{"fieldId":%d,%s%s}`, node.Result.Node.BackendNodeID, frame, with))
					said = "done"
					if _, message, ok := strings.Cut(got[len(got)-1], `"message":`); ok {
						said, _, _ = strings.Cut(message, "}")
					}
					if _, ok := c.(*own); ok || !strings.Contains(said, "Field not found") {
						break
					}
					time.Sleep(100 * time.Millisecond)
				}
				l = append(l, fmt.Sprintf("%.9s, field %d of frame %d, as frame %d: %s %s", with, at[1], at[0], at[2], said, text("held()")))
				for _, m := range append(got, c.do("Runtime.evaluate", `{"expression":"0"}`)...) {
					var e struct {
						Method string
						Params struct {
							FilledFields []struct{ FrameID, Value, AutofillType string }
						}
					}
					if _ = json.Unmarshal([]byte(m), &e); e.Method == "Autofill.addressFormFilled" {
						for _, f := range e.Params.FilledFields {
							l = append(l, fmt.Sprintf("   frame %d %s %q", slices.Index(ids, f.FrameID), f.AutofillType, f.Value))
						}
					}
				}
			}
		}
		return l
	}
	file := filepath.Join("testdata", "autofillframes.txt")
	if chromium := os.Getenv("DEVTOOLS_CHROMIUM"); chromium != "" {
		if err := os.WriteFile(file, []byte(strings.Join(ask(newChromium(t, chromium, address)), "\n")+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	o := newOwn(t, address)
	o.settle(300 * time.Millisecond)
	if got := strings.Join(ask(o), "\n") + "\n"; got != strings.ReplaceAll(string(want), "\r\n", "\n") {
		t.Errorf("got\n%s", got)
	}
}
