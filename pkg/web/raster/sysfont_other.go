//go:build !windows && !darwin

package skia

import (
	"github.com/go-fonts/liberation/liberationmonobold"
	"github.com/go-fonts/liberation/liberationmonobolditalic"
	"github.com/go-fonts/liberation/liberationmonoitalic"
	"github.com/go-fonts/liberation/liberationmonoregular"
	"github.com/go-fonts/liberation/liberationsansbold"
	"github.com/go-fonts/liberation/liberationsansbolditalic"
	"github.com/go-fonts/liberation/liberationsansitalic"
	"github.com/go-fonts/liberation/liberationsansregular"
	"github.com/go-fonts/liberation/liberationserifbold"
	"github.com/go-fonts/liberation/liberationserifbolditalic"
	"github.com/go-fonts/liberation/liberationserifitalic"
	"github.com/go-fonts/liberation/liberationserifregular"
)

const windowsMetrics = false

// godeep has no fonts of a system, so the Liberation fonts come with it. They
// are drawn to be as wide as Arial, Times New Roman and Courier New, for which
// most pages are made, so lines end where they do in Chrome.
func init() {
	families["liberation sans"] = embedded(liberationsansregular.TTF, liberationsansbold.TTF, liberationsansitalic.TTF, liberationsansbolditalic.TTF)
	families["liberation serif"] = embedded(liberationserifregular.TTF, liberationserifbold.TTF, liberationserifitalic.TTF, liberationserifbolditalic.TTF)
	families["liberation mono"] = embedded(liberationmonoregular.TTF, liberationmonobold.TTF, liberationmonoitalic.TTF, liberationmonobolditalic.TTF)
	genericFamilies = map[string]string{}
	for fam, names := range map[string][]string{
		"liberation sans": {"sans-serif", "system-ui", "ui-sans-serif", "-apple-system", "blinkmacsystemfont", "arial", "helvetica", "helvetica neue",
			"segoe ui", "verdana", "geneva", "tahoma", "trebuchet ms", "calibri", "lucida grande", "avenir", "avenir next", "fantasy", "cursive"},
		"liberation serif": {"serif", "ui-serif", "times", "times new roman", "georgia", "cambria", "palatino", "garamond", "baskerville", "math"},
		"liberation mono":  {"monospace", "ui-monospace", "courier", "courier new", "consolas", "menlo", "monaco"},
	} {
		for _, name := range names {
			genericFamilies[name] = fam
		}
	}
}
