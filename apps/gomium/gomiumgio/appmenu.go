package gomiumgio

import (
	"slices"
	"strconv"
	"strings"

	"gioui.org/layout"

	"godeep/pkg/settings"
)

// appMenu is what ⋮ opens: of ActionAppMenuManager's rows what Gomium has, in
// their order. Missing are tabs of other devices, groups of tabs,
// extensions, printing, asking Google, searching with a picture, translating and
// casting. The words after also are those of chrome/app/action_synonym_strings.grdp.
func (w *Window) appMenu() []menuItem {
	t := w.tab()
	do := func(c command) func(layout.Context) {
		return func(gtx layout.Context) { t.command(gtx, c) }
	}
	page := func(what string) func(layout.Context) {
		return func(gtx layout.Context) { t.editPage(gtx, what) }
	}
	private, newTab, short := w.incognito(), "New &tab", "&Incognito"
	if private {
		newTab, short = "New Incognito &tab", ""
	}
	items := []menuItem{
		{part: partBlock, label: newTab, icon: "newtab", keys: keysFor(cmdNewTab), off: len(w.tabs) >= maxTabs, act: w.newTab},
		{part: partBlock, label: "&New window", icon: "newwindow", keys: keysFor(cmdNewWindow), off: w.opt.NewWindow == nil, act: func(layout.Context) { w.newWindow() }},
		{part: partBlock, label: "New &Incognito window", short: short, icon: "incognito", keys: keysFor(cmdNewIncognito), off: w.opt.NewWindow == nil, act: func(layout.Context) { w.newIncognito() },
			also: "private, anonymous, stealth, secret, safety, tracking protection, cookies, clear, cache, open incognito window"},

		{part: partYours, tall: true, label: func() string {
			if e := w.googleEmail(); e != "" {
				return e
			}
			return "Your Gomium"
		}(), icon: "account", sub: func() []menuItem {
			email := w.googleEmail()
			label := "Sign in to Google"
			if email != "" {
				label = "Google Account (" + email + ")"
			}
			return []menuItem{{label: label, icon: "account", act: func(layout.Context) { w.openTab(googleSignInURL(email), true) }}}
		}},
		{part: partYours, label: "Passwords and &autofill", icon: "passwords", sub: func() []menuItem {
			return []menuItem{{label: "&Password Manager", icon: "passwords", act: func(layout.Context) { w.showOwn(PasswordsURL) },
				also: "credentials, sign-in, passkey, lock, vault, keys, login, log in, sign in"}}
		}},
		{part: partYours, label: "&History", icon: "menuhistory", sub: w.historyMenu},
		{part: partYours, label: "&Downloads", icon: "menudownload", keys: keysFor(cmdDownloads), act: do(cmdDownloads)},
		{part: partYours, label: "&Bookmarks and lists", icon: "star", sub: t.bookmarksMenu},
		{part: partYours, label: "&Delete browsing data...", icon: "delete", keys: keysFor(cmdClearData), act: do(cmdClearData),
			also: "delete, remove, security, privacy, cleanup, storage, reset, cache, cookies, slow, speed, history"},

		{part: partTools, label: "Zoom", icon: "zoom", zoom: true},
		{part: partTools, label: "&Save and share", icon: "save", sub: func() []menuItem {
			at := t.currentURL()
			return []menuItem{
				{label: "Save", title: true},
				{label: "Save page &as...", icon: "save", keys: keysFor(cmdSave), off: at == "" || isBuiltInURL(at), act: do(cmdSave), also: "file, download, offline, PDF, HTML, document"},
				{label: "Share", title: true, line: true},
				{label: "Copy &link", icon: "link", off: at == "", act: func(gtx layout.Context) { copyText(gtx, at) }},
			}
		}},
		{part: partTools, label: "&Find, edit, and more tools", icon: "tools", sub: func() []menuItem {
			items := []menuItem{
				{label: "&Find", icon: "findinpage", keys: keysFor(cmdFind), act: do(cmdFind), also: "search, look, page, text, string, replace, editor, locate"},
				{label: "Cu&t", icon: "cut", keys: "Ctrl+X", line: true, act: page("cut")},
				{label: "&Copy", icon: "copy", keys: "Ctrl+C", act: page("copy")},
				{label: "&Paste", icon: "paste", keys: "Ctrl+V", act: page("paste")},
				{label: "More tools", title: true, line: true},
				{label: "Tab search", icon: "tabsearch", keys: keysFor(cmdTabSearch), act: func(layout.Context) { w.showFinder() }, also: "tabs, list, navigate, sidebar, controls, search, change"},
			}
			if w.opt.OnCustomize != nil {
				items = append(items, menuItem{label: "Customize Gomium", icon: "edit", act: func(layout.Context) { w.opt.OnCustomize() },
					also: "theme, color, background, wallpaper, light, dark, mode, light mode, dark mode, personal, styling, aesthetic"})
			}
			return append(items, menuItem{label: "&Developer tools", icon: "code", keys: keysFor(cmdDevTools), line: true, act: do(cmdDevTools),
				also: "inspect, CSS, HTML, console, coding, debugging, source, code, tools, javascript"})
		}},
	}
	if private {
		items = slices.DeleteFunc(items, func(it menuItem) bool { return it.icon == "menuhistory" })
		i := slices.IndexFunc(items, func(it menuItem) bool { return it.tall })
		items[i].label, items[i].icon = "Incognito", "incognitodisc"
		items[i].sub = func() []menuItem {
			return []menuItem{{label: plainLabel(w.closeIncognitoLabel()), icon: "close", act: func(layout.Context) { w.closeIncognito() }}}
		}
	}
	if !onMac && w.opt.Close != nil {
		items = append(items, menuItem{part: partFoot, label: "E&xit", icon: "leave", act: func(layout.Context) { w.profile.exit() },
			also: "quit, close, terminate, shutdown, power off, stop, end"})
	}
	return append(items, menuItem{part: partFoot, label: "Settin&gs", icon: "settings", act: do(cmdSettings), also: "controls, customization, language, privacy, defaults, advanced"},
		menuItem{part: partFoot, label: "About &Gomium", icon: "about", act: func(layout.Context) { w.openTab(aboutURL, true) }, also: "version, help, build, update"})
}

