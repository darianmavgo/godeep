# What the browser has that Chromium doesn't

Darian, 2026-12-24: delete all the code that isn't Chromium's, rename GoFar to
Gomium, and make it the purest Go port of Chromium possible. This is the list
(line numbers as of 75750ee2). A group is struck off when it is on main.

## Goes, with Chromium's way in its place

| # | What | Where | Chromium's way |
|---|---|---|---|
| ~~1~~ | Tracker and ad blocking by a list of 53 hosts | `pkg/web/fetch/adblock.go`, `fetch.go:134,564`, `transport.go:205`; turned on in `gomiumgio/tabs.go:62,86`, `apps/sh/browse.go:237` | every request a page makes is sent |
| ~~2~~ | Made-up microphone, speaker and camera ("ChromiumGo Virtual …") | `pkg/web/js/prelude/30_bom.js:1195-1197,1221-1222` | without a device: an empty list, and `NotFoundError` |
| ~~3~~ | Safari, Firefox and iPhone names; ChromiumGo's; Safari's as the default | `pkg/web/fetch/ua.go`, `content/js.go:1638`, `apps/gomium/req.go:70-78`, `cli.go` `--impersonate` | one name of its own |
| ~~4~~ | A stale copy shown as if it were the page when the network is down | `apps/gomium/httpcache.go:38,218` | the "No internet" error |
| ~~5~~ | JSON and source pages with a header, badge, line numbers and colors | `gomiumgio/viewer.go`, `webview.go:327-334` | the text in one `<pre>`, as sent |
| ~~6~~ | Navigator: OUTLINE, IMAGES, LINKS, HISTORY; Cmd+\\ and "Page outline" | `gomiumgio/gomiumgio.go:817-1010`, `chrome.go` | none |
| ~~7~~ | Cyan bar over a loading page; "◌" in the tab's title | `gomiumgio/gomiumgio.go:773-815`, `chrome.go` `tabButton` | the throbber in the tab |
| ~~8~~ | "[Hardware Video]" tag on links | `gomiumgio/webview.go:1687-1770` | the address alone |
| ~~9~~ | `godeep://home`, `bookmarks`, `history`, `go`, `shortcut`, `customize` | `gomiumgio/startpage.go:21-27`, `bookmarks.go:16-18` | `chrome://newtab`, `chrome://bookmarks`, `chrome://history`; old addresses still open |
| ~~10~~ | The first renderer: pages as lines and boxes four layers deep | `apps/gomium/blocks.go`, `render.go`, `gomium.go`, `gomiumgio/page.go`, `apps/sh/browse.go` `parseHTMLDoc`, `renderDoc` | the engine in `pkg/web` for every page |
| ~~11~~ | A second browser window made of web components, opened in Chrome or Edge | `apps/gomium/ui.go`, `ui/index.html`, `cmd/gomium/launch.go`, `--gui` on a host | none |
| ~~12~~ | curl's options on the browser's command | `apps/gomium/cli.go`, `req.go` | `--headless`, `--dump-dom`, `--screenshot`; the shell has `curl` |
| ~~13~~ | "Boot showcase" page | `kernel/hostipc_views_gomium.go:52-141` | none |
| ~~14~~ | YouTube clicks sent to a film window | `gomiumgio/webview.go` `playYouTube`, `apps/sh/youtube.go` | the page plays it (removed in other work) |
| ~~15~~ | Loads cut off after 4 to 10 s (sheets, scripts, pictures, fonts) | `pkg/web/content/progressive.go:39-44`, `webfont.go:15` | a load ends when the server or the user ends it |

Deleted later: `<script type="application/wasm" data-canvas>`, a way to draw on a
canvas that only this browser had (`pkg/web/wasm`). `WebAssembly` in scripts is
the way, and works.

Not Chromium's way yet, found while deleting:

- Files of pages are kept on disk between starts (`pkg/web/fetch/kept.go`), but
  pages themselves are always asked for again, whatever their headers allow, and
  so is what sets a cookie or varies by it. The reload button asks as a visit does.
- PDF files are saved instead of shown.
- A page wider than the window scrolls sideways, but not in a page written from right to left, boxes stuck to the left or right don't stick, and going back in the history starts at the left.
- A restart from the developer tools opens the windows again at their default size and place, without what
  sessionStorage had and what was typed into pages. A question of the tools (`confirm()`) is drawn in the
  window, where Chromium has a window of its own for it.
