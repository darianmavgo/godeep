package devtools

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"godeep/pkg/web/content"
	"github.com/darianmavgo/gomium/web/dom"
)

// What keeps a browser from filling in forms, by the rules of Chromium's
// components/autofill/content/renderer/form_autofill_issues.cc.

type formIssue struct {
	kind string // GenericIssueErrorType
	node *dom.Node
	attr string // which of its attributes, if it is one
}

const maxFormIssues = 100

// fillable reports whether autofill looks at n.
func fillable(n *dom.Node) bool {
	switch {
	case n.Type != dom.TypeElement || n.NS != "":
		return false
	case n.Tag == "select" || n.Tag == "textarea":
		return true
	case n.Tag != "input":
		return false
	}
	switch strings.ToLower(n.Get("type")) {
	case "hidden", "submit", "reset", "button", "image", "file", "checkbox", "radio", "range", "color", "time", "week", "datetime-local":
		return false
	}
	return true
}

// seenForms are the fields of each form, and those of none under nil, as text.
type seenForms map[*dom.Node]string

func (s seenForms) changed(form *dom.Node, fields []*dom.Node) bool {
	var b strings.Builder
	for _, n := range fields {
		fmt.Fprintf(&b, "%p %q %q %q\n", n, n.Get("id"), n.Get("name"), n.Get("autocomplete"))
	}
	was, there := s[form]
	s[form] = b.String()
	return !there || was != b.String()
}

// formIssues looks at the forms of doc. Labels are looked at only for those that aren't
// as in seen, which notes how they are.
func formIssues(doc *dom.Node, seen seenForms) (l []formIssue) {
	add := func(kind string, n *dom.Node, attr string) {
		if len(l) < maxFormIssues {
			l = append(l, formIssue{kind, n, attr})
		}
	}
	of := map[*dom.Node][]*dom.Node{} // the fields of the forms, and of none
	var forms, labels []*dom.Node
	labelled := map[*dom.Node]bool{}
	doc.Walk(func(n *dom.Node) { // labels in shadow trees don't count
		if n.Type != dom.TypeElement || n.NS != "" {
			return
		}
		if n.Tag == "label" {
			labels = append(labels, n)
		}
		for _, label := range n.Labels() {
			labelled[label] = true
		}
	})
	doc.WalkShadow(func(n *dom.Node) {
		if n.Type == dom.TypeElement && n.NS == "" && n.Tag == "form" && outermost(n) == n {
			forms = append(forms, n)
		} else if fillable(n) {
			form := outermost(n)
			of[form] = append(of[form], n)
		}
	})
	for _, form := range append(forms, nil) {
		fields := of[form]
		if len(fields) == 0 {
			continue
		}
		for _, label := range labels {
			if !labelled[label] && !label.HasAttr("for") {
				add("FormLabelHasNeitherForNorNestedInputError", label, "")
			}
		}
		for _, n := range fields {
			if slices.ContainsFunc(strings.Fields(n.Get("aria-labelledby")), func(id string) bool { return doc.ByID(id) == nil }) {
				add("FormAriaLabelledByToNonExistingIdError", n, "aria-labelledby")
			}
			complete := n.Get("autocomplete")
			if n.HasAttr("autocomplete") && complete == "" {
				add("FormAutocompleteAttributeEmptyError", n, "autocomplete")
			}
			if wellMeant(complete) {
				add("FormInputHasWrongButWellIntendedAutocompleteValueError", n, "autocomplete")
			}
			if n.Get("name") == "" && n.Get("id") == "" {
				add("FormEmptyIdAndNameAttributesForInputError", n, "")
			}
			if !n.HasAttr("autocomplete") {
				if namesField(n.Get("id")) {
					add("FormInputAssignedAutocompleteValueToIdOrNameAttributeError", n, "id")
				} else if namesField(n.Get("name")) {
					add("FormInputAssignedAutocompleteValueToIdOrNameAttributeError", n, "name")
				}
			}
		}
		type inTree struct {
			host *dom.Node
			id   string
		}
		byID := map[inTree][]*dom.Node{}
		var ids []inTree
		for _, n := range fields {
			if id := n.Get("id"); id != "" {
				k := inTree{shadowHost(n), id}
				if byID[k] == nil {
					ids = append(ids, k)
				}
				byID[k] = append(byID[k], n)
			}
		}
		slices.SortStableFunc(ids, func(a, b inTree) int { return strings.Compare(a.id, b.id) })
		for _, id := range ids {
			if same := byID[id]; len(same) > 1 {
				for _, n := range same {
					add("FormDuplicateIdForInputError", n, "id")
				}
			}
		}
	}
	for _, form := range append(forms, nil) {
		fields := of[form]
		if !seen.changed(form, fields) || len(fields) == 0 {
			continue
		}
		for _, label := range labels {
			if labelled[label] || !label.HasAttr("for") {
				continue
			}
			to := label.Get("for")
			if to != "" && slices.ContainsFunc(fields, func(n *dom.Node) bool { return n.Get("name") == to }) {
				add("FormLabelForNameError", label, "for")
			} else {
				add("FormLabelForMatchesNonExistingIdError", label, "for")
			}
		}
	}
	return l
}

