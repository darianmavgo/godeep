package h26x

import (
	"fmt"
	"io/fs"
	"strings"
)

// Sum is the CRC-32 of a picture's planes as NV12, or P010 for 10 bits.
type Sum struct{ Y, CbCr uint32 }

// Clip is a test stream and its pictures in display order.
type Clip struct {
	Name string
	Data []byte
	Sums []Sum
}

// Clips reads sums.txt, a line of name and two checksums for each picture,
// and the streams it names from files.
func Clips(files fs.FS, ext string) []Clip {
	var out []Clip
	sums, err := fs.ReadFile(files, "sums.txt")
	if err != nil {
		panic(err)
	}
	for _, l := range strings.Split(strings.TrimSpace(string(sums)), "\n") {
		var name string
		var s Sum
		if _, err := fmt.Sscanf(l, "%s %x %x", &name, &s.Y, &s.CbCr); err != nil {
			panic("sums.txt: " + err.Error())
		}
		if n := len(out); n == 0 || out[n-1].Name != name {
			b, err := fs.ReadFile(files, name+ext)
			if err != nil {
				panic(err)
			}
			out = append(out, Clip{Name: name, Data: b})
		}
		out[len(out)-1].Sums = append(out[len(out)-1].Sums, s)
	}
	return out
}
