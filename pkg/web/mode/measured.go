package mode

import (
	"embed"
	"strings"
	"sync"
)

// measured is what tools/modecheck -write wrote, a file for each mode that was
// measured: the differences that are left between Gomium in it and the browser it
// is named after, on the same pages of a server on one computer.
//
//go:embed measured
var measured embed.FS

// Measured is the files that Differences is from.
var Measured = sync.OnceValue(func() string {
	var all strings.Builder
	files, _ := measured.ReadDir("measured")
	for _, f := range files {
		b, _ := measured.ReadFile("measured/" + f.Name())
		all.Write(b)
	}
	return all.String()
})

// Measurement is one difference; "" is that one of them has nothing there.
type Measurement struct{ What, Chrome, Gomium, SeenIn, Reference string }

// Differences are those of the last measurement.
func Differences() (out []Measurement) {
	ref := ""
	for line := range strings.Lines(Measured()) {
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
