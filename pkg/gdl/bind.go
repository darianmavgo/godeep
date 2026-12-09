package gdl

import (
	"strings"
	"time"
)

// Source is a parsed bind.
type Source struct {
	Kind  string // "signal", "item", "sql" or "" (no bind)
	Name  string // the signal's name, the item field, or the SQL text
	Field string // a signal's field ("" for the signal's own value)
}

// ParseSource splits a bind that CheckBind accepted.
func ParseSource(bind string) Source {
	if m := itemRe.FindStringSubmatch(bind); m != nil {
		return Source{Kind: "item", Name: m[1]}
	}
	if m := signalRe.FindStringSubmatch(bind); m != nil {
		return Source{Kind: "signal", Name: m[1], Field: m[2]}
	}
	if m := sqlRe.FindStringSubmatch(bind); m != nil {
		return Source{Kind: "sql", Name: strings.ReplaceAll(m[1], `\"`, `"`)}
	}
	return Source{}
}

// Values answers binds: the current value of a signal (or one of its
// fields) and the first column of a SQL bind's first row. A nil func
// answers "".
type Values struct {
	Signal      func(name, field string) string
	SQL         func(query string) string
	Now         func() time.Time // signal(clock); nil is time.Now
	ClockFormat string           // Go time layout override for signal(clock); "" uses GDL node format
}

// Text is what a text node shows: its bound value through its format, or
// its text property. For signal(clock) the format is a Go time layout
// ("Mon 15:04"); for anything else "{}" in the format is the value.
func Text(n *Node, v Values) string {
	src := ParseSource(n.Bind)
	format := ""
	if f := n.Value("format"); quoted(f) {
		format = unquote(f)
	}
	var val string
	switch src.Kind {
	case "":
		if t := n.Value("text"); quoted(t) {
			return unquote(t)
		}
		return ""
	case "item":
		val = n.Item[src.Name]
	case "signal":
		if src.Name == "clock" {
			now := time.Now
			if v.Now != nil {
				now = v.Now
			}
			if v.ClockFormat != "" {
				format = v.ClockFormat
			}
			if format == "" {
				format = "15:04"
			}
			return now().Format(format)
		}
		if v.Signal != nil {
			val = v.Signal(src.Name, src.Field)
		}
	case "sql":
		if v.SQL != nil {
			val = v.SQL(src.Name)
		}
	}
	if format == "" {
		return val
	}
	return strings.ReplaceAll(format, "{}", val)
}
