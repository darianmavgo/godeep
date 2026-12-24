package mode

import (
	_ "embed"
	"strings"
)

// measured is what tools/modecheck -write wrote: the differences that are left
// between Gomium in Chromium mode and Chrome on the same pages of a server on
// one computer.
//
//go:embed measured.txt
var measured string

// Measured is the file that Differences is from.
func Measured() string { return measured }

// Measurement is one difference; "" is that one of them has nothing there.
type Measurement struct{ What, Chrome, Gomium, SeenIn, Reference string }

// Differences are those of the last measurement.
func Differences() (out []Measurement) {
	ref := ""
	for line := range strings.Lines(measured) {
		line = strings.TrimRight(line, "\r\n")
		if r, ok := strings.CutPrefix(line, "# reference: "); ok {
			ref = r
		}
		if f := strings.Split(line, "\t"); len(f) == 4 && !strings.HasPrefix(line, "#") {
			out = append(out, Measurement{f[0], f[1], f[2], f[3], ref})
		}
	}
	return out
}
