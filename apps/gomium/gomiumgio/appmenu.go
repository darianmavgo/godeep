package gomiumgio

import (
	"image"
	"io"
	"slices"
	"strconv"
	"strings"

	"gioui.org/io/clipboard"
	"gioui.org/layout"

	"godeep/pkg/settings"
)

// appMenu is what ⋮ opens: of AppMenuModel::Build what Gomium has, in its order.
// Missing are Incognito, the profile and passwords, tabs of other devices, groups
// of tabs, extensions, printing, Lens, translating, casting, "About" and "Exit".
func (w *Window) appMenu() []menuItem {
	t := w.tab()
	do := func(c command) func(layout.Context) {
		return func(gtx layout.Context) { t.command(gtx, c) }
	}
	return []menuItem{
		{label: "New &tab", icon: "newtab", keys: keysFor(cmdNewTab), off: len(w.tabs) >= maxTabs, act: w.newTab},
		{label: "&New window", icon: "newwindow", keys: keysFor(cmdNewWindow), off: w.opt.NewWindow == nil, act: func(layout.Context) { w.newWindow() }},
		{label: "Passwords and &autofill", icon: "password", line: true, sub: func() []menuItem {
			return []menuItem{{label: "&Passwords", icon: "password", act: func(layout.Context) { w.showOwn(PasswordsURL) }}}
		}},
		{label: "&History", icon: "menuhistory", sub: w.historyMenu},
		{label: "&Downloads", icon: "menudownload", keys: keysFor(cmdDownloads), act: do(cmdDownloads)},
		{label: "&Bookmarks and lists", icon: "star", sub: t.bookmarksMenu},
		{label: "&Delete browsing data...", icon: "delete", keys: keysFor(cmdClearData), act: do(cmdClearData)},
		{label: "Zoom", icon: "zoom", line: true, zoom: true},
		{label: "&Find and edit", icon: "findinpage", line: true, sub: func() []menuItem {
			page := func(what string) func(layout.Context) {
				return func(gtx layout.Context) { t.editPage(gtx, what) }
			}
			return []menuItem{
				{label: "&Find...", icon: "findinpage", keys: keysFor(cmdFind), act: do(cmdFind)},
				{label: "Cu&t", icon: "cut", keys: "Ctrl+X", line: true, act: page("cut")},
				{label: "&Copy", icon: "copy", keys: "Ctrl+C", act: page("copy")},
				{label: "&Paste", icon: "paste", keys: "Ctrl+V", act: page("paste")},
			}
		}},
		{label: "&Save and share", icon: "save", sub: func() []menuItem {
			at := t.currentURL()
			return []menuItem{
				{label: "Save", title: true},
				{label: "Save page &as...", icon: "save", keys: keysFor(cmdSave), off: at == "" || isBuiltInURL(at), act: do(cmdSave)},
				{label: "Share", title: true, line: true},
				{label: "Copy &link", icon: "link", off: at == "", act: func(gtx layout.Context) {
					gtx.Execute(clipboard.WriteCmd{Type: "application/text", Data: io.NopCloser(strings.NewReader(at))})
				}},
			}
		}},
		{label: "More too&ls", icon: "tools", sub: func() []menuItem {
			return []menuItem{
				{label: "Tab search", icon: "managesearch", keys: keysFor(cmdTabSearch), act: w.tabSearch},
				{label: "&Developer tools", icon: "code", keys: keysFor(cmdDevTools), line: true, act: do(cmdDevTools)},
			}
		}},
		{label: "Settin&gs", icon: "settings", keys: keysFor(cmdSettings), line: true, act: do(cmdSettings)},
	}
}

// tabSearch lists the open tabs, in the window's corner.
func (w *Window) tabSearch(gtx layout.Context) {
	var items []menuItem
	for i, tb := range w.tabs {
		items = append(items, menuItem{label: plainLabel(tb.title()), own: true, act: func(layout.Context) { w.selectTab(i) }})
	}
	w.menu.show(image.Pt(gtx.Dp(6), gtx.Dp(38)), 320, items)
}

