package edit

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"io/fs"
	"path"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"gioui.org/font"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"godeep/kernel/style"
	"godeep/pkg/panel"
)

// GioOptions connects GioApp to the host/VFS filesystem and window lifecycle.
type GioOptions struct {
	ReadFile  func(path string) ([]byte, error)
	WriteFile func(path string, data []byte) error
	ListFiles func(dir string) ([]string, error)
	RootDir   string
	Close     func()
}

type editorTab struct {
	path              string
	lang              Lang
	ed                widget.Editor
	savedText         string
	lastText          string
	dirty             bool
	hist              *History
	scroll            widget.List
	previewList       widget.List
	pendingScrollLine int // 1-based line to scroll into view on next frame
	tabBtn            widget.Clickable
	closeBtn          widget.Clickable
}

// GioApp is a Gio desktop IDE code & notes editor with multi-file tabs,
// coalesced undo/redo, in-file find, automatic gofmt on save for .go files,
// Cmd+P fuzzy quick-open, collapsible VFS file browser, line numbers, and
// syntax highlighting styled via pkg/panel.
type GioApp struct {
	th   *material.Theme
	opts GioOptions

	tabs   []*editorTab
	active int

	status      string
	statusErr   bool
	preview     bool
	begun       bool
	focusEditor bool
	lastNow     time.Time

	tabList   widget.List
	newTabBtn widget.Clickable
	filesBtn  widget.Clickable
	findBtn   widget.Clickable
	grepBtn   widget.Clickable
	modeBtn   widget.Clickable
	saveBtn   widget.Clickable

	// In-file find bar state (Cmd+F).
	findOpen     bool
	focusFind    bool
	findEd       widget.Editor
	findQuery    string
	findCase     bool
	findMatches  []Match
	findIdx      int
	findPrevBtn  widget.Clickable
	findNextBtn  widget.Clickable
	findCaseBtn  widget.Clickable
	findCloseBtn widget.Clickable

	// Project-wide search panel state (Cmd+Shift+F).
	grepOpen      bool
	focusGrep     bool
	grepEd        widget.Editor
	grepQuery     string
	grepCase      bool
	grepFiles     []string
	grepMatches   []GrepMatch
	grepTruncated bool
	grepSel       int
	grepList      widget.List
	grepBtns      []widget.Clickable
	grepCaseBtn   widget.Clickable
	grepCloseBtn  widget.Clickable

	// Quick-open fuzzy file picker state (Cmd+P).
	quickOpen    bool
	focusQuick   bool
	quickEd      widget.Editor
	quickQuery   string
	quickFiles   []string
	quickResults []FuzzyResult
	quickSel     int
	quickList    widget.List
	quickBtns    []widget.Clickable

	// Collapsible file browser sidebar state (Cmd+B).
	sidebarOpen       bool
	rootDir           string
	gitBranch         string
	sidebarFiles      []string
	sidebarList       widget.List
	sidebarBtns       []widget.Clickable
	sidebarRefreshBtn widget.Clickable

	// Go code intelligence hover info bar state (Cmd+K / Ctrl+K).
	hoverOpen     bool
	hoverInfo     GoHoverInfo
	hoverCloseBtn widget.Clickable
}

// NewGioApp creates a Gio desktop editor opening filePaths as tabs (or one
// untitled tab when none are given) using th (which carries godeep's JetBrains
// Mono face and active style palette).
func NewGioApp(th *material.Theme, opts GioOptions, filePaths ...string) *GioApp {
	a := &GioApp{
		th:      th,
		opts:    opts,
		rootDir: strings.TrimSpace(opts.RootDir),
		findIdx: -1,
	}
	a.tabList.Axis = layout.Horizontal
	a.quickList.Axis = layout.Vertical
	a.sidebarList.Axis = layout.Vertical
	a.grepList.Axis = layout.Vertical

	a.findEd.SingleLine = true
	a.findEd.Submit = true
	a.grepEd.SingleLine = true
	a.grepEd.Submit = true
	a.quickEd.SingleLine = true
	a.quickEd.Submit = true

	var opened int
	for _, p := range filePaths {
		p = strings.TrimSpace(p)
		if p == "" && len(filePaths) > 1 {
			continue
		}
		if a.rootDir == "" && p != "" {
			if dir := path.Dir(p); dir != "" && dir != "." {
				a.rootDir = dir
			}
		}
		a.openTab(p)
		opened++
	}
	if opened == 0 {
		a.openTab("")
	}
	a.active = 0
	a.RefreshGitBranch()
	return a
}

func (a *GioApp) now() time.Time {
	if !a.lastNow.IsZero() {
		return a.lastNow
	}
	return time.Now()
}

func (a *GioApp) tab() *editorTab {
	if len(a.tabs) == 0 {
		a.openTab("")
	}
	if a.active < 0 {
		a.active = 0
	}
	if a.active >= len(a.tabs) {
		a.active = len(a.tabs) - 1
	}
	return a.tabs[a.active]
}

func (a *GioApp) openTab(filePath string) *editorTab {
	t := &editorTab{
		path: filePath,
		lang: DetectLang(filePath),
		hist: NewHistory(""),
	}
	t.scroll.Axis = layout.Vertical
	t.previewList.Axis = layout.Vertical

	if filePath != "" && a.opts.ReadFile != nil {
		data, err := a.opts.ReadFile(filePath)
		switch {
		case err == nil:
			s := strings.ReplaceAll(string(data), "\r\n", "\n")
			t.ed.SetText(s)
			t.savedText = s
			t.lastText = s
			t.hist = NewHistory(s)
		case errors.Is(err, fs.ErrNotExist):
			a.status = "new file"
			a.statusErr = false
		default:
			a.status = "read failed: " + err.Error()
			a.statusErr = true
		}
	}
	a.tabs = append(a.tabs, t)
	return t
}

// Closed implements the desktop GioApp lifecycle hook.
func (a *GioApp) Closed() {}

// Path returns the file path of the active tab.
func (a *GioApp) Path() string { return a.tab().path }

// Lang returns the detected syntax highlighting language of the active tab.
func (a *GioApp) Lang() Lang { return a.tab().lang }

// Dirty reports whether the active tab has unsaved edits.
func (a *GioApp) Dirty() bool { return a.tab().dirty }

// Text returns the active tab's editor buffer contents.
func (a *GioApp) Text() string { return a.tab().ed.Text() }

// SetText replaces the active tab's buffer contents, records an undo
// checkpoint, and updates the dirty state.
func (a *GioApp) SetText(s string) {
	t := a.tab()
	t.ed.SetText(s)
	cur := t.ed.Text()
	start, end := t.ed.Selection()
	t.hist.ForceCheckpoint(cur, start, end, a.now())
	t.lastText = cur
	t.dirty = cur != t.savedText
	if a.findOpen {
		a.refreshFindMatches(false)
	}
}

// Status returns the current transient status line message.
func (a *GioApp) Status() string { return a.status }

// StatusErr reports whether the current status message is an error.
func (a *GioApp) StatusErr() bool { return a.statusErr }

// PreviewMode reports whether the syntax-highlighted reader view is active.
func (a *GioApp) PreviewMode() bool { return a.preview }

// SetPreviewMode switches between editable mode and syntax-highlighted mode.
func (a *GioApp) SetPreviewMode(on bool) { a.preview = on }

// LineCount returns the number of lines in the active buffer (at least 1).
func (a *GioApp) LineCount() int {
	return strings.Count(a.tab().ed.Text(), "\n") + 1
}

// TabCount returns the number of open tabs.
func (a *GioApp) TabCount() int { return len(a.tabs) }

// ActiveTab returns the 0-based index of the active tab.
func (a *GioApp) ActiveTab() int { return a.active }

// TabPaths returns the file paths of all open tabs in order.
func (a *GioApp) TabPaths() []string {
	out := make([]string, len(a.tabs))
	for i, t := range a.tabs {
		out[i] = t.path
	}
	return out
}

// OpenFile switches to an already-open tab for filePath, or opens filePath in
// a new tab (replacing an empty clean untitled initial tab if present).
func (a *GioApp) OpenFile(filePath string) error {
	filePath = strings.TrimSpace(filePath)
	if filePath != "" {
		for i, t := range a.tabs {
			if t.path == filePath {
				a.SwitchTab(i)
				return nil
			}
		}
	}
	if filePath != "" && len(a.tabs) == 1 {
		only := a.tabs[0]
		if only.path == "" && !only.dirty && only.ed.Text() == "" {
			a.tabs = a.tabs[:0]
		}
	}
	a.status = ""
	a.statusErr = false
	a.openTab(filePath)
	a.active = len(a.tabs) - 1
	a.focusEditor = true
	if a.findOpen {
		a.refreshFindMatches(false)
	}
	if a.statusErr {
		return errors.New(a.status)
	}
	return nil
}

