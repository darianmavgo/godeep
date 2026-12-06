package gooutside

import (
	"bytes"
	"compress/gzip"
	"io"
	"testing"
)

func TestGzipImage(t *testing.T) {
	img := make([]byte, 4096)
	copy(img[0x38:], "ARM\x64")
	gz, n, err := GzipImage(img)
	if err != nil || n != len(img) {
		t.Fatalf("raw Image: %d, %v", n, err)
	}
	zr, err := gzip.NewReader(bytes.NewReader(gz))
	if err != nil {
		t.Fatal(err)
	}
	if back, _ := io.ReadAll(zr); !bytes.Equal(back, img) {
		t.Fatal("doesn't decompress to the Image")
	}
	again, n, err := GzipImage(gz) // already gzipped: sent as is
	if err != nil || n != len(img) || !bytes.Equal(again, gz) {
		t.Fatalf("Image.gz: %d, %v", n, err)
	}
	if _, _, err := GzipImage([]byte("not a kernel, but long enough to have a header at 0x38 ......................")); err == nil {
		t.Fatal("took a non-Image")
	}
}
