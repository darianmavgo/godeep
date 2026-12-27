package content

import (
	"strings"

	"godeep/pkg/web/dom"
	"godeep/pkg/web/forms"
	"godeep/pkg/web/layout"
)

// Autofill puts a value of a person's address into n, a text field or a select, as
// far as the browser may: the field is shown and is still empty, or it is the one
// that was asked for. The values are what it may be; a field takes the first, and
// a select the option that is one of them.
func (p *Page) Autofill(n *dom.Node, asked bool, values ...string) bool {
	if len(values) == 0 || values[0] == "" || !p.within(n) || forms.Disabled(n) || n.HasAttr("readonly") {
		return false
	}
	if n.Tag == "select" {
		for _, v := range values {
			for _, o := range layout.Options(n) {
				if v == "" || layout.Disabled(o) || !strings.EqualFold(strings.TrimSpace(dom.OptionValue(o)), v) && !strings.EqualFold(strings.TrimSpace(dom.OptionText(o)), v) {
					continue
				}
				var res ClickResult
				p.choose(n, o, &res)
				n.State |= dom.Autofilled
				n.MarkStyle(dom.StyleAttr)
				return true
			}
		}
		return false
	}
	if !isEditableNode(n) || !asked && (p.isUnshown(n) || strings.TrimSpace(nodeValue(n)) != "" && n.State&dom.Autofilled == 0) {
		return false
	}
	p.fillField(n, values[0])
	return true
}