// NewTab opens a fresh untitled tab and activates it.
func (a *GioApp) NewTab() {
	a.openTab("")
	a.active = len(a.tabs) - 1
	a.focusEditor = true
	if a.findOpen {
		a.refreshFindMatches(false)
	}
}

// SwitchTab activates tab idx (clamped to valid range).
func (a *GioApp) SwitchTab(idx int) {
	if len(a.tabs) == 0 {
		return
	}
	if idx < 0 {
		idx = 0
	}
	if idx >= len(a.tabs) {
		idx = len(a.tabs) - 1
	}
	a.active = idx
	a.focusEditor = true
	if a.findOpen {
		a.refreshFindMatches(false)
	}
}

// NextTab cycles to the next open tab with wrap-around.
func (a *GioApp) NextTab() {
	if len(a.tabs) <= 1 {
		return
	}
	a.SwitchTab((a.active + 1) % len(a.tabs))
}

// PrevTab cycles to the previous open tab with wrap-around.
func (a *GioApp) PrevTab() {
	if len(a.tabs) <= 1 {
		return
	}
	a.SwitchTab((a.active - 1 + len(a.tabs)) % len(a.tabs))
}

// CloseTab closes tab idx. Closing the last remaining tab invokes opts.Close
// when configured, or resets to an empty untitled buffer.
func (a *GioApp) CloseTab(idx int) {
	if idx < 0 || idx >= len(a.tabs) {
		return
	}
	if len(a.tabs) == 1 {
		if a.opts.Close != nil {
			a.opts.Close()
			return
		}
		a.tabs = a.tabs[:0]
		a.openTab("")
		a.active = 0
		a.focusEditor = true
		if a.findOpen {
			a.refreshFindMatches(false)
		}
		return
	}
	a.tabs = append(a.tabs[:idx], a.tabs[idx+1:]...)
	if a.active >= len(a.tabs) {
		a.active = len(a.tabs) - 1
	} else if idx < a.active {
		a.active--
	}
	a.focusEditor = true
	if a.findOpen {
		a.refreshFindMatches(false)
	}
}

// CloseActiveTab closes the currently active tab.
func (a *GioApp) CloseActiveTab() {
	a.CloseTab(a.active)
}

// Undo reverts the active tab to the previous undo checkpoint.
func (a *GioApp) Undo() bool {
	t := a.tab()
	entry, ok := t.hist.Undo()
	if !ok {
		return false
	}
	t.ed.SetText(entry.Text)
	t.ed.SetCaret(entry.CaretStart, entry.CaretEnd)
	t.lastText = entry.Text
	t.dirty = entry.Text != t.savedText
	a.status = "undone"
	a.statusErr = false
	if a.findOpen {
		a.refreshFindMatches(false)
	}
	return true
}

// Redo re-applies the next undone checkpoint in the active tab.
func (a *GioApp) Redo() bool {
	t := a.tab()
	entry, ok := t.hist.Redo()
	if !ok {
		return false
	}
	t.ed.SetText(entry.Text)
	t.ed.SetCaret(entry.CaretStart, entry.CaretEnd)
	t.lastText = entry.Text
	t.dirty = entry.Text != t.savedText
	a.status = "redone"
	a.statusErr = false
	if a.findOpen {
		a.refreshFindMatches(false)
	}
	return true
}

// CanUndo reports whether the active tab can undo.
func (a *GioApp) CanUndo() bool { return a.tab().hist.CanUndo() }

// CanRedo reports whether the active tab can redo.
func (a *GioApp) CanRedo() bool { return a.tab().hist.CanRedo() }

// FindOpen reports whether the in-file find bar is open.
func (a *GioApp) FindOpen() bool { return a.findOpen }

// FindMatchesList returns the current search matches in the active tab.
func (a *GioApp) FindMatchesList() []Match { return a.findMatches }

// FindIndex returns the 0-based index of the active match, or -1 if none.
func (a *GioApp) FindIndex() int { return a.findIdx }

// OpenFind opens and focuses the in-file find bar, pre-filling any single-line
// editor selection.
func (a *GioApp) OpenFind() {
	a.findOpen = true
	a.quickOpen = false
	a.focusFind = true
	t := a.tab()
	if sel := t.ed.SelectedText(); sel != "" && !strings.Contains(sel, "\n") {
		a.findEd.SetText(sel)
		a.findQuery = sel
	}
	qLen := utf8.RuneCountInString(a.findEd.Text())
	a.findEd.SetCaret(0, qLen)
	a.refreshFindMatches(true)
}

// CloseFind closes the find bar and returns focus to the editor.
func (a *GioApp) CloseFind() {
	a.findOpen = false
	a.focusFind = false
	a.focusEditor = true
}

// SetFindQuery updates the find bar query and jumps to the nearest match.
func (a *GioApp) SetFindQuery(q string) {
	a.findEd.SetText(q)
	a.findQuery = q
	a.refreshFindMatches(true)
}

// FindNext selects the next match in the active tab (wrapping around).
func (a *GioApp) FindNext() bool {
	if len(a.findMatches) == 0 {
		a.refreshFindMatches(false)
	}
	if len(a.findMatches) == 0 {
		return false
	}
	a.findIdx = StepMatchIndex(len(a.findMatches), a.findIdx, 1)
	a.selectCurrentMatch()
	return true
}

// FindPrev selects the previous match in the active tab (wrapping around).
func (a *GioApp) FindPrev() bool {
	if len(a.findMatches) == 0 {
		a.refreshFindMatches(false)
	}
	if len(a.findMatches) == 0 {
		return false
	}
	a.findIdx = StepMatchIndex(len(a.findMatches), a.findIdx, -1)
	a.selectCurrentMatch()
	return true
}

func (a *GioApp) refreshFindMatches(jump bool) {
	t := a.tab()
	a.findMatches = FindMatches(t.ed.Text(), a.findQuery, a.findCase)
	if len(a.findMatches) == 0 {
		a.findIdx = -1
		return
	}
	if jump {
		start, end := t.ed.Selection()
		caret := min(start, end)
		a.findIdx = NearestMatchIndex(a.findMatches, caret)
		a.selectCurrentMatch()
	} else if a.findIdx < 0 || a.findIdx >= len(a.findMatches) {
		a.findIdx = 0
	}
}

func (a *GioApp) selectCurrentMatch() {
	if a.findIdx < 0 || a.findIdx >= len(a.findMatches) {
		return
	}
	m := a.findMatches[a.findIdx]
	a.tab().ed.SetCaret(m.EndRune, m.StartRune)
}

// QuickOpenVisible reports whether the Cmd+P fuzzy file picker is open.
func (a *GioApp) QuickOpenVisible() bool { return a.quickOpen }

// QuickOpenResults returns the currently ranked fuzzy picker entries.
func (a *GioApp) QuickOpenResults() []FuzzyResult { return a.quickResults }

// OpenQuickOpen opens the Cmd+P fuzzy file picker and refreshes its file list.
func (a *GioApp) OpenQuickOpen() {
	a.quickOpen = true
	a.focusQuick = true
	a.quickEd.SetText("")
	a.quickQuery = ""
	a.quickSel = 0
	a.quickFiles = a.collectFiles()
	a.quickResults = FuzzyFilter(a.quickFiles, "")
}

// CloseQuickOpen closes the fuzzy file picker and focuses the active editor.
func (a *GioApp) CloseQuickOpen() {
	a.quickOpen = false
	a.focusQuick = false
	a.focusEditor = true
}

// SetQuickOpenQuery filters the Cmd+P picker with query.
func (a *GioApp) SetQuickOpenQuery(query string) {
	a.quickEd.SetText(query)
	a.quickQuery = query
	a.quickResults = FuzzyFilter(a.quickFiles, query)
	a.quickSel = 0
}

// ConfirmQuickOpen opens the currently selected fuzzy picker result.
func (a *GioApp) ConfirmQuickOpen() error {
	if len(a.quickResults) == 0 {
		a.CloseQuickOpen()
		return nil
	}
	if a.quickSel < 0 || a.quickSel >= len(a.quickResults) {
		a.quickSel = 0
	}
	chosen := a.quickResults[a.quickSel].Path
	a.CloseQuickOpen()
	return a.OpenFile(chosen)
}

