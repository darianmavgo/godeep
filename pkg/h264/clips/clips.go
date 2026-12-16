// Package clips holds short H.264 streams x264 made, with the checksums of
// the pictures ffmpeg's software decoder gets from them: what the M1 Pro's
// hardware decoder is tested with. All are 320x240 blends of testsrc2 and
// mandelbrot with a fade, for weighted prediction, but 1080p (testsrc2):
//
//	ffmpeg -f lavfi -i testsrc2=size=320x240:rate=25 -f lavfi -i mandelbrot=size=320x240:rate=25 \
//	  -filter_complex "[0][1]blend=all_mode=average,fade=t=in:s=0:n=8,format=yuv420p" -frames:v N -c:v libx264 \
//	  -profile:v P -crf 26 -x264-params X -bsf:v filter_units=remove_types=6 -f h264 NAME.h264
//
//	baseline: slices=3:ref=3:keyint=250
//	main:     bframes=3:b-pyramid=normal:ref=4:weightp=2:weightb=1:direct=temporal:keyint=10
//	high:     bframes=3:ref=4:weightp=2:direct=spatial:8x8dct=1:cqm=jvt:slices=2:keyint=250:deblock=-2,2
//	high10:   bframes=2:ref=3:keyint=250 (yuv420p10le)
//	1080p:    bframes=2:ref=2:keyint=250, 1920x1080
package clips

import (
	"embed"
	"fmt"
	"strings"
)

//go:embed *.h264 sums.txt
var files embed.FS

// Sum is the CRC-32 of a picture's planes as NV12, or P010 for 10 bits.
type Sum struct{ Y, CbCr uint32 }

// Clip is one stream and its pictures in display order.
type Clip struct {
	Name string
	Data []byte
	Sums []Sum
}

// All are the clips.
var All = load()

func load() []Clip {
	var out []Clip
	sums, _ := files.ReadFile("sums.txt")
	for _, l := range strings.Split(strings.TrimSpace(string(sums)), "\n") {
		var name string
		var s Sum
		if _, err := fmt.Sscanf(l, "%s %x %x", &name, &s.Y, &s.CbCr); err != nil {
			panic("clips: sums.txt: " + err.Error())
		}
		if n := len(out); n == 0 || out[n-1].Name != name {
			b, err := files.ReadFile(name + ".h264")
			if err != nil {
				panic(err)
			}
			out = append(out, Clip{Name: name, Data: b})
		}
		out[len(out)-1].Sums = append(out[len(out)-1].Sums, s)
	}
	return out
}
