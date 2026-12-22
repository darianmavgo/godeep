package edit

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"io/fs"
	"strings"
	"testing"
	"time"

	ginput "gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"gioui.org/widget/material"

	"godeep/pkg/panel"
)

func testTheme() *material.Theme {
	return panel.Theme(
		color.NRGBA{R: 0x1a, G: 0x1b, B: 0x26, A: 0xff},
		color.NRGBA{R: 0xc0, G: 0xca, B: 0xf5, A: 0xff},
		color.NRGBA{R: 0x7a, G: 0xa2, B: 0xf7, A: 0xff},
		nil, nil,
	)
}

type gioHarness struct {
	app    *GioApp
	router ginput.Router
	ops    op.Ops
	now    time.Time
}

func newGioHarness(app *GioApp) *gioHarness {
	return &gioHarness{
		app: app,
		now: time.Unix(100, 0),
	}
}

func (h *gioHarness) render() {
	h.ops.Reset()
	gtx := layout.Context{
		Ops:         &h.ops,
		Now:         h.now,
		Source:      h.router.Source(),
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(image.Pt(960, 600)),
	}
	h.app.Frame(gtx)
	h.router.Frame(&h.ops)
}

func (h *gioHarness) press(name key.Name, mods key.Modifiers) {
	h.router.Queue(
		key.Event{Name: name, Modifiers: mods, State: key.Press},
		key.Event{Name: name, Modifiers: mods, State: key.Release},
	)
	h.render()
}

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

func TestHistoryCoalescingAndUndoRedo(t *testing.T) {
	h := NewHistory("")
	t0 := time.Unix(10, 0)

	// Consecutive single-rune typing within 750ms coalesces into one undo step.
	h.Record("f", 1, 1, t0)
	h.Record("fo", 2, 2, t0.Add(100*time.Millisecond))
	h.Record("foo", 3, 3, t0.Add(200*time.Millisecond))
	if h.UndoLen() != 1 {
		t.Fatalf("expected 1 coalesced undo entry, got %d", h.UndoLen())
	}

	// Space breaks coalescing; next word starts a new checkpoint.
	h.Record("foo ", 4, 4, t0.Add(300*time.Millisecond))
	h.Record("foo b", 5, 5, t0.Add(400*time.Millisecond))
	h.Record("foo bar", 7, 7, t0.Add(500*time.Millisecond)) // multi-rune edit -> new checkpoint

	// Consecutive backspaces within coalesce window coalesce together.
	tDel := t0.Add(600 * time.Millisecond)
	h.Record("foo ba", 6, 6, tDel)
	h.Record("foo b", 5, 5, tDel.Add(80*time.Millisecond))

	// Undo back through checkpoints.
	e, ok := h.Undo()
	if !ok || e.Text != "foo bar" {
		t.Fatalf("undo 1 = (%q, %v), want %q", e.Text, ok, "foo bar")
	}
	e, ok = h.Undo()
	if !ok || e.Text != "foo b" {
		t.Fatalf("undo 2 = (%q, %v), want %q", e.Text, ok, "foo b")
	}
	e, ok = h.Undo()
	if !ok || e.Text != "foo " {
		t.Fatalf("undo 3 = (%q, %v), want %q", e.Text, ok, "foo ")
	}
	e, ok = h.Undo()
	if !ok || e.Text != "foo" {
		t.Fatalf("undo 4 = (%q, %v), want %q", e.Text, ok, "foo")
	}
	e, ok = h.Undo()
	if !ok || e.Text != "" {
		t.Fatalf("undo 5 = (%q, %v), want %q", e.Text, ok, "")
	}
	if _, ok := h.Undo(); ok {
		t.Fatal("expected no more undo entries")
	}

	// Redo forward.
	e, ok = h.Redo()
	if !ok || e.Text != "foo" {
		t.Fatalf("redo 1 = (%q, %v), want %q", e.Text, ok, "foo")
	}
	// New edit clears redo stack.
	h.ForceCheckpoint("baz", 3, 3, t0.Add(2*time.Second))
	if h.CanRedo() {
		t.Fatal("expected redo stack to clear after new edit")
	}
}

