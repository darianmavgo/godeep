package forms

import "godeep/pkg/web/dom"

// What input.value stands for.
const (
	ownValue   = iota // what the field holds
	attrValue         // the attribute value
	attrOrOn          // that, or else "on"
	filesValue        // the name of the file
)

func valueMode(typ string) int {
	switch typ {
	case "hidden", "submit", "image", "reset", "button":
		return attrValue
	case "checkbox", "radio":
		return attrOrOn
	case "file":
		return filesValue
	}
	return ownValue
}

// Selects reports whether scripts can select the text of an input of a type.
func Selects(typ string) bool {
	switch typ {
	case "text", "search", "url", "tel", "password":
		return true
	}
	return false
}

// Retype gives the input n the attribute type v, or with on false none, and has
// it hold what follows from that. caret is that the text can be selected only
// now, from its beginning.
func Retype(n *dom.Node, v string, on bool) (caret bool) {
	was, held := Type(n), Value(n)
	n.Give("type", v, on)
	is := Type(n)
	if is == was {
		return false
	}
	n.Date = nil
	from, to := valueMode(was), valueMode(is)
	switch {
	case from == ownValue && (to == attrValue || to == attrOrOn):
		if n.LiveValue() && held != "" {
			n.SetMarked("value", held, true)
		}
		n.DropLive("value")
	case from != ownValue && to == ownValue, to == filesValue:
		n.DropLive("value")
	case to == ownValue:
		if now := Clean(n); n.LiveValue() && now != n.Get("value") {
			n.SetLive("value", now, true)
		}
	}
	if from == filesValue {
		n.Chosen = ""
	}
	n.State &^= dom.Typed
	return Selects(is) && !Selects(was)
}
