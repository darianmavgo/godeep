# What the browser has that Chromium doesn't

Darian, 2026-12-24: delete all the code that isn't Chromium's, rename GoFar to
Gomium, and make it the purest Go port of Chromium possible. This is the list
(line numbers as of 75750ee2). A group is struck off when it is on main.

## Goes, with Chromium's way in its place

| # | What | Where | Chromium's way |
|---|---|---|---|
| ~~1~~ | Tracker and ad blocking by a list of 53 hosts | `pkg/web/fetch/adblock.go`, `fetch.go:134,564`, `transport.go:205`; turned on in `gofargio/tabs.go:62,86`, `apps/sh/browse.go:237` | every request a page makes is sent |
| ~~2~~ | Made-up microphone, speaker and camera ("ChromiumGo Virtual …") | `pkg/web/js/prelude/30_bom.js:1195-1197,1221-1222` | without a device: an empty list, and `NotFoundError` |
| ~~3~~ | Safari, Firefox and iPhone names; ChromiumGo's; Safari's as the default | `pkg/web/fetch/ua.go`, `content/js.go:1638`, `apps/gofar/req.go:70-78`, `cli.go` `--impersonate` | one name of its own |
| ~~4~~ | A stale copy shown as if it were the page when the network is down | `apps/gofar/httpcache.go:38,218` | the "No internet" error |
| ~~5~~ | JSON and source pages with a header, badge, line numbers and colors | `gofargio/viewer.go`, `webview.go:327-334` | the text in one `<pre>`, as sent |
| ~~6~~ | Navigator: OUTLINE, IMAGES, LINKS, HISTORY; Cmd+\\ and "Page outline" | `gofargio/gofargio.go:817-1010`, `chrome.go` | none |
| ~~7~~ | Cyan bar over a loading page; "◌" in the tab's title | `gofargio/gofargio.go:773-815`, `chrome.go` `tabButton` | the throbber in the tab |
| ~~8~~ | "[Hardware Video]" tag on links | `gofargio/webview.go:1687-1770` | the address alone |
| ~~9~~ | `godeep://home`, `bookmarks`, `history`, `go`, `shortcut`, `customize` | `gofargio/startpage.go:21-27`, `bookmarks.go:16-18` | `chrome://newtab`, `chrome://bookmarks`, `chrome://history`; old addresses still open |
| ~~10~~ | The first renderer: pages as lines and boxes four layers deep | `apps/gofar/blocks.go`, `render.go`, `gofar.go`, `gofargio/page.go`, `apps/sh/browse.go` `parseHTMLDoc`, `renderDoc` | the engine in `pkg/web` for every page |
| ~~11~~ | A second browser window made of web components, opened in Chrome or Edge | `apps/gofar/ui.go`, `ui/index.html`, `cmd/gofar/launch.go`, `--gui` on a host | none |
| ~~12~~ | curl's options on the browser's command | `apps/gofar/cli.go`, `req.go` | `--headless`, `--dump-dom`, `--screenshot`; the shell has `curl` |
| ~~13~~ | "Boot showcase" page | `kernel/hostipc_views_gofar.go:52-141` | none |
| ~~14~~ | YouTube clicks sent to a film window | `gofargio/webview.go` `playYouTube`, `apps/sh/youtube.go` | the page plays it (removed in other work) |
| ~~15~~ | Loads cut off after 4 to 10 s (sheets, scripts, pictures, fonts) | `pkg/web/content/progressive.go:39-44`, `webfont.go:15` | a load ends when the server or the user ends it |

Deleted later: `<script type="application/wasm" data-canvas>`, a way to draw on a
canvas that only this browser had (`pkg/web/wasm`). `WebAssembly` in scripts is
the way, and works.

Not Chromium's way yet, found while deleting:

- `apps/gofar/httpcache.go`, a disk cache in godeep.db with Chromium's rules,
  served the first renderer only. The window's own loads keep theirs in memory.
  It stays, with its tests, to be given to `pkg/web/fetch`.
- A page is shown when its document has come whole, not as it comes, so one
  stopped before that leaves the page before it.
- A module that a page shown asks for is waited for 4 s at most: V8 asks for
  modules on the goroutine that draws the window (`moduleWait`).
- A picture shown alone doesn't zoom at a click, JSON has no "Pretty-print"
  box, and video and PDF files are saved instead of shown.

## Pure Go

Everything the browser runs is Go or Go assembly: no cgo, no `os/exec`, no
library of another language in the binary (checked with `go list -deps` on
`apps/gofar` on 2026-12-24). WebAssembly of pages runs in wazero, which is Go.
Not code, but shipped as data: fonts, Unicode tables, pictures, the pages
and scripts of the browser itself (HTML, CSS and JavaScript, as in Chromium).
SQLite, for godeep.db, is a Go translation of its C code.

## Moved out

SQLite tables in a tab (Banquet URLs) are an app of their own now, Sqliter
(`apps/sqliter`), as Darian decided on 2026-12-24. The browser keeps none of
it; the SQLite files that bookmarks, history and links name open in Sqliter.

## Stays

- What a browser needs from its system: Gio's window, the network, storage in
  godeep.db, sound with its speaker protection, the hardware video decoder.
- `webterm`, `tools/webref`, `livecmp`, `look` and the selftests: they test it.
- Its own honest name at `accounts.google.com` and `nytimes.com`
  (`pkg/web/fetch/ownname.go`).
- DuckDuckGo for searches: it is on Chromium's own list of engines, and Google
  answers the browser's searches with a CAPTCHA (`gofargio/startpage.go:30-36`).
