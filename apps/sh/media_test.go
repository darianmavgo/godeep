package sh

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"

	"godeep/fs/memfs"
	"godeep/kernel/vfs"
)

func TestViewAndBrowse(t *testing.T) {
	ctx := context.Background()
	ns := vfs.New(ctx, nil)
	ram := memfs.New("ram")

	// Write a tiny 4x4 PNG to ram:/pic.png.
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	img.Set(0, 0, color.RGBA{0xff, 0, 0, 0xff})
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, img); err != nil {
		t.Fatal(err)
	}
	if err := ram.WriteFile("pic.png", pngBuf.Bytes()); err != nil {
		t.Fatal(err)
	}

	// Write a tiny HTML document to ram:/index.html.
	htmlDoc := `<html><head><title>Mavgo Docs</title><style>body{color:red}</style></head>
<body><h1>Hello Mavgo</h1><p>Pure Go &amp; zero cgo.</p><a href="/next">Next</a></body></html>`
	if err := ram.WriteFile("index.html", []byte(htmlDoc)); err != nil {
		t.Fatal(err)
	}
	ns.Mount("ram", ram)

	var out bytes.Buffer
	env := Env{FS: ns, Sh: NewState(), Out: &out}

	// 1. view /ram/pic.png (headless metadata output).
	if err := runLine(ctx, env, nil, "view /ram/pic.png"); err != nil {
		t.Fatalf("view png failed: %v", err)
	}
	if got := out.String(); !strings.Contains(got, "png 4x4") {
		t.Fatalf("view output = %q, want png 4x4", got)
	}

	// 2. A page without a window: its document. With neither, it says so.
	out.Reset()
	if err := runLine(ctx, env, nil, "browse --dump-dom --timeout=20 /ram/index.html"); err != nil {
		t.Fatalf("browse html failed: %v", err)
	}
	if got := out.String(); !strings.Contains(got, "<title>Mavgo Docs</title>") || !strings.Contains(got, "<p>Pure Go &amp; zero cgo.</p>") {
		t.Fatalf("browse output = %q", got)
	}
	if err := runLine(ctx, env, nil, "browse /ram/index.html"); err == nil {
		t.Error("browse opened a window without a desktop")
	}
}
