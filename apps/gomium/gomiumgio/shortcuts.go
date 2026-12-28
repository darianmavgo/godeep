package gomiumgio

import (
	"slices"
	"strings"

	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"

	"github.com/darianmavgo/gomium/web/devtools"
)

// The keys that do something in the window, as in Chromium: on a Mac those of
// chrome/browser/ui/cocoa/accelerators_cocoa.mm and
// chrome/browser/global_keyboard_shortcuts_mac.mm, else those of
// chrome/browser/ui/accelerator_table.cc. Left out is what Gomium has not:
// printing, opening files, groups of tabs.

type command int

const (
	cmdNone command = iota
	cmdAddress
	cmdBookmark
	cmdBookmarkAll
	cmdBookmarks
	cmdBookmarkBar
	cmdHistory
	cmdFind
	cmdFindNext
	cmdFindPrevious
	cmdReload
	cmdReloadAnew
	cmdStop
	cmdSave
	cmdSource
	cmdDevTools
	cmdInspect
	cmdConsole
	cmdBack
	cmdForward
	cmdZoomIn
	cmdZoomOut
	cmdZoomReset
	cmdHome
	cmdDownloads
	cmdClearData
	cmdSettings
	cmdTabSearch
	cmdDuplicate
	// Those of the window, of which no page hears (IsReservedCommandOrKey).
	cmdNewTab
	cmdCloseTab
	cmdNextTab
	cmdPreviousTab
	cmdMoveTabNext
	cmdMoveTabPrevious
	cmdNewWindow
	cmdNewIncognito
	cmdReopen
	cmdFullScreen
	cmdCloseWindow
)

type chord struct {
	mods key.Modifiers
	name key.Name
}

type keyCommand struct {
	do   command
	keys []chord // menus show the first
}

const (
	ctrl  = key.ModCtrl
	shift = key.ModShift
	alt   = key.ModAlt
	cmd   = key.ModCommand
)

var macShortcuts = []keyCommand{
	{cmdAddress, []chord{{cmd, "L"}, {key.ModSuper, "L"}}},
	{cmdBookmark, []chord{{cmd, "D"}}},
	{cmdBookmarkAll, []chord{{cmd | shift, "D"}}},
	{cmdBookmarks, []chord{{cmd | alt, "B"}}},
	{cmdBookmarkBar, []chord{{cmd | shift, "B"}}},
	{cmdHistory, []chord{{cmd, "Y"}}},
	{cmdFind, []chord{{cmd, "F"}}},
	{cmdFindNext, []chord{{cmd, "G"}}},
	{cmdFindPrevious, []chord{{cmd | shift, "G"}}},
	{cmdReload, []chord{{cmd, "R"}}},
	{cmdReloadAnew, []chord{{cmd | shift, "R"}}},
	{cmdStop, []chord{{cmd, "."}}},
	{cmdSave, []chord{{cmd, "S"}}},
	{cmdSource, []chord{{cmd | alt, "U"}}},
	{cmdDevTools, []chord{{cmd | alt, "I"}, {0, key.NameF12}}},
	{cmdInspect, []chord{{cmd | alt, "C"}, {cmd | shift, "C"}}},
	{cmdConsole, []chord{{cmd | alt, "J"}}},
	{cmdBack, []chord{{cmd, "["}, {cmd, key.NameLeftArrow}}},
	{cmdForward, []chord{{cmd, "]"}, {cmd, key.NameRightArrow}}},
	{cmdZoomIn, []chord{{cmd, "+"}, {cmd | shift, "+"}, {cmd, "="}, {cmd | shift, "="}}},
	{cmdZoomOut, []chord{{cmd, "-"}}},
	{cmdZoomReset, []chord{{cmd, "0"}}},
	{cmdHome, []chord{{cmd | shift, "H"}}},
	{cmdDownloads, []chord{{cmd | shift, "J"}, {cmd | alt, "L"}}},
	{cmdClearData, []chord{{cmd | shift, key.NameDeleteBackward}}},
	{cmdSettings, []chord{{cmd, ","}}},
	{cmdTabSearch, []chord{{cmd | shift, "A"}}},
	{cmdFullScreen, []chord{{cmd | ctrl, "F"}}},
	{cmdNewWindow, []chord{{cmd, "N"}}},
	{cmdNewIncognito, []chord{{cmd | shift, "N"}}},
	{cmdReopen, []chord{{cmd | shift, "T"}}},
	{cmdCloseWindow, []chord{{cmd | shift, "W"}}},
	{cmdNewTab, []chord{{cmd, "T"}}},
	{cmdCloseTab, []chord{{cmd, "W"}}},
	{cmdNextTab, []chord{{ctrl, key.NameTab}, {cmd | shift, "]"}, {cmd | shift, "}"}, {cmd | alt, key.NameRightArrow}, {ctrl, key.NamePageDown}}},
	{cmdPreviousTab, []chord{{ctrl | shift, key.NameTab}, {cmd | shift, "["}, {cmd | shift, "{"}, {cmd | alt, key.NameLeftArrow}, {ctrl, key.NamePageUp}}},
	{cmdMoveTabNext, []chord{{ctrl | shift, key.NamePageDown}}},
	{cmdMoveTabPrevious, []chord{{ctrl | shift, key.NamePageUp}}},
}

