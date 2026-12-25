// Package forms tells whether what is in the fields of a form is what the
// page asks for: required fields, email addresses, patterns, limits.
package forms

import (
	"context"
	"math"
	"math/big"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	"godeep/pkg/web/dom"
	"godeep/pkg/web/v8/regexp"
	"godeep/pkg/web/v8/value"
)

// Flaw is a set of what is wrong with a field, by the names of ValidityState.
type Flaw uint16

const (
	ValueMissing Flaw = 1 << iota
	TypeMismatch
	PatternMismatch
	TooLong
	TooShort
	RangeUnderflow
	RangeOverflow
	StepMismatch
	BadInput
	CustomError
)

// lower has the letters A to Z small, and no others.
func lower(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'A' && r <= 'Z' {
			r += 'a' - 'A'
		}
		return r
	}, s)
}

// Type is the type of an input, with "text" for those that aren't known.
func Type(n *dom.Node) string {
	switch t := lower(n.Get("type")); t {
	case "hidden", "search", "tel", "url", "email", "password", "date", "month", "week", "time", "datetime-local", "number",
		"range", "color", "checkbox", "radio", "file", "submit", "image", "reset", "button":
		return t
	}
	return "text"
}

// Value is the text in an input or a textarea.
func Value(n *dom.Node) string {
	if n.Tag == "textarea" {
		return n.AreaText()
	}
	if n.Tag == "input" {
		return Clean(n)
	}
	return n.Get("value")
}

// Disabled reports whether n is, itself or by a fieldset around it.
func Disabled(n *dom.Node) bool { return DisabledIn(n, nil) }

// DisabledIn is Disabled as if in had nothing around it.
func DisabledIn(n, in *dom.Node) bool {
	if n.HasAttr("disabled") {
		return true
	}
	for from, up := n, n.Parent; up != nil && from != in; from, up = up, up.Parent {
		if up.Tag != "fieldset" || !up.HasAttr("disabled") {
			continue
		}
		if from.Tag == "legend" && firstLegend(up) == from {
			continue
		}
		return true
	}
	return false
}

func firstLegend(set *dom.Node) *dom.Node {
	for _, c := range set.Children {
		if c.Tag == "legend" {
			return c
		}
	}
	return nil
}

// Checked reports whether n is a control that a form is checked for.
func Checked(n *dom.Node) bool {
	if n.Type != dom.TypeElement || n.NS != "" {
		return false
	}
	switch n.Tag {
	case "input":
		switch Type(n) {
		case "hidden", "reset", "button":
			return false
		}
		if n.HasAttr("readonly") { // of any type
			return false
		}
	case "button":
		if t := strings.ToLower(n.Get("type")); t == "button" || t == "reset" {
			return false
		}
	case "textarea":
		if n.HasAttr("readonly") {
			return false
		}
	case "select":
	default:
		if !n.IsField() || n.HasAttr("readonly") {
			return false
		}
	}
	for up := n.Parent; up != nil; up = up.Parent {
		if up.Tag == "datalist" {
			return false
		}
	}
	return !Disabled(n)
}

func takesReadOnly(n *dom.Node) bool {
	switch Type(n) {
	case "range", "color", "checkbox", "radio", "file", "submit", "image":
		return false
	}
	return true
}

// Writable reports whether a person can edit the text of n.
func Writable(n *dom.Node) bool {
	switch {
	case n.NS != "":
		return false
	case n.Tag == "textarea", n.Tag == "input" && Type(n) != "hidden" && Type(n) != "button" && Type(n) != "reset" && takesReadOnly(n):
		return !n.HasAttr("readonly") && !Disabled(n)
	}
	for ; n != nil; n = n.Parent {
		if n.HasAttr("contenteditable") {
			switch strings.ToLower(n.Get("contenteditable")) {
			case "", "true", "plaintext-only":
				return true
			case "false":
				return false
			}
		}
	}
	return false
}

// Form is the form that n belongs to, or nil.
func Form(n *dom.Node) *dom.Node { return n.Form() }

func length(s string) int { return len(utf16.Encode([]rune(s))) }

func attrLength(n *dom.Node, name string) (int, bool) {
	v, err := strconv.Atoi(strings.TrimSpace(n.Get(name)))
	return v, err == nil && v >= 0
}

