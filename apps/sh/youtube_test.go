package sh

import (
	"io/fs"
	"testing"

	"godeep/fs/memfs"
	"godeep/pkg/youtube"
)

func TestResolveYouTubeToFit(t *testing.T) {
	// Sizes in bytes at each height, as resolved for a 3.5 hour video.
	sizes := map[int]int64{1080: 506, 720: 316, 480: 267, 360: 242, 240: 220, 144: 210}
	resolve := func(h int) (*youtube.Video, error) {
		return &youtube.Video{Title: "t", Video: &youtube.Stream{Height: h, ContentLength: sizes[h]}}, nil
	}
	for _, c := range []struct {
		max   int
		limit int64
		want  int // 0: refused
	}{{1080, 600, 1080}, {1080, 320, 720}, {1080, 250, 360}, {480, 320, 480}, {480, 250, 360}, {1080, 210, 144}, {1080, 100, 0}, {144, 100, 0}} {
		v, err := resolveYouTubeToFit(c.max, c.limit, resolve)
		if c.want == 0 {
			if err == nil {
				t.Errorf("max %d limit %d: got %dp, want an error", c.max, c.limit, v.Video.Height)
			}
			continue
		}
		if err != nil || v.Video.Height != c.want {
			t.Errorf("max %d limit %d: got %v, %v; want %dp", c.max, c.limit, v, err, c.want)
		}
	}
}

func TestRemoveOldYouTube(t *testing.T) {
	f := memfs.New("ram")
	for _, n := range []string{"youtube-a.mp4", "youtube-b.mp4", "notes.txt"} {
		if err := f.WriteFile(n, []byte("x")); err != nil {
			t.Fatal(err)
		}
	}
	removeOldYouTube(f)
	left, _ := fs.Glob(f, "*")
	if len(left) != 1 || left[0] != "notes.txt" {
		t.Fatalf("left %v, want only notes.txt", left)
	}
}