func TestFindMatchesAndNavigation(t *testing.T) {
	src := "func Alpha() {\n\talpha := \"αβγ alpha\"\n}\n"
	ms := FindMatches(src, "alpha", false)
	if len(ms) != 3 {
		t.Fatalf("FindMatches case-insensitive count = %d, want 3: %+v", len(ms), ms)
	}
	if ms[0].Line != 0 || ms[0].Col != 5 {
		t.Fatalf("match 0 pos = (%d,%d), want (0,5)", ms[0].Line, ms[0].Col)
	}
	if ms[1].Line != 1 || ms[1].Col != 1 {
		t.Fatalf("match 1 pos = (%d,%d), want (1,1)", ms[1].Line, ms[1].Col)
	}
	// Verify UTF-8 rune offsets slice back cleanly.
	runes := []rune(src)
	for i, m := range ms {
		got := string(runes[m.StartRune:m.EndRune])
		if !strings.EqualFold(got, "alpha") {
			t.Fatalf("match %d rune slice = %q", i, got)
		}
	}

	cs := FindMatches(src, "Alpha", true)
	if len(cs) != 1 {
		t.Fatalf("FindMatches case-sensitive count = %d, want 1", len(cs))
	}

	if got := NearestMatchIndex(ms, ms[0].StartRune+1); got != 1 {
		t.Fatalf("NearestMatchIndex = %d, want 1", got)
	}
	if got := NearestMatchIndex(ms, ms[2].StartRune+1); got != 0 {
		t.Fatalf("NearestMatchIndex wrap = %d, want 0", got)
	}
	if got := StepMatchIndex(3, 2, 1); got != 0 {
		t.Fatalf("StepMatchIndex forward wrap = %d, want 0", got)
	}
	if got := StepMatchIndex(3, 0, -1); got != 2 {
		t.Fatalf("StepMatchIndex backward wrap = %d, want 2", got)
	}
}

func TestFuzzyFilterRanking(t *testing.T) {
	paths := []string{
		"/ram/apps/sh/editgio_cmd.go",
		"/ram/apps/edit/editgio.go",
		"/ram/apps/edit/history.go",
		"/ram/docs/readme.md",
	}
	res := FuzzyFilter(paths, "editgio")
	if len(res) != 2 {
		t.Fatalf("FuzzyFilter count = %d, want 2: %+v", len(res), res)
	}
	if res[0].Path != "/ram/apps/edit/editgio.go" {
		t.Fatalf("top fuzzy hit = %q, want /ram/apps/edit/editgio.go", res[0].Path)
	}
}

func TestFormatGoSourceAndCaretClamp(t *testing.T) {
	raw := "package main\nfunc   main(){\nprintln(\"hi\")\n}\n"
	out, changed, err := FormatGoSource(raw)
	if err != nil {
		t.Fatalf("FormatGoSource error: %v", err)
	}
	if !changed {
		t.Fatal("expected changed == true for unformatted source")
	}
	if !strings.Contains(out, "\tprintln(\"hi\")\n") {
		t.Fatalf("unexpected formatted output:\n%s", out)
	}
	if _, changed2, err := FormatGoSource(out); err != nil || changed2 {
		t.Fatalf("second FormatGoSource = (changed=%v, err=%v), want (false, nil)", changed2, err)
	}
	if _, _, err := FormatGoSource("package main\nfunc broken( {\n"); err == nil {
		t.Fatal("expected syntax error from FormatGoSource")
	}
	if off := RuneOffsetForLineCol("abc\ndef\n", 1, 99); off != 7 {
		t.Fatalf("RuneOffsetForLineCol = %d, want 7", off)
	}
}