// SidebarOpen reports whether the collapsible file browser sidebar is shown.
func (a *GioApp) SidebarOpen() bool { return a.sidebarOpen }

// SetSidebarOpen toggles the collapsible file browser sidebar.
func (a *GioApp) SetSidebarOpen(open bool) {
	a.sidebarOpen = open
	if open {
		a.RefreshFiles()
	}
}

// RefreshFiles reloads the file list from GioOptions.ListFiles and refreshes
// the detected git branch.
func (a *GioApp) RefreshFiles() {
	a.sidebarFiles = a.collectFiles()
	a.RefreshGitBranch()
}

// GitBranch returns the detected git branch name for the current workspace,
// or "" if no .git/HEAD is readable.
func (a *GioApp) GitBranch() string { return a.gitBranch }

// RefreshGitBranch re-reads .git/HEAD from the workspace root via ReadFile.
func (a *GioApp) RefreshGitBranch() {
	dir := a.rootDir
	if dir == "" {
		if p := a.tab().path; p != "" {
			if d := path.Dir(p); d != "" && d != "." {
				dir = d
			}
		}
	}
	a.gitBranch = DetectGitBranch(dir, a.opts.ReadFile)
}

// ProjectSearchOpen reports whether the Cmd+Shift+F project-wide search panel is open.
func (a *GioApp) ProjectSearchOpen() bool { return a.grepOpen }

// ProjectSearchMatches returns the current project-wide search hits.
func (a *GioApp) ProjectSearchMatches() []GrepMatch { return a.grepMatches }

// ProjectSearchTruncated reports whether project-wide search hit the match cap.
func (a *GioApp) ProjectSearchTruncated() bool { return a.grepTruncated }

// OpenProjectSearch opens and focuses the Cmd+Shift+F project-wide search panel,
// pre-filling any single-line editor selection.
func (a *GioApp) OpenProjectSearch() {
	a.grepOpen = true
	a.quickOpen = false
	a.focusGrep = true
	a.grepFiles = a.collectFiles()
	t := a.tab()
	if sel := t.ed.SelectedText(); sel != "" && !strings.Contains(sel, "\n") {
		a.grepEd.SetText(sel)
		a.grepQuery = sel
	}
	qLen := utf8.RuneCountInString(a.grepEd.Text())
	a.grepEd.SetCaret(0, qLen)
	a.runProjectSearch()
}

// CloseProjectSearch closes the project-wide search panel and returns focus to the editor.
func (a *GioApp) CloseProjectSearch() {
	a.grepOpen = false
	a.focusGrep = false
	a.focusEditor = true
}

// SetProjectSearchQuery updates the project-wide search query and runs the search.
func (a *GioApp) SetProjectSearchQuery(q string) {
	a.grepEd.SetText(q)
	a.grepQuery = q
	if len(a.grepFiles) == 0 {
		a.grepFiles = a.collectFiles()
	}
	a.runProjectSearch()
}

func (a *GioApp) runProjectSearch() {
	a.grepSel = 0
	if a.grepQuery == "" {
		a.grepMatches = nil
		a.grepTruncated = false
		return
	}
	// Prefer open tab contents so unsaved edits are searchable immediately.
	readFn := func(fp string) ([]byte, error) {
		for _, t := range a.tabs {
			if t.path == fp {
				return []byte(t.ed.Text()), nil
			}
		}
		if a.opts.ReadFile == nil {
			return nil, fs.ErrNotExist
		}
		return a.opts.ReadFile(fp)
	}
	a.grepMatches, a.grepTruncated = SearchFiles(
		context.Background(),
		a.grepFiles,
		readFn,
		a.grepQuery,
		a.grepCase,
		MaxSearchMatches,
	)
}

// ConfirmProjectSearch opens the selected project-wide search match in a tab,
// jumps straight to its line, scrolls it into view, and focuses the editor.
func (a *GioApp) ConfirmProjectSearch() error {
	if len(a.grepMatches) == 0 {
		return nil
	}
	if a.grepSel < 0 || a.grepSel >= len(a.grepMatches) {
		a.grepSel = 0
	}
	m := a.grepMatches[a.grepSel]
	if err := a.OpenFile(m.Path); err != nil {
		return err
	}
	t := a.tab()
	if m.EndRune > m.StartRune {
		t.ed.SetCaret(m.EndRune, m.StartRune)
	} else {
		off := RuneOffsetForLineCol(t.ed.Text(), m.Line-1, m.Col-1)
		t.ed.SetCaret(off, off)
	}
	t.pendingScrollLine = m.Line
	a.focusEditor = true
	return nil
}

// JumpToLine moves the active tab's caret to the 1-based line and 1-based col,
// schedules scrolling that line into view, and focuses the editor.
func (a *GioApp) JumpToLine(line, col int) {
	t := a.tab()
	if line < 1 {
		line = 1
	}
	if col < 1 {
		col = 1
	}
	off := RuneOffsetForLineCol(t.ed.Text(), line-1, col-1)
	t.ed.SetCaret(off, off)
	t.pendingScrollLine = line
	a.focusEditor = true
}

// CheckDiagnostics runs a fast pure-Go syntax check on the active .go buffer
// (Cmd+Shift+B / Ctrl+Shift+B), reporting status and jumping to any error line.
func (a *GioApp) CheckDiagnostics() error {
	t := a.tab()
	if t.lang != LangGo {
		a.status = "diagnostics: active buffer is not a .go file"
		a.statusErr = false
		return nil
	}
	name := t.path
	if name == "" {
		name = "buffer.go"
	}
	line, col, err := CheckGoSource(name, t.ed.Text())
	if err != nil {
		a.status = "Go check: " + err.Error()
		a.statusErr = true
		if line > 0 {
			a.JumpToLine(line, max(1, col))
		}
		return err
	}
	a.status = "Go syntax OK"
	a.statusErr = false
	return nil
}

// GotoDefinition jumps to the declaration of the Go symbol under the cursor
// (F12), opening the target file if it is in another file of the package or
// workspace.
func (a *GioApp) GotoDefinition() bool {
	t := a.tab()
	if t.lang != LangGo {
		a.status = "go def: active buffer is not a .go file"
		a.statusErr = false
		return false
	}
	src := t.ed.Text()
	caret, _ := t.ed.Selection()
	line, col := lineColForRuneOffset(src, caret)
	res, ok := GoDefinition(context.Background(), t.path, src, line, col, a.collectFiles(), a.opts.ReadFile)
	if !ok {
		a.status = "go def: no symbol under cursor"
		a.statusErr = false
		return false
	}
	if res.Location.Path != "" && res.Location.Path != "buffer.go" && res.Location.Path != t.path {
		if err := a.OpenFile(res.Location.Path); err != nil {
			a.status = "go def: " + err.Error()
			a.statusErr = true
			return false
		}
	}
	a.JumpToLine(res.Location.Line, res.Location.Col)
	a.status = fmt.Sprintf("def: %s (%s:%d)", res.Hover.Name, relDisplayPath(a.rootDir, res.Location.Path), res.Location.Line)
	a.statusErr = false
	return true
}

// HoverSymbol displays signature and doc comment info for the Go symbol under
// the cursor (Cmd+K / Ctrl+K) in the hover bar and status line.
func (a *GioApp) HoverSymbol() bool {
	t := a.tab()
	if t.lang != LangGo {
		a.status = "go hover: active buffer is not a .go file"
		a.statusErr = false
		return false
	}
	src := t.ed.Text()
	caret, _ := t.ed.Selection()
	line, col := lineColForRuneOffset(src, caret)
	info, ok := GoHover(context.Background(), t.path, src, line, col, a.collectFiles(), a.opts.ReadFile)
	if !ok {
		a.hoverOpen = false
		a.status = "go hover: no symbol under cursor"
		a.statusErr = false
		return false
	}
	a.hoverInfo = info
	a.hoverOpen = true
	a.status = info.Signature
	a.statusErr = false
	return true
}

// CloseHover dismisses the Go symbol hover bar.
func (a *GioApp) CloseHover() {
	a.hoverOpen = false
	a.focusEditor = true
}

// HoverInfo returns the active Go hover information and whether the hover bar
// is currently visible.
func (a *GioApp) HoverInfo() (GoHoverInfo, bool) {
	return a.hoverInfo, a.hoverOpen
}

