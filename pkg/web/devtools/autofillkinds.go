package devtools

import (
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"godeep/pkg/web/content"
	"github.com/darianmavgo/gomium/web/dom"
)

// This file is about what the fields of a form are for, and which belong together. It
// comes from their autocomplete attributes, else from words in their labels, names and
// ids, as in Chromium's components/autofill/core/browser. The words here are those that
// forms use most in seven languages; Chromium knows many more, and has models besides.

type formField struct {
	p       *content.Page
	n       *dom.Node
	kind    string // FieldType, or ""
	said    bool   // by autocomplete
	odd     bool   // autocomplete has something that isn't known: people fill it in themselves
	abroad  bool   // a telephone number whose country's code is in the field before
	shown   bool
	section string // fields are filled together with those in the same one
	label   string
}

var saidKind = map[string]string{"name": "NAME_FULL", "honorific-prefix": "NAME_HONORIFIC_PREFIX", "given-name": "NAME_FIRST", "first-name": "NAME_FIRST",
	"additional-name": "NAME_MIDDLE", "family-name": "NAME_LAST", "username": "EMAIL_ADDRESS", "organization": "COMPANY_NAME", "company": "COMPANY_NAME",
	"street-address": "ADDRESS_HOME_STREET_ADDRESS", "address": "ADDRESS_HOME_STREET_ADDRESS", "address-line1": "ADDRESS_HOME_LINE1", "address-line2": "ADDRESS_HOME_LINE2",
	"address-line3": "ADDRESS_HOME_LINE3", "address-level1": "ADDRESS_HOME_STATE", "region": "ADDRESS_HOME_STATE", "address-level2": "ADDRESS_HOME_CITY", "locality": "ADDRESS_HOME_CITY",
	"address-level3": "ADDRESS_HOME_DEPENDENT_LOCALITY", "country": "ADDRESS_HOME_COUNTRY", "country-name": "ADDRESS_HOME_COUNTRY", "postal-code": "ADDRESS_HOME_ZIP",
	"cc-name": "CREDIT_CARD_NAME_FULL", "cc-given-name": "CREDIT_CARD_NAME_FIRST", "cc-family-name": "CREDIT_CARD_NAME_LAST", "cc-number": "CREDIT_CARD_NUMBER",
	"cc-exp": "CREDIT_CARD_EXP_DATE_4_DIGIT_YEAR", "cc-exp-month": "CREDIT_CARD_EXP_MONTH", "cc-exp-year": "CREDIT_CARD_EXP_4_DIGIT_YEAR", "cc-csc": "CREDIT_CARD_VERIFICATION_CODE",
	"cc-type": "CREDIT_CARD_TYPE", "email": "EMAIL_ADDRESS", "one-time-code": "ONE_TIME_CODE",
	"tel": "PHONE_HOME_WHOLE_NUMBER", "tel-country-code": "PHONE_HOME_COUNTRY_CODE", "tel-national": "PHONE_HOME_CITY_AND_NUMBER", "tel-area-code": "PHONE_HOME_CITY_CODE",
	"tel-local": "PHONE_HOME_NUMBER", "tel-local-prefix": "PHONE_HOME_NUMBER_PREFIX", "tel-local-suffix": "PHONE_HOME_NUMBER_SUFFIX", "tel-extension": "PHONE_HOME_EXTENSION"}