// Flaws is what is wrong with n. It only counts if n is Checked.
func Flaws(n *dom.Node) (f Flaw) {
	if n.State&dom.Custom != 0 {
		f |= CustomError
	}
	switch n.Tag {
	case "select":
		if n.HasAttr("required") && emptyChoice(n) {
			f |= ValueMissing
		}
		return f
	case "input", "textarea":
	default:
		if n.IsField() {
			return Flaw(n.Own.Flaws)
		}
		return f
	}
	fixed := Disabled(n) || n.HasAttr("readonly") && (n.Tag == "textarea" || takesReadOnly(n))
	v, t := Value(n), "textarea"
	if n.Tag == "input" {
		t = Type(n)
	}
	if v == "" && badlyTyped(n, t) {
		f |= BadInput
	}
	if n.HasAttr("required") {
		switch t {
		case "checkbox":
			if !n.HasAttr("checked") {
				f |= ValueMissing
			}
		case "range", "color", "submit", "image":
		case "radio":
		case "file":
			if n.Chosen == "" {
				f |= ValueMissing
			}
		default:
			if v == "" && !fixed {
				f |= ValueMissing
			}
		}
	}
	if t == "radio" && !groupChosen(n) {
		f |= ValueMissing
	}
	if v == "" {
		return f
	}
	switch t {
	case "text", "search", "tel", "url", "email", "password", "textarea":
		if n.State&dom.Typed != 0 && !(t == "textarea" && fixed) {
			if most, ok := attrLength(n, "maxlength"); ok && length(v) > most {
				f |= TooLong
			}
			if least, ok := attrLength(n, "minlength"); ok && length(v) < least {
				f |= TooShort
			}
		}
		if p, ok := n.Attr["pattern"]; ok && t != "textarea" && !matches(p, v, t == "email" && n.HasAttr("multiple")) {
			f |= PatternMismatch
		}
	}
	switch t {
	case "email":
		if _, bad := wrongAddress(n, Clean(n)); bad {
			f |= TypeMismatch
		}
	case "url":
		if u, err := parseURL(strings.TrimSpace(v)); err != nil || u.Scheme == "" || u.Host == "" && (u.Scheme == "http" || u.Scheme == "https" || u.Scheme == "ftp" || u.Scheme == "ws" || u.Scheme == "wss") {
			f |= TypeMismatch
		}
	}
	if x, ok := Number(t, v); ok && Steppable(t) {
		r := RangeOf(n)
		if r.under(x) {
			f |= RangeUnderflow
		}
		if r.above(x) {
			f |= RangeOverflow
		}
		if r.off(x) {
			f |= StepMismatch
		}
	}
	return f
}

// badlyTyped reports whether the person has left something in n, of type t,
// that is no value.
func badlyTyped(n *dom.Node, t string) bool {
	if t == "number" {
		return n.State&dom.Typed != 0 && n.Get("value") != ""
	}
	return n.Date != nil && slices.ContainsFunc(n.Date.Parts, func(v int) bool { return v >= 0 })
}

func number(s string) (float64, bool) {
	if !aNumber.MatchString(s) {
		return 0, false
	}
	v, err := strconv.ParseFloat(s, 64)
	return v, err == nil
}

func emptyChoice(sel *dom.Node) bool {
	size, _ := attrLength(sel, "size")
	menu := !sel.HasAttr("multiple") && size <= 1
	o := sel.ChosenOption()
	if o == nil {
		return true
	}
	first := true
	sel.EachOption(func(f *dom.Node) bool { first = f == o; return false })
	if !first {
		return false
	}
	return menu && dom.OptionValue(o) == "" && firstItem(sel) == o
}

// parseURL is url.Parse, but a host may have spaces, as in Chromium.
func parseURL(v string) (*url.URL, error) {
	if scheme, rest, ok := strings.Cut(v, "://"); ok {
		v = scheme + "://" + strings.ReplaceAll(rest, " ", "-")
	}
	return url.Parse(v)
}

// firstItem is the first option, group or line in a select.
func firstItem(n *dom.Node) *dom.Node {
	for _, c := range n.Children {
		if c.Type != dom.TypeElement {
			continue
		}
		if c.NS == "" {
			switch c.Tag {
			case "option", "optgroup", "hr":
				return c
			case "select", "datalist":
				continue
			}
		}
		if f := firstItem(c); f != nil {
			return f
		}
	}
	return nil
}

// groupChosen reports whether a radio button of the group of n is on, or none
// has to be.
func groupChosen(n *dom.Node) bool {
	if n.HasAttr("checked") {
		return true
	}
	name, need, on := n.Get("name"), n.HasAttr("required"), false
	if name == "" {
		return true
	}
	top, form := n, Form(n)
	for top.Parent != nil {
		top = top.Parent
	}
	top.Walk(func(o *dom.Node) {
		if o.Tag == "input" && o.Get("name") == name && Type(o) == "radio" && Form(o) == form {
			need, on = need || o.HasAttr("required"), on || o.HasAttr("checked")
		}
	})
	return on || !need
}