func (a *GioApp) collectFiles() []string {
	if a.opts.ListFiles != nil {
		dir := a.rootDir
		if dir == "" {
			if p := a.tab().path; p != "" {
				if d := path.Dir(p); d != "" && d != "." {
					dir = d
				}
			}
		}
		if files, err := a.opts.ListFiles(dir); err == nil {
			return files
		}
	}
	// Fallback: offer currently open tab paths when no VFS lister is wired.
	var out []string
	for _, t := range a.tabs {
		if t.path != "" {
			out = append(out, t.path)
		}
	}
	return out
}

// Save writes the active buffer via GioOptions.WriteFile. For Go files (.go),
// it automatically runs go/format.Source before writing; on syntax error it
// preserves and saves the user's edits and reports the gofmt error on the
// status line.
func (a *GioApp) Save() error {
	if a.opts.WriteFile == nil {
		err := errors.New("editor is read-only (no WriteFile configured)")
		a.status = err.Error()
		a.statusErr = true
		return err
	}
	t := a.tab()
	if t.path == "" {
		err := errors.New("no file path set")
		a.status = err.Error()
		a.statusErr = true
		return err
	}

	content := t.ed.Text()
	var (
		formatted bool
		fmtErr    error
	)
	if t.lang == LangGo {
		out, changed, err := FormatGoSource(content)
		if err != nil {
			fmtErr = err
		} else if changed {
			line, col := t.ed.CaretPos()
			newCaret := RuneOffsetForLineCol(out, line, col)
			t.ed.SetText(out)
			t.ed.SetCaret(newCaret, newCaret)
			t.hist.ForceCheckpoint(out, newCaret, newCaret, a.now())
			t.lastText = out
			content = out
			formatted = true
			if a.findOpen {
				a.refreshFindMatches(false)
			}
		}
	}

	if err := a.opts.WriteFile(t.path, []byte(content)); err != nil {
		a.status = "save failed: " + err.Error()
		a.statusErr = true
		return err
	}
	t.savedText = content
	t.lastText = content
	t.dirty = false

	switch {
	case fmtErr != nil:
		a.status = "saved (gofmt error: " + fmtErr.Error() + ")"
		a.statusErr = true
	case formatted:
		a.status = fmt.Sprintf("formatted & saved %d lines, %d bytes", a.LineCount(), len(content))
		a.statusErr = false
	default:
		a.status = fmt.Sprintf("saved %d lines, %d bytes", a.LineCount(), len(content))
		a.statusErr = false
	}
	return nil
}

// Frame draws one frame of the editor and processes keyboard/pointer events.
func (a *GioApp) Frame(gtx layout.Context) {
	a.lastNow = gtx.Now
	t := a.tab()

	if !a.begun {
		a.begun = true
		a.focusEditor = true
	}

	// Process global and modal keyboard shortcuts BEFORE widget.Editor.Update
	// so our coalesced Undo/Redo, Find, Quick-Open, and Tab shortcuts take
	// precedence cleanly without double-handling.
	if a.handleKeys(gtx, t) {
		return
	}

	// Drain Quick-Open input events when open.
	if a.quickOpen {
		for {
			ev, ok := a.quickEd.Update(gtx)
			if !ok {
				break
			}
			if _, isSubmit := ev.(widget.SubmitEvent); isSubmit {
				_ = a.ConfirmQuickOpen()
				break
			}
		}
		if a.quickOpen {
			if q := a.quickEd.Text(); q != a.quickQuery {
				a.quickQuery = q
				a.quickResults = FuzzyFilter(a.quickFiles, q)
				a.quickSel = 0
			}
		}
	}

	// Drain Find bar input events when open.
	if a.findOpen {
		for {
			ev, ok := a.findEd.Update(gtx)
			if !ok {
				break
			}
			if _, isSubmit := ev.(widget.SubmitEvent); isSubmit {
				a.FindNext()
			}
		}
		if q := a.findEd.Text(); q != a.findQuery {
			a.findQuery = q
			a.refreshFindMatches(true)
		}
	}

	// Drain Project-Wide Search input events when open.
	if a.grepOpen {
		for {
			ev, ok := a.grepEd.Update(gtx)
			if !ok {
				break
			}
			if _, isSubmit := ev.(widget.SubmitEvent); isSubmit {
				_ = a.ConfirmProjectSearch()
				break
			}
		}
		if a.grepOpen {
			if q := a.grepEd.Text(); q != a.grepQuery {
				a.grepQuery = q
				a.runProjectSearch()
			}
		}
	}

	// Refresh active tab reference in case Quick-Open switched tabs.
	t = a.tab()

	// Drain active editor events, record coalesced undo history, and update dirty state.
	for {
		if _, ok := t.ed.Update(gtx); !ok {
			break
		}
	}
	cur := t.ed.Text()
	if cur != t.lastText {
		start, end := t.ed.Selection()
		t.hist.Record(cur, start, end, gtx.Now)
		t.lastText = cur
		if a.findOpen {
			a.refreshFindMatches(false)
		}
	}
	t.dirty = cur != t.savedText

	// Handle toolbar & modal button clicks.
	if a.saveBtn.Clicked(gtx) {
		_ = a.Save()
		cur = a.tab().ed.Text()
	}
	if a.modeBtn.Clicked(gtx) {
		a.preview = !a.preview
		if !a.preview {
			a.focusEditor = true
		}
	}
	if a.findBtn.Clicked(gtx) {
		if a.findOpen {
			a.CloseFind()
		} else {
			a.OpenFind()
		}
	}
	if a.grepBtn.Clicked(gtx) {
		if a.grepOpen {
			a.CloseProjectSearch()
		} else {
			a.OpenProjectSearch()
		}
	}
	if a.grepCaseBtn.Clicked(gtx) {
		a.grepCase = !a.grepCase
		a.runProjectSearch()
	}
	if a.grepCloseBtn.Clicked(gtx) {
		a.CloseProjectSearch()
	}
	if a.filesBtn.Clicked(gtx) {
		a.SetSidebarOpen(!a.sidebarOpen)
	}
	if a.newTabBtn.Clicked(gtx) {
		a.NewTab()
		cur = a.tab().ed.Text()
	}
	if a.findPrevBtn.Clicked(gtx) {
		a.FindPrev()
	}
	if a.findNextBtn.Clicked(gtx) {
		a.FindNext()
	}
	if a.findCaseBtn.Clicked(gtx) {
		a.findCase = !a.findCase
		a.refreshFindMatches(true)
	}
	if a.findCloseBtn.Clicked(gtx) {
		a.CloseFind()
	}
	if a.sidebarRefreshBtn.Clicked(gtx) {
		a.RefreshFiles()
	}
	if a.hoverCloseBtn.Clicked(gtx) {
		a.CloseHover()
	}

	// Apply deferred focus transitions after event draining.
	switch {
	case a.focusQuick && a.quickOpen:
		a.focusQuick = false
		gtx.Execute(key.FocusCmd{Tag: &a.quickEd})
	case a.focusGrep && a.grepOpen:
		a.focusGrep = false
		gtx.Execute(key.FocusCmd{Tag: &a.grepEd})
	case a.focusFind && a.findOpen:
		a.focusFind = false
		gtx.Execute(key.FocusCmd{Tag: &a.findEd})
	case a.focusEditor && !a.preview && !a.quickOpen:
		a.focusEditor = false
		gtx.Execute(key.FocusCmd{Tag: &a.tab().ed})
	}

	look := panel.Look(a.th)
	paint.Fill(gtx.Ops, look.Page)

	cur = a.tab().ed.Text()
	layout.Stack{Alignment: layout.N}.Layout(gtx,
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return a.tabBar(gtx, look)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return hrule(gtx, look.Edge)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return a.toolbar(gtx, look)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return hrule(gtx, look.Edge)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					if !a.findOpen {
						return layout.Dimensions{}
					}
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return a.findBar(gtx, look)
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return hrule(gtx, look.Edge)
						}),
					)
				}),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							if !a.sidebarOpen {
								return layout.Dimensions{}
							}
							return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									return a.fileSidebar(gtx, look)
								}),
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									return vrule(gtx, look.Edge)
								}),
							)
						}),
						layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							if a.preview {
								return a.syntaxView(gtx, look, cur)
							}
							return a.editView(gtx, look, cur)
						}),
					)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					if !a.grepOpen {
						return layout.Dimensions{}
					}
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return hrule(gtx, look.Edge)
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return a.projectSearchPanel(gtx, look)
						}),
					)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					if !a.hoverOpen {
						return layout.Dimensions{}
					}
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return hrule(gtx, look.Edge)
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return a.hoverBar(gtx, look)
						}),
					)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return hrule(gtx, look.Edge)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return a.statusBar(gtx, look, cur)
				}),
			)
		}),
		layout.Stacked(func(gtx layout.Context) layout.Dimensions {
			if !a.quickOpen {
				return layout.Dimensions{}
			}
			return a.quickOpenOverlay(gtx, look)
		}),
	)
}

