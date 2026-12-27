package pdfview

import (
	"bytes"
	"compress/zlib"
	"context"
	"fmt"
	"strings"
	"testing"

	"gioui.org/widget/material"

	"godeep/kernel/prog"
)

func buildTestPDF(t *testing.T) []byte {
	t.Helper()

	// Page 1: uncompressed content stream with Tj, Td, TJ, and hex string.
	p1Stream := "BT /F1 12 Tf 72 720 Td (Hello \\(GoDeep\\)) Tj 0 -16 Td [(Pure) -200 (Go) -200 <504446>] TJ ET"

	// Page 2: FlateDecode zlib-compressed content stream with T* and '.
	p2Raw := "BT /F1 12 Tf (Second Page) Tj T* (Compressed with FlateDecode) Tj ET"
	var p2Buf bytes.Buffer
	zw := zlib.NewWriter(&p2Buf)
	if _, err := zw.Write([]byte(p2Raw)); err != nil {
		t.Fatalf("zlib write: %v", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zlib close: %v", err)
	}
	p2Compressed := p2Buf.Bytes()

	var pdf bytes.Buffer
	pdf.WriteString("%PDF-1.7\n")
	pdf.WriteString("1 0 obj\n<< /Type /Catalog /Pages 2 0 R >>\nendobj\n")
	pdf.WriteString("2 0 obj\n<< /Type /Pages /Kids [3 0 R 5 0 R] /Count 2 /MediaBox [0 0 612 792] >>\nendobj\n")
	pdf.WriteString("3 0 obj\n<< /Type /Page /Parent 2 0 R /Contents 4 0 R >>\nendobj\n")
	fmt.Fprintf(&pdf, "4 0 obj\n<< /Length %d >>\nstream\n%s\nendstream\nendobj\n", len(p1Stream), p1Stream)
	pdf.WriteString("5 0 obj\n<< /Type /Page /Parent 2 0 R /MediaBox [0 0 595 842] /Contents 6 0 R >>\nendobj\n")
	fmt.Fprintf(&pdf, "6 0 obj\n<< /Filter /FlateDecode /Length %d >>\nstream\n", len(p2Compressed))
	pdf.Write(p2Compressed)
	pdf.WriteString("\nendstream\nendobj\n")
	pdf.WriteString("7 0 obj\n<< /Title (GoDeep Manual) /Author (GoDeep Team) >>\nendobj\n")
	pdf.WriteString("trailer\n<< /Root 1 0 R /Info 7 0 R >>\n%%EOF\n")
	return pdf.Bytes()
}

func TestParseMultiPageAndFlateDecode(t *testing.T) {
	data := buildTestPDF(t)
	doc, err := Parse(data)
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	if doc.Version != "1.7" {
		t.Errorf("Version = %q, want 1.7", doc.Version)
	}
	if doc.Title != "GoDeep Manual" {
		t.Errorf("Title = %q, want GoDeep Manual", doc.Title)
	}
	if doc.Author != "GoDeep Team" {
		t.Errorf("Author = %q, want GoDeep Team", doc.Author)
	}
	if len(doc.Pages) != 2 {
		t.Fatalf("len(Pages) = %d, want 2", len(doc.Pages))
	}

	p1 := doc.Pages[0]
	if p1.Width != 612 || p1.Height != 792 {
		t.Errorf("Page 1 size = %.0fx%.0f, want 612x792", p1.Width, p1.Height)
	}
	if !strings.Contains(p1.Text, "Hello (GoDeep)") {
		t.Errorf("Page 1 missing literal string: %q", p1.Text)
	}
	if !strings.Contains(p1.Text, "Pure Go PDF") {
		t.Errorf("Page 1 missing TJ/hex text: %q", p1.Text)
	}

	p2 := doc.Pages[1]
	if p2.Width != 595 || p2.Height != 842 {
		t.Errorf("Page 2 size = %.0fx%.0f, want 595x842", p2.Width, p2.Height)
	}
	if !strings.Contains(p2.Text, "Second Page") || !strings.Contains(p2.Text, "Compressed with FlateDecode") {
		t.Errorf("Page 2 FlateDecode text mismatch: %q", p2.Text)
	}
}

func TestParseErrors(t *testing.T) {
	if _, err := Parse([]byte("not a pdf")); err == nil {
		t.Fatal("expected error for non-PDF input")
	}
	if _, err := Parse([]byte("%PDF-1.4\n%%EOF\n")); err == nil {
		t.Fatal("expected error for empty PDF with no objects")
	}
}

func TestProgRegistered(t *testing.T) {
	if _, ok := prog.Lookup("pdfview"); !ok {
		t.Fatal("pdfview program not registered via prog.Register")
	}
}

func TestRunCLI(t *testing.T) {
	data := buildTestPDF(t)
	readFn := func(string) ([]byte, error) { return data, nil }

	var infoBuf bytes.Buffer
	if err := RunWithReader(context.Background(), []string{"--info", "manual.pdf"}, readFn, &infoBuf); err != nil {
		t.Fatalf("--info error: %v", err)
	}
	if !strings.Contains(infoBuf.String(), "GoDeep Manual") || !strings.Contains(infoBuf.String(), "Pages:   2") {
		t.Fatalf("unexpected --info output:\n%s", infoBuf.String())
	}

	var p2Buf bytes.Buffer
	if err := RunWithReader(context.Background(), []string{"--page", "2", "manual.pdf"}, readFn, &p2Buf); err != nil {
		t.Fatalf("--page 2 error: %v", err)
	}
	if !strings.Contains(p2Buf.String(), "Compressed with FlateDecode") {
		t.Fatalf("unexpected --page 2 output:\n%s", p2Buf.String())
	}

	if err := RunWithReader(context.Background(), []string{"--page", "9", "manual.pdf"}, readFn, &bytes.Buffer{}); err == nil {
		t.Fatal("expected error for out-of-range page")
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := RunWithReader(ctx, []string{"manual.pdf"}, readFn, &bytes.Buffer{}); err != context.Canceled {
		t.Fatalf("cancelled RunWithReader = %v, want context.Canceled", err)
	}
}

func TestGioAppNavigationZoomAndSearch(t *testing.T) {
	data := buildTestPDF(t)
	app := NewGioApp(material.NewTheme(), GioOptions{
		ReadFile: func(string) ([]byte, error) { return data, nil },
	}, "manual.pdf")

	if app.ErrText() != "" {
		t.Fatalf("unexpected load error: %q", app.ErrText())
	}
	if app.Page() != 1 || app.PageCount() != 2 {
		t.Fatalf("Page=%d PageCount=%d, want 1/2", app.Page(), app.PageCount())
	}

	app.NextPage()
	if app.Page() != 2 {
		t.Fatalf("after NextPage, Page=%d, want 2", app.Page())
	}
	app.PrevPage()
	if app.Page() != 1 {
		t.Fatalf("after PrevPage, Page=%d, want 1", app.Page())
	}

	app.ZoomIn()
	if app.Zoom() != 115 {
		t.Fatalf("Zoom after ZoomIn = %d, want 115", app.Zoom())
	}
	app.ZoomOut()
	if app.Zoom() != 100 {
		t.Fatalf("Zoom after ZoomOut = %d, want 100", app.Zoom())
	}

	app.SetSearch("FlateDecode")
	if !app.SearchNext() {
		t.Fatal("SearchNext failed to find FlateDecode")
	}
	if app.Page() != 2 {
		t.Fatalf("SearchNext jumped to page %d, want 2", app.Page())
	}
}
