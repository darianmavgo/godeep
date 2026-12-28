package content

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"godeep/pkg/web/fetch"
	"github.com/darianmavgo/gomium/web/mode"
)

// The rows limits.* say how much a page may have, as far as there is memory.
func TestRowsOfLimits(t *testing.T) {
	const gb = 1 << 30
	m := mode.Chromium()
	for _, c := range []struct {
		m           *mode.Mode
		frames, ans int
	}{
		{nil, 24, 32},
		{m, 24, 32},
		{m.On(mode.Computer{Memory: 16 * gb}), 409, 1024},
		{m.On(mode.Computer{Memory: 64 * gb}), 1000, 4096},
		{m.On(mode.Computer{Memory: 16 * gb}).With("limits.frames", "30").With("limits.answer_megabytes", "7"), 30, 7},
	} {
		f := fetch.New()
		f.SetMode(c.m)
		p := &Page{fetcher: f, frameCount: new(atomic.Int32)}
		if got := p.frameRoom(); got != c.frames {
			t.Errorf("%d frames, want %d", got, c.frames)
		}
		if got := f.MaxBody() >> 20; got != c.ans {
			t.Errorf("%d MB, want %d", got, c.ans)
		}
	}
}

// Frames count in the whole tab, give their place back, and may be in each other
// but not in themselves without end.
func TestFramesInFrames(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		switch n := strings.TrimPrefix(r.URL.Path, "/"); {
		case n == "self":
			_, _ = w.Write([]byte("<iframe src=/self></iframe>"))
		case n == "5":
			_, _ = w.Write([]byte("<p>end"))
		default:
			_, _ = w.Write([]byte("<iframe src=/" + string(n[0]+1) + "></iframe>"))
		}
	}))
	defer srv.Close()
	f := fetch.New()
	open := func(at string) *Page {
		p, err := LoadWithOptions(t.Context(), srv.URL+at, Options{Fetcher: f, ViewportWidth: 800, ViewportHeight: 600})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	p := open("/1")
	if got := p.frameCount.Load(); got != 4 {
		t.Errorf("%d frames in each other, want 4", got)
	}
	p.closeFrames()
	if got := p.frameCount.Load(); got != 0 {
		t.Errorf("%d frames after they are gone", got)
	}
	_ = p.Close()
	p = open("/self")
	if got := p.frameCount.Load(); got != 1 {
		t.Errorf("%d frames of a page in itself, want 1", got)
	}
	_ = p.Close()
	f.SetMode(mode.Chromium().With("limits.frames", "2"))
	p = open("/1")
	defer p.Close()
	if got := p.frameCount.Load(); got != 2 {
		t.Errorf("%d frames where 2 may be", got)
	}
}

func TestRowsOfMediaBuffers(t *testing.T) {
	f := fetch.New()
	f.SetMode(mode.Chromium().With("limits.video_buffer_megabytes", "20").With("limits.audio_buffer_megabytes", "3"))
	pl := &mediaPlayer{page: &Page{fetcher: f}}
	if v, a := (&mediaBuffer{pl: pl}).most()>>20, (&mediaBuffer{pl: pl, audio: true}).most()>>20; v != 20 || a != 3 {
		t.Errorf("%d and %d MB, want 20 and 3", v, a)
	}
}
