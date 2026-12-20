package edit

import (
	"image"
	"image/color"
	"strings"
	"testing"
	"time"

	ginput "gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"godeep/pkg/panel"
)

func TestDetectLangAndHighlightLossless(t *testing.T) {
	cases := []struct {
		path string
		lang Lang
		line string
		want TokenKind
	}{
		{"main.go", LangGo, `func main() { x := 42 // hi "str" }`, TokKeyword},
		{"notes.md", LangMarkdown, "# Daily Driver Plan", TokHeading},
		{"config.json", LangJSON, `  "charge_limit": 80,`, TokKey},
		{"schema.sql", LangSQL, `SELECT count(*) FROM web_bookmarks -- total`, TokKeyword},
		{"readme.txt", LangPlain, "plain text", TokPlain},
	}
	for _, tc := range cases {
		if got := DetectLang(tc.path); got != tc.lang {
			t.Errorf("DetectLang(%q) = %v, want %v", tc.path, got, tc.lang)
		}
		toks := HighlightLine(tc.lang, tc.line)
		var rebuilt strings.Builder
		sawWant := false
		for _, tok := range toks {
			rebuilt.WriteString(tok.Text)
			if tok.Kind == tc.want {
				sawWant = true
			}
		}
		if rebuilt.String() != tc.line {
			t.Errorf("%v HighlightLine not lossless: got %q, want %q", tc.lang, rebuilt.String(), tc.line)
		}
		if !sawWant {
			t.Errorf("%v HighlightLine(%q) missing expected token kind %v in %+v", tc.lang, tc.line, tc.want, toks)
		}
	}
}

func TestGioAppRenderDirtyAndSave(t *testing.T) {
	th := panel.Theme(
		color.NRGBA{R: 0x1a, G: 0x1b, B: 0x26, A: 0xff},
		color.NRGBA{R: 0xc0, G: 0xca, B: 0xf5, A: 0xff},
		color.NRGBA{R: 0x7a, G: 0xa2, B: 0xf7, A: 0xff},
		nil, nil,
	)

	var savedPath string
	var savedBody string
	app := NewGioApp(th, GioOptions{
		ReadFile: func(p string) ([]byte, error) {
			return []byte("package main\n\nfunc main() {}\n"), nil
		},
		WriteFile: func(p string, data []byte) error {
			savedPath = p
			savedBody = string(data)
			return nil
		},
	}, "/ram/main.go")

	if app.Lang() != LangGo {
		t.Fatalf("Lang() = %v, want Go", app.Lang())
	}
	if app.Dirty() {
		t.Fatal("freshly loaded buffer should not be dirty")
	}

	var router ginput.Router
	var ops op.Ops
	render := func() {
		ops.Reset()
		gtx := layout.Context{
			Ops:         &ops,
			Now:         time.Unix(1, 0),
			Source:      router.Source(),
			Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Exact(image.Pt(720, 480)),
		}
		app.Frame(gtx)
		router.Frame(&ops)
	}

	// Render edit mode and syntax-highlighted mode without panicking.
	render()
	app.SetPreviewMode(true)
	render()
	app.SetPreviewMode(false)
	render()

	// Edit buffer -> dirty becomes true.
	app.SetText("package main\n\nfunc main() { println(\"hi\") }\n")
	render()
	if !app.Dirty() {
		t.Fatal("expected Dirty() after SetText")
	}

	// Cmd+S saves via WriteFile and clears Dirty().
	router.Queue(
		key.Event{Name: "S", Modifiers: key.ModShortcut, State: key.Press},
		key.Event{Name: "S", Modifiers: key.ModShortcut, State: key.Release},
	)
	render()
	if app.Dirty() {
		t.Fatal("expected Dirty() == false after Cmd+S save")
	}
	if savedPath != "/ram/main.go" || !strings.Contains(savedBody, `println("hi")`) {
		t.Fatalf("unexpected saved result: path=%q body=%q", savedPath, savedBody)
	}
}
