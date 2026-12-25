package layout

import (
	"fmt"
	"math"
	"time"

	"godeep/pkg/web/dom"
	"godeep/pkg/web/forms"
)

// showPart is how a part shows.
func showPart(kind rune, v int, typ string) string {
	if v < 0 {
		switch {
		case kind == 'N':
			return "---------"
		case kind == 'Y' && (typ == "month" || typ == "week"):
			return "----"
		}
		if s := map[rune]string{'Y': "yyyy", 'M': "mm", 'D': "dd"}[kind]; s != "" {
			return s
		}
		return "--"
	}
	switch kind {
	case 'Y':
		return fmt.Sprintf("%04d", v)
	case 'N':
		return time.Month(max(1, v)).String()
	case 'p':
		return [2]string{"AM", "PM"}[min(v, 1)]
	}
	return fmt.Sprintf("%02d", v)
}

// valuesOf is the parts of the date or time field n as they are now: those of
// its value, or those that the person has typed so far.
func valuesOf(n *dom.Node) []int {
	if n.Date != nil {
		return n.Date.Parts
	}
	return forms.DateValues(FieldType(n), n.Get("value"))
}

// DatePartAt is which part of the field in b is the nearest to x.
func DatePartAt(b *Box, x float64) (at int) {
	if b == nil || len(b.Lines) == 0 {
		return 0
	}
	shown, _, _ := dateParts(FieldType(b.Node), nil)
	i, near := 0, math.Inf(1)
	for k, r := range b.Lines[0].Runs {
		if k >= len(shown) || !shown[k].field {
			continue
		}
		if d := max(r.X-x, x-r.X-r.W, 0); d < near {
			near, at = d, i
		}
		i++
	}
	return at
}