func (a *GioApp) handleKeys(gtx layout.Context, t *editorTab) (closed bool) {
	event.Op(gtx.Ops, a)

	filters := []event.Filter{
		// Save
		key.Filter{Name: "S", Required: key.ModShortcut},
		key.Filter{Name: "S", Required: key.ModCtrl},
		// Close tab / window
		key.Filter{Name: "W", Required: key.ModShortcut},
		key.Filter{Name: "W", Required: key.ModCtrl},
		// Cycle tabs (Ctrl+Tab / Ctrl+Shift+Tab)
		key.Filter{Name: key.NameTab, Required: key.ModCtrl, Optional: key.ModShift},
		// Find (Cmd+F), Project Search (Cmd+Shift+F) & Find Next/Prev
		key.Filter{Name: "F", Required: key.ModShortcut, Optional: key.ModShift},
		key.Filter{Name: "F", Required: key.ModCtrl, Optional: key.ModShift},
		key.Filter{Name: "G", Required: key.ModShortcut, Optional: key.ModShift},
		key.Filter{Name: "G", Required: key.ModCtrl, Optional: key.ModShift},
		// Quick-Open (Cmd+P / Ctrl+P), Sidebar (Cmd+B / Ctrl+B), Go Diagnostics (Cmd+Shift+B)
		key.Filter{Name: "P", Required: key.ModShortcut},
		key.Filter{Name: "P", Required: key.ModCtrl},
		key.Filter{Name: "B", Required: key.ModShortcut, Optional: key.ModShift},
		key.Filter{Name: "B", Required: key.ModCtrl, Optional: key.ModShift},
		// New tab (Cmd+T / Ctrl+T)
		key.Filter{Name: "T", Required: key.ModShortcut},
		key.Filter{Name: "T", Required: key.ModCtrl},
		// Go code intelligence: Go-to-Definition (F12) and Hover/Signature info (Cmd+K / Ctrl+K)
		key.Filter{Name: key.NameF12},
		key.Filter{Name: "K", Required: key.ModShortcut},
		key.Filter{Name: "K", Required: key.ModCtrl},
		// Escape closes Quick-Open, Project Search, Find bar, or Hover bar
		key.Filter{Name: key.NameEscape},
	}

	// Intercept Undo/Redo for the active buffer (both focused and unfocused) so
	// Gio's widget.Editor doesn't run its own separate uncoalesced undo stack.
	if !a.quickOpen && (!a.findOpen || !gtx.Focused(&a.findEd)) && (!a.grepOpen || !gtx.Focused(&a.grepEd)) {
		filters = append(filters,
			key.Filter{Focus: &t.ed, Name: "Z", Required: key.ModShortcut, Optional: key.ModShift},
			key.Filter{Focus: &t.ed, Name: "Z", Required: key.ModCtrl, Optional: key.ModShift},
			key.Filter{Focus: &t.ed, Name: "Y", Required: key.ModCtrl},
			key.Filter{Name: "Z", Required: key.ModShortcut, Optional: key.ModShift},
			key.Filter{Name: "Z", Required: key.ModCtrl, Optional: key.ModShift},
			key.Filter{Name: "Y", Required: key.ModCtrl},
		)
	}

	// Modal navigation keys when Find bar is open.
	if a.findOpen {
		filters = append(filters,
			key.Filter{Focus: &a.findEd, Name: key.NameEscape},
			key.Filter{Focus: &a.findEd, Name: key.NameReturn, Optional: key.ModShift},
			key.Filter{Focus: &a.findEd, Name: key.NameEnter, Optional: key.ModShift},
		)
	}

	// Modal navigation keys when Project Search panel is open.
	if a.grepOpen {
		filters = append(filters,
			key.Filter{Focus: &a.grepEd, Name: key.NameEscape},
			key.Filter{Focus: &a.grepEd, Name: key.NameUpArrow},
			key.Filter{Focus: &a.grepEd, Name: key.NameDownArrow},
			key.Filter{Focus: &a.grepEd, Name: key.NameReturn},
			key.Filter{Focus: &a.grepEd, Name: key.NameEnter},
		)
	}

	// Modal navigation keys when Quick-Open is open.
	if a.quickOpen {
		filters = append(filters,
			key.Filter{Focus: &a.quickEd, Name: key.NameEscape},
			key.Filter{Focus: &a.quickEd, Name: key.NameUpArrow},
			key.Filter{Focus: &a.quickEd, Name: key.NameDownArrow},
			key.Filter{Focus: &a.quickEd, Name: key.NameReturn},
			key.Filter{Focus: &a.quickEd, Name: key.NameEnter},
			key.Filter{Name: key.NameUpArrow},
			key.Filter{Name: key.NameDownArrow},
		)
	}

	for {
		ev, ok := gtx.Event(filters...)
		if !ok {
			break
		}
		ke, ok := ev.(key.Event)
		if !ok || ke.State != key.Press {
			continue
		}
		switch ke.Name {
		case "S":
			if ke.Modifiers.Contain(key.ModShortcut) || ke.Modifiers.Contain(key.ModCtrl) {
				_ = a.Save()
			}
		case "W":
			if ke.Modifiers.Contain(key.ModShortcut) || ke.Modifiers.Contain(key.ModCtrl) {
				wasLast := len(a.tabs) == 1 && a.opts.Close != nil
				a.CloseActiveTab()
				if wasLast {
					return true
				}
			}
		case key.NameTab:
			if ke.Modifiers.Contain(key.ModCtrl) {
				if ke.Modifiers.Contain(key.ModShift) {
					a.PrevTab()
				} else {
					a.NextTab()
				}
			}
		case "Z":
			if ke.Modifiers.Contain(key.ModShortcut) || ke.Modifiers.Contain(key.ModCtrl) {
				if ke.Modifiers.Contain(key.ModShift) {
					a.Redo()
				} else {
					a.Undo()
				}
			}
		case "Y":
			if ke.Modifiers.Contain(key.ModCtrl) {
				a.Redo()
			}
		case "F":
			if ke.Modifiers.Contain(key.ModShortcut) || ke.Modifiers.Contain(key.ModCtrl) {
				if ke.Modifiers.Contain(key.ModShift) {
					a.OpenProjectSearch()
				} else {
					a.OpenFind()
				}
			}
		case "G":
			if ke.Modifiers.Contain(key.ModShortcut) || ke.Modifiers.Contain(key.ModCtrl) {
				if ke.Modifiers.Contain(key.ModShift) {
					a.FindPrev()
				} else {
					a.FindNext()
				}
			}
		case "P":
			if ke.Modifiers.Contain(key.ModShortcut) || ke.Modifiers.Contain(key.ModCtrl) {
				if a.quickOpen {
					a.CloseQuickOpen()
				} else {
					a.OpenQuickOpen()
				}
			}
		case "B":
			if ke.Modifiers.Contain(key.ModShortcut) || ke.Modifiers.Contain(key.ModCtrl) {
				if ke.Modifiers.Contain(key.ModShift) {
					_ = a.CheckDiagnostics()
				} else {
					a.SetSidebarOpen(!a.sidebarOpen)
				}
			}
		case "T":
			if ke.Modifiers.Contain(key.ModShortcut) || ke.Modifiers.Contain(key.ModCtrl) {
				a.NewTab()
			}
		case key.NameF12:
			a.GotoDefinition()
		case "K":
			if ke.Modifiers.Contain(key.ModShortcut) || ke.Modifiers.Contain(key.ModCtrl) {
				a.HoverSymbol()
			}
		case key.NameEscape:
			if a.quickOpen {
				a.CloseQuickOpen()
			} else if a.grepOpen {
				a.CloseProjectSearch()
			} else if a.findOpen {
				a.CloseFind()
			} else if a.hoverOpen {
				a.CloseHover()
			}
		case key.NameUpArrow:
			if a.quickOpen && len(a.quickResults) > 0 {
				a.quickSel = (a.quickSel - 1 + len(a.quickResults)) % len(a.quickResults)
			} else if a.grepOpen && len(a.grepMatches) > 0 {
				a.grepSel = (a.grepSel - 1 + len(a.grepMatches)) % len(a.grepMatches)
			}
		case key.NameDownArrow:
			if a.quickOpen && len(a.quickResults) > 0 {
				a.quickSel = (a.quickSel + 1) % len(a.quickResults)
			} else if a.grepOpen && len(a.grepMatches) > 0 {
				a.grepSel = (a.grepSel + 1) % len(a.grepMatches)
			}
		case key.NameReturn, key.NameEnter:
			if a.quickOpen {
				_ = a.ConfirmQuickOpen()
			} else if a.grepOpen && gtx.Focused(&a.grepEd) {
				_ = a.ConfirmProjectSearch()
			} else if a.findOpen {
				if ke.Modifiers.Contain(key.ModShift) {
					a.FindPrev()
				} else {
					a.FindNext()
				}
			}
		}
	}
	return false
}

