package godev

import (
	"testing"
	"time"
)

func TestParseLivenetArgs(t *testing.T) {
	f, err := parseLivenetArgs([]string{"github.com/golang/go", "--target", "10.0.0.5:5640", "--settle", "2s", "--out", "bin/livenet/gh", "--no-cache", "--json"})
	if err != nil {
		t.Fatalf("parseLivenetArgs: %v", err)
	}
	if f.url != "https://github.com/golang/go" {
		t.Fatalf("url = %q", f.url)
	}
	if f.target != "10.0.0.5:5640" || f.settle != 2*time.Second || f.outDir != "bin/livenet/gh" || !f.noCache || !f.asJSON {
		t.Fatalf("unexpected flags: %+v", f)
	}
}
