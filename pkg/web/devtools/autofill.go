package devtools

import (
	"regexp"
	"slices"
	"strings"

	"godeep/pkg/web/content"
	"godeep/pkg/web/dom"
)

// Autofill: filling forms with addresses and cards that the client gives (Chromium's
// chrome/browser/devtools/protocol/autofill_handler.cc). What a field is for comes
// from its autocomplete attribute, else from English words in its name, id and
// labels; Chromium knows more languages, and formats values for the country. The
// test addresses are kept, but the window doesn't offer them on a field yet, and
// forms aren't followed into frames.

func init() { Register("Autofill", newAutofill) }

type autofill struct {
	s         *Session
	on        bool
	addresses []address // to test forms with
}

type address []addressField

type addressField struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

type card struct{ Number, Name, ExpiryMonth, ExpiryYear, Cvc string }

func newAutofill(s *Session) Part {
	a := &autofill{s: s}
	return Part{Commands: Commands{
		"enable":       func(*Call) (any, error) { a.on = true; return nil, nil },
		"disable":      func(*Call) (any, error) { a.on = false; return nil, nil },
		"setAddresses": a.set,
		"trigger":      a.trigger,
	}}
}

func (a *autofill) set(c *Call) (any, error) {
	var in struct {
		Addresses []struct{ Fields address }
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	var l []address
	for _, d := range in.Addresses {
		for _, f := range d.Fields {
			if !isAddress(f.Name) {
				return nil, invalid("Invalid address fields")
			}
		}
		if d.Fields.get("ADDRESS_HOME_COUNTRY") != "DE" { // as Chromium does
			l = append(l, d.Fields)
		}
	}
	a.addresses = l
	return nil, nil
}

func isAddress(field string) bool {
	return slices.ContainsFunc([]string{"NAME_", "ADDRESS_HOME_", "PHONE_HOME_", "ALTERNATIVE_"}, func(s string) bool { return strings.HasPrefix(field, s) }) ||
		field == "COMPANY_NAME" || field == "EMAIL_ADDRESS"
}

func (a *autofill) trigger(c *Call) (any, error) {
	var in struct {
		FieldID int
		FrameID *string
		Card    *card
		Address *struct{ Fields address }
	}
	if err := c.Bind(&in); err != nil {
		return nil, err
	}
	p := c.Page
	switch {
	case p == nil:
		return nil, &Error{Code: serverError, Message: "No web contents in the target"}
	case in.FrameID != nil && *in.FrameID != a.s.FrameID():
		return nil, &Error{Code: serverError, Message: "Frame not found"}
	}
	field := a.s.Nodes().OfBackend(in.FieldID)
	switch {
	case field == nil || !fillable(field):
		return nil, &Error{Code: invalidRequest, Message: "Field not found"}
	case in.Card != nil && in.Address != nil:
		return nil, &Error{Code: invalidRequest, Message: "Card and address cannot both be provided"}
	case in.Card == nil && in.Address == nil:
		return nil, &Error{Code: invalidRequest, Message: "Either card or address must be provided"}
	}
	fieldsOf := formFields(p.Doc, field)
	if in.Card != nil {
		for _, f := range fieldsOf {
			p.Autofill(f.n, f.n == field, in.Card.get(f)...)
		}
		return nil, nil
	}
	for _, f := range in.Address.Fields {
		if !isAddress(f.Name) {
			return nil, &Error{Code: invalidRequest, Message: "Unsupported field type: " + f.Name}
		}
	}
	a.fill(p, fieldsOf, field, in.Address.Fields)
	return nil, nil
}

func (a *autofill) fill(p *content.Page, form []formField, asked *dom.Node, with address) {
	filled := []fields{}
	for _, f := range form {
		value := ""
		if isAddress(f.kind) {
			if l := with.values(f.kind); p.Autofill(f.n, f.n == asked, l...) {
				value = l[0]
			}
		}
		how := "autofillInferred"
		if f.said {
			how = "autocompleteAttribute"
		}
		filled = append(filled, fields{"htmlType": controlType(f.n), "id": f.n.Get("id"), "name": f.n.Get("name"), "value": value,
			"autofillType": kindTitle[f.kind], "fillingStrategy": how, "frameId": a.s.FrameID(), "fieldId": a.s.Nodes().Backend(f.n)})
	}
	if !a.on || !slices.ContainsFunc(filled, func(f fields) bool { return f["value"] != "" }) {
		return
	}
	lines := []fields{}
	for _, names := range [][]string{{"NAME_FULL"}, {"COMPANY_NAME"}, {"ADDRESS_HOME_STREET_ADDRESS"}, {"ADDRESS_HOME_CITY", "ADDRESS_HOME_STATE", "ADDRESS_HOME_ZIP"},
		{"ADDRESS_HOME_COUNTRY"}, {"PHONE_HOME_WHOLE_NUMBER", "EMAIL_ADDRESS"}} {
		line := address{}
		for _, name := range names {
			line = append(line, addressField{name, append(with.values(name), "")[0]})
		}
		lines = append(lines, fields{"fields": line})
	}
	a.s.Event("Autofill.addressFormFilled", fields{"filledFields": filled, "addressUi": fields{"addressFields": lines}})
}

func controlType(n *dom.Node) string {
	switch n.Tag {
	case "select":
		return "select-one"
	case "textarea":
		return "textarea"
	}
	switch t := strings.ToLower(n.Get("type")); t {
	case "email", "password", "search", "tel", "url", "number", "month", "date":
		return t
	}
	return "text"
}

// ---- what is in an address -------------------------------------------------

func (a address) get(name string) string {
	for _, f := range a {
		if f.Name == name {
			return strings.TrimSpace(f.Value)
		}
	}
	return ""
}

// values are what a field of that kind may get from a, the best first.
func (a address) values(kind string) []string {
	v := a.get(kind)
	name := strings.Fields(a.get("NAME_FULL"))
	street := strings.Split(a.get("ADDRESS_HOME_STREET_ADDRESS"), "\n")
	switch kind {
	case "ADDRESS_HOME_COUNTRY":
		code := strings.ToUpper(v)
		if title := countries[code]; title != "" {
			return []string{title, code}
		}
	case "NAME_FULL":
		if v == "" {
			v = join(" ", a.get("NAME_FIRST"), a.get("NAME_MIDDLE"), a.get("NAME_LAST"))
		}
	case "NAME_FIRST":
		if v == "" && len(name) > 1 {
			v = name[0]
		}
	case "NAME_MIDDLE":
		if v == "" && len(name) > 2 {
			v = strings.Join(name[1:len(name)-1], " ")
		}
	case "NAME_MIDDLE_INITIAL":
		if m := []rune(append(a.values("NAME_MIDDLE"), "")[0]); v == "" && len(m) > 0 {
			v = string(m[:1])
		}
	case "NAME_LAST":
		if v == "" && len(name) > 0 {
			v = name[len(name)-1]
		}
	case "ADDRESS_HOME_STREET_ADDRESS":
		if v == "" {
			v = join("\n", a.get("ADDRESS_HOME_LINE1"), a.get("ADDRESS_HOME_LINE2"), a.get("ADDRESS_HOME_LINE3"))
		}
	case "ADDRESS_HOME_LINE1", "ADDRESS_HOME_LINE2", "ADDRESS_HOME_LINE3":
		if i := int(kind[len(kind)-1] - '1'); v == "" && i < len(street) {
			v = street[i]
		}
	case "PHONE_HOME_COUNTRY_CODE", "PHONE_HOME_CITY_AND_NUMBER", "PHONE_HOME_CITY_CODE", "PHONE_HOME_NUMBER", "PHONE_HOME_NUMBER_PREFIX", "PHONE_HOME_NUMBER_SUFFIX":
		// The parts are those of numbers in North America; of others it is not known where they part.
		if n, ok := strings.CutPrefix(a.get("PHONE_HOME_WHOLE_NUMBER"), "+1"); v == "" && ok && len(n) == 10 {
			v = map[string]string{"PHONE_HOME_COUNTRY_CODE": "+1", "PHONE_HOME_CITY_AND_NUMBER": n, "PHONE_HOME_CITY_CODE": n[:3],
				"PHONE_HOME_NUMBER": n[3:], "PHONE_HOME_NUMBER_PREFIX": n[3:6], "PHONE_HOME_NUMBER_SUFFIX": n[6:]}[kind]
		}
	}
	if v == "" {
		return nil
	}
	return []string{v}
}

func join(with string, l ...string) string {
	return strings.Join(slices.DeleteFunc(l, func(s string) bool { return s == "" }), with)
}

// countries are those that the tools have addresses of, and some that forms often list.
var countries = map[string]string{"AU": "Australia", "BR": "Brazil", "CA": "Canada", "DE": "Germany", "ES": "Spain", "FR": "France", "GB": "United Kingdom",
	"IN": "India", "IT": "Italy", "JP": "Japan", "MX": "Mexico", "NL": "Netherlands", "US": "United States"}

func (c *card) get(f formField) []string {
	month, year := c.ExpiryMonth, c.ExpiryYear
	if len(month) == 1 {
		month = "0" + month
	}
	short := year[max(0, len(year)-2):]
	if f.n.Get("maxlength") == "2" {
		year = short
	}
	v := map[string]string{"CREDIT_CARD_NUMBER": c.Number, "CREDIT_CARD_NAME_FULL": c.Name, "CREDIT_CARD_VERIFICATION_CODE": c.Cvc,
		"CREDIT_CARD_EXP_MONTH": month, "CREDIT_CARD_EXP_4_DIGIT_YEAR": year, "CREDIT_CARD_EXP_DATE_4_DIGIT_YEAR": month + "/" + year}[f.kind]
	switch f.kind {
	case "CREDIT_CARD_EXP_DATE_4_DIGIT_YEAR":
		if m := f.n.Get("maxlength"); m == "5" || strings.HasSuffix(strings.ToLower(f.n.Get("placeholder")), "/yy") {
			v = month + "/" + short
		}
	case "CREDIT_CARD_EXP_MONTH":
		return []string{v, strings.TrimPrefix(v, "0")}
	case "CREDIT_CARD_EXP_4_DIGIT_YEAR":
		return []string{v, short}
	}
	return []string{v}
}

// ---- what a field is for ---------------------------------------------------

type formField struct {
	n    *dom.Node
	kind string // FieldType, or ""
	said bool   // by autocomplete
}

var saidKind = map[string]string{"name": "NAME_FULL", "honorific-prefix": "NAME_HONORIFIC_PREFIX", "given-name": "NAME_FIRST", "first-name": "NAME_FIRST",
	"additional-name": "NAME_MIDDLE", "family-name": "NAME_LAST", "organization": "COMPANY_NAME", "company": "COMPANY_NAME",
	"street-address": "ADDRESS_HOME_STREET_ADDRESS", "address": "ADDRESS_HOME_STREET_ADDRESS", "address-line1": "ADDRESS_HOME_LINE1", "address-line2": "ADDRESS_HOME_LINE2",
	"address-line3": "ADDRESS_HOME_LINE3", "address-level1": "ADDRESS_HOME_STATE", "region": "ADDRESS_HOME_STATE", "address-level2": "ADDRESS_HOME_CITY", "locality": "ADDRESS_HOME_CITY",
	"address-level3": "ADDRESS_HOME_DEPENDENT_LOCALITY", "country": "ADDRESS_HOME_COUNTRY", "country-name": "ADDRESS_HOME_COUNTRY", "postal-code": "ADDRESS_HOME_ZIP",
	"cc-name": "CREDIT_CARD_NAME_FULL", "cc-number": "CREDIT_CARD_NUMBER", "cc-exp": "CREDIT_CARD_EXP_DATE_4_DIGIT_YEAR", "cc-exp-month": "CREDIT_CARD_EXP_MONTH",
	"cc-exp-year": "CREDIT_CARD_EXP_4_DIGIT_YEAR", "cc-csc": "CREDIT_CARD_VERIFICATION_CODE", "email": "EMAIL_ADDRESS",
	"tel": "PHONE_HOME_WHOLE_NUMBER", "tel-country-code": "PHONE_HOME_COUNTRY_CODE", "tel-national": "PHONE_HOME_CITY_AND_NUMBER", "tel-area-code": "PHONE_HOME_CITY_CODE",
	"tel-local": "PHONE_HOME_NUMBER", "tel-local-prefix": "PHONE_HOME_NUMBER_PREFIX", "tel-local-suffix": "PHONE_HOME_NUMBER_SUFFIX", "tel-extension": "PHONE_HOME_EXTENSION"}

// kindTitle is what the panel calls each kind.
var kindTitle = map[string]string{"NAME_FULL": "Full name", "NAME_HONORIFIC_PREFIX": "Honorific prefix", "NAME_FIRST": "First name", "NAME_MIDDLE": "Middle name",
	"NAME_MIDDLE_INITIAL": "Middle name initial", "NAME_LAST": "Last name", "COMPANY_NAME": "Company name", "EMAIL_ADDRESS": "Email address",
	"ADDRESS_HOME_STREET_ADDRESS": "Street address", "ADDRESS_HOME_LINE1": "Address line 1", "ADDRESS_HOME_LINE2": "Address line 2", "ADDRESS_HOME_LINE3": "Address line 3",
	"ADDRESS_HOME_CITY": "City", "ADDRESS_HOME_STATE": "State", "ADDRESS_HOME_ZIP": "ZIP code", "ADDRESS_HOME_COUNTRY": "Country", "ADDRESS_HOME_DEPENDENT_LOCALITY": "Dependent locality",
	"PHONE_HOME_WHOLE_NUMBER": "Phone number", "PHONE_HOME_NUMBER": "Phone number", "PHONE_HOME_CITY_AND_NUMBER": "Phone number", "PHONE_HOME_COUNTRY_CODE": "Phone number country code",
	"PHONE_HOME_CITY_CODE": "Phone number city code", "PHONE_HOME_NUMBER_PREFIX": "Phone number prefix", "PHONE_HOME_NUMBER_SUFFIX": "Phone number suffix",
	"PHONE_HOME_EXTENSION": "Phone number extension", "CREDIT_CARD_NUMBER": "Credit card number", "CREDIT_CARD_NAME_FULL": "Credit card full name"}

// guesses are tried in this order.
var guesses = []struct {
	words *regexp.Regexp
	kind  string
}{
	{regexp.MustCompile(`e.?mail`), "EMAIL_ADDRESS"},
	{regexp.MustCompile(`phone|mobile|\btel\b`), "PHONE_HOME_WHOLE_NUMBER"},
	{regexp.MustCompile(`name.{0,4}on.{0,6}card|card.?(holder|owner)|\bcc.?name`), "CREDIT_CARD_NAME_FULL"},
	{regexp.MustCompile(`cvc|cvv|csc|security.?code|verification`), "CREDIT_CARD_VERIFICATION_CODE"},
	{regexp.MustCompile(`(card|cc).?(number|no\b|num)`), "CREDIT_CARD_NUMBER"},
	{regexp.MustCompile(`exp.{0,12}month|card.?month|^mm$`), "CREDIT_CARD_EXP_MONTH"},
	{regexp.MustCompile(`exp.{0,12}year|card.?year|^yy(yy)?$`), "CREDIT_CARD_EXP_4_DIGIT_YEAR"},
	{regexp.MustCompile(`expir|exp.?date`), "CREDIT_CARD_EXP_DATE_4_DIGIT_YEAR"},
	{regexp.MustCompile(`company|business|organi[sz]ation`), "COMPANY_NAME"},
	{regexp.MustCompile(`address.{0,2}line.?2|address.?2|addr2|\bsuite\b|\bapt\b|apartment|\bunit\b`), "ADDRESS_HOME_LINE2"},
	{regexp.MustCompile(`address.{0,2}line.?3|address.?3|addr3`), "ADDRESS_HOME_LINE3"},
	{regexp.MustCompile(`country`), "ADDRESS_HOME_COUNTRY"},
	{regexp.MustCompile(`\bzip|postal|post.?code`), "ADDRESS_HOME_ZIP"},
	{regexp.MustCompile(`city|town|suburb`), "ADDRESS_HOME_CITY"},
	{regexp.MustCompile(`\bstate|region|province|county`), "ADDRESS_HOME_STATE"},
	{regexp.MustCompile(`street|address|addr1`), "ADDRESS_HOME_LINE1"},
	{regexp.MustCompile(`user.?name|user.?id|nick`), ""},
	{regexp.MustCompile(`first.?name|fname|given.?name|^first$`), "NAME_FIRST"},
	{regexp.MustCompile(`middle.?initial|\bm\.?i\.?\b`), "NAME_MIDDLE_INITIAL"},
	{regexp.MustCompile(`middle.?name|mname`), "NAME_MIDDLE"},
	{regexp.MustCompile(`last.?name|lname|surname|family.?name|^last$`), "NAME_LAST"},
	{regexp.MustCompile(`^name|full.?name|your.?name|contact.?name|(bill|ship)[a-z]*.?name`), "NAME_FULL"},
}

// formFields are the fields of the form that field is in, with what they are for.
func formFields(doc, field *dom.Node) (l []formField) {
	form := field.Form()
	doc.Walk(func(n *dom.Node) {
		if fillable(n) && n.Form() == form {
			l = append(l, formField{n: n})
		}
	})
	for i := range l {
		f := &l[i]
		tokens := strings.Fields(strings.ToLower(f.n.Get("autocomplete")))
		if !switches(tokens) {
			f.kind = saidKind[strings.ReplaceAll(tokens[len(tokens)-1], "_", "-")]
			f.said = f.kind != ""
			continue
		}
		if len(l) < 3 || strings.EqualFold(f.n.Get("type"), "password") { // too little to guess by
			continue
		}
		texts := []string{f.n.Get("aria-label"), f.n.Get("placeholder"), f.n.Get("name"), f.n.Get("id")}
		for _, label := range f.n.Labels() {
			texts = append([]string{label.TextContent()}, texts...)
		}
	guess:
		for _, g := range guesses {
			for _, s := range texts {
				if g.words.MatchString(strings.ToLower(strings.TrimSpace(s))) {
					f.kind = g.kind
					break guess
				}
			}
		}
	}
	return l
}
