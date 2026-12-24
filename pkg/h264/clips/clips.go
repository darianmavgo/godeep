// Package clips holds short H.264 streams x264 made, with the checksums of
// the pictures ffmpeg's software decoder gets from them: what the M1 Pro's
// hardware decoder is tested with. All are 320x240 blends of testsrc2 and
// mandelbrot with a fade, for weighted prediction, but 1080p and the upright ones (testsrc2):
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
//	upright, upright720: the same with -crf 30, 1080x1920 and 720x1280
package clips

import (
	"embed"

	"godeep/pkg/h26x"
)

//go:embed *.h264 sums.txt
var files embed.FS

// All are the clips.
var All = h26x.Clips(files, ".h264")
