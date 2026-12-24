package css

import (
	"strconv"
	"strings"

	"godeep/pkg/web/dom"
)

// imgHints tells hint what the older attributes of the picture n stand for.
func imgHints(n *dom.Node, hint func(prop, val string)) {
	if n.HasAttr("border") {
		w, _ := strconv.Atoi(strings.TrimSpace(n.Get("border")))
		for _, side := range [4]string{"top", "right", "bottom", "left"} {
			hint("border-"+side+"-width", strconv.Itoa(max(w, 0))+"px")
			hint("border-"+side+"-style", "solid")
		}
	}
	for _, a := range [2][3]string{{"hspace", "margin-left", "margin-right"}, {"vspace", "margin-top", "margin-bottom"}} {
		v := strings.TrimSpace(n.Get(a[0]))
		if f, err := strconv.ParseFloat(strings.TrimSuffix(v, "%"), 64); err == nil && f >= 0 {
			if !strings.HasSuffix(v, "%") {
				v += "px"
			}
			hint(a[1], v)
			hint(a[2], v)
		}
	}
	switch at := strings.ToLower(strings.TrimSpace(n.Get("align"))); at {
	case "left", "right":
		hint("float", at)
		hint("vertical-align", "top")
	case "top":
		hint("vertical-align", "top")
	case "absmiddle", "abscenter", "middle", "center":
		hint("vertical-align", "middle")
	case "absbottom":
		hint("vertical-align", "bottom")
	case "texttop":
		hint("vertical-align", "text-top")
	}
}
