package devtools

import (
	_ "embed"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/darianmavgo/gomium/web/dom"
	"github.com/darianmavgo/gomium/web/v8/cldr"
)

// This file is about what the fields of a form get from an address or a card, as
// Chromium's components/autofill/core/browser/filling chooses it. Where the parts of a
// telephone number end is known for the countries in dialing only.

// Each line has a region, the lines of an address there (as in libaddressinput, see addresses/LICENSE: Name,
// Organization, street Address, Dependent locality, City, State, Zip code, sorting code X)
// and its languages.
//
//go:embed addresses/regions.txt
var regionLines string

type region struct {
	lines     string
	languages []string
}

func regionOf(code string) region {
	r := region{}
	if _, after, ok := strings.Cut("\n"+strings.ReplaceAll(regionLines, "\r", ""), "\n"+code+" "); ok && len(code) == 2 {
		l, _, _ := strings.Cut(after, "\n")
		lines, languages, _ := strings.Cut(l, " ")
		r = region{strings.Trim(lines, "-"), strings.FieldsFunc(languages, func(c rune) bool { return c == ',' || c == '-' })}
	}
	if r.lines == "" {
		r.lines = "N|O|A|CSZ"
	}
	// What people there give, though letters don't have it.
	switch code {
	case "FR":
		r.lines += "|S|D"
	case "GB", "PL":
		r.lines += "|S"
	case "DE":
		r.lines += "S"
	case "MX":
		r.lines = strings.Replace(r.lines, "D|", "D|M|", 1)
	case "JP":
		r.lines = strings.Replace(r.lines, "N", "N|K", 1)
	}
	return r
}

var lineKinds = map[rune]string{'N': "NAME_FULL", 'O': "COMPANY_NAME", 'A': "ADDRESS_HOME_STREET_ADDRESS", 'D': "ADDRESS_HOME_DEPENDENT_LOCALITY", 'C': "ADDRESS_HOME_CITY",
	'S': "ADDRESS_HOME_STATE", 'Z': "ADDRESS_HOME_ZIP", 'X': "ADDRESS_HOME_SORTING_CODE", 'M': "ADDRESS_HOME_ADMIN_LEVEL2", 'K': "ALTERNATIVE_FULL_NAME"}

// countryNames are what a country is called: in English, by its code and by its people.
func countryNames(code string) []string {
	l := []string{}
	for _, tag := range append([]string{"en"}, regionOf(code).languages...) {
		if at := cldr.Find(tag); at != nil {
			if s := at.Get(cldr.Names, "r/"+code); s != "" && !slices.Contains(l, s) {
				l = append(l, s)
			}
		}
	}
	l = append(l, code)
	switch code {
	case "US":
		l = append(l, "United States of America", "U.S.A.", "USA")
	case "GB":
		l = append(l, "Great Britain", "UK")
	}
	return l
}

// lines is the address as the settings of the browser show it.
func (a address) lines() (l []fields) {
	line := func(kinds ...string) {
		values := address{}
		for _, k := range kinds {
			values = append(values, addressField{k, a.info(k)})
		}
		l = append(l, fields{"fields": values})
	}
	for _, s := range strings.Split(regionOf(strings.ToUpper(a.get("ADDRESS_HOME_COUNTRY"))).lines, "|") {
		kinds := []string{}
		for _, c := range s {
			kinds = append(kinds, lineKinds[c])
		}
		line(kinds...)
	}
	line("ADDRESS_HOME_COUNTRY")
	line("PHONE_HOME_WHOLE_NUMBER", "EMAIL_ADDRESS")
	return l
}

func (a address) get(name string) string {
	for _, f := range a {
		if f.Name == name {
			return strings.TrimSpace(f.Value)
		}
	}
	return ""
}

// info is what an address says of a kind, also if it has it in another form.
func (a address) info(kind string) string {
	v := a.get(kind)
	street := strings.Split(a.get("ADDRESS_HOME_STREET_ADDRESS"), "\n")
	switch kind {
	case "ADDRESS_HOME_COUNTRY":
		if l := countryNames(strings.ToUpper(v)); v != "" {
			return l[0]
		}
	case "NAME_MIDDLE_INITIAL":
		if r, _ := utf8.DecodeRuneInString(a.get("NAME_MIDDLE")); v == "" && r != utf8.RuneError {
			v = string(r)
		}
	case "ADDRESS_HOME_STREET_ADDRESS":
		if v == "" {
			v = strings.Join(slices.DeleteFunc([]string{a.get("ADDRESS_HOME_LINE1"), a.get("ADDRESS_HOME_LINE2"), a.get("ADDRESS_HOME_LINE3")}, func(s string) bool { return s == "" }), "\n")
		}
	case "ADDRESS_HOME_LINE1", "ADDRESS_HOME_LINE2", "ADDRESS_HOME_LINE3":
		if i := int(kind[len(kind)-1] - '1'); v == "" && i < len(street) {
			v = strings.TrimSpace(street[i])
		}
	}
	if strings.HasPrefix(kind, "PHONE_HOME_") && v != "" || strings.HasPrefix(kind, "PHONE_HOME_") && kind != "PHONE_HOME_WHOLE_NUMBER" {
		n := numberOf(a.get("PHONE_HOME_WHOLE_NUMBER"))
		return n.part(kind)
	}
	return v
}