// The values of autocomplete that Chromium knows (autocomplete_parsing_util.cc).
var knownFields = func() map[string]bool {
	m := map[string]bool{}
	for _, name := range strings.Fields(`additional-name address-level1 address-level2 address-level3 address-line1 address-line2 address-line3
		bday-day bday-month bday-year cc-csc cc-exp cc-exp-month cc-exp-year cc-family-name cc-given-name cc-name cc-number cc-type country
		country-name email family-name given-name honorific-prefix name one-time-code organization postal-code street-address tel-area-code
		tel-country-code tel-extension tel tel-local tel-local-prefix tel-local-suffix tel-national transaction-amount transaction-currency
		address coupon-code username company first-name gift-code iban locality promo-code promotional-code promotion-code region tel-ext`) {
		m[name] = true
	}
	return m
}()

func knownField(token string) bool {
	token = strings.ReplaceAll(token, "_", "-")
	if rest, ok := strings.CutPrefix(token, "phone"); ok {
		token = "tel" + rest
	}
	return knownFields[token]
}

func switches(tokens []string) bool {
	return len(tokens) == 0 || len(tokens) == 1 && (tokens[0] == "on" || tokens[0] == "off" || tokens[0] == "false")
}

// namesField reports whether an id or a name is a value that autocomplete has.
func namesField(value string) bool {
	tokens := strings.Fields(strings.ToLower(value))
	if switches(tokens) {
		return false
	}
	last := func() string { return tokens[len(tokens)-1] }
	for len(tokens) > 0 && (last() == "webauthn" || last() == "webidentity" || last() == "email-verification-token") {
		tokens = tokens[:len(tokens)-1]
	}
	if len(tokens) == 0 || !knownField(last()) {
		return false
	}
	field := strings.ReplaceAll(last(), "_", "-")
	tokens = tokens[:len(tokens)-1]
	if len(tokens) > 0 && (last() == "home" || last() == "work" || last() == "mobile") {
		phone := strings.HasPrefix(field, "tel") || strings.HasPrefix(field, "phone")
		if !phone && (last() == "mobile" || field != "email" && field != "username") {
			return false
		}
		tokens = tokens[:len(tokens)-1]
	}
	if len(tokens) > 0 && (last() == "shipping" || last() == "billing") {
		tokens = tokens[:len(tokens)-1]
	}
	if len(tokens) > 0 && strings.HasPrefix(last(), "section-") {
		tokens = tokens[:len(tokens)-1]
	}
	return len(tokens) == 0
}