// kindTitle is what the panel calls each kind.
var kindTitle = map[string]string{"NAME_FULL": "Full name", "NAME_HONORIFIC_PREFIX": "Honorific prefix", "NAME_FIRST": "First name", "NAME_MIDDLE": "Middle name",
	"NAME_MIDDLE_INITIAL": "Middle name initial", "NAME_LAST": "Last name", "COMPANY_NAME": "Company name", "EMAIL_ADDRESS": "Email address",
	"ADDRESS_HOME_STREET_ADDRESS": "Street address", "ADDRESS_HOME_LINE1": "Address line 1", "ADDRESS_HOME_LINE2": "Address line 2", "ADDRESS_HOME_LINE3": "Address line 3",
	"ADDRESS_HOME_STREET_NAME": "Street name", "ADDRESS_HOME_HOUSE_NUMBER": "House number", "ADDRESS_HOME_ZIP_PREFIX": "ZIP code prefix", "ADDRESS_HOME_ZIP_SUFFIX": "ZIP code suffix",
	"ADDRESS_HOME_CITY": "City", "ADDRESS_HOME_STATE": "State", "ADDRESS_HOME_ZIP": "ZIP code", "ADDRESS_HOME_COUNTRY": "Country", "ADDRESS_HOME_DEPENDENT_LOCALITY": "Dependent locality",
	"PHONE_HOME_WHOLE_NUMBER": "Phone number", "PHONE_HOME_NUMBER": "Phone number", "PHONE_HOME_CITY_AND_NUMBER": "Phone number", "PHONE_HOME_COUNTRY_CODE": "Phone number country code",
	"PHONE_HOME_CITY_CODE": "Phone number city code", "PHONE_HOME_NUMBER_PREFIX": "Phone number prefix", "PHONE_HOME_NUMBER_SUFFIX": "Phone number suffix",
	"PHONE_HOME_EXTENSION": "Phone number extension", "CREDIT_CARD_NUMBER": "Credit card number", "CREDIT_CARD_NAME_FULL": "Credit card full name", "CREDIT_CARD_NAME_FIRST": "Credit card first name",
	"CREDIT_CARD_NAME_LAST": "Credit card last name", "CREDIT_CARD_EXP_MONTH": "Credit card exp month", "CREDIT_CARD_EXP_4_DIGIT_YEAR": "Credit card exp year",
	"CREDIT_CARD_EXP_DATE_4_DIGIT_YEAR": "Credit card exp year", "CREDIT_CARD_TYPE": "Credit card type", "CREDIT_CARD_VERIFICATION_CODE": "Credit card verification code", "ONE_TIME_CODE": "One time code", aloneCode: "One time code"}

// guesses are tried in this order.
var guesses = []struct {
	words *regexp.Regexp
	kind  string
}{
	{regexp.MustCompile(`e.?mail|courriel|correo`), "EMAIL_ADDRESS"},
	{regexp.MustCompile(`\bext\b|extension`), "PHONE_HOME_EXTENSION"},
	{regexp.MustCompile(`phone|mobile|\btel\b|telefon|téléphone|teléfono|celular|handy`), "PHONE_HOME_CITY_AND_NUMBER"},
	{regexp.MustCompile(`name.{0,4}on.{0,6}card|card.?(holder|owner|name)|\bcc.?name|karteninhaber|titulaire|titular`), "CREDIT_CARD_NAME_FULL"},
	{regexp.MustCompile(`cvc|cvv|csc|security.?code|verification|prüfnummer`), "CREDIT_CARD_VERIFICATION_CODE"},
	{regexp.MustCompile(`(card|cc).?(number|no\b|num)|kartennummer|num[ée]ro.{0,4}(carte|tarjeta)`), "CREDIT_CARD_NUMBER"},
	{regexp.MustCompile(`exp.{0,12}month|card.?month|^mm$`), "CREDIT_CARD_EXP_MONTH"},
	{regexp.MustCompile(`exp.{0,12}year|card.?year|^yy(yy)?$`), "CREDIT_CARD_EXP_4_DIGIT_YEAR"},
	{regexp.MustCompile(`expir|\bexp.?(date)?\b|gültig bis|ablaufdatum`), "CREDIT_CARD_EXP_DATE_4_DIGIT_YEAR"},
	{regexp.MustCompile(`company|business|organi[sz]ation|firma|soci[ée]t[ée]|empresa|azienda|bedrijf`), "COMPANY_NAME"},
	{regexp.MustCompile(`address.?level|user.?name|user.?id|nick|benutzername`), ""},
	{regexp.MustCompile(`^(house|building).?(no\b|num)|^haus(nr|nummer)|^huisnummer|^num[ée]ro$`), "ADDRESS_HOME_HOUSE_NUMBER"},
	{regexp.MustCompile(`address.{0,2}line.?2|address.?2|addr2|\bsuite\b|\bapt\b|apartment|\bunit\b|adresszusatz|complemento`), "ADDRESS_HOME_LINE2"},
	{regexp.MustCompile(`address.{0,2}line.?3|address.?3|addr3`), "ADDRESS_HOME_LINE3"},
	{regexp.MustCompile(`country|\bland\b|\bpays\b|\bpa[ií]s\b|\bpaese\b`), "ADDRESS_HOME_COUNTRY"},
	{regexp.MustCompile(`\bzip.?5`), "ADDRESS_HOME_ZIP_PREFIX"},
	{regexp.MustCompile(`\bzip.?4`), "ADDRESS_HOME_ZIP_SUFFIX"},
	{regexp.MustCompile(`\bzip|postal|post.?code|postleitzahl|\bplz\b|\bcep\b|\bcap\b`), "ADDRESS_HOME_ZIP"},
	{regexp.MustCompile(`city|town|suburb|\bort\b|stadt|\bville\b|ciudad|cidade|citt[àa]\b|woonplaats`), "ADDRESS_HOME_CITY"},
	{regexp.MustCompile(`\bstate|region|province|county|bundesland|\bestado\b|provinci`), "ADDRESS_HOME_STATE"},
	{regexp.MustCompile(`street|address|addr1|stra(ß|ss)e|adresse|\brue\b|direcci[óo]n|endere[çc]o|indirizzo|straat`), "ADDRESS_HOME_LINE1"},
	{regexp.MustCompile(`first.?name|fname|given.?name|^first$|vorname|pr[ée]nom|voornaam`), "NAME_FIRST"},
	{regexp.MustCompile(`middle.?initial|\bm\.?i\.?\b`), "NAME_MIDDLE_INITIAL"},
	{regexp.MustCompile(`middle.?name|mname`), "NAME_MIDDLE"},
	{regexp.MustCompile(`last.?name|lname|surname|family.?name|^last$|nachname|nom de famille|apellidos?|sobrenome|cognome|achternaam`), "NAME_LAST"},
	{regexp.MustCompile(`^name|full.?name|your.?name|contact.?name|(bill|ship)[a-z]*.?name|^nombre|^nome\b|^nom\b|^naam\b`), "NAME_FULL"},
}