// values are what a field may get from an address, the best first.
func (a address) values(f *formField) []string {
	v := a.info(f.kind)
	code := strings.ToUpper(a.get("ADDRESS_HOME_COUNTRY"))
	most := 0
	if f.n.Tag != "select" {
		most = lengthOf(f.n)
	}
	switch {
	case v == "":
		return nil
	case strings.HasPrefix(f.kind, "PHONE_HOME_"):
		n := numberOf(a.get("PHONE_HOME_WHOLE_NUMBER"))
		if f.kind == "PHONE_HOME_COUNTRY_CODE" {
			if f.n.Tag == "select" {
				return append(dialed(f.n, v), countryNames(code)...)
			}
			return []string{v}
		}
		if f.abroad { // the code of the country is in another field
			v = strings.TrimPrefix(v, n.trunk)
		}
		if most > 0 && len(v) > most {
			if v = n.part("PHONE_HOME_CITY_AND_NUMBER"); len(v) > most {
				v = n.part(f.kind)
				v = v[len(v)-min(len(v), most):]
			}
		}
	case f.kind == "ADDRESS_HOME_COUNTRY":
		return countryNames(code)
	case f.kind == "ADDRESS_HOME_STREET_ADDRESS" && f.n.Tag != "textarea":
		with := ", "
		if code == "JP" || code == "CN" || code == "TW" || code == "HK" || code == "MO" {
			with = ""
		}
		return []string{strings.ReplaceAll(v, "\n", with)}
	case f.kind == "ADDRESS_HOME_STATE" && code == "US":
		short, long := v, v
		for _, s := range strings.Split(states, ",") {
			if strings.EqualFold(s[:2], v) || strings.EqualFold(s[3:], v) {
				short, long = s[:2], s[3:]
			}
		}
		if f.n.Tag == "select" {
			return []string{v, short, long}
		}
		if most > 0 && len(v) > most {
			v = short
		}
	}
	return []string{v}
}

const states = `AL Alabama,AK Alaska,AZ Arizona,AR Arkansas,CA California,CO Colorado,CT Connecticut,DE Delaware,DC District of Columbia,FL Florida,GA Georgia,HI Hawaii,ID Idaho,IL Illinois,IN Indiana,IA Iowa,KS Kansas,KY Kentucky,LA Louisiana,ME Maine,MD Maryland,MA Massachusetts,MI Michigan,MN Minnesota,MS Mississippi,MO Missouri,MT Montana,NE Nebraska,NV Nevada,NH New Hampshire,NJ New Jersey,NM New Mexico,NY New York,NC North Carolina,ND North Dakota,OH Ohio,OK Oklahoma,OR Oregon,PA Pennsylvania,RI Rhode Island,SC South Carolina,SD South Dakota,TN Tennessee,TX Texas,UT Utah,VT Vermont,VA Virginia,WA Washington,WV West Virginia,WI Wisconsin,WY Wyoming`

// ---- telephone numbers -----------------------------------------------------

// phoneNumber has the digits of a number: the country's code, the digit in front of
// numbers within the country, the area's code and the rest.
type phoneNumber struct{ country, trunk, area, local string }

// dialing says of a country's code which digit is in front, how long the areas' codes
// are, and which areas have shorter ones.
var dialing = []struct {
	code, trunk string
	area        int
	other       map[string]int
}{
	{code: "1", area: 3}, {code: "7", area: 3}, {code: "31", trunk: "0", area: 2}, {code: "33", trunk: "0", area: 1}, {code: "34"}, {code: "39"},
	{"44", "0", 4, map[string]int{"2": 2, "11": 3, "121": 3, "131": 3, "141": 3, "151": 3, "161": 3, "171": 3, "181": 3, "191": 3, "7": 0}}, {code: "45"}, {code: "47"}, {code: "48"},
	{"49", "0", 4, map[string]int{"30": 2, "40": 2, "69": 2, "89": 2, "15": 0, "16": 0, "17": 0}},
	{"52", "", 3, map[string]int{"33": 2, "55": 2, "56": 2, "81": 2}}, {code: "55", area: 2}, {code: "61", trunk: "0", area: 1}, {code: "65"}, {code: "91", trunk: "0", area: 2},
}

