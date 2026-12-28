package content

import (
	"bytes"
	"image"
	"testing"
	"time"

	"github.com/darianmavgo/puremedia/mp4"
	"github.com/darianmavgo/puremedia/yuv"
)

// TestScreenFile films a dark picture that becomes a light one.
func TestScreenFile(t *testing.T) {
	f := NewScreenFile()
	var file []byte
	for i := range 10 {
		img := image.NewNRGBA(image.Rect(0, 0, 160, 120))
		for j := range img.Pix {
			if img.Pix[j] = 30; i >= 5 || j%4 == 3 {
				img.Pix[j] = 255
			}
		}
		file = append(file, f.Add(img, time.Duration(i)*100*time.Millisecond)...)
	}
	file = append(file, f.End(2*time.Second)...)
	m, err := mp4.Open(bytes.NewReader(file), int64(len(file)))
	if err != nil || len(m.Tracks) != 1 || m.Tracks[0].Codec != "av01" {
		t.Fatal(err, len(file))
	}
	var light []byte
	d := newAV1Decoder(func(im *yuv.Image) error {
		if im.Width != 160 || im.Height != 120 {
			t.Errorf("%d by %d", im.Width, im.Height)
		}
		light = append(light, im.Y[50*im.Stride+50])
		return nil
	})
	samples := samplesOf(m.Tracks[0], file, forever, 0)
	for _, s := range samples {
		if err := d.DecodeAt(t.Context(), s.data, s.show); err != nil {
			t.Fatal(err)
		}
	}
	if len(light) != 11 || light[0] > 70 || light[4] > 70 || light[5] < 200 || light[10] < 200 {
		t.Errorf("light %v", light)
	}
	if last := samples[len(samples)-1].show; last < 1900*time.Millisecond {
		t.Errorf("the last picture is at %v", last)
	}
}