var (
	justName    = regexp.MustCompile(`^(your )?name\W*$`)
	datePattern = regexp.MustCompile(`m{1,2}(\s?[/\-.]?\s?)(y{4}|y{2})`)
)

func lengthOf(n *dom.Node) int {
	most, _ := strconv.Atoi(n.Get("maxlength"))
	return most
}

// labelOf is what a page has in front of a field to say what it is for: a label, or
// the text between it and the field before.
func labelOf(n, form *dom.Node) string {
	if l := n.Labels(); len(l) > 0 {
		return strings.TrimSpace(l[0].TextContent())
	}
	for at := n; at != nil && at.Parent != nil && at != form && at.Tag != "body"; at = at.Parent {
		beside := at.Parent.Children
		for i := slices.Index(beside, at) - 1; i >= 0; i-- {
			s, field := beside[i], false
			s.Walk(func(d *dom.Node) { field = field || fillable(d) || d.Tag == "button" })
			if field {
				return ""
			}
			if s.Type == dom.TypeElement && (s.Tag == "script" || s.Tag == "style") {
				continue
			}
			if text := strings.TrimSpace(s.TextContent()); text != "" && s.Type != dom.TypeComment {
				return text
			}
		}
	}
	return ""
}

// inForm are the fields of p that are in a form, or in none, and all those of the frames
// that are in it.
func inForm(p *content.Page, form *dom.Node, all bool) (l []formField) {
	p.Doc.Walk(func(n *dom.Node) {
		switch {
		case fillable(n) && (all || n.Form() == form):
			l = append(l, formField{p: p, n: n, shown: p.FieldShown(n), label: labelOf(n, n.Form())})
		case n.Tag == "iframe" && (all || formAround(n) == form):
			if sub := p.FramePage(n); sub != nil && sub.Doc != nil {
				l = append(l, inForm(sub, nil, true)...)
			}
		}
	})
	return l
}

// formAround is the form that an element is in, or nil.
func formAround(n *dom.Node) *dom.Node {
	for n = n.Parent; n != nil && n.Tag != "form"; n = n.Parent {
	}
	return n
}

// wholeForm is the form that field is in, or that the outermost frame around it is in, and
// the page of that form.
func wholeForm(t *Nodes, field *dom.Node) (*content.Page, *dom.Node) {
	p, form := t.Page(field), field.Form()
	for {
		frame := t.owner(p.Doc)
		if frame == nil || t.Page(frame) == nil {
			return p, form
		}
		p, form = t.Page(frame), formAround(frame)
	}
}

var searchPath = regexp.MustCompile(`(?i)/search(/|(\w*\.\w+)?$)`)

