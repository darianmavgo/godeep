package css

import "strings"

// The names of pseudo-classes and pseudo-elements that a page's style sheet
// can use in Chromium 162, as core/css/css_selector.cc has them. The ones with
// "(" take arguments. More than this package matches: such a rule stays in a
// sheet's list of rules, and does nothing.
var (
	pseudoClasses = names(`-internal-autofill-previewed -internal-autofill-selected -internal-dialog-in-top-layer
		-internal-popover-in-top-layer -webkit-any-link -webkit-autofill -webkit-drag -webkit-full-page-media
		-webkit-full-screen -webkit-full-screen-ancestor active active-view-transition any-link autofill
		buffering checked corner-present current decrement default defined disabled double-button empty enabled
		end first-child first-of-type focus focus-visible focus-within fullscreen future has-slotted horizontal
		host hover in-range increment indeterminate interest-source interest-target invalid last-child
		last-of-type link modal muted no-button only-child only-of-type open optional out-of-range past paused
		picture-in-picture placeholder-shown playing popover-open read-only read-write required root scope
		seeking single-button stalled start target target-after target-before target-current user-invalid
		user-valid valid vertical visited volume-locked window-inactive xr-overlay
		-webkit-any( active-view-transition-type( dir( has( host( host-context( is( lang( not( nth-child(
		nth-last-child( nth-last-of-type( nth-of-type( state( where(
		before after first-line first-letter`)
	pseudoElements = names(`after backdrop before checkmark column cue details-content file-selector-button
		first-letter first-line grammar-error marker picker-icon placeholder scroll-marker scroll-marker-group
		search-text selection spelling-error target-text view-transition
		cue( highlight( part( picker( scroll-button( slotted( view-transition-group(
		view-transition-group-children( view-transition-image-pair( view-transition-new( view-transition-old(`)
)

func names(s string) map[string]bool {
	m := map[string]bool{}
	for _, n := range strings.Fields(s) {
		m[n] = true
	}
	return m
}

// KnownRule reports whether Chromium keeps a rule, as far as its selector's
// pseudo-classes and pseudo-elements say.
func KnownRule(rule string) bool {
	if rule == "" || rule[0] == '@' {
		return true
	}
	for i := 0; i < len(rule); i++ {
		switch rule[i] {
		case '\\':
			i++
		case '"', '\'':
			i = skipString(rule, i) - 1
		case '{':
			return knownPseudos(rule[:i])
		}
	}
	return true
}

func knownPseudos(s string) bool {
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case '"', '\'':
			i = skipString(s, i) - 1
		case '[':
			i = closeAt(s, i, ']')
		case ':':
			known, element := pseudoClasses, false
			if i++; i < len(s) && s[i] == ':' {
				known, element = pseudoElements, true
				i++
			}
			from := i
			for i < len(s) && (inPseudoName(s[i]) || s[i] == '\\') {
				if s[i] == '\\' {
					return true // an escape: not looked into
				}
				i++
			}
			name, args := strings.ToLower(s[from:i]), ""
			if i < len(s) && s[i] == '(' {
				end := closeAt(s, i, ')')
				args = s[i+1 : min(end, len(s))]
				name, i = name+"(", end
			} else {
				i--
			}
			if !known[name] && !(element && strings.HasPrefix(name, "-webkit-") && !strings.HasSuffix(name, "(")) {
				return false
			}
			switch name { // is( and where( pass over what they don't know
			case "not(", "has(", "host(", "host-context(", "slotted(", "cue(", "-webkit-any(":
				if !knownPseudos(args) {
					return false
				}
			}
		}
	}
	return true
}

func inPseudoName(c byte) bool {
	return c == '-' || c == '_' || c >= 0x80 || c >= '0' && c <= '9' || c|0x20 >= 'a' && c|0x20 <= 'z'
}

// closeAt is where the bracket at i closes, or the end of s.
func closeAt(s string, i int, end byte) int {
	open, depth := s[i], 0
	for ; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case '"', '\'':
			i = skipString(s, i) - 1
		case open:
			depth++
		case end:
			if depth--; depth == 0 {
				return i
			}
		}
	}
	return len(s)
}
