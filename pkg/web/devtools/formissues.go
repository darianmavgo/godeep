package devtools

import (
	"slices"
	"strings"

	"godeep/pkg/web/dom"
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

func formIssues(doc *dom.Node) (l []formIssue) {
	add := func(kind string, n *dom.Node, attr string) {
		if len(l) < maxFormIssues {
			l = append(l, formIssue{kind, n, attr})
		}
	}
	of := map[*dom.Node][]*dom.Node{} // the fields of the forms, and of none
	var forms, labels []*dom.Node
	labelled, named := map[*dom.Node]bool{}, map[string]bool{}
	doc.Walk(func(n *dom.Node) {
		if n.Type != dom.TypeElement || n.NS != "" {
			return
		}
		switch n.Tag {
		case "form":
			forms = append(forms, n)
		case "label":
			labels = append(labels, n)
		}
		for _, label := range n.Labels() {
			labelled[label] = true
		}
		if fillable(n) {
			form := n.Form()
			of[form] = append(of[form], n)
			named[n.Get("name")] = true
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
		byID := map[string][]*dom.Node{}
		var ids []string
		for _, n := range fields {
			if id := n.Get("id"); id != "" {
				byID[id] = append(byID[id], n)
				ids = append(ids, id)
			}
		}
		slices.Sort(ids)
		for _, id := range slices.Compact(ids) {
			if same := byID[id]; len(same) > 1 {
				for _, n := range same {
					add("FormDuplicateIdForInputError", n, "id")
				}
			}
		}
	}
	if len(of) == 0 {
		return l
	}
	for _, label := range labels {
		if labelled[label] || !label.HasAttr("for") {
			continue
		}
		if to := label.Get("for"); to != "" && named[to] {
			add("FormLabelForNameError", label, "for")
		} else {
			add("FormLabelForMatchesNonExistingIdError", label, "for")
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