// wellMeant reports whether a value of autocomplete is wrong, but meant to help.
func wellMeant(value string) bool {
	tokens := strings.Fields(strings.ToLower(value))
	if len(value) >= 70 || switches(tokens) {
		return false
	}
	for _, name := range []string{"webauthn", "webidentity"} {
		if tokens[len(tokens)-1] == name {
			if tokens = tokens[:len(tokens)-1]; len(tokens) == 0 {
				return false
			}
		}
	}
	token := tokens[len(tokens)-1]
	if token == "new-password" || token == "current-password" || knownField(token) {
		return false
	}
	has := func(words ...string) bool {
		return slices.ContainsFunc(words, func(w string) bool { return strings.Contains(token, w) })
	}
	return has("street", "password", "address", "bday", "cc-", "family", "name", "country", "tel", "phone", "transaction", "code", "zip", "state", "city", "shipping", "billing") &&
		!has("off", "disabled", "nope", "noop", "fake", "false", "new")
}

// formsThrottle is how long a page's forms may go on changing before they are looked at.
const formsThrottle = 100 * time.Millisecond

// lookedAt is a page whose forms are.
type lookedAt struct {
	seen  seenForms
	parts map[*dom.Node]*dom.Node // the forms and fields there are, with their forms
	waits bool
}

// watchForms looks at the forms of p and of what is in its frames, and again as they get
// more. A document that isn't all there says so once it is.
func (a *audits) watchForms(p *content.Page) {
	if p == nil {
		return
	}
	if p.FormsThere() {
		a.formsOf(p)
	}
	p.Frames(func(_ *dom.Node, sub *content.Page) { a.watchForms(sub) })
}

// formsOf looks twice, as Chromium does: for itself and for the tools.
func (a *audits) formsOf(p *content.Page) {
	if p.Doc == nil {
		return
	}
	if a.looked == nil {
		a.looked = map[*content.Page]*lookedAt{}
	}
	at := &lookedAt{parts: formParts(p.Doc)}
	a.looked[p] = at
	for range 2 {
		at.seen = seenForms{}
		a.tellForms(p, at)
	}
	p.Watch(a, func() {
		if at.waits || p.Runtime == nil {
			return
		}
		at.waits = true
		a.s.target.Do(func(*content.Page) {
			at.waits = false
			if a.looked[p] != at || p.Doc == nil {
				return
			}
			was := at.parts
			at.parts = formParts(p.Doc)
			for n, form := range at.parts {
				if of, there := was[n]; there && of == form {
					continue
				}
				at.waits = true
				p.Runtime.After(formsThrottle, func() {
					at.waits = false
					if a.looked[p] == at && p.Doc != nil {
						at.parts = formParts(p.Doc)
						a.tellForms(p, at)
					}
				})
				return
			}
		})
	})
}

func formParts(doc *dom.Node) map[*dom.Node]*dom.Node {
	m := map[*dom.Node]*dom.Node{}
	doc.WalkShadow(func(n *dom.Node) {
		if n.Type == dom.TypeElement && n.NS == "" && n.Tag == "form" {
			m[n] = nil
		} else if fillable(n) {
			m[n] = outermost(n)
		}
	})
	return m
}

func (a *audits) tellForms(p *content.Page, at *lookedAt) {
	for _, i := range formIssues(p.Doc, at.seen) {
		a.add("GenericIssue", "genericIssueDetails", fields{"errorType": i.kind, "violatingNodeId": a.s.Nodes().Backend(i.node), "violatingNodeAttribute": i.attr})
	}
}

// outermost is the form that Chromium's autofill counts n to, which may be itself: the
// outermost one, also across the bounds of shadow trees.
func outermost(n *dom.Node) (form *dom.Node) {
	if n.Tag != "form" {
		if form = n.Form(); form != nil {
			n = form
		}
	}
	for ; n != nil; n = above(n) {
		if n.Type == dom.TypeElement && n.NS == "" && n.Tag == "form" {
			form = n
		}
	}
	return form
}

func above(n *dom.Node) *dom.Node {
	if n.Parent != nil {
		return n.Parent
	}
	return n.ShadowHost
}

// shadowHost is the host of the shadow tree that n is in, or nil.
func shadowHost(n *dom.Node) *dom.Node {
	for n.Parent != nil {
		n = n.Parent
	}
	return n.ShadowHost
}