func (a *GioApp) tabBar(gtx layout.Context, look style.Look) layout.Dimensions {
	h := gtx.Dp(unit.Dp(32))
	gtx.Constraints.Min.Y, gtx.Constraints.Max.Y = h, h
	paint.FillShape(gtx.Ops, look.Side, clip.Rect{Max: image.Pt(gtx.Constraints.Max.X, h)}.Op())

	// Handle tab clicks and close clicks before laying out.
	closeIdx := -1
	for i, t := range a.tabs {
		if t.closeBtn.Clicked(gtx) {
			closeIdx = i
			break
		}
		if t.tabBtn.Clicked(gtx) {
			a.SwitchTab(i)
		}
	}
	if closeIdx >= 0 {
		a.CloseTab(closeIdx)
	}

	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return a.tabList.Layout(gtx, len(a.tabs), func(gtx layout.Context, i int) layout.Dimensions {
				t := a.tabs[i]
				active := i == a.active
				name := "Untitled"
				if t.path != "" {
					name = path.Base(t.path)
				}
				bg := look.Side
				fg := look.Muted
				if active {
					bg = look.Page
					fg = look.Text
				} else if t.tabBtn.Hovered() {
					bg = look.Card
				}

				return t.tabBtn.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					rec := op.Record(gtx.Ops)
					gtx.Constraints.Min.Y, gtx.Constraints.Max.Y = h, h
					d := layout.Inset{Left: 10, Right: 6}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								l := material.Label(a.th, 12, name)
								l.Color = fg
								l.MaxLines = 1
								if active {
									l.Font.Weight = font.Bold
								}
								return l.Layout(gtx)
							}),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								if !t.dirty {
									return layout.Dimensions{}
								}
								return layout.Inset{Left: 6}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
									return panel.Dot(gtx, look.Accent)
								})
							}),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return layout.Inset{Left: 6}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
									return t.closeBtn.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
										return layout.UniformInset(2).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
											l := material.Label(a.th, 11, "×")
											l.Color = look.Muted
											if t.closeBtn.Hovered() {
												l.Color = look.Text
											}
											return l.Layout(gtx)
										})
									})
								})
							}),
						)
					})
					call := rec.Stop()
					sz := d.Size
					paint.FillShape(gtx.Ops, bg, clip.Rect{Max: sz}.Op())
					call.Add(gtx.Ops)
					if active {
						barH := max(2, gtx.Dp(2))
						paint.FillShape(gtx.Ops, look.Accent, clip.Rect{
							Min: image.Pt(0, sz.Y-barH),
							Max: image.Pt(sz.X, sz.Y),
						}.Op())
					}
					w := max(1, gtx.Dp(1))
					paint.FillShape(gtx.Ops, look.Edge, clip.Rect{
						Min: image.Pt(sz.X-w, 4),
						Max: image.Pt(sz.X, sz.Y-4),
					}.Op())
					return d
				})
			})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Left: 4, Right: 8}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return a.newTabBtn.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Top: 4, Bottom: 4, Left: 8, Right: 8}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						l := material.Label(a.th, 13, "+")
						l.Color = look.Muted
						l.Font.Weight = font.Bold
						if a.newTabBtn.Hovered() {
							l.Color = look.Text
						}
						return l.Layout(gtx)
					})
				})
			})
		}),
	)
}

func (a *GioApp) toolbar(gtx layout.Context, look style.Look) layout.Dimensions {
	t := a.tab()
	h := gtx.Dp(unit.Dp(38))
	gtx.Constraints.Min.Y, gtx.Constraints.Max.Y = h, h
	paint.FillShape(gtx.Ops, look.Side, clip.Rect{Max: image.Pt(gtx.Constraints.Max.X, h)}.Op())

	title := "Untitled"
	if t.path != "" {
		title = path.Base(t.path)
	}
	modeLabel := "Highlight"
	if a.preview {
		modeLabel = "Edit"
	}

	return layout.Inset{Left: 12, Right: 12}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if a.opts.ListFiles == nil {
					return layout.Dimensions{}
				}
				return layout.Inset{Right: 8}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					if a.sidebarOpen {
						return panel.Primary(a.th, &a.filesBtn, "Files")(gtx)
					}
					return panel.Button(a.th, &a.filesBtn, "Files")(gtx)
				})
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				l := material.Label(a.th, 14, title)
				l.Font.Weight = font.Bold
				l.Color = look.Text
				l.MaxLines = 1
				return l.Layout(gtx)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if !t.dirty {
					return layout.Dimensions{}
				}
				return layout.Inset{Left: 8}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return panel.Dot(gtx, look.Accent)
				})
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Left: 10}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					l := material.Label(a.th, 11, t.lang.String())
					l.Color = look.Muted
					l.MaxLines = 1
					return l.Layout(gtx)
				})
			}),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return layout.Dimensions{Size: image.Pt(gtx.Constraints.Max.X, 1)}
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Right: 8}.Layout(gtx, panel.Button(a.th, &a.findBtn, "Find"))
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Right: 8}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					if a.grepOpen {
						return panel.Primary(a.th, &a.grepBtn, "Grep")(gtx)
					}
					return panel.Button(a.th, &a.grepBtn, "Grep")(gtx)
				})
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Right: 8}.Layout(gtx, panel.Button(a.th, &a.modeBtn, modeLabel))
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if t.dirty {
					return panel.Primary(a.th, &a.saveBtn, "Save")(gtx)
				}
				return panel.Button(a.th, &a.saveBtn, "Save")(gtx)
			}),
		)
	})
}

func (a *GioApp) findBar(gtx layout.Context, look style.Look) layout.Dimensions {
	h := gtx.Dp(unit.Dp(38))
	gtx.Constraints.Min.Y, gtx.Constraints.Max.Y = h, h
	paint.FillShape(gtx.Ops, look.Card, clip.Rect{Max: image.Pt(gtx.Constraints.Max.X, h)}.Op())

	matchLabel := ""
	matchColor := look.Muted
	if a.findQuery != "" {
		if len(a.findMatches) == 0 {
			matchLabel = "No matches"
			matchColor = style.Warn
		} else {
			matchLabel = fmt.Sprintf("%d / %d", a.findIdx+1, len(a.findMatches))
		}
	}

	return layout.Inset{Left: 12, Right: 12}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Right: 8}.Layout(gtx, panel.Line(a.th, 12, "Find", look.Muted))
			}),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				maxW := gtx.Dp(260)
				if gtx.Constraints.Max.X > maxW {
					gtx.Constraints.Max.X = maxW
				}
				return panel.Field(gtx, a.th, &a.findEd, "Search in file…")
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Left: 8, Right: 8}.Layout(gtx, panel.Line(a.th, 11, matchLabel, matchColor))
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Right: 4}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					if a.findCase {
						return panel.Primary(a.th, &a.findCaseBtn, "Aa")(gtx)
					}
					return panel.Button(a.th, &a.findCaseBtn, "Aa")(gtx)
				})
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Right: 4}.Layout(gtx, panel.Button(a.th, &a.findPrevBtn, "Prev"))
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Right: 4}.Layout(gtx, panel.Button(a.th, &a.findNextBtn, "Next"))
			}),
			layout.Rigid(panel.Button(a.th, &a.findCloseBtn, "×")),
		)
	})
}