- On a device that the developer tools emulate, Shift with a drag enlarges the page as in Chromium, and so do two
  fingers of the protocol (`Input.dispatchTouchEvent`), but `Page.captureScreenshot` takes the page as if it weren't
  enlarged, and without such a device nothing pinches.
- A program that drives the browser (`--remote-debugging-port`, `--remote-debugging-pipe`) can't print to PDF
  (`Page.printToPDF`), reach targets that Chromium hides, or speak CBOR over the pipe. A tab's own target is
  named `tab-` and the page's id. A dialog's frame is always the page's. The browser on GoDeep's own desktop doesn't
  offer it: only `gomium` on a host.
- chrome://inspect lists what this browser has. Devices and other browsers, tools for Node.js and the server that
  Chromium starts from that page are off: nothing listens in Gomium without `--remote-debugging-port`. The tools of
  a worker close with the browser window that they were opened from.
- The certificate viewer is a box in the window, which can't be dragged out of it, and Export writes what the file's ending
  says (`.crt`, `.pem`, `.der`, `.p7c`), for the dialog has no list of formats: the chain in letters can't be chosen.
- The mouse goes by what it is over, not by the page's `cursor`. Over a picture
  that a click zooms it is a hand: Gio has no magnifying glass.
- A video in a page without a script shows no first picture until it is played,
  unless it has `autoplay`: the player is a part of the script engine.
- `mailto:`, `tel:` and other apps' addresses open none, and the console says so, as in a
  Chromium for whose computer no app has registered. Gomium doesn't ask whether one has.
- A script of a page that never ends stops when the page is left, its tab closes or "Exit page" is
  chosen. Two kinds go on and keep a core until they end by themselves: a loop in WebAssembly
  (wazero can check for it, which makes loops 3 to 55 times slower), and a product of giant BigInts.
  Chromium ends the whole process. The stop button ends a script of a page that still loads, too;
  in Chromium the script goes on.
- WebAssembly lacks waiting for promises (`Suspending`, `promising`, `SuspendError`), 64-bit
  addresses, garbage-collected types and the old exception instructions (`try`, `catch`; wazero has
  only `try_table`): sites look for these and do without. A module can't catch what a script
  throws, and an exception that leaves a module has no tag. An error in a function's code has
  wazero's words, a trap's stack doesn't name the module's functions, an index outside of a table
  says "null function", and `compile` does its work at once instead of beside the page.
- `alert`, `confirm` and `prompt` show no dialog; `navigation` (the Navigation API) knows
  only the page's own address.
- The source of a page (`view-source:`, Ctrl+U) doesn't remember "Line wrap".
- A film whose coding only a hardware decoder has (H.264, on a machine without
  one) plays its sound alone.
- In the mode `googlechrome159` on a Mac whose hardware decodes H.264, `MediaSource.isTypeSupported`,
  `addSourceBuffer` and `decodingInfo` say no to VP9 and AV1, where Chrome says yes. YouTube
  prefers them to H.264, and software decodes them: the hardware's VP9 is off (`pageVP9`) since
  the Mac reset itself twice while it ran, and it has no AV1. `canPlayType` says yes, and files
  play. In `chromium162`, which has no H.264, all of them say yes.
- Videos of more than 1920x1080 are refused by type (`canPlayType`, `isTypeSupported`), where
  Chromium says yes: software isn't known to be fast enough for them.

- Google's sites get `Chrome-Search-Capabilities-Version: 1.6` in `chromium162` (`request.search_capabilities`), as from
  Chromium: the version of its side panel for searching with AI (tab picker, "add context" from open tabs, titles of
  threads). Gomium has no such panel. Without the header Search takes a browser for an older one and hides its search box
  there; with it, a control on google.com may ask for the panel and then do nothing. Look here first if one does. Not
  seen at google.com yet, only read in Chromium's source.

## Pure Go

Everything the browser runs is Go or Go assembly: no cgo, no `os/exec`, no
library of another language in the binary (checked with `go list -deps` on
`apps/gomium` on 2026-12-24). WebAssembly of pages runs in wazero, which is Go.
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
- Its own honest name, as the mode `gomium162` ([BrowserModes.md](BrowserModes.md)). No site
  has values of its own.
