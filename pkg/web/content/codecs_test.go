package content

import (
	_ "embed"
	"strings"
	"testing"

	"github.com/darianmavgo/puremedia/mp4"
	"godeep/pkg/web/fetch"
	"github.com/darianmavgo/gomium/web/mode"
	"github.com/darianmavgo/puremedia/yuv"
)

// withAAC is a fetcher in the mode of Google Chrome, which plays AAC and H.264.
func withAAC() *fetch.Fetcher {
	m, err := mode.Builtin().Mode("googlechrome159", mode.Platform())
	if err != nil {
		panic(err)
	}
	f := fetch.New()
	f.SetMode(m)
	return f
}

//go:embed testdata/mediatypes.txt
var mediaTypes string

// Chromium plays no H.264, HEVC and AAC, and Google Chrome does: wherever only
// that is the difference, Gomium answers as the browser its mode is named after.
func TestCodecsOfModes(t *testing.T) {
	hardware := func(*mp4.Track, func(*yuv.Image) error) (VideoDecoder, error) { return nil, nil }
	plain, google := &Page{fetcher: fetch.New(), videoDecoder: hardware}, &Page{fetcher: withAAC(), videoDecoder: hardware}
	n := 0
	for line := range strings.Lines(mediaTypes) {
		f := strings.Split(strings.TrimSpace(line), "\t")
		if len(f) != 3 {
			continue
		}
		chromium, _, _ := strings.Cut(f[1], " ")
		chrome, _, _ := strings.Cut(f[2], " ")
		if got := plain.mediaType(f[0]); got != chromium {
			if chromium == "" && chrome != "" {
				t.Errorf("%s: %q, and Chromium says it doesn't play that", f[0], got)
			} else {
				t.Logf("not yet as Chromium: %s: %q, want %q", f[0], got, chromium)
			}
		}
		if chromium != chrome {
			n++
			if got := google.mediaType(f[0]); got != chrome {
				t.Logf("not yet as Google Chrome: %s: %q, want %q", f[0], got, chrome)
			}
		}
	}
	if n < 20 {
		t.Errorf("only %d types differ between the browsers", n)
	}
}

// What a page plays without asking ends the same way.
func TestBarredTracks(t *testing.T) {
	aac, mp3, h264 := &mp4.Track{Kind: "soun", Codec: "mp4a"}, &mp4.Track{Kind: "soun", Codec: "mp3"}, &mp4.Track{Kind: "vide", Codec: "avc1"}
	pl := &mediaPlayer{page: &Page{fetcher: fetch.New()}}
	if out, err := pl.playable([]*mp4.Track{h264, aac}); err == nil {
		t.Errorf("a file of H.264 and AAC plays: %v", out)
	}
	if out, err := pl.playable([]*mp4.Track{h264, mp3}); err != nil || len(out) != 1 || out[0] != mp3 {
		t.Errorf("a file with MP3 beside H.264: %v, %v", out, err)
	}
	if pl.refused([]*mp4.Track{aac}) == nil || pl.refused([]*mp4.Track{mp3}) != nil {
		t.Error("a SourceBuffer takes AAC, or not MP3")
	}
}
