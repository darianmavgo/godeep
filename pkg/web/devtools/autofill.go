package devtools

import (
	"slices"
	"strings"

	"godeep/pkg/web/content"
	"github.com/darianmavgo/gomium/web/dom"
)

// Autofill: filling forms with addresses and cards that the client gives (Chromium's
// chrome/browser/devtools/protocol/autofill_handler.cc). What the fields are for is in
// autofillkinds.go, what they get in autofillvalues.go. The page lists the test addresses
// at fields (content.TestAddresses). Forms aren't followed into frames of other sites.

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

func newAutofill(s *Session) Part {
	a := &autofill{s: s}
	return Part{Commands: Commands{
		"enable":       func(*Call) (any, error) { a.on = true; return nil, nil },
		"disable":      func(*Call) (any, error) { a.on = false; a.offer(nil); return nil, nil },
		"setAddresses": a.set,
		"trigger":      a.trigger,
	}, Page: func(*content.Page) { a.offer(a.addresses) }, Close: func() { a.offer(nil) }}
}

// offer has the page list addresses at fields that are for one.
func (a *autofill) offer(l []address) {
	p, had := a.s.page, len(a.addresses) > 0
	a.addresses = l
	switch {
	case p == nil:
	case len(l) > 0:
		p.TestAddresses = func(field *dom.Node) (names []string, fill func(int)) {
			if !fillable(field) || a.s.Nodes().Page(field) == nil || !filledIn(a.s.Nodes(), field) {
				return nil, nil
			}
			form := formFields(a.s.Nodes(), field)
			if !slices.ContainsFunc(form, func(f formField) bool { return f.n == field && isAddress(f.kind) }) {
				return nil, nil
			}
			for _, one := range l {
				names = append(names, one.info("ADDRESS_HOME_COUNTRY"))
			}
			return names, func(i int) { a.fill(field, l[i]) }
		}
	case had: // else they may be another session's
		p.TestAddresses = nil
	}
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
	a.offer(l)
	return nil, nil
}

func isAddress(field string) bool {
	return slices.ContainsFunc([]string{"NAME_", "ADDRESS_HOME_", "PHONE_HOME_", "ALTERNATIVE_"}, func(s string) bool { return strings.HasPrefix(field, s) }) ||
		field == "COMPANY_NAME" || field == "EMAIL_ADDRESS"
}

func isCard(kind string) bool { return strings.HasPrefix(kind, "CREDIT_CARD_") }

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
	if p == nil {
		return nil, &Error{Code: serverError, Message: "No web contents in the target"}
	}
	if in.FrameID != nil {
		if p = a.s.pageOf(*in.FrameID); p == nil {
			return nil, &Error{Code: serverError, Message: "Frame not found"}
		}
	}
	field := a.s.Nodes().OfBackend(in.FieldID)
	switch {
	case field == nil || !fillable(field) || a.s.Nodes().Page(field) != p || !filledIn(a.s.Nodes(), field):
		return nil, &Error{Code: invalidRequest, Message: "Field not found"}
	case in.Card != nil && in.Address != nil:
		return nil, &Error{Code: invalidRequest, Message: "Card and address cannot both be provided"}
	case in.Card == nil && in.Address == nil:
		return nil, &Error{Code: invalidRequest, Message: "Either card or address must be provided"}
	}
	if in.Card != nil {
		fill(formFields(a.s.Nodes(), field), field, isCard, in.Card.values)
		return nil, nil
	}
	for _, f := range in.Address.Fields {
		if !isAddress(f.Name) {
			return nil, &Error{Code: invalidRequest, Message: "Unsupported field type: " + f.Name}
		}
	}
	a.fill(field, in.Address.Fields)
	return nil, nil
}

func (a *autofill) fill(field *dom.Node, with address) {
	form := formFields(a.s.Nodes(), field)
	a.tell(form, fill(form, field, isAddress, with.values), with)
}

// fill gives the fields of form that are in the section of the one asked for, and of a
// kind that is wanted, their values. It returns what they get, as the browser sees it: a
// field that may not be written, or not hold as much, is said to have it all the same.
func fill(form []formField, asked *dom.Node, wanted func(string) bool, values func(*formField) []string) map[*dom.Node]string {
	at := slices.IndexFunc(form, func(f formField) bool { return f.n == asked })
	if at < 0 {
		return nil
	}
	got := map[*dom.Node]string{}
	numbered := false // the section has a whole telephone number
	for i := range form {
		f := &form[i]
		switch {
		case !wanted(f.kind) || f.section != form[at].section || f.odd,
			strings.HasPrefix(f.kind, "PHONE_") && numbered,
			i != at && (!f.shown && f.n.Tag != "select" || f.p.FieldTaken(f.n)):
			continue
		}
		l := values(f)
		if len(l) == 0 || l[0] == "" {
			continue
		}
		switch f.kind {
		case "PHONE_HOME_WHOLE_NUMBER", "PHONE_HOME_CITY_AND_NUMBER", "PHONE_HOME_NUMBER", "PHONE_HOME_NUMBER_SUFFIX":
			numbered = true
		}
		option, ok := f.p.Autofill(f.n, l...)
		if f.n.Tag != "select" {
			got[f.n] = l[0]
		} else if ok {
			got[f.n] = option
		}
	}
	return got
}

// tell says what a form got from an address.
func (a *autofill) tell(form []formField, got map[*dom.Node]string, with address) {
	if !a.on {
		return
	}
	type part struct { // a form of a frame
		p    *content.Page
		form *dom.Node
	}
	given := map[part]bool{}
	for _, f := range form {
		if _, ok := got[f.n]; ok {
			given[part{f.p, f.n.Form()}] = true
		}
	}
	filled := []fields{}
	for _, f := range form {
		if !given[part{f.p, f.n.Form()}] {
			continue
		}
		how := "autofillInferred"
		if f.said {
			how = "autocompleteAttribute"
		}
		filled = append(filled, fields{"htmlType": controlType(f.n), "id": f.n.Get("id"), "name": f.n.Get("name"), "value": got[f.n],
			"autofillType": kindTitle[f.kind], "fillingStrategy": how, "frameId": a.s.Nodes().FrameIDOf(f.p.Doc), "fieldId": a.s.Nodes().Backend(f.n)})
	}
	a.s.Event("Autofill.addressFormFilled", fields{"filledFields": filled, "addressUi": fields{"addressFields": with.lines()}})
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
