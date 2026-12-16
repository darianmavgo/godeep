// Package clips holds two ProRes frames made by ffmpeg (prores_ks): what
// the software decoder is tested with, and what the M1 Pro's hardware
// decoder is given in its self-test.
//
//	ffmpeg -f lavfi -i testsrc2=s=320x240 -frames:v 1 -c:v prores_ks -profile:v 3 -pix_fmt yuv422p10le a.mov
//	ffmpeg -f lavfi -i mandelbrot=s=330x250 -frames:v 1 -c:v prores_ks -profile:v 4 -pix_fmt yuv444p10le b.mov
//	ffmpeg -i a.mov -c copy -f rawvideo 422hq.prores
package clips

import _ "embed"

// HQ422 is a 320x240 4:2:2 HQ frame, P4444 a 330x250 4:4:4 one.
var (
	//go:embed 422hq.prores
	HQ422 []byte
	//go:embed 4444.prores
	P4444 []byte
)