var otherShortcuts = []keyCommand{
	{cmdAddress, []chord{{ctrl, "L"}, {cmd, "L"}, {key.ModSuper, "L"}, {alt, "D"}}},
	{cmdBookmark, []chord{{ctrl, "D"}}},
	{cmdBookmarkAll, []chord{{ctrl | shift, "D"}}},
	{cmdBookmarks, []chord{{ctrl | shift, "O"}}},
	{cmdBookmarkBar, []chord{{ctrl | shift, "B"}}},
	{cmdHistory, []chord{{ctrl, "H"}}},
	{cmdFind, []chord{{ctrl, "F"}}},
	{cmdFindNext, []chord{{ctrl, "G"}, {0, key.NameF3}}},
	{cmdFindPrevious, []chord{{ctrl | shift, "G"}, {shift, key.NameF3}}},
	{cmdReload, []chord{{ctrl, "R"}, {0, key.NameF5}}},
	{cmdReloadAnew, []chord{{ctrl | shift, "R"}, {ctrl, key.NameF5}, {shift, key.NameF5}}},
	{cmdSave, []chord{{ctrl, "S"}}},
	{cmdSource, []chord{{ctrl, "U"}}},
	{cmdDevTools, []chord{{ctrl | shift, "I"}, {0, key.NameF12}}},
	{cmdInspect, []chord{{ctrl | shift, "C"}}},
	{cmdConsole, []chord{{ctrl | shift, "J"}}},
	{cmdBack, []chord{{alt, key.NameLeftArrow}}},
	{cmdForward, []chord{{alt, key.NameRightArrow}}},
	{cmdZoomIn, []chord{{ctrl, "+"}, {ctrl | shift, "+"}, {ctrl, "="}, {ctrl | shift, "="}}},
	{cmdZoomOut, []chord{{ctrl, "-"}, {ctrl | shift, "-"}}},
	{cmdZoomReset, []chord{{ctrl, "0"}}},
	{cmdHome, []chord{{alt, key.NameHome}}},
	{cmdDownloads, []chord{{ctrl, "J"}}},
	{cmdClearData, []chord{{ctrl | shift, key.NameDeleteForward}}},
	{cmdTabSearch, []chord{{ctrl | shift, "A"}}},
	{cmdDuplicate, []chord{{alt | shift, "D"}}},
	{cmdFullScreen, []chord{{0, key.NameF11}}},
	{cmdNewWindow, []chord{{ctrl, "N"}}},
	{cmdNewIncognito, []chord{{ctrl | shift, "N"}}},
	{cmdReopen, []chord{{ctrl | shift, "T"}}},
	{cmdCloseWindow, []chord{{ctrl | shift, "W"}}},
	{cmdNewTab, []chord{{ctrl, "T"}}},
	{cmdCloseTab, []chord{{ctrl, "W"}, {ctrl, key.NameF4}, {cmd, "W"}}},
	{cmdNextTab, []chord{{ctrl, key.NameTab}, {ctrl, key.NamePageDown}}},
	{cmdPreviousTab, []chord{{ctrl | shift, key.NameTab}, {ctrl, key.NamePageUp}}},
	{cmdMoveTabNext, []chord{{ctrl | shift, key.NamePageDown}}},
	{cmdMoveTabPrevious, []chord{{ctrl | shift, key.NamePageUp}}},
}

// shortcuts are those of the system.
func shortcuts() []keyCommand {
	if onMac {
		return macShortcuts
	}
	return otherShortcuts
}

// commandIn is what e does by a table.
func commandIn(table []keyCommand, e key.Event) command {
	for _, s := range table {
		if slices.Contains(s.keys, chord{e.Modifiers, e.Name}) {
			return s.do
		}
	}
	return cmdNone
}

// commandKeys are the filters for the commands from first to last.
func commandKeys(first, last command) (fs []event.Filter) {
	for _, s := range shortcuts() {
		if s.do >= first && s.do <= last {
			for _, c := range s.keys {
				fs = append(fs, key.Filter{Name: c.name, Required: c.mods})
			}
		}
	}
	return fs
}

// keysFor is how menus write the keys for do.
func keysFor(do command) string { return keysIn(shortcuts(), do) }

