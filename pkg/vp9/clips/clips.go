// Package clips holds short VP9 streams libvpx made, with the checksums of
// the pictures software gets from them: what the M1 Pro's hardware decoder
// is tested with. ffmpeg's decoder and libvpx's agree on all but resize,
// where the checksums are libvpx's (ffmpeg scales references its own way).
// They are 416x240 blends of testsrc2 and mandelbrot, but odd (350x198),
// 1080p (testsrc2) and resize (640x480 with noise, 480x360 from picture 60
// and 320x240 from picture 90, without a key picture):
//
//	vpxenc --ivf --threads=1 --cpu-used=2 --end-usage=q --cq-level=34 X -o NAME.ivf IN.y4m
//
//	main:      --passes=2 --auto-alt-ref=1 --lag-in-frames=16
//	segments:  --passes=2 --auto-alt-ref=1 --lag-in-frames=12 --aq-mode=2
//	cyclic:    --passes=1 --aq-mode=3 --end-usage=cbr --target-bitrate=300 --rt --lag-in-frames=0 --cpu-used=5
//	resilient: --passes=1 --error-resilient=1 --lag-in-frames=0
//	parallel:  --passes=1 --frame-parallel=1 --lag-in-frames=0 --sharpness=4
//	lossless:  --passes=1 --lossless=1 --lag-in-frames=0
//	odd:       --passes=2 --auto-alt-ref=1 --lag-in-frames=8
//	main10:    --passes=2 --auto-alt-ref=1 --lag-in-frames=8 --profile=2 --bit-depth=10
//	1080p:     --passes=2 --auto-alt-ref=1 --tile-columns=2 --tile-rows=1 --cq-level=40 --lag-in-frames=16
//	resize:    --passes=1 --rt --end-usage=cbr --target-bitrate=40 --resize-allowed=1 --resize-down=60
//	           --resize-up=90 --buf-sz=600 --buf-initial-sz=300 --buf-optimal-sz=400 --lag-in-frames=0
//	           --cpu-used=6 --kf-max-dist=9999
package clips

import (
	"embed"

	"godeep/pkg/h26x"
)

//go:embed *.ivf sums.txt
var files embed.FS

// All are the clips.
var All = h26x.Clips(files, ".ivf")