func (a *GioApp) fileSidebar(gtx layout.Context, look style.Look) layout.Dimensions {
	if len(a.sidebarBtns) < len(a.sidebarFiles) {
		a.sidebarBtns = make([]widget.Clickable, len(a.sidebarFiles))
	}
	for i, f := range a.sidebarFiles {
		if a.sidebarBtns[i].Clicked(gtx) {
			_ = a.OpenFile(f)
			break
		}
	}
	activePath := a.tab().path
	headerTitle := "FILES"
	if a.rootDir != "" {
		headerTitle = path.Base(a.rootDir)
	}

	return panel.Sidebar(gtx, a.th, 210, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: 8, Bottom: 6, Left: 12, Right: 8}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							l := material.Label(a.th, 11, strings.ToUpper(headerTitle))
							l.Color = look.Muted
							l.Font.Weight = font.Bold
							l.MaxLines = 1
							return l.Layout(gtx)
						}),
						layout.Rigid(panel.Button(a.th, &a.sidebarRefreshBtn, "↻")),
					)
				})
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return hrule(gtx, look.Edge)
			}),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				if len(a.sidebarFiles) == 0 {
					return layout.Inset{Top: 12, Left: 12, Right: 12}.Layout(gtx, panel.Line(a.th, 12, "No files", look.Muted))
				}
				return material.List(a.th, &a.sidebarList).Layout(gtx, len(a.sidebarFiles), func(gtx layout.Context, idx int) layout.Dimensions {
					fp := a.sidebarFiles[idx]
					label := relDisplayPath(a.rootDir, fp)
					chosen := fp == activePath
					return panel.Row(gtx, a.th, &a.sidebarBtns[idx], chosen, func(gtx layout.Context) layout.Dimensions {
						l := material.Label(a.th, 12, label)
						l.MaxLines = 1
						l.Color = look.Text
						if !chosen {
							l.Color = look.Muted
						}
						return l.Layout(gtx)
					})
				})
			}),
		)
	})
}

func (a *GioApp) quickOpenOverlay(gtx layout.Context, look style.Look) layout.Dimensions {
	if len(a.quickBtns) < len(a.quickResults) {
		a.quickBtns = make([]widget.Clickable, len(a.quickResults))
	}
	for i := range a.quickResults {
		if a.quickBtns[i].Clicked(gtx) {
			a.quickSel = i
			_ = a.ConfirmQuickOpen()
			return layout.Dimensions{}
		}
	}

	maxW := min(gtx.Dp(460), max(220, gtx.Constraints.Max.X-gtx.Dp(40)))
	maxH := min(gtx.Dp(340), max(160, gtx.Constraints.Max.Y-gtx.Dp(80)))

	return layout.Inset{Top: 42}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Min.X = maxW
		gtx.Constraints.Max.X = maxW
		gtx.Constraints.Max.Y = maxH
		return panel.CardEdge(gtx, a.th, look.Accent, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return panel.Field(gtx, a.th, &a.quickEd, "Quick Open (type filename, Enter to open, Esc to close)…")
				}),
				layout.Rigid(layout.Spacer{Height: 6}.Layout),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					if len(a.quickResults) == 0 {
						return layout.Inset{Top: 8, Left: 6}.Layout(gtx, panel.Line(a.th, 12, "No matching files", look.Muted))
					}
					return material.List(a.th, &a.quickList).Layout(gtx, len(a.quickResults), func(gtx layout.Context, i int) layout.Dimensions {
						res := a.quickResults[i]
						chosen := i == a.quickSel
						return panel.Row(gtx, a.th, &a.quickBtns[i], chosen, func(gtx layout.Context) layout.Dimensions {
							return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									l := material.Label(a.th, 12, path.Base(res.Path))
									l.Color = look.Text
									l.Font.Weight = font.Bold
									l.MaxLines = 1
									return l.Layout(gtx)
								}),
								layout.Rigid(layout.Spacer{Width: 8}.Layout),
								layout.Flexed(1, panel.Line(a.th, 11, relDisplayPath(a.rootDir, res.Path), look.Muted)),
							)
						})
					})
				}),
			)
		})
	})
}

func (a *GioApp) editView(gtx layout.Context, look style.Look, content string) layout.Dimensions {
	const (
		codeSp = unit.Sp(13)
		lineH  = unit.Sp(19)
	)
	t := a.tab()
	nLines := strings.Count(content, "\n") + 1
	gutterW := gtx.Dp(unit.Dp(50))

	if t.pendingScrollLine > 0 {
		linePx := gtx.Sp(lineH)
		target := max(0, (t.pendingScrollLine-1-3)*linePx)
		t.scroll.Position.First = 0
		t.scroll.Position.Offset = target
		t.pendingScrollLine = 0
	}

	return material.List(a.th, &t.scroll).Layout(gtx, 1, func(gtx layout.Context, _ int) layout.Dimensions {
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Start}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return a.lineNumberGutter(gtx, look, gutterW, nLines, codeSp, lineH)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				w := max(1, gtx.Dp(1))
				paint.FillShape(gtx.Ops, look.Edge, clip.Rect{Max: image.Pt(w, gtx.Constraints.Max.Y)}.Op())
				return layout.Dimensions{Size: image.Pt(w, 1)}
			}),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: 8, Bottom: 16, Left: 10, Right: 12}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					ed := material.Editor(a.th, &t.ed, "Start typing…")
					ed.TextSize = codeSp
					ed.LineHeight = lineH
					ed.Color = look.Text
					ed.HintColor = look.Muted
					ed.SelectionColor = look.Tint
					return ed.Layout(gtx)
				})
			}),
		)
	})
}

func (a *GioApp) lineNumberGutter(gtx layout.Context, look style.Look, gutterW, nLines int, sp, lh unit.Sp) layout.Dimensions {
	var b strings.Builder
	for i := 1; i <= nLines; i++ {
		if i > 1 {
			b.WriteByte('\n')
		}
		b.WriteString(strconv.Itoa(i))
	}
	gtx.Constraints.Min.X, gtx.Constraints.Max.X = gutterW, gutterW
	return layout.Inset{Top: 8, Bottom: 16, Left: 6, Right: 8}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		l := material.Label(a.th, sp, b.String())
		l.LineHeight = lh
		l.Alignment = text.End
		l.Color = look.Muted
		return l.Layout(gtx)
	})
}

func (a *GioApp) syntaxView(gtx layout.Context, look style.Look, content string) layout.Dimensions {
	const (
		codeSp = unit.Sp(13)
		lineH  = unit.Sp(19)
	)
	t := a.tab()
	lines := strings.Split(content, "\n")
	gutterW := gtx.Dp(unit.Dp(50))

	if t.pendingScrollLine > 0 {
		t.previewList.ScrollTo(max(0, t.pendingScrollLine-1-3))
		t.pendingScrollLine = 0
	}

	curMatchLine := -1
	if a.findOpen && a.findIdx >= 0 && a.findIdx < len(a.findMatches) {
		curMatchLine = a.findMatches[a.findIdx].Line
	}

	return material.List(a.th, &t.previewList).Layout(gtx, len(lines), func(gtx layout.Context, idx int) layout.Dimensions {
		line := strings.ReplaceAll(lines[idx], "\t", "    ")
		toks := HighlightLine(t.lang, line)
		return layout.Stack{}.Layout(gtx,
			layout.Expanded(func(gtx layout.Context) layout.Dimensions {
				if idx == curMatchLine {
					paint.FillShape(gtx.Ops, look.Tint, clip.Rect{Max: gtx.Constraints.Min}.Op())
				}
				return layout.Dimensions{Size: gtx.Constraints.Min}
			}),
			layout.Stacked(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: 1, Bottom: 1}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Baseline}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							gtx.Constraints.Min.X, gtx.Constraints.Max.X = gutterW, gutterW
							return layout.Inset{Left: 6, Right: 8}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								l := material.Label(a.th, codeSp, strconv.Itoa(idx+1))
								l.LineHeight = lineH
								l.Alignment = text.End
								l.Color = look.Muted
								l.MaxLines = 1
								return l.Layout(gtx)
							})
						}),
						layout.Rigid(layout.Spacer{Width: 10}.Layout),
						layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							if len(toks) == 0 {
								l := material.Label(a.th, codeSp, " ")
								l.LineHeight = lineH
								l.MaxLines = 1
								return l.Layout(gtx)
							}
							children := make([]layout.FlexChild, 0, len(toks))
							for _, tok := range toks {
								tok := tok
								children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									l := material.Label(a.th, codeSp, tok.Text)
									l.LineHeight = lineH
									l.MaxLines = 1
									l.Color = tokenColor(look, tok.Kind)
									if tok.Kind == TokKeyword || tok.Kind == TokHeading {
										l.Font.Weight = font.Bold
									}
									return l.Layout(gtx)
								}))
							}
							return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Baseline}.Layout(gtx, children...)
						}),
					)
				})
			}),
		)
	})
}