func keysIn(table []keyCommand, do command) string {
	i := slices.IndexFunc(table, func(s keyCommand) bool { return s.do == do })
	if i < 0 {
		return ""
	}
	c := table[i].keys[0]
	var b strings.Builder
	for _, m := range []struct {
		mod  key.Modifiers
		name string
	}{{ctrl, "Ctrl+"}, {cmd, "Cmd+"}, {alt, altName}, {shift, "Shift+"}} {
		if c.mods.Contain(m.mod) {
			b.WriteString(m.name)
		}
	}
	switch c.name {
	case key.NameLeftArrow:
		b.WriteString("Left Arrow")
	case key.NameRightArrow:
		b.WriteString("Right Arrow")
	case key.NameDeleteBackward:
		b.WriteString("Backspace")
	case key.NameDeleteForward:
		b.WriteString("Del")
	default:
		b.WriteString(string(c.name))
	}
	return b.String()
}

// editing reports whether one of the window's own text fields has the focus,
// where some keys move the caret.
func (w *Tab) editing(gtx layout.Context) bool {
	if w.toolsOf != nil {
		return w.toolsOf.editing(gtx)
	}
	return gtx.Focused(&w.bar) || gtx.Focused(&w.find.input) || gtx.Focused(&w.win.finder.input) || gtx.Focused(&w.win.starred.name) || w.toolsHaveKeys(gtx)
}

// commandFilters are the keys that do something in the tab.
func (w *Tab) commandFilters(gtx layout.Context) []event.Filter {
	fs := commandKeys(cmdAddress, cmdTabSearch)
	if onMac && w.editing(gtx) {
		fs = slices.DeleteFunc(fs, func(f event.Filter) bool {
			n := f.(key.Filter).Name
			return n == key.NameLeftArrow || n == key.NameRightArrow
		})
	}
	return fs
}

// commandOf does what e says in the window, if anything.
func (w *Tab) commandOf(gtx layout.Context, e key.Event) {
	w.command(gtx, commandIn(shortcuts(), e))
}

func (w *Tab) command(gtx layout.Context, do command) {
	if w.toolsOf != nil { // what the developer tools have no use for is the browser's
		if w.toolsIn.out.Load() != nil {
			w.toolsIn.tell(func(gtx layout.Context) { w.toolsOf.command(gtx, do) })
			return
		}
		w.toolsOf.command(gtx, do)
		return
	}
	switch do {
	case cmdAddress:
		w.omni.focused = true
		w.omni.focusAsked = true
		w.omni.settleAll = true
		if !w.omni.told {
			w.omni.told = true
			w.focusedBar()
		}
		gtx.Execute(key.FocusCmd{Tag: &w.bar})
		w.bar.SetCaret(w.bar.Len(), 0)
		gtx.Execute(op.InvalidateCmd{})
	case cmdBookmark:
		w.star()
	case cmdBookmarkAll:
		w.win.bookmarkAllTabs()
	case cmdBookmarks:
		w.navigate(BookmarksURL, true)
	case cmdBookmarkBar:
		w.toggleBookmarkBar()
	case cmdHistory:
		if w.win.incognito() {
			w.tellIncognito(aboutHistory)
			return
		}
		w.navigate(HistoryURL, true)
	case cmdFind:
		w.OpenFind(gtx)
	case cmdFindNext, cmdFindPrevious:
		w.OpenFind(gtx)
		if do == cmdFindNext {
			w.FindStep(1)
		} else {
			w.FindStep(-1)
		}
	case cmdReload:
		w.reload()
	case cmdReloadAnew:
		w.anew = true
		w.reload()
		w.anew = false
	case cmdStop:
		if w.loading {
			w.stopLoad()
		}
	case cmdSave:
		w.savePage()
	case cmdSource:
		w.viewSource()
	case cmdDevTools:
		w.toggleTools()
	case cmdInspect:
		w.openTools("elements", (*devtools.Frontend).Pick)
	case cmdConsole: // which doesn't close them, unlike cmdDevTools
		w.openTools("console", func(f *devtools.Frontend) { f.Show("console") })
	case cmdBack:
		w.goBack(-1)
	case cmdForward:
		w.goBack(1)
	case cmdZoomIn:
		w.zoomBy(w.ZoomIn)
	case cmdZoomOut:
		w.zoomBy(w.ZoomOut)
	case cmdZoomReset:
		w.zoomBy(w.ResetZoom)
	case cmdHome:
		w.navigate(w.win.home(), true)
	case cmdDownloads:
		w.win.showOwn(DownloadsURL)
	case cmdClearData:
		if w.win.incognito() {
			w.tellIncognito(aboutClearing)
			return
		}
		w.win.showOwn(clearDataURL)
	case cmdSettings:
		w.win.openTab(SettingsURL, true)
	case cmdTabSearch:
		w.win.showFinder()
	case cmdDuplicate:
		w.win.duplicate(w.win.tabOf(w.seat))
	}
}
