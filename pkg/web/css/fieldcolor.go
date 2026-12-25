package css

import (
	"fmt"

	"godeep/pkg/web/forms"
)

// The value of a colour field may be any CSS colour, of which its opacity is
// left out.
func init() {
	forms.AsColor = func(s string) (string, bool) {
		c, _, ok := ParseColor(s)
		return fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B), ok
	}
}