// filledIn is whether the browser fills in the form of field at all: one of a page from the
// web that isn't for a search (which has but one field to write in) and has more than lists
// to choose from (autofill::GetFormParsingPermissions, as Chromium's own field trials have it).
func filledIn(t *Nodes, field *dom.Node) bool {
	p, form := wholeForm(t, field)
	if !strings.HasPrefix(p.URL, "http://") && !strings.HasPrefix(p.URL, "https://") {
		return false
	}
	to, written, shown := p.URL, 0, 0
	if form != nil && form.Get("action") != "" {
		to, _ = p.Resolve(form.Get("action"))
	}
	for _, f := range inForm(p, form, false) {
		if f.n.Tag != "select" {
			written++
			if f.shown {
				shown++
			}
		}
	}
	u, err := url.Parse(to)
	return written > 0 && (shown > 1 || err != nil || !searchPath.MatchString(u.Path))
}

// formFields are the fields of the form that field is in, with what they are for. A
// frame's fields are part of the form that the frame is in.
func formFields(t *Nodes, field *dom.Node) (l []formField) {
	p, form := wholeForm(t, field)
	l = inForm(p, form, false)
	guessed := map[string]bool{}
	for i := range l {
		f := &l[i]
		tokens := strings.Fields(strings.ToLower(f.n.Get("autocomplete")))
		if !switches(tokens) {
			f.kind = saidKind[strings.ReplaceAll(tokens[len(tokens)-1], "_", "-")]
			f.said, f.odd = f.kind != "", f.kind == ""
			if f.said {
				f.section = saidSection(tokens[:len(tokens)-1])
			}
		}
		if kind := guess(f); kind != "" {
			guessed[kind] = true
			if !f.said {
				f.kind = kind
			}
		}
	}
	unlabelled(l, guessed)
	noCard(l, guessed)
	for i := range l { // too little to guess by, but for some
		if f := &l[i]; !f.said && len(guessed) < 3 && f.kind != "EMAIL_ADDRESS" && f.kind != "ADDRESS_HOME_ZIP" && f.kind != aloneCode {
			f.kind = ""
		}
	}
	together(l, guessed)
	sections(l)
	return l
}

func guess(f *formField) string {
	if strings.EqualFold(f.n.Get("type"), "password") {
		return ""
	}
	texts := []string{f.label, f.n.Get("placeholder"), f.n.Get("aria-label"), f.n.Get("name"), f.n.Get("id")}
	for _, g := range guesses {
		for _, s := range texts {
			if !g.words.MatchString(strings.ToLower(strings.TrimSpace(strings.ReplaceAll(s, "_", " ")))) {
				continue
			}
			if g.kind == "ADDRESS_HOME_LINE1" && f.n.Tag == "textarea" {
				return "ADDRESS_HOME_STREET_ADDRESS"
			}
			return g.kind
		}
	}
	return ""
}

// unlabelled takes what follows a field called just name, and has no label, for the
// rest of the name.
func unlabelled(l []formField, guessed map[string]bool) {
	give := func(f *formField, kind string) {
		if f.kind == "" && !f.said {
			f.kind, guessed[kind] = kind, true
		}
	}
	for i := range l {
		f := &l[i]
		if f.kind != "NAME_FULL" || f.said || i+1 == len(l) || l[i+1].label != "" || !justName.MatchString(strings.ToLower(f.label)) && !(f.label == "" && justName.MatchString(strings.ToLower(f.n.Get("name")))) {
			continue
		}
		f.kind = ""
		give(f, "NAME_FIRST")
		last := &l[i+1]
		if i+2 < len(l) && l[i+2].label == "" {
			give(last, "NAME_MIDDLE_INITIAL")
			last = &l[i+2]
		}
		give(last, "NAME_LAST")
	}
}

// aloneCode is the code of a card in a form that doesn't ask for the card.
const aloneCode = "CREDIT_CARD_STANDALONE_VERIFICATION_CODE"

