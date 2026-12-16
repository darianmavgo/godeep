// Package clips holds short H.265 streams x265 made, with the checksums of
// the pictures ffmpeg's software decoder gets from them: what the M1 Pro's
// hardware decoder is tested with. All are 416x240 blends of testsrc2 and
// mandelbrot with a fade, for weighted prediction, but 1080p (testsrc2):
//
//	ffmpeg -f lavfi -i testsrc2=size=416x240:rate=25 -f lavfi -i mandelbrot=size=416x240:rate=25 \
//	  -filter_complex "[0][1]blend=all_mode=average,fade=t=in:s=0:n=8,format=yuv420p" -frames:v N -c:v libx265 \
//	  -crf 26 -x265-params X -bsf:v filter_units=remove_types=39-40 -f hevc NAME.h265
//
//	main:      bframes=3:ref=3:keyint=8:min-keyint=8:scenecut=0:open-gop=1:weightp=1:weightb=1
//	nocontrol: bframes=2:ref=3:no-sao=1:no-strong-intra-smoothing=1:weightp=0 (no deblocking parameters:
//	           Linux's driver leaves deblocking out)
//	weights:   bframes=2:ref=3:weightp=1:weightb=1
//	scaling:   scaling-list=default:bframes=2:weightp=0:ctu=32
//	small:     ctu=16:min-cu-size=8:amp=1:rect=1:tskip=1:bframes=2:weightp=0:cu-lossless=1:constrained-intra=1
//	slices:    slices=3:bframes=2:weightp=0
//	1080p:     bframes=2:ref=2, 1920x1080
//
// Not covered, for want of an encoder that makes them: 10 bits and tiles.
package clips

import (
	"embed"

	"godeep/pkg/h26x"
)

//go:embed *.h265 sums.txt
var files embed.FS

// All are the clips.
var All = h26x.Clips(files, ".h265")