// plainLabel is a page's or a person's text as a label, without a letter to press.
func plainLabel(s string) string { return strings.ReplaceAll(shortened(s, 40), "&", "&&") }

// maxRecent is how many closed tabs and windows the menu has
// (RecentTabsSubMenuModel's kMaxLocalEntries).
const maxRecent = 8

// historyMenu is RecentTabsSubMenuModel.
func (w *Window) historyMenu() []menuItem {
	t := w.tab()
	items := []menuItem{{label: "&Open history page", icon: "history", keys: keysFor(cmdHistory), act: func(gtx layout.Context) { t.command(gtx, cmdHistory) },
		also: "past pages, journeys, timeline, crash, recovery, restore, reopen, closed tab, tabs, find, site, visited, sites, previous, yesterday, before, earlier"}}
	closed := w.profile.recentlyClosed()
	if len(closed) == 0 {
		return items
	}
	items = append(items, menuItem{label: "Recent tabs", title: true, line: true})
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
	do := func(c command) func(layout.Context) {
		return func(gtx layout.Context) { w.command(gtx, c) }
	}
	star := menuItem{label: "Bookmark this tab...", icon: "star", also: "save, star, favorite, keep, page, list, remember", keys: keysFor(cmdBookmark), off: at == "" || w.win.bookmarkSet[at], act: do(cmdBookmark)}
	allTabs := menuItem{label: "Bookmark all tabs...", icon: "folder", also: "save all tabs, bookmark all, folder", keys: keysFor(cmdBookmarkAll), off: w.win.saved == nil || len(w.win.bookmarkableTabs()) == 0, act: do(cmdBookmarkAll)}
	items := []menuItem{star, allTabs,
		{label: "&Show bookmark bar", icon: "toolbar", line: true, sub: w.barMenu},
		{label: "&Open bookmark manager", icon: "bookmarkmanager", also: "favorites, organizer, search, backup", keys: keysFor(cmdBookmarks), act: do(cmdBookmarks)},
	}
	marks := w.markItems(w.win.barNodes())
	if r := w.win.markRoot; r != nil {
		marks = append(marks, w.markItems([]*settings.WebBookmarkNode{r.Children[1]})...)
		marks[len(marks)-1].line = len(marks) > 1
	}
	if len(marks) > 0 {
		marks[0].line = true
	}
	return append(items, marks...)
}

// barMenu is when the bookmark bar is there.
func (w *Tab) barMenu() (items []menuItem) {
	now := w.win.ensureFetcher().Mode().Get(barShown)
	for _, c := range [][2]string{{"Always hide", barNever}, {"Always show", barAlways}, {"Only show on New Tab page", barNewTab}} {
		items = append(items, menuItem{label: c[0], check: true, on: now == c[1], act: func(layout.Context) { w.choose(barShown, c[1]) }})
	}
	return items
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