// noCard takes back what was guessed about a card if the form doesn't ask for its number
// and until when it is valid, the month before the year.
func noCard(l []formField, guessed map[string]bool) {
	at := func(kind string) int {
		return slices.IndexFunc(l, func(f formField) bool { return f.kind == kind && !f.said })
	}
	month, year := at("CREDIT_CARD_EXP_MONTH"), at("CREDIT_CARD_EXP_4_DIGIT_YEAR")
	if at("CREDIT_CARD_NUMBER") >= 0 && (at("CREDIT_CARD_EXP_DATE_4_DIGIT_YEAR") >= 0 || month >= 0 && month < year) {
		return
	}
	for i := range l {
		f := &l[i]
		if f.said || !isCard(f.kind) {
			continue
		}
		delete(guessed, f.kind)
		if f.kind == "CREDIT_CARD_VERIFICATION_CODE" && !guessed["EMAIL_ADDRESS"] {
			f.kind = aloneCode
		} else {
			f.kind = ""
		}
	}
}

// together corrects the kinds of fields by those beside them.
func together(l []formField, guessed map[string]bool) {
	phone := func(i int) bool { return i >= 0 && i < len(l) && strings.HasPrefix(l[i].kind, "PHONE_") }
	for i := range l {
		f := &l[i]
		after := i > 0 && l[i-1].kind == "PHONE_HOME_COUNTRY_CODE"
		switch f.kind {
		case "ADDRESS_HOME_LINE1":
			if !f.said && guessed["ADDRESS_HOME_HOUSE_NUMBER"] {
				f.kind = "ADDRESS_HOME_STREET_NAME"
			}
		case "PHONE_HOME_COUNTRY_CODE":
			if !phone(i + 1) {
				f.kind, f.said = "", false
			}
		case "PHONE_HOME_CITY_AND_NUMBER":
			switch most := lengthOf(f.n); {
			case after:
				f.abroad, f.said = true, false
			case !f.said && phone(i+1) && phone(i+2) && most == 3 && lengthOf(l[i+1].n) == 3 && lengthOf(l[i+2].n) == 4:
				f.kind, l[i+1].kind, l[i+2].kind = "PHONE_HOME_CITY_CODE", "PHONE_HOME_NUMBER_PREFIX", "PHONE_HOME_NUMBER_SUFFIX"
			case !f.said && phone(i+1) && most > 0 && most < 6 && lengthOf(l[i+1].n) > most:
				f.kind, l[i+1].kind = "PHONE_HOME_CITY_CODE", "PHONE_HOME_NUMBER"
			}
		case "PHONE_HOME_CITY_CODE":
			f.abroad, f.said = after, f.said && after
		case "CREDIT_CARD_EXP_MONTH":
			if !slices.ContainsFunc(l[i:], func(f formField) bool { return f.kind == "CREDIT_CARD_EXP_4_DIGIT_YEAR" }) {
				f.kind, f.said = "", false
			}
		}
	}
}

// ---- sections --------------------------------------------------------------

// saidSection is the section that autocomplete names in front of the field, or "".
func saidSection(tokens []string) (s string) {
	for _, t := range tokens {
		if strings.HasPrefix(t, "section-") || t == "shipping" || t == "billing" {
			s += t + " "
		}
	}
	return s
}

// sections gives each field that says no section one: those of cards are in one, and a
// kind that comes again, but not at once, starts another.
func sections(l []formField) {
	group := func(kind string) string {
		switch {
		case kind == "ADDRESS_HOME_ZIP", kind == "ADDRESS_HOME_CITY", kind == "ADDRESS_HOME_STATE", kind == "ADDRESS_HOME_COUNTRY", kind == "ADDRESS_HOME_DEPENDENT_LOCALITY",
			kind == "ADDRESS_HOME_ZIP_PREFIX", kind == "ADDRESS_HOME_ZIP_SUFFIX":
			return "place"
		case strings.HasPrefix(kind, "NAME_"):
			return "name"
		}
		return kind
	}
	at, seen, before := 0, map[string]bool{}, ""
	for i := range l {
		f := &l[i]
		if f.section != "" || !f.shown && (f.n.Tag != "select" || f.kind == "") {
			continue
		}
		if isCard(f.kind) && f.kind != aloneCode {
			f.section = "card"
			continue
		}
		if f.kind != "" && group(f.kind) != group(before) && !strings.HasPrefix(f.kind, "PHONE_") {
			parts := seen["NAME_FIRST"] || seen["NAME_LAST"]
			if seen[f.kind] || f.kind == "NAME_FULL" && parts || (f.kind == "NAME_FIRST" || f.kind == "NAME_LAST") && seen["NAME_FULL"] {
				at++
				clear(seen)
			}
		}
		f.section = strconv.Itoa(at)
		seen[f.kind], before = true, f.kind
	}
}