// plainLabel is a page's or a person's text as a label, without a letter to press.
func plainLabel(s string) string { return strings.ReplaceAll(shortened(s, 40), "&", "&&") }

// maxRecent is how many closed tabs and windows the menu has
// (RecentTabsSubMenuModel's kMaxLocalEntries).
const maxRecent = 8

// historyMenu is RecentTabsSubMenuModel.
func (w *Window) historyMenu() []menuItem {
	t := w.tab()
	items := []menuItem{{label: "&Open history page", icon: "history", keys: keysFor(cmdHistory), act: func(gtx layout.Context) { t.command(gtx, cmdHistory) }}}
	closed := w.profile.recentlyClosed()
	if len(closed) == 0 {
		return append(items, menuItem{label: "Recently closed", keys: keysFor(cmdReopen), line: true, off: true})
	}
	items = append(items, menuItem{label: "Recently closed", title: true, line: true})
	for i, e := range slices.Backward(closed) {
		it := menuItem{own: true}
		if e.window {
			it.label, it.icon = strconv.Itoa(len(e.tabs))+menuCase(" tabs"), "newtab"
			it.sub = func() []menuItem {
				in := []menuItem{{label: "&Restore window", icon: "openinnew", act: func(layout.Context) { w.reopenEntry(e.id, -1) }}}
				for k, c := range e.tabs {
					in = append(in, menuItem{label: plainLabel(c.name()), own: true, site: c.history[c.at], line: k == 0, act: func(layout.Context) { w.reopenEntry(e.id, k) }})
				}
				return in
			}
		} else {
			it.label, it.site = plainLabel(e.tabs[0].name()), e.tabs[0].history[e.tabs[0].at]
			it.act = func(layout.Context) { w.reopenEntry(e.id, -1) }
		}
		if i == len(closed)-1 && !e.window {
			it.keys = keysFor(cmdReopen)
		}
		if items = append(items, it); len(closed)-i == maxRecent {
			break
		}
	}
	return items
}

// bookmarksMenu is BookmarkSubMenuModel: the commands, and then the bookmarks.
func (w *Tab) bookmarksMenu() []menuItem {
	at := w.currentURL()
	bar := "&Show bookmarks bar"
	if w.win.ensureFetcher().Mode().Get(barShown) == barAlways {
		bar = "&Hide bookmarks bar"
	}
	do := func(c command) func(layout.Context) {
		return func(gtx layout.Context) { w.command(gtx, c) }
	}
	star := menuItem{label: "Bookmark this tab...", keys: keysFor(cmdBookmark), off: at == "" || w.win.bookmarkSet[at], act: do(cmdBookmark)}
	items := []menuItem{star,
		{label: bar, keys: keysFor(cmdBookmarkBar), line: true, act: do(cmdBookmarkBar)},
		{label: "&Open bookmarks manager", keys: keysFor(cmdBookmarks), act: do(cmdBookmarks)},
	}
	marks := w.markItems(w.win.barNodes())
	if r := w.win.markRoot; r != nil && len(r.Children[1].Children) > 0 {
		marks = append(marks, w.markItems([]*settings.WebBookmarkNode{r.Children[1]})...)
		marks[len(marks)-1].line = len(marks) > 1
	}
	if len(marks) > 0 {
		marks[0].line = true
	}
	return append(items, marks...)
}

// markItems are nodes in a menu; a folder has its own menu.
func (w *Tab) markItems(nodes []*settings.WebBookmarkNode) []menuItem {
	var items []menuItem
	for _, m := range nodes {
		it := menuItem{label: plainLabel(m.Title), own: true}
		if m.URL == "" {
			it.icon, it.sub = "folder", func() []menuItem { return w.markItems(m.Children) }
		} else {
			it.site, it.act = m.URL, func(layout.Context) { w.navigate(m.URL, true) }
		}
		items = append(items, it)
	}
	return items
}
