package kernel

import (
	"bytes"
	"compress/gzip"
	"testing"
)

func TestImageHas(t *testing.T) {
	const commit = "0123abcd"
	for _, at := range []int{0, 5, 1<<20 - 9, 1<<20 - 4, 1 << 20, 2<<20 - 8, 3<<20 - 8} {
		img := make([]byte, 3<<20)
		copy(img[at:], commit)
		var z bytes.Buffer
		w := gzip.NewWriter(&z)
		w.Write(img)
		w.Close()
		if !imageHas(t.Context(), bytes.NewReader(z.Bytes()), commit) {
			t.Errorf("not found at %d", at)
		}
		if imageHas(t.Context(), bytes.NewReader(z.Bytes()), "0123abce") {
			t.Errorf("another commit is found, with ours at %d", at)
		}
	}
	if imageHas(t.Context(), bytes.NewReader([]byte("no gzip")), commit) {
		t.Error("found in what is no gzip")
	}
}
