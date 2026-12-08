package gdl

import (
	"strconv"
	"strings"
)

// MaxItems caps the rows one list is expanded for.
const MaxItems = 256

// Expand is a copy of root with every list's item node repeated once per
// row that rows returns for that list (nil rows: none). Copies get the
// template's ids with ".i" appended (pill.0, pill.1, …), and they and
// their descendants carry the row in Item, for item.FIELD binds,
// item-field states and {field} in actions. The document itself is not
// changed, so it can be expanded again with the next rows.
func Expand(root *Node, rows func(list *Node) []map[string]string) *Node {
	return expand(root, nil, "", rows)
}

func expand(n *Node, item map[string]string, suffix string, rows func(*Node) []map[string]string) *Node {
	c := *n
	c.ID = n.ID + suffix
	c.Item = item
	c.Children = nil
	tmpl := ""
	if n.Kind == "list" {
		if t := n.Value("item"); quoted(t) {
			tmpl = unquote(t)
		}
	}
	for _, k := range n.Children {
		if tmpl != "" && k.ID == tmpl {
			var data []map[string]string
			if rows != nil {
				data = rows(n)
			}
			for i, row := range data {
				if i >= MaxItems {
					break
				}
				c.Children = append(c.Children, expand(k, row, suffix+"."+strconv.Itoa(i), rows))
			}
			continue
		}
		c.Children = append(c.Children, expand(k, item, suffix, rows))
	}
	return &c
}

// Truthy reports whether an item field counts as set for a state.
func Truthy(v string) bool {
	switch strings.ToLower(v) {
	case "", "0", "false", "no", "off":
		return false
	}
	return true
}

// Fill puts n's item fields into s's {field} placeholders ({{ is a brace).
func (n *Node) Fill(s string) string {
	if !strings.Contains(s, "{") {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '{' && i+1 < len(s) && s[i+1] == '{' {
			b.WriteByte('{')
			i++
			continue
		}
		if s[i] == '{' {
			if end := strings.IndexByte(s[i:], '}'); end > 0 {
				b.WriteString(n.Item[s[i+1:i+end]])
				i += end
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}