func TestGioAppRenderDirtyAndSave(t *testing.T) {
	var savedPath string
	var savedBody string
	app := NewGioApp(testTheme(), GioOptions{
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

	h := newGioHarness(app)

	// Render edit mode and syntax-highlighted mode without panicking.
	h.render()
	app.SetPreviewMode(true)
	h.render()
	app.SetPreviewMode(false)
	h.render()

	// Edit buffer -> dirty becomes true.
	app.SetText("package main\n\nfunc main() { println(\"hi\") }\n")
	h.render()
	if !app.Dirty() {
		t.Fatal("expected Dirty() after SetText")
	}

	// Cmd+S saves via WriteFile and clears Dirty().
	h.press("S", key.ModShortcut)
	if app.Dirty() {
		t.Fatal("expected Dirty() == false after Cmd+S save")
	}
	if savedPath != "/ram/main.go" || !strings.Contains(savedBody, `println("hi")`) {
		t.Fatalf("unexpected saved result: path=%q body=%q", savedPath, savedBody)
	}
}

func TestGioAppTabsLifecycleAndShortcuts(t *testing.T) {
	files := map[string]string{
		"/ram/a.go": "package a\n",
		"/ram/b.go": "package b\n",
		"/ram/c.md": "# Notes\n",
	}
	windowClosed := false
	app := NewGioApp(testTheme(), GioOptions{
		ReadFile: func(p string) ([]byte, error) {
			if body, ok := files[p]; ok {
				return []byte(body), nil
			}
			return nil, fs.ErrNotExist
		},
		Close: func() { windowClosed = true },
	}, "/ram/a.go", "/ram/b.go")

	h := newGioHarness(app)
	h.render()

	if app.TabCount() != 2 || app.ActiveTab() != 0 || app.Path() != "/ram/a.go" {
		t.Fatalf("initial tabs: count=%d active=%d path=%q", app.TabCount(), app.ActiveTab(), app.Path())
	}

	// Opening an already-open path switches to it without duplicating.
	if err := app.OpenFile("/ram/b.go"); err != nil {
		t.Fatalf("OpenFile(b.go): %v", err)
	}
	if app.TabCount() != 2 || app.ActiveTab() != 1 {
		t.Fatalf("after duplicate OpenFile: count=%d active=%d", app.TabCount(), app.ActiveTab())
	}

	// Open a third file.
	if err := app.OpenFile("/ram/c.md"); err != nil {
		t.Fatalf("OpenFile(c.md): %v", err)
	}
	if app.TabCount() != 3 || app.ActiveTab() != 2 || app.Lang() != LangMarkdown {
		t.Fatalf("after 3rd tab: count=%d active=%d lang=%v", app.TabCount(), app.ActiveTab(), app.Lang())
	}
	h.render()

	// Ctrl+Tab cycles forward (2 -> 0 -> 1).
	h.press(key.NameTab, key.ModCtrl)
	if app.ActiveTab() != 0 || app.Path() != "/ram/a.go" {
		t.Fatalf("Ctrl+Tab #1: active=%d path=%q", app.ActiveTab(), app.Path())
	}
	// Ctrl+Shift+Tab cycles backward (0 -> 2).
	h.press(key.NameTab, key.ModCtrl|key.ModShift)
	if app.ActiveTab() != 2 || app.Path() != "/ram/c.md" {
		t.Fatalf("Ctrl+Shift+Tab: active=%d path=%q", app.ActiveTab(), app.Path())
	}

	// Cmd+W closes active tab (c.md), window stays open.
	h.press("W", key.ModShortcut)
	if windowClosed || app.TabCount() != 2 {
		t.Fatalf("after Cmd+W #1: closed=%v count=%d", windowClosed, app.TabCount())
	}
	// Close remaining two tabs; last Cmd+W invokes Close().
	h.press("W", key.ModShortcut)
	if windowClosed || app.TabCount() != 1 {
		t.Fatalf("after Cmd+W #2: closed=%v count=%d", windowClosed, app.TabCount())
	}
	h.press("W", key.ModShortcut)
	if !windowClosed {
		t.Fatal("expected Cmd+W on last tab to invoke opts.Close")
	}
}

func TestGioAppUndoRedoShortcuts(t *testing.T) {
	app := NewGioApp(testTheme(), GioOptions{
		ReadFile: func(p string) ([]byte, error) {
			return []byte("v0\n"), nil
		},
	}, "/ram/notes.txt")

	h := newGioHarness(app)
	h.render()

	app.SetText("v1\n")
	h.render()
	app.SetText("v2\n")
	h.render()

	if !app.CanUndo() || app.Text() != "v2\n" {
		t.Fatalf("before undo: canUndo=%v text=%q", app.CanUndo(), app.Text())
	}

	// Cmd+Z reverts to v1.
	h.press("Z", key.ModShortcut)
	if app.Text() != "v1\n" {
		t.Fatalf("after Cmd+Z #1: text=%q, want %q", app.Text(), "v1\n")
	}
	// Cmd+Z again reverts to v0 and clears Dirty().
	h.press("Z", key.ModShortcut)
	if app.Text() != "v0\n" || app.Dirty() {
		t.Fatalf("after Cmd+Z #2: text=%q dirty=%v", app.Text(), app.Dirty())
	}
	// Cmd+Shift+Z redoes back to v1.
	h.press("Z", key.ModShortcut|key.ModShift)
	if app.Text() != "v1\n" || !app.Dirty() {
		t.Fatalf("after Cmd+Shift+Z: text=%q dirty=%v", app.Text(), app.Dirty())
	}
}

func TestGioAppFindBarShortcuts(t *testing.T) {
	app := NewGioApp(testTheme(), GioOptions{
		ReadFile: func(p string) ([]byte, error) {
			return []byte("alpha beta\ngamma alpha\ndelta ALPHA\n"), nil
		},
	}, "/ram/search.txt")

	h := newGioHarness(app)
	h.render()

	// Cmd+F opens find bar.
	h.press("F", key.ModShortcut)
	if !app.FindOpen() {
		t.Fatal("expected FindOpen() after Cmd+F")
	}
	app.SetFindQuery("alpha")
	h.render()

	if len(app.FindMatchesList()) != 3 || app.FindIndex() != 0 {
		t.Fatalf("matches=%d idx=%d, want 3 and 0", len(app.FindMatchesList()), app.FindIndex())
	}

	// Enter advances to match 1, then match 2.
	h.press(key.NameReturn, 0)
	if app.FindIndex() != 1 {
		t.Fatalf("after Enter #1: findIdx=%d, want 1", app.FindIndex())
	}
	h.press(key.NameReturn, 0)
	if app.FindIndex() != 2 {
		t.Fatalf("after Enter #2: findIdx=%d, want 2", app.FindIndex())
	}

	// Shift+Enter goes back to match 1.
	h.press(key.NameReturn, key.ModShift)
	if app.FindIndex() != 1 {
		t.Fatalf("after Shift+Enter: findIdx=%d, want 1", app.FindIndex())
	}

	// Preview mode renders highlighted match line cleanly.
	app.SetPreviewMode(true)
	h.render()
	app.SetPreviewMode(false)
	h.render()

	// Esc closes find bar.
	h.press(key.NameEscape, 0)
	if app.FindOpen() {
		t.Fatal("expected FindOpen() == false after Esc")
	}
}

func TestGioAppGofmtOnSaveAndSyntaxErrorFallback(t *testing.T) {
	var written string
	app := NewGioApp(testTheme(), GioOptions{
		ReadFile: func(p string) ([]byte, error) {
			return []byte("package main\nfunc  main(){\nprintln(\"hi\")\n}\n"), nil
		},
		WriteFile: func(p string, data []byte) error {
			written = string(data)
			return nil
		},
	}, "/ram/main.go")

	h := newGioHarness(app)
	h.render()

	// Save unformatted Go file -> auto-formats via go/format.Source.
	h.press("S", key.ModShortcut)
	wantFmt := "package main\n\nfunc main() {\n\tprintln(\"hi\")\n}\n"
	if app.Text() != wantFmt || written != wantFmt {
		t.Fatalf("gofmt-on-save mismatch:\nbuf:\n%s\nwritten:\n%s", app.Text(), written)
	}
	if app.StatusErr() || !strings.Contains(app.Status(), "formatted & saved") {
		t.Fatalf("unexpected status after gofmt save: err=%v status=%q", app.StatusErr(), app.Status())
	}

	// Cmd+Z can undo the gofmt formatting cleanly.
	h.press("Z", key.ModShortcut)
	if !strings.Contains(app.Text(), "func  main(){") {
		t.Fatalf("expected Cmd+Z to revert gofmt, got:\n%s", app.Text())
	}

	// Syntax error: Save still writes user's edits without losing them and shows status error.
	broken := "package main\nfunc main() {\n\tprintln(\n"
	app.SetText(broken)
	h.render()
	h.press("S", key.ModShortcut)
	if app.Text() != broken || written != broken {
		t.Fatalf("syntax-error save lost edits:\nbuf=%q\nwritten=%q", app.Text(), written)
	}
	if app.Dirty() {
		t.Fatal("expected Dirty() == false since raw edits were saved")
	}
	if !app.StatusErr() || !strings.Contains(app.Status(), "gofmt error:") {
		t.Fatalf("expected gofmt error in status line, got err=%v status=%q", app.StatusErr(), app.Status())
	}
}

func TestGioAppQuickOpenAndSidebar(t *testing.T) {
	files := map[string]string{
		"/ram/proj/main.go":    "package main\n",
		"/ram/proj/handler.go": "package main\n// handler\n",
		"/ram/proj/README.md":  "# Proj\n",
	}
	app := NewGioApp(testTheme(), GioOptions{
		ReadFile: func(p string) ([]byte, error) {
			if body, ok := files[p]; ok {
				return []byte(body), nil
			}
			return nil, fs.ErrNotExist
		},
		ListFiles: func(dir string) ([]string, error) {
			return []string{
				"/ram/proj/main.go",
				"/ram/proj/handler.go",
				"/ram/proj/README.md",
			}, nil
		},
		RootDir: "/ram/proj",
	}, "/ram/proj/main.go")

	h := newGioHarness(app)
	h.render()

	// Cmd+B toggles collapsible file browser sidebar.
	h.press("B", key.ModShortcut)
	if !app.SidebarOpen() {
		t.Fatal("expected SidebarOpen() after Cmd+B")
	}
	h.render()
	h.press("B", key.ModShortcut)
	if app.SidebarOpen() {
		t.Fatal("expected SidebarOpen() == false after second Cmd+B")
	}

	// Cmd+P opens fuzzy Quick-Open palette.
	h.press("P", key.ModShortcut)
	if !app.QuickOpenVisible() {
		t.Fatal("expected QuickOpenVisible() after Cmd+P")
	}
	app.SetQuickOpenQuery("hand")
	h.render()
	if len(app.QuickOpenResults()) != 1 || app.QuickOpenResults()[0].Path != "/ram/proj/handler.go" {
		t.Fatalf("unexpected QuickOpenResults: %+v", app.QuickOpenResults())
	}

	// Enter opens handler.go in a new tab and closes Quick-Open.
	h.press(key.NameReturn, 0)
	if app.QuickOpenVisible() {
		t.Fatal("expected QuickOpenVisible() == false after Enter")
	}
	if app.Path() != "/ram/proj/handler.go" || app.TabCount() != 2 {
		t.Fatalf("after Quick-Open confirm: path=%q tabs=%d", app.Path(), app.TabCount())
	}
	if !strings.Contains(app.Text(), "// handler") {
		t.Fatalf("unexpected loaded content: %q", app.Text())
	}
}

func TestSearchFilesFilteringAndLimits(t *testing.T) {
	huge := strings.Repeat("needle line\n", (MaxSearchFileSize/12)+10)
	files := map[string][]byte{
		"/ram/proj/main.go":         []byte("package main\n\nfunc FindNeedle() {}\n// another NEEDLE\n"),
		"/ram/proj/sub/util.go":     []byte("package sub\nconst x = \"needle\"\n"),
		"/ram/proj/.git/config":     []byte("needle in git metadata\n"),
		"/ram/proj/bin/app.txt":     []byte("needle in bin dir\n"),
		"/ram/proj/vendor/lib.go":   []byte("needle in vendor dir\n"),
		"/ram/proj/image.png":       []byte("needle in png ext\n"),
		"/ram/proj/blob.dat":        []byte("needle\x00binary\n"),
		"/ram/proj/huge.txt":        []byte(huge),
		"/ram/proj/sub/clean.go":    []byte("package sub\nfunc NothingHere() {}\n"),
	}
	paths := []string{
		"/ram/proj/main.go",
		"/ram/proj/sub/util.go",
		"/ram/proj/.git/config",
		"/ram/proj/bin/app.txt",
		"/ram/proj/vendor/lib.go",
		"/ram/proj/image.png",
		"/ram/proj/blob.dat",
		"/ram/proj/huge.txt",
		"/ram/proj/sub/clean.go",
	}
	readFn := func(p string) ([]byte, error) {
		if b, ok := files[p]; ok {
			return b, nil
		}
		return nil, fs.ErrNotExist
	}

	// Case-insensitive search skips .git, bin, vendor, binary, and >512KB files.
	matches, truncated := SearchFiles(context.Background(), paths, readFn, "needle", false, MaxSearchMatches)
	if truncated {
		t.Fatal("expected truncated == false")
	}
	if len(matches) != 3 {
		t.Fatalf("SearchFiles case-insensitive count = %d, want 3: %+v", len(matches), matches)
	}
	if matches[0].Path != "/ram/proj/main.go" || matches[0].Line != 3 {
		t.Fatalf("match 0 = %+v, want main.go:3", matches[0])
	}
	if matches[1].Path != "/ram/proj/main.go" || matches[1].Line != 4 {
		t.Fatalf("match 1 = %+v, want main.go:4", matches[1])
	}
	if matches[2].Path != "/ram/proj/sub/util.go" || matches[2].Line != 2 {
		t.Fatalf("match 2 = %+v, want sub/util.go:2", matches[2])
	}

	// Case-sensitive search only matches exact case.
	csMatches, _ := SearchFiles(context.Background(), paths, readFn, "NEEDLE", true, MaxSearchMatches)
	if len(csMatches) != 1 || csMatches[0].Line != 4 {
		t.Fatalf("SearchFiles case-sensitive = %+v, want 1 match at line 4", csMatches)
	}

	// Match cap stops early and reports truncated.
	capped, trunc := SearchFiles(context.Background(), paths, readFn, "needle", false, 2)
	if !trunc || len(capped) != 2 {
		t.Fatalf("capped search = (len=%d, trunc=%v), want (2, true)", len(capped), trunc)
	}

	// Cancelled context stops promptly.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	cancelled, _ := SearchFiles(ctx, paths, readFn, "needle", false, MaxSearchMatches)
	if len(cancelled) != 0 {
		t.Fatalf("expected 0 matches on cancelled context, got %d", len(cancelled))
	}
}

func TestParseGitHeadAndDetectBranch(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"ref: refs/heads/main\n", "main"},
		{"ref: refs/heads/feat/editor-grep\r\n", "feat/editor-grep"},
		{"ref: refs/tags/v1.0.0\n", "v1.0.0"},
		{"a1b2c3d4e5f60718293a4b5c6d7e8f9012345678\n", "a1b2c3d"},
		{"   ", ""},
		{"not-a-head-file", ""},
	}
	for _, tc := range cases {
		if got := ParseGitHead([]byte(tc.in)); got != tc.want {
			t.Errorf("ParseGitHead(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	// DetectGitBranch walks upward to find .git/HEAD from a subdirectory.
	readFn := func(p string) ([]byte, error) {
		if p == "/ram/repo/.git/HEAD" {
			return []byte("ref: refs/heads/daily-driver\n"), nil
		}
		return nil, fs.ErrNotExist
	}
	if got := DetectGitBranch("/ram/repo/apps/edit", readFn); got != "daily-driver" {
		t.Fatalf("DetectGitBranch subdir = %q, want %q", got, "daily-driver")
	}
	if got := DetectGitBranch("/ram/other", readFn); got != "" {
		t.Fatalf("DetectGitBranch missing = %q, want empty", got)
	}
}

func TestGioAppProjectSearchJumpAndGitBranch(t *testing.T) {
	var longFile strings.Builder
	longFile.WriteString("package sub\n\n")
	for i := 3; i <= 25; i++ {
		if i == 18 {
			longFile.WriteString("func TargetSymbol() int { return 42 }\n")
		} else {
			fmt.Fprintf(&longFile, "// filler line %d\n", i)
		}
	}

	files := map[string][]byte{
		"/ram/repo/.git/HEAD":     []byte("ref: refs/heads/feature/ide\n"),
		"/ram/repo/main.go":       []byte("package main\n\nfunc main() {}\n"),
		"/ram/repo/sub/target.go": []byte(longFile.String()),
		"/ram/repo/.git/config":   []byte("TargetSymbol should be skipped\n"),
		"/ram/repo/bin/tool":      []byte("TargetSymbol should be skipped\n"),
		"/ram/repo/raw.bin":       []byte("TargetSymbol\x00binary\n"),
	}

	app := NewGioApp(testTheme(), GioOptions{
		ReadFile: func(p string) ([]byte, error) {
			if b, ok := files[p]; ok {
				return b, nil
			}
			return nil, fs.ErrNotExist
		},
		ListFiles: func(dir string) ([]string, error) {
			return []string{
				"/ram/repo/main.go",
				"/ram/repo/sub/target.go",
				"/ram/repo/.git/config",
				"/ram/repo/bin/tool",
				"/ram/repo/raw.bin",
			}, nil
		},
		RootDir: "/ram/repo",
	}, "/ram/repo/main.go")

	if got := app.GitBranch(); got != "feature/ide" {
		t.Fatalf("GitBranch() = %q, want %q", got, "feature/ide")
	}

	h := newGioHarness(app)
	h.render()

	// Cmd+Shift+F opens project-wide search panel.
	h.press("F", key.ModShortcut|key.ModShift)
	if !app.ProjectSearchOpen() {
		t.Fatal("expected ProjectSearchOpen() after Cmd+Shift+F")
	}
	app.SetProjectSearchQuery("targetsymbol")
	h.render()

	matches := app.ProjectSearchMatches()
	if len(matches) != 1 {
		t.Fatalf("ProjectSearchMatches count = %d, want 1: %+v", len(matches), matches)
	}
	if matches[0].Path != "/ram/repo/sub/target.go" || matches[0].Line != 18 {
		t.Fatalf("match 0 = %+v, want sub/target.go:18", matches[0])
	}

	// Pressing Enter opens target.go in a new tab and jumps to line 18 (0-based 17).
	h.press(key.NameReturn, 0)
	h.render()
	if app.Path() != "/ram/repo/sub/target.go" || app.TabCount() != 2 {
		t.Fatalf("after Enter on match: path=%q tabs=%d", app.Path(), app.TabCount())
	}
	caretLine, _ := app.tab().ed.CaretPos()
	if caretLine != 17 {
		t.Fatalf("caretLine = %d, want 17 (1-based line 18)", caretLine)
	}

	// Escape closes project search panel cleanly.
	h.press(key.NameEscape, 0)
	if app.ProjectSearchOpen() {
		t.Fatal("expected ProjectSearchOpen() == false after Esc")
	}
}

func TestGioAppDiagnosticsShortcut(t *testing.T) {
	app := NewGioApp(testTheme(), GioOptions{
		ReadFile: func(p string) ([]byte, error) {
			return []byte("package main\n\nfunc main() {}\n"), nil
		},
	}, "/ram/main.go")

	h := newGioHarness(app)
	h.render()

	// Cmd+Shift+B on valid Go code reports OK.
	h.press("B", key.ModShortcut|key.ModShift)
	if app.StatusErr() || app.Status() != "Go syntax OK" {
		t.Fatalf("valid Go check: err=%v status=%q", app.StatusErr(), app.Status())
	}

	// Cmd+Shift+B on invalid Go code reports error and jumps to the error line.
	app.SetText("package main\n\nfunc main() {\n\tx := (\n}\n")
	h.render()
	h.press("B", key.ModShortcut|key.ModShift)
	if !app.StatusErr() || !strings.Contains(app.Status(), "Go check:") {
		t.Fatalf("broken Go check: err=%v status=%q", app.StatusErr(), app.Status())
	}
	caretLine, _ := app.tab().ed.CaretPos()
	if caretLine < 3 {
		t.Fatalf("expected caret to jump to error line (>=3), got %d", caretLine)
	}
}