func matches(pattern, v string, list bool) bool {
	if _, err := regexp.Compile(pattern, regexp.Flags{UnicodeSets: true}); err != nil { // as in "a)(b"
		return true
	}
	prog, err := regexp.Compile("^(?:"+pattern+")$", regexp.Flags{UnicodeSets: true})
	if err != nil {
		return true
	}
	vs := []string{v}
	if list {
		vs = strings.Split(v, ",")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	for _, v := range vs {
		if list {
			v = strings.TrimSpace(v)
		}
		if m, err := prog.Exec(ctx, regexp.NewInput(value.FromString(v)), 0); err == nil && m == nil {
			return false
		}
	}
	return true
}

const localSigns = ".!#$%&'*+/=?^_`{|}~-"

func wordChar(c rune) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}
func badLocal(c rune) bool  { return !wordChar(c) && !strings.ContainsRune(localSigns, c) }
func badDomain(c rune) bool { return !wordChar(c) && c != '.' && c != '-' }

func isAddress(s string) bool {
	local, domain, ok := strings.Cut(s, "@")
	if !ok || local == "" || domain == "" || strings.IndexFunc(local, badLocal) >= 0 || strings.IndexFunc(domain, badDomain) >= 0 {
		return false
	}
	for _, l := range strings.Split(domain, ".") {
		if l == "" || len(l) > 63 || l[0] == '-' || l[len(l)-1] == '-' {
			return false
		}
	}
	return true
}

// wrongAddress is the first in the email field n that is none.
func wrongAddress(n *dom.Node, v string) (string, bool) {
	const spaces = " \t\n\f\r"
	if !n.HasAttr("multiple") {
		v = strings.Trim(v, spaces)
		return v, !isAddress(v)
	}
	for _, a := range strings.Split(v, ",") {
		if a = strings.Trim(a, spaces); !isAddress(a) {
			return a, true
		}
	}
	return "", false
}

// Message is what to tell the person about a flaw of n, as Chromium says it.
// sub is a second line. One that a script has set isn't known here.
func Message(n *dom.Node, f Flaw) (text, sub string) {
	if n.IsField() {
		if f == 0 {
			return "", ""
		}
		if f&PatternMismatch != 0 {
			sub = n.Get("title")
		}
		return n.Own.Message, sub
	}
	t := n.Tag
	if t == "input" {
		t = Type(n)
	}
	v := Value(n)
	dated := t == "date" || t == "month" || t == "week" || t == "time" || t == "datetime-local"
	show := func(attr string) string {
		if dated {
			return showDate(t, n.Get(attr))
		}
		x, _ := number(n.Get(attr))
		return plain(x)
	}
	switch {
	case f&BadInput != 0 && dated:
		return "Please enter a valid value. The field is incomplete or has an invalid date.", ""
	case f&BadInput != 0:
		return "Please enter a number.", ""
	case f&ValueMissing != 0:
		switch t {
		case "checkbox":
			return "Please check this box if you want to proceed.", ""
		case "radio":
			return "Please select one of these options.", ""
		case "select":
			return "Please select an item in the list.", ""
		case "file":
			if n.HasAttr("multiple") {
				return "Please select one or more files.", ""
			}
			return "Please select a file.", ""
		}
		return "Please fill out this field.", ""
	case f&TypeMismatch != 0 && t == "url":
		return "Please enter a URL.", ""
	case f&TypeMismatch != 0:
		return wrongAddressText(n, v), ""
	case f&PatternMismatch != 0:
		return "Please match the requested format.", n.Get("title")
	case f&TooLong != 0:
		return "Please shorten this text to " + strings.TrimSpace(n.Get("maxlength")) + " characters or less (you are currently using " + strconv.Itoa(length(v)) + " characters).", ""
	case f&TooShort != 0:
		s := " characters)."
		if length(v) == 1 {
			s = " character)."
		}
		return "Please lengthen this text to " + strings.TrimSpace(n.Get("minlength")) + " characters or more (you are currently using " + strconv.Itoa(length(v)) + s, ""
	case dated && f&(RangeUnderflow|RangeOverflow) != 0 && turned(n):
		return "Minimum date (" + show("min") + ") must come before Maximum date (" + show("max") + ").", ""
	case !dated && f&(RangeUnderflow|RangeOverflow) != 0 && turned(n):
		return "Minimum value (" + show("min") + ") must be less than the maximum value (" + show("max") + ").", ""
	case f&(RangeUnderflow|RangeOverflow) != 0 && n.Get("min") != "" && n.Get("min") == n.Get("max"):
		return "Value must be " + show("min") + ".", ""
	case f&RangeUnderflow != 0 && dated:
		return "Value must be " + show("min") + " or later.", ""
	case f&RangeUnderflow != 0:
		return "Value must be greater than or equal to " + show("min") + ".", ""
	case f&RangeOverflow != 0 && dated:
		return "Value must be " + show("max") + " or earlier.", ""
	case f&RangeOverflow != 0:
		return "Value must be less than or equal to " + show("max") + ".", ""
	case f&StepMismatch != 0:
		x, _ := Number(t, v)
		r := RangeOf(n)
		show := func(x *big.Rat) string {
			if s := r.text(t, x); !dated {
				return s
			} else {
				return showDate(t, s)
			}
		}
		low, high := r.at(x, down), r.at(x, up)
		if show(low) == show(high) || high.Cmp(r.Max) > 0 {
			return "Please enter a valid value. The nearest valid value is " + show(low) + ".", ""
		}
		return "Please enter a valid value. The two nearest valid values are " + show(low) + " and " + show(high) + ".", ""
	}
	return "", ""
}

