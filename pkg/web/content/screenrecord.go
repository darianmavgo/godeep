package content

import (
	"image"
	"time"

	"github.com/darianmavgo/puremedia/av1"
)

// Drawn counts the times that p looked different. waits says that it does again, which the
// window hasn't shown yet. Only the page's goroutine may ask.
func (p *Page) Drawn() (n int, waits bool) {
	return p.drawings, p.stylesDirty || p.boxDirty || p.frameDirty || len(p.motions.parts) > 0
}

// ScreenFile makes a film of pictures for the developer tools: AV1 in an MP4 file, without
// sound. One goroutine at a time may use it.
type ScreenFile struct {
	r    *recording
	out  []byte
	last *image.NRGBA
	at   time.Duration
}

// NewScreenFile returns an empty one.
func NewScreenFile() *ScreenFile {
	f := &ScreenFile{}
	f.r = &recording{video: true, mp4: true, videoBits: 2_500_000, av1: &av1.Encoder{}, say: func(a ...any) {
		if len(a) > 1 {
			if b, ok := a[1].([]byte); ok {
				f.out = append(f.out, b...)
			}
		}
	}}
	return f
}

// Add adds what is seen from at on, and returns what there is more of the file. All pictures
// have the size of the first one.
func (f *ScreenFile) Add(img *image.NRGBA, at time.Duration) []byte {
	f.last, f.at = img, at
	f.r.addPicture(img, at)
	if time.Since(f.r.sliced) >= time.Second {
		f.r.take("data")
	}
	return f.taken()
}

// End returns the rest of the file, whose last picture is seen until at.
func (f *ScreenFile) End(at time.Duration) []byte {
	if f.last != nil && at > f.at {
		f.r.addPicture(f.last, at)
	}
	f.r.take("end")
	return f.taken()
}

func (f *ScreenFile) taken() []byte {
	b := f.out
	f.out = nil
	return b
}