func (a *GioApp) projectSearchPanel(gtx layout.Context, look style.Look) layout.Dimensions {
	if len(a.grepBtns) < len(a.grepMatches) {
		a.grepBtns = make([]widget.Clickable, len(a.grepMatches))
	}
	for i := range a.grepMatches {
		if a.grepBtns[i].Clicked(gtx) {
			a.grepSel = i
			_ = a.ConfirmProjectSearch()
			break
		}
	}

	panelH := min(gtx.Dp(unit.Dp(210)), max(gtx.Dp(unit.Dp(120)), gtx.Constraints.Max.Y/3))
	gtx.Constraints.Min.Y, gtx.Constraints.Max.Y = panelH, panelH
	paint.FillShape(gtx.Ops, look.Card, clip.Rect{Max: image.Pt(gtx.Constraints.Max.X, panelH)}.Op())

	countLabel := ""
	countColor := look.Muted
	if a.grepQuery != "" {
		switch {
		case len(a.grepMatches) == 0:
			countLabel = "No matches"
			countColor = style.Warn
		case a.grepTruncated:
			countLabel = fmt.Sprintf("%d+ matches", len(a.grepMatches))
		default:
			countLabel = fmt.Sprintf("%d matches", len(a.grepMatches))
		}
	}

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: 6, Bottom: 6, Left: 12, Right: 12}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Right: 8}.Layout(gtx, panel.Line(a.th, 12, "Search in Files", look.Muted))
					}),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						maxW := gtx.Dp(320)
						if gtx.Constraints.Max.X > maxW {
							gtx.Constraints.Max.X = maxW
						}
						return panel.Field(gtx, a.th, &a.grepEd, "Search across workspace… (Enter to open, Esc to close)")
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Left: 8, Right: 8}.Layout(gtx, panel.Line(a.th, 11, countLabel, countColor))
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Right: 4}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							if a.grepCase {
								return panel.Primary(a.th, &a.grepCaseBtn, "Aa")(gtx)
							}
							return panel.Button(a.th, &a.grepCaseBtn, "Aa")(gtx)
						})
					}),
					layout.Rigid(panel.Button(a.th, &a.grepCloseBtn, "×")),
				)
			})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return hrule(gtx, look.Edge)
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			if a.grepQuery == "" {
				return layout.Inset{Top: 10, Left: 12, Right: 12}.Layout(gtx, panel.Line(a.th, 12, "Type a query to search across workspace files", look.Muted))
			}
			if len(a.grepMatches) == 0 {
				return layout.Inset{Top: 10, Left: 12, Right: 12}.Layout(gtx, panel.Line(a.th, 12, "No matching lines found", look.Muted))
			}
			return material.List(a.th, &a.grepList).Layout(gtx, len(a.grepMatches), func(gtx layout.Context, i int) layout.Dimensions {
				m := a.grepMatches[i]
				chosen := i == a.grepSel
				loc := fmt.Sprintf("%s:%d:", relDisplayPath(a.rootDir, m.Path), m.Line)
				return panel.Row(gtx, a.th, &a.grepBtns[i], chosen, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							l := material.Label(a.th, 12, loc)
							l.Color = look.Accent
							l.Font.Weight = font.Bold
							l.MaxLines = 1
							return l.Layout(gtx)
						}),
						layout.Rigid(layout.Spacer{Width: 8}.Layout),
						layout.Flexed(1, panel.Line(a.th, 12, m.Snippet, look.Text)),
					)
				})
			})
		}),
	)
}

func (a *GioApp) hoverBar(gtx layout.Context, look style.Look) layout.Dimensions {
	info := a.hoverInfo
	h := gtx.Dp(unit.Dp(32))
	if info.Doc != "" {
		h = gtx.Dp(unit.Dp(48))
	}
	gtx.Constraints.Min.Y, gtx.Constraints.Max.Y = h, h
	paint.FillShape(gtx.Ops, look.Side, clip.Rect{Max: image.Pt(gtx.Constraints.Max.X, h)}.Op())

	loc := ""
	if info.Location.Path != "" && info.Location.Line > 0 {
		loc = fmt.Sprintf("%s:%d", relDisplayPath(a.rootDir, info.Location.Path), info.Location.Line)
	}

	return layout.Inset{Left: 12, Right: 12, Top: 4, Bottom: 4}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								l := material.Label(a.th, 12, info.Signature)
								l.Color = look.Accent
								l.Font.Weight = font.Bold
								l.MaxLines = 1
								return l.Layout(gtx)
							}),
							layout.Rigid(layout.Spacer{Width: 10}.Layout),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								if loc == "" {
									return layout.Dimensions{}
								}
								return panel.Line(a.th, 11, loc, look.Muted)(gtx)
							}),
						)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						if info.Doc == "" {
							return layout.Dimensions{}
						}
						return panel.Line(a.th, 11, info.Doc, look.Text)(gtx)
					}),
				)
			}),
			layout.Rigid(layout.Spacer{Width: 8}.Layout),
			layout.Rigid(panel.Button(a.th, &a.hoverCloseBtn, "×")),
		)
	})
}

func (a *GioApp) statusBar(gtx layout.Context, look style.Look, content string) layout.Dimensions {
	t := a.tab()
	h := gtx.Dp(unit.Dp(24))
	gtx.Constraints.Min.Y, gtx.Constraints.Max.Y = h, h
	paint.FillShape(gtx.Ops, look.Side, clip.Rect{Max: image.Pt(gtx.Constraints.Max.X, h)}.Op())

	fileLabel := "new buffer"
	if t.path != "" {
		fileLabel = t.path
	}
	if t.dirty {
		fileLabel += " ●"
	}

	statusColor := look.Muted
	if a.statusErr {
		statusColor = style.Bad
	} else if a.status != "" {
		statusColor = style.Good
	}

	line, col := t.ed.CaretPos()
	right := fmt.Sprintf("Ln %d, Col %d · %d lines · F12 Def · Cmd+K Info · Cmd+P Open · Cmd+F Find · Cmd+S Fmt+Save",
		line+1, col+1, strings.Count(content, "\n")+1)

	return layout.Inset{Left: 12, Right: 12}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if a.gitBranch == "" {
					return layout.Dimensions{}
				}
				return layout.Inset{Right: 10}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					l := material.Label(a.th, 11, "git:"+a.gitBranch)
					l.Color = look.Accent
					l.Font.Weight = font.Bold
					l.MaxLines = 1
					return l.Layout(gtx)
				})
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return panel.Line(a.th, 11, fileLabel, look.Text)(gtx)
			}),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				if a.status == "" {
					return layout.Dimensions{Size: image.Pt(gtx.Constraints.Max.X, 1)}
				}
				return layout.Inset{Left: 8}.Layout(gtx, panel.Line(a.th, 11, "· "+a.status, statusColor))
			}),
			layout.Rigid(layout.Spacer{Width: 12}.Layout),
			layout.Rigid(panel.Line(a.th, 11, right, look.Muted)),
		)
	})
}

func relDisplayPath(rootDir, p string) string {
	if rootDir == "" {
		return p
	}
	prefix := strings.TrimRight(rootDir, "/") + "/"
	if strings.HasPrefix(p, prefix) {
		return strings.TrimPrefix(p, prefix)
	}
	return p
}

func tokenColor(look style.Look, k TokenKind) color.NRGBA {
	switch k {
	case TokKeyword, TokHeading:
		return look.Accent
	case TokString:
		return style.Good
	case TokComment:
		return look.Muted
	case TokNumber:
		return style.Warn
	case TokKey:
		return style.Mix(look.Accent, look.Text, 0.7)
	default:
		return look.Text
	}
}

func hrule(gtx layout.Context, c color.NRGBA) layout.Dimensions {
	h := max(1, gtx.Dp(1))
	sz := image.Pt(gtx.Constraints.Max.X, h)
	paint.FillShape(gtx.Ops, c, clip.Rect{Max: sz}.Op())
	return layout.Dimensions{Size: sz}
}

func vrule(gtx layout.Context, c color.NRGBA) layout.Dimensions {
	w := max(1, gtx.Dp(1))
	sz := image.Pt(w, gtx.Constraints.Max.Y)
	paint.FillShape(gtx.Ops, c, clip.Rect{Max: sz}.Op())
	return layout.Dimensions{Size: sz}
}