// turned reports whether the least value of n is over the greatest.
func turned(n *dom.Node) bool {
	r := RangeOf(n)
	return !r.over && r.Min.Cmp(r.Max) > 0
}

func plain(x float64) string {
	return strconv.FormatFloat(math.Round(x*1e10)/1e10, 'f', -1, 64)
}

// showDate is a value of a date or time field as a person in the USA reads it.
func showDate(t, v string) string {
	from, to := "2006-01-02", "01/02/2006"
	switch t {
	case "month":
		from, to = "2006-01", "January 2006"
	case "time":
		from, to = "15:04", "03:04 PM"
	case "datetime-local":
		from, to = "2006-01-02T15:04", "01/02/2006, 03:04 PM"
	case "week":
		if y, w, ok := strings.Cut(v, "-W"); ok {
			return "Week " + w + ", " + y
		}
	}
	at, err := time.Parse(from, v)
	if err != nil {
		return v
	}
	return at.Format(to)
}

func wrongAddressText(n *dom.Node, v string) string {
	a, _ := wrongAddress(n, Clean(n))
	local, domain, ok := strings.Cut(a, "@")
	first := func(s string, bad func(rune) bool) string {
		for _, c := range s {
			if bad(c) {
				return string(c)
			}
		}
		return ""
	}
	switch {
	case a == "":
		return "Please enter a non-empty email address."
	case !ok:
		return "Please include an '@' in the email address. '" + a + "' is missing an '@'."
	case local == "":
		return "Please enter a part followed by '@'. '" + a + "' is incomplete."
	case domain == "":
		return "Please enter a part following '@'. '" + a + "' is incomplete."
	case first(local, badLocal) != "":
		return "A part followed by '@' should not contain the symbol '" + first(local, badLocal) + "'."
	case first(domain, badDomain) != "":
		return "A part following '@' should not contain the symbol '" + first(domain, badDomain) + "'."
	case domain[0] == '.' || domain[len(domain)-1] == '.' || strings.Contains(domain, ".."):
		return "'.' is used at a wrong position in '" + domain + "'."
	case n.HasAttr("multiple"):
		return "Please enter a comma separated list of email addresses."
	}
	return "Please enter an email address."
}

// Controls are the controls of a form that it is checked for, in the order of
// the page.
func Controls(form *dom.Node) (l []*dom.Node) {
	top := form
	for top.Parent != nil {
		top = top.Parent
	}
	top.Walk(func(n *dom.Node) {
		if Checked(n) && Form(n) == form {
			l = append(l, n)
		}
	})
	return l
}

// Mark sets the states dom.Valid and dom.Invalid, for the selectors of those
// names, in the fields, forms and fieldsets of doc.
func Mark(doc *dom.Node) {
	set := func(n *dom.Node, st dom.State) {
		if n.State&(dom.Valid|dom.Invalid) != st {
			n.State = n.State&^(dom.Valid|dom.Invalid) | st
			n.MarkStyle(dom.StyleAttr)
		}
	}
	var around []*dom.Node
	bad := map[*dom.Node]bool{}
	doc.Walk(func(n *dom.Node) {
		if n.Tag == "form" || n.Tag == "fieldset" {
			around = append(around, n)
			return
		}
		if !isControl(n) {
			return
		}
		switch {
		case !Checked(n):
			set(n, 0)
		case Flaws(n) == 0:
			set(n, dom.Valid)
		default:
			set(n, dom.Invalid)
			bad[Form(n)] = true
			for up := n.Parent; up != nil; up = up.Parent {
				if up.Tag == "fieldset" {
					bad[up] = true
				}
			}
		}
	})
	for _, n := range around {
		if bad[n] {
			set(n, dom.Invalid)
		} else {
			set(n, dom.Valid)
		}
	}
}

func isControl(n *dom.Node) bool {
	return n.Tag == "input" || n.Tag == "select" || n.Tag == "textarea" || n.Tag == "button" || n.IsField()
}
