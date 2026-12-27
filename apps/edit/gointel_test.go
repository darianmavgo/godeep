package edit

import (
	"context"
	"os"
	"strings"
	"testing"

	"gioui.org/widget/material"
)

func TestGoIntelSameFileTypes(t *testing.T) {
	src := `package demo

// Widget represents a UI widget.
type Widget struct {
	// Title is shown in the header.
	Title string
}

// Render draws the widget.
func (w *Widget) Render(scale int) string {
	return w.Title
}

func use() {
	var w Widget
	_ = w.Render(2)
}
`
	// Cursor on "Render" in "_ = w.Render(2)" (line 16, col 9).
	res, ok := GoDefinition(context.Background(), "/proj/demo.go", src, 16, 9, nil, nil)
	if !ok {
		t.Fatal("GoDefinition failed to resolve method Render")
	}
	if !res.Hover.Typed {
		t.Error("expected go/types resolution (Typed=true)")
	}
	if res.Location.Path != "/proj/demo.go" || res.Location.Line != 10 {
		t.Fatalf("got location %+v, want /proj/demo.go:10", res.Location)
	}
	if !strings.Contains(res.Hover.Signature, "Render(scale int) string") {
		t.Errorf("unexpected signature: %q", res.Hover.Signature)
	}
	if res.Hover.Doc != "Render draws the widget." {
		t.Errorf("got doc %q, want %q", res.Hover.Doc, "Render draws the widget.")
	}

	// Cursor on "Widget" in "var w Widget" (line 15, col 9).
	info, ok := GoHover(context.Background(), "/proj/demo.go", src, 15, 9, nil, nil)
	if !ok {
		t.Fatal("GoHover failed to resolve type Widget")
	}
	if info.Location.Line != 4 {
		t.Errorf("got line %d, want 4", info.Location.Line)
	}
	if info.Doc != "Widget represents a UI widget." {
		t.Errorf("got doc %q, want %q", info.Doc, "Widget represents a UI widget.")
	}

	// Cursor on local variable "w" in "_ = w.Render(2)" (line 16, col 6).
	locInfo, ok := GoHover(context.Background(), "/proj/demo.go", src, 16, 6, nil, nil)
	if !ok {
		t.Fatal("GoHover failed to resolve local var w")
	}
	if locInfo.Location.Line != 15 {
		t.Errorf("got local var line %d, want 15", locInfo.Location.Line)
	}
	if !strings.Contains(locInfo.Signature, "var w Widget") {
		t.Errorf("unexpected local var signature: %q", locInfo.Signature)
	}
}

func TestGoIntelCrossFileSamePackage(t *testing.T) {
	mainSrc := `package demo

func caller() int {
	return Helper(42)
}
`
	helperSrc := `package demo

// Helper doubles its input.
func Helper(n int) int {
	return n * 2
}
`
	files := []string{"/proj/main.go", "/proj/helper.go"}
	readFile := func(p string) ([]byte, error) {
		switch p {
		case "/proj/main.go":
			return []byte(mainSrc), nil
		case "/proj/helper.go":
			return []byte(helperSrc), nil
		default:
			return nil, os.ErrNotExist
		}
	}

	// Cursor on "Helper" at line 4, col 10.
	res, ok := GoDefinition(context.Background(), "/proj/main.go", mainSrc, 4, 10, files, readFile)
	if !ok {
		t.Fatal("GoDefinition failed across sibling package files")
	}
	if res.Location.Path != "/proj/helper.go" || res.Location.Line != 4 {
		t.Fatalf("got location %+v, want /proj/helper.go:4", res.Location)
	}
	if res.Hover.Doc != "Helper doubles its input." {
		t.Errorf("got doc %q, want %q", res.Hover.Doc, "Helper doubles its input.")
	}
}

func TestGoIntelWorkspaceASTFallback(t *testing.T) {
	mainSrc := `package main

import "example.com/proj/util"

func main() {
	_ = util.Greet("godeep")
}
`
	utilSrc := `package util

// Greet returns a greeting string.
func Greet(name string) string {
	return "hi " + name
}
`
	files := []string{"/proj/main.go", "/proj/util/greet.go"}
	readFile := func(p string) ([]byte, error) {
		switch p {
		case "/proj/main.go":
			return []byte(mainSrc), nil
		case "/proj/util/greet.go":
			return []byte(utilSrc), nil
		default:
			return nil, os.ErrNotExist
		}
	}

	// Cursor on "Greet" at line 6, col 12.
	res, ok := GoDefinition(context.Background(), "/proj/main.go", mainSrc, 6, 12, files, readFile)
	if !ok {
		t.Fatal("GoDefinition failed on cross-package workspace AST fallback")
	}
	if res.Location.Path != "/proj/util/greet.go" || res.Location.Line != 4 {
		t.Fatalf("got location %+v, want /proj/util/greet.go:4", res.Location)
	}
	if !strings.Contains(res.Hover.Signature, "func Greet(name string) string") {
		t.Errorf("unexpected signature: %q", res.Hover.Signature)
	}
	if res.Hover.Doc != "Greet returns a greeting string." {
		t.Errorf("got doc %q, want %q", res.Hover.Doc, "Greet returns a greeting string.")
	}
}

func TestGoIntelCancelledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, ok := GoDefinition(ctx, "/proj/a.go", "package a\nfunc F() {}\n", 2, 6, nil, nil); ok {
		t.Fatal("expected false on cancelled context")
	}
}

func TestGioAppGotoDefinitionAndHover(t *testing.T) {
	mainSrc := `package demo

func entry() int {
	return Compute(7)
}
`
	mathSrc := `package demo

// Compute squares x.
func Compute(x int) int {
	return x * x
}
`
	files := []string{"/proj/main.go", "/proj/math.go"}
	readFile := func(p string) ([]byte, error) {
		switch p {
		case "/proj/main.go":
			return []byte(mainSrc), nil
		case "/proj/math.go":
			return []byte(mathSrc), nil
		default:
			return nil, os.ErrNotExist
		}
	}
	app := NewGioApp(material.NewTheme(), GioOptions{
		RootDir:   "/proj",
		ReadFile:  readFile,
		ListFiles: func(string) ([]string, error) { return files, nil },
	}, "/proj/main.go")

	// Move caret onto "Compute" (line 4, col 10 -> 0-based line 3, col 9).
	app.JumpToLine(4, 10)

	if !app.HoverSymbol() {
		t.Fatalf("HoverSymbol failed: status=%q", app.Status())
	}
	info, open := app.HoverInfo()
	if !open {
		t.Fatal("expected hover bar to be open")
	}
	if !strings.Contains(info.Signature, "Compute(x int) int") {
		t.Errorf("unexpected hover signature: %q", info.Signature)
	}
	if info.Doc != "Compute squares x." {
		t.Errorf("unexpected hover doc: %q", info.Doc)
	}
	app.CloseHover()
	if _, open := app.HoverInfo(); open {
		t.Fatal("expected hover bar to be closed after CloseHover")
	}

	if !app.GotoDefinition() {
		t.Fatalf("GotoDefinition failed: status=%q", app.Status())
	}
	if got := app.tab().path; got != "/proj/math.go" {
		t.Fatalf("active tab path = %q, want /proj/math.go", got)
	}
	caret, _ := app.tab().ed.Selection()
	line, _ := lineColForRuneOffset(app.tab().ed.Text(), caret)
	if line != 4 {
		t.Fatalf("caret line = %d, want 4", line)
	}
}
