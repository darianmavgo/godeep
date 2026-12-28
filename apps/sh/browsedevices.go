package sh

import (
	"context"
	"errors"
	"time"

	"godeep/drivers/apple/aop"
	"godeep/drivers/apple/isp"
	"github.com/darianmavgo/gomium/web/content"
	"github.com/darianmavgo/puremedia/yuv"
)

// pageDevices are the machine's camera and microphones as Gomium's pages have
// them, once the person allows it. Only the Mac without another system under it
// has drivers for them.
type pageDevices struct{ env Env }

func (d pageDevices) EnumerateDevices() []content.MediaTrackDesc {
	if d.env.Dev == nil {
		return nil
	}
	var out []content.MediaTrackDesc
	if mic, ok := find[*aop.Mic](d.env); ok && mic != nil {
		out = append(out, content.MediaTrackDesc{ID: "aop-mic", Kind: "audioinput", Label: "MacBook Pro Microphone"})
	}
	if cam, ok := find[*isp.Camera](d.env); ok && cam != nil {
		out = append(out, content.MediaTrackDesc{ID: "isp-camera", Kind: "videoinput", Label: "FaceTime HD Camera"})
	}
	return out
}

func (d pageDevices) StreamMicrophone(ctx context.Context, _ string, f func([]float32, int, int) bool) error {
	mic, ok := find[*aop.Mic](d.env)
	if !ok || mic == nil {
		return errors.New("no microphone")
	}
	channels, rate := mic.Format()
	return mic.Record(ctx, func(samples []float32) bool { return f(samples, channels, rate) })
}

func (d pageDevices) StreamCamera(ctx context.Context, _ string, f func(*yuv.Image) bool) error {
	cam, ok := find[*isp.Camera](d.env)
	if !ok || cam == nil {
		return errors.New("no camera")
	}
	var first time.Time
	return cam.Stream(ctx, func(fr isp.Frame) bool {
		im := frameImage(fr)
		if im == nil {
			return true
		}
		if first.IsZero() {
			first = fr.At
		}
		im.At = max(0, fr.At.Sub(first))
		return f(im)
	})
}

// frameImage is a camera's picture as the page draws them, nil if it isn't whole.
func frameImage(fr isp.Frame) *yuv.Image {
	stride, rows := fr.StrideUV, (fr.Height+1)/2
	if stride <= 0 {
		stride = fr.StrideY
	}
	luma := fr.StrideY * fr.Height
	if fr.Width <= 0 || fr.Height <= 0 || fr.StrideY < fr.Width || stride < fr.Width || len(fr.NV12) < luma+stride*rows {
		return nil
	}
	chroma := fr.NV12[luma : luma+stride*rows]
	if stride != fr.StrideY { // yuv.Image has one for both
		same := make([]byte, fr.StrideY*rows)
		for y := range rows {
			copy(same[y*fr.StrideY:(y+1)*fr.StrideY], chroma[y*stride:(y+1)*stride])
		}
		chroma = same
	}
	return &yuv.Image{Width: fr.Width, Height: fr.Height, Depth: 8, Stride: fr.StrideY, Y: fr.NV12[:luma], CbCr: chroma, Matrix: 6}
}
