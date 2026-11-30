package webbrowser

import (
	"bytes"
	"context"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"
)

func TestDetectAndParseHTML(t *testing.T) {
	raw := []byte(`<!DOCTYPE html><html><head><title>GoDeep Test</title></head><body><h1>Hello</h1><p>World <a href="/x">link</a></p></body></html>`)
	doc, err := DetectAndParse("index.html", raw)
	if err != nil {
		t.Fatalf("DetectAndParse: %v", err)
	}
	if doc.Kind != KindHTML {
		t.Fatalf("got kind %v, want html", doc.Kind)
	}
	if doc.Title != "GoDeep Test" {
		t.Fatalf("got title %q, want GoDeep Test", doc.Title)
	}
	var out bytes.Buffer
	if err := RenderText(&out, doc); err != nil {
		t.Fatalf("RenderText: %v", err)
	}
	if !strings.Contains(out.String(), "Hello") || !strings.Contains(out.String(), "World") {
		t.Fatalf("unexpected rendered output: %s", out.String())
	}
}

func TestDetectAndParsePNG(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 4, 3))
	img.Set(0, 0, color.RGBA{255, 0, 0, 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	doc, err := DetectAndParse("logo.png", buf.Bytes())
	if err != nil {
		t.Fatalf("DetectAndParse: %v", err)
	}
	if doc.Kind != KindImage || doc.Format != "png" {
		t.Fatalf("got kind=%v format=%q, want image/png", doc.Kind, doc.Format)
	}
	if doc.Image == nil || doc.Image.Bounds().Dx() != 4 || doc.Image.Bounds().Dy() != 3 {
		t.Fatalf("unexpected image bounds: %v", doc.Image)
	}
}

func TestDetectAndParsePDF(t *testing.T) {
	raw := []byte("%PDF-1.7\n1 0 obj << /Type /Pages >> endobj\n2 0 obj << /Type /Page >> endobj\n")
	doc, err := DetectAndParse("manual.pdf", raw)
	if err != nil {
		t.Fatalf("DetectAndParse: %v", err)
	}
	if doc.Kind != KindPDF || doc.Format != "pdf-1.7" {
		t.Fatalf("got kind=%v format=%q, want pdf/pdf-1.7", doc.Kind, doc.Format)
	}
}

func TestDetectAndParseSQLite(t *testing.T) {
	hdr := make([]byte, 100)
	copy(hdr[:16], "SQLite format 3\x00")
	binary.BigEndian.PutUint16(hdr[16:18], 4096)
	binary.BigEndian.PutUint32(hdr[28:32], 12)
	binary.BigEndian.PutUint32(hdr[56:60], 1)
	doc, err := DetectAndParse("app.db", hdr)
	if err != nil {
		t.Fatalf("DetectAndParse: %v", err)
	}
	if doc.Kind != KindSQLite {
		t.Fatalf("got kind=%v, want sqlite3", doc.Kind)
	}
	if !strings.Contains(doc.Lines[1].Text, "4096") {
		t.Fatalf("expected page size 4096 in %q", doc.Lines[1].Text)
	}
}

func TestOpenLocalAndFileURL(t *testing.T) {
	readLocal := func(path string) ([]byte, error) {
		return []byte("hello from " + path), nil
	}
	doc, err := Open(context.Background(), "file:///notes.txt", readLocal, nil)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if doc.Kind != KindText || !strings.Contains(doc.Lines[0].Text, "/notes.txt") {
		t.Fatalf("unexpected doc: %+v", doc)
	}
}