func numberOf(s string) (n phoneNumber) {
	digits := strings.Map(func(c rune) rune {
		if c < '0' || c > '9' {
			return -1
		}
		return c
	}, s)
	n.local = digits
	if !strings.HasPrefix(strings.TrimSpace(s), "+") {
		return n
	}
	for _, d := range dialing {
		rest, ok := strings.CutPrefix(digits, d.code)
		if !ok {
			continue
		}
		area, longest := d.area, 0
		for start, l := range d.other {
			if strings.HasPrefix(rest, start) && len(start) > longest {
				area, longest = l, len(start)
			}
		}
		area = min(area, len(rest))
		return phoneNumber{d.code, d.trunk, rest[:area], rest[area:]}
	}
	return n
}

func (n phoneNumber) part(kind string) string {
	switch kind {
	case "PHONE_HOME_WHOLE_NUMBER":
		if n.country == "" || n.country == "1" {
			return n.country + n.area + n.local
		}
		return "+" + n.country + n.area + n.local
	case "PHONE_HOME_CITY_AND_NUMBER":
		return n.trunk + n.area + n.local
	case "PHONE_HOME_COUNTRY_CODE":
		return n.country
	case "PHONE_HOME_CITY_CODE":
		if n.area == "" {
			return ""
		}
		return n.trunk + n.area
	case "PHONE_HOME_NUMBER":
		return n.local
	case "PHONE_HOME_NUMBER_PREFIX":
		return n.local[:max(0, len(n.local)-4)]
	case "PHONE_HOME_NUMBER_SUFFIX":
		return n.local[max(0, len(n.local)-4):]
	}
	return ""
}

// dialed are the options of a list that have a country's code, as +1 or 001.
func dialed(list *dom.Node, code string) (l []string) {
	list.Walk(func(o *dom.Node) {
		if o.Tag != "option" {
			return
		}
		for _, s := range []string{dom.OptionValue(o), dom.OptionText(o)} {
			for _, front := range []string{"+", "00"} {
				if _, after, ok := strings.Cut(s, front+code); ok && (after == "" || after[0] < '0' || after[0] > '9') && !slices.Contains(l, dom.OptionText(o)) {
					l = append(l, dom.OptionText(o))
				}
			}
		}
	})
	if len(l) != 1 { // others have that code too
		return nil
	}
	return l
}

// ---- cards -----------------------------------------------------------------

type card struct{ Number, Name, ExpiryMonth, ExpiryYear, Cvc string }

func (c *card) values(f *formField) []string {
	month, year := c.ExpiryMonth, c.ExpiryYear
	if len(month) == 1 {
		month = "0" + month
	}
	short := year[max(0, len(year)-2):]
	most := lengthOf(f.n)
	first, last := "", c.Name
	if i := strings.LastIndexByte(c.Name, ' '); i > 0 {
		first, _, _ = strings.Cut(c.Name, " ")
		last = c.Name[i+1:]
	}
	switch f.kind {
	case "CREDIT_CARD_NUMBER":
		return []string{c.Number}
	case "CREDIT_CARD_NAME_FULL":
		return []string{c.Name}
	case "CREDIT_CARD_NAME_FIRST":
		return []string{first}
	case "CREDIT_CARD_NAME_LAST":
		return []string{last}
	case "CREDIT_CARD_VERIFICATION_CODE", aloneCode:
		return []string{c.Cvc}
	case "CREDIT_CARD_TYPE":
		return []string{cardType(c.Number)}
	case "CREDIT_CARD_EXP_MONTH":
		return []string{month, strings.TrimPrefix(month, "0")}
	case "CREDIT_CARD_EXP_4_DIGIT_YEAR":
		if most == 2 || most == 3 {
			return []string{short}
		}
		return []string{year, short}
	case "CREDIT_CARD_EXP_DATE_4_DIGIT_YEAR":
		if strings.EqualFold(f.n.Get("type"), "month") {
			return []string{year + "-" + month}
		}
		between, long := "/", true
		if m := datePattern.FindStringSubmatch(strings.ToLower(f.n.Get("placeholder"))); m != nil {
			between, long = m[1], len(m[2]) == 4
		}
		switch {
		case most == 4:
			between, long = "", false
		case most == 5:
			long = false
		case most == 6:
			between, long = "", true
		}
		if long {
			return []string{month + between + year}
		}
		return []string{month + between + short}
	}
	return nil
}

func cardType(number string) string {
	for _, c := range []struct{ start, name string }{{"4", "Visa"}, {"34", "American Express"}, {"37", "American Express"}, {"5", "Mastercard"}, {"2", "Mastercard"}, {"6011", "Discover"}, {"65", "Discover"},
		{"35", "JCB"}, {"62", "UnionPay"}, {"30", "Diners Club"}, {"36", "Diners Club"}, {"38", "Diners Club"}} {
		if strings.HasPrefix(number, c.start) {
			return c.name
		}
	}
	return ""
}
