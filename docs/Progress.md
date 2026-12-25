# godeep progress, by driver and capability

Generated from `docs/progress.db` by `godev progress md`. **Don't edit this file**: change a row with `godev progress set` (`docs/Progress.md` is rewritten each time) and commit with `godev progress commit`. The append-only log before 2026-12-09 is `docs/TargetMyMacProgress.log`. The Platforms section compares macOS, Linux and Windows 11 with godeep (`godev progress platforms`).

Times are local (`YYYY-MM-DD HH:MM`, or a day). **Started**: work on it began. **Parallels**: first seen working on Parallels. **Native**: confirmed by a native boot of the Mac (a log, a photo, ssh). `n/a`: it can't run there. Empty: not yet.

1079 capabilities of 170 drivers and subsystems: 271 confirmed native, 10 seen on Parallels.

## `.claude/skills`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| keep-working | 2026-12-23 06:41 | n/a | n/a | Grok skill arms a 5-minute wake and ships main when the Mac is behind. Host skill; not a Mac boot capability. |

## `apps/deskmode`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| Alt+Tab window switching in macOS mode | 2026-12-21 18:01 |  |  | Added ALT + TAB (cycle_next) and ALT + SHIFT + TAB (cycle_prev) alongside SUPER + TAB in apps/deskmode/modes/macos.json so both Cmd+Tab and Alt+Tab switch windows in macOS mode; verified 3x |
| desktop modes (macos, omarchy) | 2026-12-17 07:21 |  | 2026-12-17 07:27 | TestDesktop switched modes live on the 07:27 boot; pictures looked at. Left: a person using them |

## `apps/doc`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| table-backed document editor | 2026-12-10 05:42 |  |  | Gio window rendered through gioapp's CPU renderer to PNG and checked by eye: gutter, current line, caret, headings, lists, quotes, to-dos, borderless tables and Ctrl+G borders. Fixed: pasted markdown marks now style the line; quote and to-do marks use glyphs Go Mono has. Terminal editing tested over a real hosted TTY. Not yet run on a godeep desktop (Parallels or the Mac). |

## `apps/edit`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| daily-driver Gio code editor (tabs, undo/redo, find, gofmt, quick-open) | 2026-12-20 17:47 |  |  | Added Cmd+Shift+F project-wide Search in Files (grep.go with open-tab awareness, .git/bin/vendor/binary/>512KB filtering, jump-to-file+line), .git/HEAD branch indicator in status bar (git.go), and Cmd+Shift+B instant Go syntax diagnostics + jump-to-error (format.go); 3x host + Gio frame tests, nofakes, go vet, and applem1 build pass; pending native Mac boot |

## `apps/focus`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| system apply in godeep | 2026-12-10 04:19 |  |  | The separate whole-computer button is gone: starting or changing a block applies the hosts file and the firewall. The Focus page from the restarted tray daemon has no apply control. The x.com block already in force was left running (root timer until 11:59:39Z; hosts still sink x.com and www.x.com). A start the administrator prompt cancels is dropped so it can be started again. macOS pf and Windows Firewall were not run on those machines. |

## `apps/gocmd`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| GoDeep builds its own kernel (build image, build install) | 2026-12-23 11:39 | n/a | 2026-12-23 12:50 | build install makes a one-time start: it writes godeep/try/Image.gz and try_once, so the next restart starts that kernel once and the one after is the installed version. The linker writes and relocates on all cores (same bytes as before, compared on the PC) and the ELF stays in memory. Not run on the Mac yet: needs a timed rebuild there, target 30 s |
| build and test a checkout | 2026-12-23 12:56 | n/a |  | In a git checkout, build image builds it and build test runs go test on it, with modules and untracked files from the archive. Checked on the PC: a clone made with the shell's git library plus the archive has every file the archive has, and tests compile from the archive offline. git status there no longer shows executable files as changed. Not run in godeep: needs a new src.zip and a native boot |
| go build in the kernel (tools in-process) | 2026-12-10 09:57 |  | 2026-12-16 14:46 | TestGoBuild passes natively: a linux/arm64 program (the same size as the host's build) compiled and linked twice from an empty cache in about 7 s each, byte-identical, and once from and onto ram: in 0.5 s. What broke the link was the in-memory file system (syscall/fs_godeep.go), fixed in the previous cycle. A program for GOOS=godeep still needs a board package to link. Next: output to GODEEPDATA, then build an image and install it in a slot. |
| go build reads and writes volumes | 2026-12-10 10:05 |  | 2026-12-20 21:00 | Confirmed natively on M1 Pro GODEEPDATA SSD (87e9f7f8): cd /Volumes/GODEEPDATA/hellotest && GOOS=linux GOARCH=arm64 go build -o hello main.go compiled a 2290 KB ELF binary directly onto GODEEPDATA via Proc.Dir/Proc.Env forwarding |
| go test and go run in the kernel (WebAssembly) | 2026-12-23 11:59 | n/a | 2026-12-23 | selftest TestGoTest passes on the Mac in 6.1 s (4ea7f036), with the RemoveAll fix (tools/godeep-overlay/wazero_unlink_godeep.go) |

## `apps/gomium`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| 1080p60 video from a media source | 2026-12-24 00:16 |  | 2026-12-24 00:58 | Mac, 61ac9fd8, one run each, pictures a second: H.264 59.0 at page size, 52.4 filling a 1728x993 window at scale 2 (42.7 on c91e87a0), 57.7 with a busy script, 59.5 after a jump; VP9 59.7, 50.8, 56.4 and 59.5 (it stopped near 12 s on c91e87a0). AV1 in mp4 is not supported there. Left: filling the window; most of the time is yuv Table.Draw and copying window contents. e1f5200a: H.264 filling the window 49.3 a second after a start, 19.3 straight after nine page loads and 50.4 minutes later, clocks fast throughout; cause open. The drop to 19 did not come back: straight after nine loads 51.0 on e1f5200a and 50.5 with 6b445ecb; bbfc9390 after a start 54.4. |
| @supports, :dir() and :lang() | 2026-12-23 20:14 |  |  | Conditions are evaluated: Chrome's answer for 150 of 162 tried. Wikipedia's search icon and radio buttons now as in Chrome. CSS nesting is still missing. |
| BBC load | 2026-12-23 20:52 |  |  | The load event of a picture no longer reaches the window, which made BBC hang in 1 of 7 loads; 12 of 12 finished after it. Its ad frame stays blank and there is a gap above the first stories |
| Background tabs | 2026-12-23 21:51 |  | 2026-12-23 23:36 | document.hidden, visibilityState, hasFocus and visibilitychange tell a page and its frames when their tab is behind another; it has no animation frames there and runs its scripts once a second, or once a minute after 5 minutes without media or a pop-up. Mac, 6e2afb83: an animated page got hidden, then visible, and Gomium's share of a core went from 2-12 % to 0 while it was behind. |
| CSS gradients and layered backgrounds | 2026-12-23 20:14 |  |  | Linear, radial, conic and repeating gradients, several layers, background-clip:text and masks look as in Chrome on 26 examples. Not yet seen on Parallels or the Mac. |
| Calculated round corners | 2026-12-23 22:27 |  |  | border-radius with calc, min, max and clamp is round (it was square), see-through pills have no line in the middle, no seam between a shadow and its box: equal to Chrome on a test page but for 0.01% of pixels; not checked on the Mac |
| Chromium mode | 2026-12-24 08:55 |  | 2026-12-24 13:33 | Gomium's defaults are Chromium 159's, from a table of modes (chromium, native, dev) in godeep.db: 50 values with their source file and whether Gomium follows them. Commands list, compare and choose modes. modecheck compares a real Chrome with Gomium on local pages: 1342 answers the same, 582 not, recorded in the table. Not run on the Mac; left: TLS hello, header order, HTTP/2 settings, icons in webterm, hints about the screen. Mac, b64bc650, 12-24 13:33: --choose-mode and --modes work, the user agent of googlechrome159 reaches a page; H.264 1080p plays in it (1 of 238 pictures dropped). |
| Chromium's question for camera and microphone | 2026-12-24 12:35 | n/a |  | getUserMedia asks with Chromium's three answers, opens the device only after a yes, and closes it with the last track, the page, or when the answer is taken back; a sign in the address field while it is in use, and a list behind the icon there to switch off or reset. Input from a program (look) can't answer it. Defaults are read from site.* of browser_settings. Tested on Windows without a device (question, answers, sign, NotFoundError); not tested against a real camera or microphone: needs the Mac. Sound to a connection goes out as PCMU; video isn't sent (no encoder), hosts have no capture code, and input that Windows or macOS injects looks like the person's. |
| CloseWatcher | 2026-12-24 14:18 | n/a |  | Pages close their panels by Escape through CloseWatcher, and dialogs and popovers go by the same groups as in Chromium 162's source: who has done nothing on the page gets one for free, and cancel can't hold a page for ever. Ported from the source, not compared with a recording. Host tests; not run on the Mac. |
| Content-Security-Policy | 2026-12-23 22:24 |  |  | A page's rules on what it may load and run are kept as in Chrome. Compared with Chrome on the PC under the rules of 25 public start pages, on a local server, with up to 140 addresses each for pictures, scripts, styles, frames, media and requests: two wrong refusals, now fixed (pictures with an http address, which go over https first, and text scripts made by a trusted script under strict-dynamic). http addresses that a page has upgraded are allowed for requests and media where Chrome refuses them. Gaps: style attributes, reports to the site, Trusted Types, data: and blob: requests, a meta rule added by a script, about:blank pop-ups. Not run on the Mac. |
| Delete browsing data | 2026-12-24 15:59 | n/a |  | Chromium's dialog (Ctrl+Shift+Del, chrome://settings/clearBrowserData) deletes history, cookies and other site data, cache, download history and site settings of a time or all; what was chosen is kept. Tested off screen with a real store; no real window yet. Left: what sites changed before 2026-12-24 goes only with All time, and zoom levels too. |
| Dialogs of pages: alert, confirm, prompt | 2026-12-24 17:08 | n/a |  | A page's alert, confirm and prompt show Chromium 162's dialog in their tab and the script waits for the answer; until now confirm always said no. Frames of other sites are refused, sandboxes need allow-modals, none while a page is left. Escape while a page's script ran long could end the window; fixed. Tested off screen; not tried in a real window on Windows or the Mac |
| Dragging in pages | 2026-12-24 01:09 |  | 2026-12-24 01:47 | An element that has captured the pointer, a player's time bar, gets every mouse event with offsets counted from it until the button is up, as in Chrome; pointer events say button -1 when no button changed. Compared with Chrome on test pages on Windows; not seen on Parallels or the Mac. Left: a captured element that is removed during the drag Mac, 92d9dd11: a time bar dragged with the pointer leaving it got all 20 moves, and the video followed. |
| EditContext | 2026-12-24 14:18 | n/a |  | Elements and canvases take keys through an EditContext for editors that draw their text themselves: typing, Backspace and Delete also by words, Enter, formats, undo and paste send what a recording of Chromium 162 has. Focus now puts the caret into the first text of what is edited, as there. Host tests; not run on the Mac or with Google Docs. Left: nothing composes text yet, so textformatupdate, characterboundsupdate and composition events never come. |
| Full screen and keys in frames | 2026-12-24 02:21 |  | 2026-12-24 02:57 | The windows of a page and of a frame hear focus and blur as the focus moves between them, and querySelector asks again for :focus, :checked and other states instead of giving an old answer. Full screen, keys and focus in a frame compared with Chrome on test pages on Windows; not tried with a real embedded player, not seen on Parallels or the Mac. Left: Tab into a frame, focus() in a frame that has no focus Mac, e1f5200a: a player in a frame fills the screen (1728x1080), gets K and Space, and Escape brings back 640x400. |
| Full screen for pages | 2026-12-23 23:13 |  | 2026-12-24 00:42 | requestFullscreen, exitFullscreen, :fullscreen, ::backdrop and events compared with Chrome over 19 steps; Gomium hides its tabs and bar, the window takes the whole screen; Escape, another tab and the window's own keys end it. Not seen on Parallels; left: pages in iframes, event targets in shadow trees. Mac, 6e2afb83: a page's button filled the screen, and Escape, a new tab and Cmd+Ctrl+F each ended it. Mac, 93a205cd: the size inside fullscreenchange is the final one, 1728x1080 going in and 1152x751 after Escape. |
| GIFs that end too early | 2026-12-24 10:56 | n/a |  | A GIF without picture data, or cut off in it, is shown as far as it goes, as in Chromium 162; before, it was an error. Many sites use such files of one pixel. Host tests; not run on the Mac. Left: the later pictures of an animation that is cut off. |
| GitHub sign-in, Origin/Referer form POSTs, Tab cycling, and godeep.db cookie persistence | 2026-12-21 17:19 |  |  | Added Origin, Referer, InitiatorOrigin, Sec-Fetch-Mode/Dest/Site to FormSubmission & LoadFormPost/SubmitWebForm, wrapped external req.Client with wrapRoundTrip, stripped POST-only Origin/Content-Type on 302/303 redirects while preserving Set-Cookie, skipped hidden/display:none subtrees in Tab focus cycling, and wired CookieJar.AttachStore to godeep.db; verified live against https://github.com/login (200 OK, no 422 CSRF) and 3x across all 5 packages |
| Gomium tells sites what it is | 2026-12-23 19:57 | n/a | 2026-12-23 20:15 | Also on nytimes.com, which refuses Gomium as Chrome (403) and serves it under its own name. On accounts.google.com Gomium gives its own name (Gomium/0.2), as Google's rules for sign-in ask: in requests, in those its pages and frames make, and in what their scripts read, with no client hints and no window.chrome. navigator.webdriver is true in webterm, in webref's checks and in a window that the look command has driven. Left: whether Google lets Gomium sign in (needs a person with an account); every other site still hears Chrome 136 on a Mac, and Facebook and Instagram look worse under Gomium's name. |
| HTTP cache in godeep.db's hash table (Chromium's logic, LRU at 4 GiB) | 2026-12-10 14:08 |  |  | The limit is 1 GiB by default now, not 4 (the row's name is older). The window keeps the files of pages in godeep.db between starts, by Chromium's rules, apart for each site of the page. Second visit, 21 files from a server 50 ms away: first picture 47 ms, about 70 without it, Chrome 36 (Windows). Not run on the Mac |
| Hide outline sidebar by default | 2026-12-21 20:56 |  |  | Set showSide: false by default in apps/gomium/gomiumgio/tabs.go so Gomium opens full-width without the left OUTLINE pane; updated TestWebViewHoverURLPill coordinates; verified by go test -count=3 and nofakes |
| JavaScript (goja) | 2026-12-10 13:42 |  |  | Page scripts run with goja on the parsed page before layout: DOM queries and edits, document.write, timers, load events, 3 s budget; host tests pass (-race x50). Not run on Parallels or the Mac yet; no events after load, fetch/XHR or ES modules. |
| Keys for pages | 2026-12-24 00:17 |  |  | Keys reach a page wherever its focus is, as in Chrome: keydown, keypress and keyup, held keys, Enter and Space clicking, Tab and Escape heard; the window scrolls by what scripts leave. fullscreenchange waits until the window has stopped growing. Compared with Chrome on test pages on Windows; not seen on Parallels or the Mac, where the size in fullscreenchange was wrong. Ctrl, Alt and Cmd combinations stay the window's; Tab doesn't stop at the end of the page |
| New tab page icons from the store | 2026-12-24 16:35 | n/a |  | Tiles show the icons that visits have left in godeep.db (chrome://favicon2, by page, else by host) and ask no site. Tested off screen; no real window yet. Left: icons for sites never visited show a letter, as in Chromium. |
| Only Chromium's behaviour | 2026-12-23 23:36 |  |  | Without a camera or microphone a page sees an empty device list and NotFoundError, not made-up devices; offline shows the error, not a stale copy; the Safari, Firefox, iPhone and ChromiumGo names and --impersonate are gone. Host tests pass; not run on Parallels or the Mac. |
| Only Chromium's window | 2026-12-23 23:24 |  |  | The SQLite tables and the side panel (outline, links, images, history; Cmd+\) are out of the browser. A SQLite file named by a bookmark, history, a link or the address field opens in Sqliter. Host tests pass (gomiumgio, gomium, sqliter, sh); not run on Parallels or the Mac. |
| Pop-ups and sign-in | 2026-12-23 21:37 |  | 2026-12-23 22:06 | Mac, d6480f70, local pages: a click opens a pop-up, its message reaches the opener, sessionStorage is copied, it closes itself; one without a click is blocked and the bar's Open button opens it; godeep:// and file:// are refused from a web page. Ten tabs: typing 58 ms (55 with one), 0.2 cores (0.1). Left: real sign-in pages with a pop-up |
| QR code sign-in (Facebook) | 2026-12-23 18:34 |  |  | Assigning an address to window.location (also location, self.location, top.location) goes there: it replaced the location object with a string and went nowhere, so Facebook's QR login stopped without an error after the code was approved. On the Mac (c10a0f20) a page that assigns window.location goes to the new address. Tests: TestAssignToLocation, TestSignInApprovedOnAnotherDevice. Not tested with a real Facebook sign-in; needs Darian's account and phone |
| ScrollTimeline and ViewTimeline | 2026-12-24 14:18 | n/a |  | Scripts tie animations to scrolling, with ranges, percent times and CSSUnitValue. 31 lines of values compared with a running Chromium 162; the first time is known at once here and a frame later there. Host tests; not run on the Mac. Left: getAnimations() leaves out CSS animations that follow scrolling, and the other classes of Typed OM and CSS.px() are missing. |
| Search suggestions: switch and first row | 2026-12-24 16:35 | n/a |  | chrome://settings has Improve search suggestions; the first row under the address bar is the search for what is typed, and Escape closes the rows before it undoes the text. Tested off screen. Left: on by default waits for Darian. |
| Streaming answers | 2026-12-23 23:56 |  |  | fetch and XMLHttpRequest get the head and each part of an answer as they arrive, compared with Chrome on a local server; statusText, AbortError, resource timing entries. Not seen on Parallels or the Mac; PerformanceObserver and other resources have no entries yet |
| URL parsing | 2026-12-23 19:24 |  |  | URL and URLSearchParams follow the WHATWG rules, checked against Chrome. Left: Windows drive letters and backslashes in other schemes |
| Upright videos | 2026-12-24 02:47 | n/a |  | Pages may play videos up to 1080x1920 at 60 pictures a second; the limit was a height of 1088, which left Shorts at 480 across. By its code the Mac's decoder takes that size. Not tested on the Mac; needs TestAVD, which has two upright H.264 clips now, and a Short |
| VP9 for pages follows the computer | 2026-12-24 13:26 |  | 2026-12-24 13:55 | on where software decodes video (Windows, Linux), off on the Mac as before, unless the setting vp9 says otherwise; the table of browser settings shows it for each platform. On Windows VP9 played before this too, since the switch only counts beside a hardware decoder. Host tests; not tried in the window Mac, 43da261d, 12-24 13:59: gomium162 plays H.264 1080p with 0 of 238 pictures dropped and says no to VP9 in media sources; in chromium162 the log says decodes vp09 in software. |
| VP9 off for pages on the Mac | 2026-12-24 02:42 | n/a | 2026-12-24 02:57 | Pages are told VP9 isn't supported and a VP9 file or stream ends in an error before the hardware decoder, since the Mac reset itself twice while playing it; settings set pkg.godeep/apps/gomium vp9 true turns it on for new windows. Tested on Windows, not seen on the Mac; needs the cause of the resets Mac, e1f5200a: isTypeSupported is false for both VP9 names and true for avc1.640028. The setting works for windows opened from the desktop, not with gomium --gui in a terminal: the setting is read after the command's context has ended. |
| Web component callbacks | 2026-12-23 22:27 |  |  | callbacks run when a change is done, element by element, as Chrome does (TestElementReactions): the saved YouTube video page builds Chrome's 3893 elements, with its Subscribed button; not checked on live YouTube or the Mac |
| WebRTC hardware MediaBridge and inline <video> playback | 2026-12-21 07:42 |  |  | Wired BindWebRTC (isp.Camera, aop.Mic, macaudio.Card -> webrtc.MediaBridgeConfig) into Gomium/content.Options auto-binding on JS RTCPeerConnection, added <video> dark poster + centered play badge in pkg/web/paint, and routed <video>/YouTube card clicks via OnVideo into GoDeep hardware AVD player; 3x paint/webrtc/gomium tests, nofakes, go vet, and applem1 build pass |
| YouTube Home, Search, and Channel hydration | 2026-12-21 13:52 |  |  | Added pkg/youtube/browse.go (ytInitialData extractor + InnerTube FEwhat_to_watch/FEtrending/search fallback + dark-mode responsive video grid RenderBrowseHTML with thumbnails, duration pills, topic chips, working search form, and /watch?v= hardware player links) and wired into apps/gomium/gomiumgio/youtube_browse.go; live test verified 16 search videos + 12 home videos, nofakes, go vet, and applem1 build pass |
| YouTube header Sign in link and auth-cookie status | 2026-12-21 17:24 |  |  | Added Sign in button (linking to accounts.google.com ServiceLogin) and Signed in status badge (checking YouTube/Google auth cookies in CookieJar) to YouTube browse header; verified 3x across pkg/youtube and apps/gomium |
| YouTube signed-in account name & avatar in header | 2026-12-21 23:04 |  |  | Added pkg/youtube/account.go (SAPISIDHASH + /youtubei/v1/account/account_menu parser) and wired Gomium YouTube browse header to display signed-in account name, handle/email, and circular avatar; verified by go test -count=3 and nofakes |
| YouTube video page starts | 2026-12-23 21:39 |  |  | history methods taken from a hidden blank iframe work on the page's own history (TestFrameHistory): a saved video page builds 3879 elements, Chrome 3893, main since the iframe bridge 966; not checked on live YouTube or the Mac |
| YouTube videos play in the page | 2026-12-23 22:43 |  | 2026-12-24 19:24 | On the Mac (3775abb5) the owner watched videos on youtube.com with sound. 480p AV1 ran at 23 to 24 pictures a second; 720p at 3.5 to 6.5, where painting the page took 380 to 760 ms. The owner sees flicker while choosing a video |
| addresses typed, as Chrome reads them | 2026-12-24 08:05 | n/a |  | data: and blob: addresses open in the window, in frames and in webterm; on GoDeep they were taken for files of a volume. An address with spaces no longer goes to the search engine: data:, javascript:, a site's path (en.wikipedia.org/wiki/Jim Beam). Only endings that exist make a site (node.js is searched for), and name:port opens. A data: page may not lead to files or the browser's pages. Tested on Windows with a local site; not yet on the Mac. Not done: javascript: typed doesn't run, mailto: opens no mail app. |
| addresses without a page | 2026-12-24 09:40 | n/a |  | javascript: runs when typed or linked, with its text replacing the document; pasted text loses it; mailto:, tel: and unknown schemes keep the page and say so in the console. Visits are recorded when a page shows. Not run on the Mac. |
| answers to forms | 2026-12-24 04:39 |  |  | The answer to a posted form is shown while it arrives and may be a download. What is typed after the site has answered goes to the page that comes, once it has focused a field; autofocus works before the page's slow scripts are there. Tested on Windows; not on the Mac |
| blob: addresses | 2026-12-24 00:36 |  |  | Pictures, scripts, modules, style sheets, frames and workers load blob: addresses, also each other's, as in Chrome; fetch and XHR of one know ranges and lengths. Compared with Chrome on test pages on Windows; not seen on Parallels or the Mac, where Amazon's page showed the fault |
| bookmarks bar | 2026-12-24 14:39 | n/a |  | Bookmarks bar under the toolbar as in Chromium 162: on the new tab page by default, Appearance and Ctrl+Shift+B change it, the rest is behind its last button. Tests and an off-screen picture; not seen in a real window. Left: folders, dragging, the bar's own menu. |
| bookmarks, history, autocomplete and F12 DevTools (godeep.db) | 2026-12-20 22:48 |  |  | Added godeep.db-backed Bookmarks (Cmd+D + toolbar star, web_bookmarks), History (Cmd+Y, web_history migration), built-in godeep://bookmarks and godeep://history pages, live URL-bar autocomplete dropdown (bookmarks + history, keyboard/click), and F12/Cmd+Shift+I DevTools console with live QuickJS eval and history recall; 3x host + Gio frame tests, nofakes, go vet, and applem1 build pass |
| boxes that scroll in a page | 2026-12-23 18:44 |  | 2026-12-23 18:58 | Seen on the Mac by wheel: a box scrolls alone and the page around it scrolls alone. overflow auto and scroll keep their height and scroll by wheel, keys, bar and scripts (scrollTop, scrollTo, scrollIntoView, scroll events); sticky inside them. Matches Chrome's numbers on a test page. Keys and bar not tried on the Mac; no smooth scroll from scripts |
| camera and microphone are refused until Gomium can ask | 2026-12-24 | n/a |  | Replaced by the question (row: Chromium's question for camera and microphone). |
| choosing files | 2026-12-24 20:02 |  |  | File fields open Windows' own dialog, show the names, tell scripts input, change or cancel, and send the files, up to 1 GB at once. TestDialog tries the real dialog. Left: folders (webkitdirectory), files dropped on a field, a dialog in godeep itself; not tested on macOS and Linux, where AppleScript and zenity are asked |
| chrome:// addresses | 2026-12-23 23:59 |  | 2026-12-24 00:42 | The browser's own pages are chrome://newtab, chrome://bookmarks and chrome://history; the godeep:// addresses in old bookmarks and shortcuts still open them, and an unknown page is an error. Tested on a Windows host. Mac, 93a205cd: chrome://newtab, bookmarks and history open with the entries from before, and godeep://bookmarks leads to chrome://bookmarks. |
| chrome://downloads | 2026-12-24 15:24 | n/a |  | Lists what was saved and what failed from web_downloads in godeep.db, by day, with search, copy link, show in folder, delete from history and clear all, laid out by Chromium's own sheets. Tested off screen; no real window yet. Left: progress, pause and resume, retry, undo; a file that Gomium can't show is shown in its folder, not opened. |
| chrome://settings | 2026-12-24 14:20 | n/a | 2026-12-24 15:51 | On the Mac (15f365ae): opens from the menu in a tab; the home button and the text size change at once in open pages and survive a restart of Gomium. Settings page drawn as Chromium 162's: home button and home page, order of Ctrl+Tab, text size, search engine, what opens at the start; nine preference rows of browser_settings are used and changed there. Left: suggestions, bookmarks bar, site permissions |
| click() on an element that a script moved into a frame | 2026-12-24 13:04 | n/a |  | The frame's listeners hear of it again; they had stopped with the trusted events. Host test TestFrameBridge. |
| clicks as in Chromium 162 | 2026-12-24 12:30 | n/a |  | What a page hears of clicks matches Chromium 162's record on a local page of 60 steps: by mouse, by key, through a label (now a person's click on the control, focus first) and by script (dispatchEvent of a click follows links and sends forms). Ctrl, Alt, Shift and Meta reach mouse events; scripts' own mouse, pointer, wheel and key events have Chromium's defaults and old init methods; a link to a fragment moves the focus; details open in markup tell of it. Full content and window suites not run yet; not seen on the Mac. Left: wheel, right and middle button events. |
| client hints under its own name | 2026-12-24 11:28 | n/a |  | On accounts.google.com and with what that page asks other servers for, Sec-CH-UA (and its details where the page asks for them) and navigator.userAgentData say Gomium 0.2 and the system, never Chromium; values are fixed rows (own.*) of the mode table. No other site gets hints beside that name. Tested on a local TLS server; not tried against Google, not run on the Mac. Not expected to change Google's refusal: Firefox and Safari send none. |
| cookieStore | 2026-12-24 14:18 | n/a |  | Lists and change events say all that Chromium 162 says of a cookie: domain, expires, partitioned, path, sameSite, secure and value; 40 lines compared with a running Chromium 162. A cookie with an IP address as its domain is one for that host only. Host tests; not run on the Mac. |
| copy and paste with the terminal | 2026-12-24 21:56 | n/a |  | ClipboardItem and navigator.clipboard.write, which were missing, answer as Chromium 162. On github.com, on the PC, Copy raw file and the copy buttons of code copied nothing before and copy now; text selected in a file and the clone address copied before too. A copied text is on the clipboard as soon as the page has done it, not one or two frames later. A click in the terminal that shakes a little no longer copies a letter over what was copied. Not yet seen on the Mac, where Darian said that github.com to terminal fails. readText still gives nothing; pictures and HTML are not kept |
| default dark mode (prefers-color-scheme: dark) | 2026-12-20 22:58 |  |  | Enabled DarkMode: true across all Gomium content.Options page loads (startpage.go, webview.go) so GitHub, YouTube, and modern sites open natively in Dark Mode matching GoDeep's desktop theme; 3x apps/gomium tests, nofakes, and applem1 image build pass |
| desktop window: Banquet bar, navigator, 4-layer HTML, images, SQLite grids | 2026-12-10 13:42 |  |  | Added daily-driver Gomium UX upgrades in apps/gomium/gomiumgio: Retina page zoom (Cmd+=/Cmd+-/Cmd+0, 50%-200% with clickable toolbar badge), smooth trackpad/wheel & keyboard navigation (Space/PageUp/PageDown/Home/End/Cmd+Up/Down/Cmd+[/]/Cmd+R), smart URL bar search routing (DuckDuckGo) + upgraded 6-card start page, and floating bottom-left hover URL preview pill with [Hardware Video] YouTube badge; 3x host + Gio frame tests, nofakes, go vet, and applem1 build pass; pending native Mac push |
| details and summary | 2026-12-24 10:56 | n/a |  | A click on the heading of a details element opens and closes it, with and without scripts on the page; before, it did nothing. Those with the same name are open one at a time, and toggle events come as in Chromium 162. Host tests; the same page gives the same lines in both browsers; not run on the Mac. Left: a details element that is open in the page's HTML gets no toggle event, in Chromium it does. |
| file downloads and pretty JSON/source viewer | 2026-12-20 22:56 |  |  | Added binary/Content-Disposition download handler in apps/gomium/gomiumgio/downloads.go (wired in apps/sh/browse.go to GODEEPDATA:/Downloads with ram:/Downloads fallback, filename sanitization & deduplication, non-blanking dismissible download toast) and dark-themed syntax-colored JSON + line-numbered plain-text/code viewer (viewer.go); 3x host + Gio tests, nofakes, go vet, and applem1 image build pass |
| files by address: pictures, JSON, media | 2026-12-24 03:48 |  |  | A picture, JSON, a film or a sound opened by its address is shown as Chrome shows it: a click on a large picture shows it in its own size where it was clicked and another makes it fit again, JSON has the Pretty-print box (its text is the same as Chrome 156's for 18 samples), and a film or sound plays in the tab instead of being saved, the space bar pausing it. Its document loads only the start of a film. Compared with Chromium 156 on the PC; not run on the Mac. |
| files kept between runs | 2026-12-24 15:24 |  |  | The store in godeep.db also keeps redirects (301 and 308 for good, others as long as they say), errors that say for how long, and answers to requests with an Authorization; an answer within its stale-while-revalidate is used at once while a newer one is fetched beside it, not for pages and frames; Clear-Site-Data cache empties the disk too. Rules from Chromium 162's net/http. Host tests with a local server; not run on the Mac. What comes after a redirect isn't kept yet. |
| flex and grid sizing | 2026-12-23 20:14 |  |  | Items share and squeeze into a fixed height, grid-template sets rows, max-height holds when stretched; 17 layouts give Chrome's numbers. Not yet seen on Parallels or the Mac. |
| fonts cut for their size (opsz) | 2026-12-24 09:58 | n/a |  | A font with an opsz axis is cut for the size in CSS pixels, so small text on a display with 2 pixels for each is drawn as wide as it was measured; words had gaps that were too wide in Inter, as on Cloudflare's sign-in page. As wide as in Chrome 159 at both scales (Inter 4, 13 to 28 px); host tests; not run on the Mac. Left: font-optical-sizing and opsz in font-variation-settings. |
| forms in frames | 2026-12-24 05:52 |  |  | The answer to a form in a frame, GET or POST, is shown in that frame, in the iframe its target names, or in the whole tab for _top; before, a POST took over the tab and in a sandbox did nothing. A POST from a page that hides where it is says Origin: null. Tested with local sites on the PC (TestSignInFormInFrame). Not run on the Mac yet. |
| forms, compared with Chromium 162 | 2026-12-24 17:24 |  |  | TestFormsHere: all 32 forms with 169 fields arrive the same; httpbin.org and selenium.dev too. Left: pop-ups for dates and colours, seconds in time fields, min and max of the parts of a date |
| height of address suggestions | 2026-12-24 04:08 |  |  | A suggestion's row is as high as its two lines need in the fonts there are, instead of a fixed 38 dp; reported cut off on the Mac. On the PC at scale 1 the lines need 39. Not seen on the Mac yet. |
| history expiry | 2026-12-24 13:45 |  |  | How long visited pages are kept is a row of browser_settings, history.days: 90 as in Chromium 162, forever in native mode. Older ones go with their icons, 30 seconds after the start and then every hour; a bookmark keeps both. A value that is no whole number above 0, an unreadable store or a clock that isn't set deletes nothing. Left: one row for an address, not for each visit; no :visited yet. Tested on this PC, not on the Mac. Joined with main at 5ce06c0f. |
| history of pages that go on by themselves | 2026-12-24 13:13 | n/a |  | As in Chromium 162's source: where a script leads before the load event is over takes the page's place, later it gets an entry of its own and the Back button passes by the page the user has done nothing in; before, it always took its place, so history.length was too small. Also for forms that scripts send. Host tests against a local site; not run on the Mac. Left: no back/forward cache. |
| hover and focus styles | 2026-12-23 13:52 |  | 2026-12-23 14:07 | Mac, 63442bcc: on a saved YouTube page Subscribe and one of the like and share buttons change under the pointer and nothing else does; focus styles not looked at there. CSS :hover, :focus, :focus-visible and :focus-within apply, also after scrolling under a still mouse; before, none did. On saved pages on the PC a mouse move with its repaint takes 13 ms or less for 95% of moves, 47 ms at most. :active and focus by clicking a button are not done. Not run on Parallels or the Mac yet |
| hover highlight, click pulse and video-launch toast feedback | 2026-12-21 14:44 |  |  | Added interactive element hover highlight box (cyan wash + 2px border on hovered links/buttons/YouTube cards), 320ms click flash + expanding pulse dot at exact click coordinates, and immediate top-center 'Loading YouTube video in hardware player...' toast banner on YouTube/<video> clicks in apps/gomium/gomiumgio/webview.go; 3x gomium tests, nofakes, go vet, and applem1 image build pass |
| http inside https pages | 2026-12-24 05:16 |  |  | A page over https no longer shows a frame that is, or is redirected, to http, as in Chrome. Scripts, styles, fetches and web sockets over http were refused already, and pictures are asked for over https. Tested on the PC in the window against local sites; not on the Mac. |
| iframes | 2026-12-23 18:44 |  | 2026-12-23 18:58 | Seen on the Mac with a srcdoc frame: shows its document, takes typing, clicks and the wheel; idle Gomium 3 percent with a page that updates twice a second, and memory is steady after opening and closing six such pages. They also get postMessage; sandbox and X-Frame-Options are kept. Scripts of the page around can't reach the document inside, and no caret is drawn in one |
| interactive scrollbar, form typing, fast resize and + tab fix | 2026-12-21 15:26 |  |  | Fixed all 4 hello.txt Gomium issues: interactive 16dp vertical scrollbar (thumb drag, track click, hover), immediate form typing acknowledgment (EditEvent + printable key fallback, cyan focus ring + blinking caret, Escape blur), 60fps resize with stretched cached frame and 90ms throttled re-layout, and exact 30dp + new-tab button with overflow handling; host-verified with 9 new tests in review_fixes_test.go (3x), deploying to M1 Pro |
| its own settings read from browser_settings | 2026-12-24 12:21 | n/a |  | zoom steps, number of suggestions, shortcuts and most visited pages of the new tab page, and the bytes of video and sound that a player keeps come from the settings table instead of constants; a test changes the table and sees the window change. Fonts, frames, engagement and the pref.* rows are left. |
| keyboard shortcuts | 2026-12-24 16:02 |  |  | All in two tables from Chromium 162's source, for the Mac's keys (also GoDeep) and for the others: Cmd+Y opens the history also from a text field, Cmd+Option+I the developer tools, Cmd+Option+J or C too, Cmd+Option+U the source, Cmd+G the next match, Cmd+Shift+R loads anew, Cmd+. stops, Cmd+, the settings, Cmd+Shift+B the bookmark bar, Cmd+Option+arrows the tabs; Ctrl+H the history on Windows and Linux. Menus show the keys from the same tables. Host tests of both tables and of a window on Windows; not pressed on the Mac yet. No keys for printing, opening a file and groups of tabs, which Gomium hasn't. |
| keys as in Chromium 162 | 2026-12-24 13:04 | n/a |  | Pages hear of every key first, also of Ctrl, Alt, Meta and Shift themselves and of what is held with them, so a site's own Ctrl+K or Ctrl+F works; the window does its part only if no script prevents it. Keys for tabs stay the window's, and all of them do once a script has hung for a second. keyup comes when the key goes up, a held key repeats in fields, and copy, cut and paste events come from the keyboard. Enter, deleting nothing and the value of a checkbox are as Chromium 162 told local pages. Host tests; full suites not run yet, not run on Parallels or the Mac. Left: no composition events, Ctrl and Shift always count as the left ones. |
| keys before scripts, quiet pages rest | 2026-12-23 18:17 |  |  | A quiet page no longer asks for frame after frame (Gomium kept one core of the Mac at 100%), and a key shows in the frame that takes it, before the page's timers run. Posted tasks wake the window; a page is looked at every 200 ms otherwise, 30 ms with video or audio. Race detector not run: no C compiler on the PC. Not yet measured on the Mac |
| launch screen like Chromium | 2026-12-22 17:41 |  | 2026-12-22 20:46 | The Add shortcut tile is a flex column, so its icon stays level with the others now that a button centres its content. On the M1 Pro with dd311d32: the logo is full width and centred at 2x, Back after a search returns to the start page, and Add shortcut opens with the cursor in Name |
| link previews on Wikipedia | 2026-12-23 20:14 |  | 2026-12-23 21:02 | Mac, 8a9dcf01: resting the pointer on a link in Wikipedia's Gopher article opens its preview with picture and text. |
| live node lists | 2026-12-23 20:52 |  |  | childNodes, children and getElementsBy lists follow the tree as in Chrome (TestLiveLists has Chrome's answers); a loop over 2001 children 20 times takes 0.02 s, was 16.6 s. Not seen on Parallels or the Mac |
| live pages while they load | 2026-12-24 02:08 |  | 2026-12-24 02:57 | Closing a page while a frame in it loads is no longer a data race: the frame's loader keeps the engine it started with, and whether the window has a page is told before it gets that. A page and its frames are live from the first picture on. The race detector found it in a Linux container; it can't run on the PC, so the fix has yet to be run under it. |
| live web tests (tests/web) | 2026-12-10 14:31 |  |  | make check-web: Gomium against mavgo.com, darianhickman.com and google.com/gmail over the real network on a temporary godeep.db, run on Linux 2026-12-10: all 3 sites load, have a title, text and links, at most 4 layers, and are drawn by cpurender. Second visits fetched fewer bytes (37 KB -> 34 KB, 788 KB -> 68 KB, 947 KB -> 944 KB: Gmail's sign-in page is no-store). Gmail's script error (atob) is fixed: atob and btoa were added. Page requests to localhost are refused and flagged. TestWebLocalhostListeners fails with REVIEW lines for every localhost listener (Linux /proc; the macOS lsof and Windows netstat paths have not been run). |
| load times on the Mac | 2026-12-23 23:58 |  | 2026-12-24 00:42 | webterm signed out with 4 s settle, middle of three runs (range), 6e2afb83, c91e87a0, 93a205cd: CNN 29.6, 24.4, 13.4 s (12.8-14.9); AP 33.1, 37.2, 29.0 s (26.6-29.0); Amazon 12.5, 9.5, 11.6 s (11.3-12.8). On AP restyling fell from 49 % to 23 % of the first 30 s; scripts are now most of it. Heap in use right after a load was 1.1 to 1.9 GiB on 93a205cd. |
| media keys and navigator.mediaSession | 2026-12-24 21:56 | n/a |  | Play/pause, back and forward go to the page that was heard last: to what it has set with setActionHandler, else play and pause go to its video or sound. The Player has them if no page has any, or while it plays and the page is paused. With nothing loaded play no longer starts the built-in tune. A test with a real sound file passes on the PC. Not yet tried on the Mac |
| media queries, screen and iframe size as Chromium has them | 2026-12-24 19:49 | n/a |  | All 1,362 of Chromium's own media query tests pass. screen, outerWidth, screenX and (device-width) are the real screen's and window's: compared with Chromium 162 in a window on Windows. An iframe's size is there as soon as a script changes it. Not tested on GoDeep yet: needs the Mac. macOS and Linux windows still say the page's size. |
| menu shortcuts | 2026-12-24 02:16 |  | 2026-12-24 02:57 | The menu's shortcuts have the room they need: Cmd+Shift+B was cut off on the Mac. Seen in the window's picture on Windows. Mac, e1f5200a: Cmd+Shift+B is whole. |
| messages to hidden frames | 2026-12-24 20:34 |  |  | A hidden frame answers at once instead of up to half a second late, and a page without a window runs timers and frames while it waits for a script. Zoom's saved page still gives up after 1.5 s in slow replays |
| minimized window (Windows) | 2026-12-24 22:32 |  |  | Pages go on as hidden ones while the window is minimized. Before, their scripts stood still. |
| no flicker under the mouse | 2026-12-24 22:13 |  |  | The frame and the pulse that Gomium drew over links and clicks are gone, as Chromium has none, and what blurs the page behind it is painted whole when a part of the page is. Not yet seen on the Mac. |
| omnibox hover and click-to-select like Chrome on macOS | 2026-12-23 00:06 |  |  | Address field darkens on hover, shows the I-beam left of the star, and the focusing click selects all on release unless dragged; icon and padding clicks and drags behave like Chrome; suggestion rows become active on hover. TestOmniboxHoverAndClickSelect passed 50x on the host; not yet checked visually on the Mac. |
| only Chromium's behaviour | 2026-12-23 23:56 |  |  | The first renderer, the second window, curl's options and the boot showcase are gone: every page goes through pkg/web, text and JSON are Chromium's one <pre>, pictures its image page, a loading tab has its spinner, and the command takes --headless, --dump-dom and --screenshot. Tested on a Windows host only; left: chrome:// addresses, the fixed load cut-offs, the rename to Gomium |
| overlapped script prefetch, decoded image LRU, OnPreview instant paint, and default tracker blocking | 2026-12-21 17:58 |  |  | Overlapped external script prefetch with stylesheet fetch, skipped non-screen (media=print) sheets, bumped assetWorkers 6->12, added 48 MiB / 256-entry decoded image LRU cache, wired race-free OnPreview instant first paint before JS runs, and enabled BlockTrackers by default in Gomium; verified 3x across pkg/web/content and apps/gomium |
| override Accept-Language to en-US in NewReqClient | 2026-12-21 18:31 |  |  | Fixed apps/gomium/req.go NewReqClient (used by Gomium on the Mac) to override imroc/req ImpersonateChrome's default Accept-Language: zh-CN,zh;q=0.9 to en-US,en;q=0.9; verified 3x across apps/gomium/... |
| page while its document arrives | 2026-12-24 03:17 |  |  | A page appears while its document is still coming in, as in Chrome: the parser goes on with each part, and the part's styles, scripts and pictures start downloading at once. On the PC a page sent over 1 s has its first picture after 20 to 100 ms (before 1007 to 1084, Chrome 32 to 120); pages that come at once take as long as before. A test page sent in parts shows scripts what Chromium 156 shows them, but for the order of two records. Frames and posted forms still wait for the whole document. Not seen on the Mac yet. |
| pages from a service worker | 2026-12-24 12:12 | n/a |  | After a restart of Gomium the worker of a site is a secure context again: without that it had no caches, so pages from its stored files came from the network. A page opened in a tab comes from its site's service worker: fetch event with the resulting client, reload, redirects step by step, navigation preload, bodies in parts, offline page, worker updated during a visit; the same local pages ran in Chromium 162 and the scripts see the same. Way back: worker_pages false in godeep/apps/gomium. Tested on local TLS servers; not run with YouTube nor on the Mac. Left: windows share no workers; clients.get does not wait for the coming page. |
| pages kept for Back and Forward | 2026-12-24 14:18 | n/a | 2026-12-24 19:24 | Seen on the Mac (3775abb5): Back shows the page as it was left, with the typed text, and pageshow says persisted; Forward works. A page that still loads isn't kept |
| picture of a page while it loads | 2026-12-23 18:29 | n/a |  | Drawn for the window's real size and the screen's density: it was laid out 1280 wide at one pixel per CSS px and stretched. Gomium's cyan ring around a focused field is gone: the page draws its own. Not seen on the Mac yet. |
| picture-in-picture window | 2026-12-24 22:32 |  |  | The small window over all others, with Chromium's controls (play, 10 s back and on, time line, back to tab, close, and minimize on Windows). On Windows as a window of the system, in godeep's desktop through wm.NewOver. Tested by its frames; the Windows window option was tried on Windows 11. Not seen on Parallels or the Mac; a Gomium window on macOS opens it in the middle and lets it lose its shape. |
| place in a page | 2026-12-23 20:52 |  | 2026-12-23 21:49 | Mac, b291cc43: a reload keeps the scroll position, and Wikipedia's Go article opened at #Concurrency starts at that heading. Left: a window made wider or narrower keeps the scroll offset, not the text that was at the top (seen when switching to full screen). |
| popstate and history.back() | 2026-12-24 10:56 | n/a |  | A change of the fragment sends popstate at once and hashchange afterwards, a page that is still loading gets no new entry in its history, and back(), forward() and go() come after the script that calls them; go(0) loads again. The same page gives the same lines in Chromium 162; host tests; not run on the Mac. |
| progressive page loads, streaming images and load progress bar | 2026-12-21 13:57 |  |  | Implemented parallel stylesheets (6 workers, 4s timeout, cascade order), parallel script prefetch (6 workers, 5s doc budget, doc execution order), race-free AsyncImages/OnUpdate/Spawn streaming (pkg/web/content/progressive.go: first paint <300ms while <img> and CSS background-image stream in live, 60ms debounced wake, clean Close cancel), and 3dp cyan overlay progress bar + 'images n/m' pill in apps/gomium/gomiumgio; 3x content/gomium tests, nofakes, go vet, and applem1 image build pass |
| real screen scale for pages (Retina) | 2026-12-23 21:11 |  | 2026-12-23 21:29 | Mac, d7d2374c, beside Chrome at scale 2: Wikipedia's gopher picture is as sharp as Chrome's; a key shows after 50 ms (median of 22). Left: pkg.go.dev's Details, Repository and Links rows are about 3 CSS px closer together than in Chrome on Windows, perhaps by its other font. |
| refresh addresses | 2026-12-24 13:13 | n/a |  | A tab follows <meta http-equiv=refresh> and the Refresh header, after their time and also without scripts; before, only the command line did, and only with 0 seconds. Host tests; not run on the Mac. Left: a refresh that a script adds after the load event, and the Stop button doesn't call it off. |
| reopen closed tabs, new window, tab menu | 2026-12-24 15:24 | n/a | 2026-12-24 19:24 | Seen on the Mac (3775abb5): Cmd+Shift+T brings a closed tab back, Cmd+N opens a window, the tab menu's Duplicate works. A closed window isn't checked: the desktop kept Cmd+Shift+W |
| right and middle mouse button as in Chromium 162 | 2026-12-24 12:41 | n/a |  | Pages hear of the right and the middle button (pointerdown to auxclick and contextmenu) as Chromium 162 told a local page, and the focus moves with them. A middle click opens a link in a new tab behind this one, unless a script prevents it. A prevented pointerdown now keeps the focus where it is, for every button. Small tests pass on this PC; full suites not run yet, not seen on the Mac. Left: the caret and the selection don't follow a right click, Gomium has no context menu of its own, no autoscroll. |
| right-click menus | 2026-12-24 14:04 | n/a | 2026-12-24 19:24 | Seen on the Mac (3775abb5): page, link, picture, text field, video, address field and tab each open Gomium's own menu, and Escape closes it. The entries' letters weren't tried. Left to do against Chromium: the link menu has no new window or incognito entry, the picture menu no Copy image |
| sandboxed frames | 2026-12-24 05:14 |  |  | A frame in a sandbox can no longer use storage or cookies, and can't send the whole tab elsewhere by window.open, links or forms unless the page lets it. A frame of another site can now send the tab elsewhere by top.location, as in Chrome: once the user has clicked in it. Tested on the PC in the window against local sites; not on the Mac. A form without a target in a sandboxed frame does nothing yet, where Chrome loads the answer in the frame. |
| saved passwords | 2026-12-24 17:31 |  |  | Asks to save or update a password after a sign-in, fills it in so that scripts can't read it before a click or key, offers the accounts at the field, and lists them at chrome://password-manager with show, copy, delete, never for this site and the setting, as Chromium 162. Tested on Windows with made-up accounts on local servers (TestPasswords*, TestLogin*); not run on the Mac. Left: automatic sign-in, passkeys, checkup, import and export, editing, asking for the system's password before one is shown |
| scripts without a time limit | 2026-12-24 11:22 |  |  | a page's script in a window runs as long as it needs, as in Chromium (20 seconds before); leaving the page, closing the tab or Gomium and shutting down end it at once, also in optimized code; Page Unresponsive with Wait and Exit page after 15 seconds; a loop in WebAssembly and a product of giant BigInts can't be ended; tested on Windows, not yet run on GoDeep |
| scroll anchoring | 2026-12-23 21:24 |  |  | late banners and pictures above the window no longer push what is in it, same offsets as Chrome in 7 steps; meant for Wikipedia #Concurrency on the Mac, which I could not reproduce on Windows; hosted only so far |
| search engines as Chromium 162's | 2026-12-24 11:09 | n/a |  | pkg/web/search: Chromium's 67 engines and the lists of 253 countries, its address templates; Google at first, another one is chosen at chrome://settings/search and kept in godeep.db. The address bar shows the results' address after a search from the new tab page. Tested against a local server; no search sent to Google. Suggestions from the engine are still missing. |
| search results ahead of Enter | 2026-12-24 19:43 | n/a |  | In chromium162 the results of a search are asked for before Enter, by Chromium's SearchPrefetchService rules: when the engine marks what is typed as likely, or when the mouse is held down or an arrow key leads to a suggestion. Rows search.ahead* and request.priority.search_*; off in gomium162. Tested with a local search engine (TestSearchAhead), not against a real one. Left: building the page before Enter (prerender), and X-Geo. |
| selecting text on a page | 2026-12-23 20:13 |  | 2026-12-23 21:02 | Mac, 8a9dcf01: drag, double-click a word, triple-click a paragraph and Cmd+A select the right text, and getSelection agrees. Not tried there: Shift+click, and pasting copied page text. |
| service workers and caches are kept | 2026-12-24 09:58 | n/a |  | What sites install (service workers with their scripts) and put in caches stays in godeep.db when Gomium is closed: tables web_service_workers, web_caches, web_cache_entries, with room for the site of the page around a frame. All sites together have 256 MB; when that is full, the sites used longest ago that have no page open lose theirs, and one second after a page comes its worker is looked at for a new version, as in Chrome. 0.35 ms for each file of 50 kB put, 3 ms read, on the PC. Host tests, also that every older database opens; not run on the Mac. Left: a page opened in a tab does not come from its service worker, only what it loads and its frames do; Chrome's limit is a share of the disk. |
| service workers outlive their page | 2026-12-24 11:28 | n/a |  | A site's service worker belongs to the window: it goes on when its page is closed or replaced, also in the middle of being installed, ends after 30 s without anything to do and after 5 min in one event, as Chromium 162 does, and with the window. Before, YouTube's worker was cut off by the next page and fetched again. Tested on a local server; not run against YouTube nor on the Mac. Left: another window has workers of its own; a page opened in a tab doesn't come from its worker. |
| session history | 2026-12-24 09:40 | n/a |  | Back, Forward and history.* share one list of entries per tab, as in Chromium: a step inside a page (pushState, a link to a part) loads nothing, state survives leaving the page, Back passes by entries a page added before the user did anything. Tested in the hosted window; not run on the Mac. |
| sessionStorage in terminal and headless sessions | 2026-12-24 10:40 |  |  | It is kept from page to page of a tab, where each navigation lost it before. Tested on the host only. |
| settings as Chromium 162's | 2026-12-24 10:52 | n/a |  | Zoom has Chromium's steps from 25 to 500 %, belongs to the host and is kept; 8 suggestions under the address; 150 MB of video and 12 MB of sound kept for a player. docs/gomium/SettingsMap.md has the rest: 46 settings that don't map one to one, and 206 of chrome://settings that Gomium lacks. |
| several downloads in a row, and links with the attribute download | 2026-12-24 12:44 | n/a |  | One file for each thing the user does in a page, then Chromium's question 'Download multiple files' (site.automatic-downloads of browser_settings, answers by site); a[download] saves instead of opening, also of blob: and data: addresses, several at once. Tested on Windows with a local server. Left: a redirect to another site is saved instead of opened, and files are held in memory while the question waits. |
| shadow DOM styles and slots | 2026-12-23 19:24 |  |  | Shadow trees style their host, slots and parts, templates with shadowrootmode become shadow trees, and their pictures load with the page. MDN pages show their article and closed menus. Compared with Chrome on Windows; not run on the Mac. Left: exportparts, event retargeting |
| sign-in forms that swap in place | 2026-12-23 18:29 | n/a |  | On the Mac (c10a0f20) Google's page takes letters typed while it loads, and its logo, field and Next look right after a reload. Still broken there: after 'Use another account' the page stays dimmed halfway through its change and takes no letters, three times of three, with no console errors. The keyboard follows a field that a page's script focuses later, and leaves one it blurs or removes. Clicks and keys on a page still loading are kept for it. Needs that fix and a real sign-in |
| sign-in log | 2026-12-24 07:59 | n/a |  | gomium --signin-log prints what happened at the last sign-ins at Google and Facebook, from godeep.db: each request with its status and where it leads, each address of the page, console errors, which known message the page showed, the name Gomium gave and whether a program drove the window. Without anything private: no cookies, headers, bodies, names, mail addresses or codes, and of an address only the host, the path and five parameters that tell the step; the last 600 steps. Tested on a local site. Not run on Parallels or the Mac, nor with a real sign-in, which needs a person. |
| sizes of pictures in percent of a height, as Chromium has them | 2026-12-24 20:34 |  |  | A box is as wide as the picture in it that is a part of its height, also in flex rows and placed boxes: 90 boxes compared with Chromium 162, 0 differ; DuckDuckGo's saved page shows its logo. Not seen on GoDeep yet |
| slow script modules | 2026-12-24 00:55 |  | 2026-12-24 01:47 | A module and all it imports are downloaded together in the background before the engine gets them, so a slow one no longer freezes the window for 4 s or fails: import(), modules that scripts add, and modules and written scripts in frames. TestSlowModulesDoNotHoldTheWindow: frames under 2 s with 5 s modules. Not seen on the Mac or Parallels yet. Mac, 92d9dd11: the page scrolled while import() waited 6 s for its script, and the import came. |
| start page icons | 2026-12-23 20:23 |  | 2026-12-23 21:02 | Mac, 8a9dcf01: all eight tiles of the start page show their site's icon, none a broken picture. |
| sticky at the bottom | 2026-12-23 20:52 |  |  | position: sticky with bottom in the window, held by its container (TestStickyBottom); BBC's subscribe bar shows, and its frame opens before it has a height. Not seen on Parallels or the Mac |
| storage estimate | 2026-12-24 15:24 | n/a |  | navigator.storage.estimate says what a site keeps in indexedDB, caches, files and service workers, and a quota of 10 GiB more than that, as Chromium 162 does; a sandboxed page gets Chromium's error. Gomium counts the data, Chromium its files, so the numbers differ. Host tests; not run on the Mac. |
| svg icons and css masks | 2026-12-23 19:24 |  | 2026-12-23 19:37 | On the Mac the icons and arrows on pkg.go.dev, Wikipedia, w3schools and MDN show. Line ends, joins, dashes, fill rules, gradients, style rules inside an svg, and mask with size, place, repeat and gradients are drawn as in Chrome, compared on test pages on Windows; Left: mask elements, several masks |
| tab strip as the title bar | 2026-12-24 13:39 |  | 2026-12-24 13:55 | The tab strip is the top of the window, as in Chromium 162: Windows adds no title bar, and minimize, maximize and close are at the strip's right end. Tried in a real window on the PC at 125% with a real pointer: dragging, double click, the system menu, the upper edge, maximizing at the top of the screen and all three buttons; edges and areas are those of Chromium 162's window but for one corner pixel. Snap layouts over maximize, other monitors and other scales not seen yet. On GoDeep's desktop the styles with title bars draw their buttons in the strip (host tests and pictures, not on Parallels). On a Mac host the system's three buttons are over the strip: written, not built or tried on a Mac. Linux keeps the system's bar. Mac, 43da261d, 12-24 13:57: one bar, three round buttons left of the first tab, tabs, + and tab search take clicks, two clicks on the empty strip fill the screen, a full-screen video has no buttons. Dragging and the style night not tried. |
| tabs | 2026-12-10 14:31 |  |  | The Gomium window has a tab strip (gomiumgio/tabs.go): every tab has its own page, history and loads, and tabs in the back keep loading. ⌘T, ⌘W (the last tab closes the window), ⌃Tab/⌃⇧Tab, ⌘1-9, ⌘-click and ⌘⇧-click on links; new tabs go in Chromium's order. Tested by TestTabs (cpurender) and by tests/web TestWebTabs, a window of 3 live sites on Linux. Not run on Parallels or the Mac yet; keys and clicks have not been driven by a real pointer. |
| tabs share a site | 2026-12-24 09:58 | n/a |  | The tabs of a window share BroadcastChannel, IndexedDB connections, caches and service workers. Before, each page had its own, so one tab never heard another over BroadcastChannel; window.opener worked already. Host test in the window's code; not run on the Mac. |
| telling a page that it is left | 2026-12-24 13:30 | n/a |  | Closing the whole window asks Leave site? too: the pages are asked one after another, and the window closes when all let it go; a page that hangs is given half a second. Works through Gio's closing event and GoDeep's close button. Host tests of the window; the buttons themselves not clicked on Parallels, Windows or the Mac. |
| text after a script waits for it | 2026-12-24 02:35 |  |  | What follows a script that the parser waits for comes into the document when that script has run, piece by piece, as in Chromium: scripts, MutationObservers and custom elements on two test pages see the same steps as in Chromium 156. A load stopped at such a script leaves out the rest. A page that has no body yet leaves the one before it on the screen for up to half a second. Two texts that a removed script leaves next to each other are not joined. Not seen on the Mac. |
| text fields: caret, selection and editing | 2026-12-23 20:35 |  | 2026-12-23 21:02 | Mac, 8a9dcf01: typing in the middle of a word, arrows, Home, End, Shift to select, Option+arrow by words, Cmd+Left/Right, Cmd+A, C, X, V, Z and Shift+Cmd+Z work, and a long value scrolls with the caret. Fault: Cmd+Up and Cmd+Down do nothing in a text area. |
| text in flex boxes and the dots of shortened text, as Chromium draws them | 2026-12-24 20:34 |  |  | Text in a flex button is no longer cut to its line (Stripe's saved page); the dots take the block's font and color and keep the space before them, compared with Chromium 162. Not seen on GoDeep yet |
| transition and animation events (sign-in views that slide) | 2026-12-23 18:54 | n/a | 2026-12-23 18:58 | On the Mac Google's 'Use another account' now finishes: undimmed within 3 s of the click, and typed letters show without a reload; it stuck three times of three before. Pages get transitionrun, transitionstart, transitionend, transitioncancel and the animation events when Chrome would send them, also under their webkit names, though Gomium still shows the end state at once. Left: a real sign-in, animationiteration, transitions of ::before and ::after, drawing the motion itself |
| transitions and animations drawn as they move | 2026-12-23 19:12 | n/a | 2026-12-23 19:28 | On the Mac a spinner turned and typing beside it took 57 ms to the screen (median of 20). top showed Gomium at 41 to 48% of a core for the spinner, 22% sliding, 31% width, 41% text colour. Shapes inside svg pictures move too: transform, opacity, fill, stroke, widths and dashes, from CSS or element.animate(). Only their picture is drawn again, into the layout as it is; one that takes over 25 ms to draw rests until the end, so it holds up no key. On this PC at 3456x2000 an svg spinner keeps it 2 to 5% busy and a key takes 9 to 14 ms beside it, 12 ms on a still page. Before that: ::before and ::after, element.animate() with getAnimations, animationiteration, linear(), text colors without a layout, prefers-reduced-motion with a setting. Left: SMIL (<animate>), transform-box, d and r from CSS, composite add, iterationStart, scroll timelines. |
| trusted events | 2026-12-24 09:58 | n/a |  | Events that the browser sends itself have isTrusted true: messages of frames, workers and ports, focus, submit, load, scroll, abort and the rest; click(), a script's events and those it sends again have false. Cloudflare's Turnstile listens to trusted messages only, so its box had no height; on a local page with Cloudflare's test keys it now appears and works. 32 kinds as in Chrome 159; host tests; not run on the Mac. Left: clicks by the keyboard and through a label are not compared yet. |
| values of CSS declarations as Chromium takes them | 2026-12-24 19:16 | n/a |  | Style sheets drop invalid declarations too, so a valid one before them counts; layers named only for another medium are not in the order. Checked with the sheets of 48 saved sites |
| variable fonts | 2026-12-24 15:24 |  |  | font-variation-settings, font-optical-sizing and font-stretch work on elements, in @font-face, in animations and in canvas text, compared line by line with Chromium 162 on a page with one web font of three axes (wght, wdth, opsz); widths differ by at most a tenth of a pixel. A later longhand or shorthand in element.style wins as in Chromium. Host tests only: ital and slnt axes written from Chromium's source without a font to try them, reading a longhand out of a shorthand still gives an empty string for some, lists of select elements don't follow the axes. |
| video in a whole window | 2026-12-24 01:35 |  |  | Plain backgrounds, pictures drawn as they are and pictures scaled are painted on several cores, and the log tells every 10 s of video how long each step of a frame took (trial image, M1 Pro: the page is painted whole about 4 times a second, 11 to 16 ms each). The painting on several cores hasn't run on the Mac yet. |
| view-source: addresses | 2026-12-24 08:09 | n/a |  | view-source:ADDRESS and Ctrl+U (Cmd+U) show a page's source as Chromium does: counted lines, its colours, links that open, Line wrap. No script runs in it, and it isn't kept in the history. Written after blink's HTMLViewSourceDocument and its style sheet; tested on Windows with a local site, not compared with a picture of Chrome, not yet on the Mac. |
| visits kept when a window closes | 2026-12-24 05:01 |  |  | Closing a window waits, 3 s at most, until its last visits and files are in godeep.db, so the program may end right after. Tested on Windows (120 runs of TestClosingStoresTheVisit); not on the Mac |
| webterm: pure-Go browser dev loop and JS console terminal | 2026-12-20 08:49 |  |  | Merged from Omarchy with pkg/web/content/interact.go, godeep.db CookieJar, and QuickJS EvalAny (dropped goja fallback); batch JSON/report/screenshot/eval and interactive REPL pass -race host tests, nofakes, and go vet; not yet run on Parallels or native Mac |
| wheel events as in Chromium 162 | 2026-12-24 12:37 | n/a |  | Pages hear of the mouse wheel and a trackpad, with the fields of Chromium 162's record on a local page. A script can keep the page from scrolling at the first of the turns that follow one another; listeners on the window, document, html and body are passive by default; mousewheel for old pages. The window only waits for a page that asked. Small tests pass on this PC; full suites not run yet, not seen on the Mac. Left: pinch as ctrl+wheel, right and middle button events. |
| where a visitor came from | 2026-12-24 05:32 |  |  | document.referrer and the Referer of links, forms, scripts, pop-ups, frames, redirects, Back and reload follow Chrome's default and Referrer-Policy, rel=noreferrer and referrerpolicy; the page's Referrer-Policy header counts on normal loads, and plain http sites get no Sec-Fetch headers. Tested with local sites on the PC (TestSecurityReferrer). Not run on the Mac yet; left: Origin of a POST under no-referrer should be null. |
| who may show a page in a frame | 2026-12-24 05:32 |  |  | Every Content-Security-Policy with frame-ancestors counts, not only the first; tested with local sites on the PC, with X-Frame-Options too (TestSecurityFraming). Not run on the Mac yet. |
| window during long scripts | 2026-12-23 13:52 |  |  | A page's timers, tasks and layout, and the scripts of clicks, keys and mouse moves, run on a goroutine of their own, so a long script no longer stops the window: the toolbar works, the last picture scrolls into a margin of half a window above and below, clicks and keys wait for the page. Longest frame while loading on the PC, before clicks and the margin: BBC 60 ms from 232, w3schools 82 from 251 (one run each); after them 68 to 76 and 74 to 92 (two runs each). Fixed bars move with the picture until the script ends. Not run on Parallels or the Mac yet |
| windows share one browser | 2026-12-24 12:17 | n/a |  | All windows of a mode on godeep's desktop share cookies, connections, the cache, service workers, shared workers, message ports, BroadcastChannel and indexedDB, as Chromium's do. Each window keeps its own goroutine: a script that doesn't end holds up its own window only, and the rest goes on when one is closed. A window with a debug log stays apart. Tested on hosts with two windows on a local TLS site; not run on Parallels nor on the Mac. Left: on PC and hosted Mac each window is its own process and shares only godeep.db. |

## `apps/gomium/gomiumgio`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| Error pages | 2026-12-24 17:33 | n/a |  | A page that can't be loaded shows Chromium's error page: heading, reason, advice, ERR_ or HTTP ERROR code, Reload and Details; a wrong certificate shows 'Your connection is not private' with Back to safety and Advanced. The tab has the site's name, and the site's own pages can't read the page. Texts from Chromium 162's source, pictures compared with it off screen on Windows. Tests: TestErrorPage (12 kinds), TestErrorPageButtons, TestErrorPageApart. Missing: going on to a site with a wrong certificate, network diagnostics, the offline game. Not looked at in a real window. |
| Escape reaches the page | 2026-12-23 19:57 |  | 2026-12-23 20:15 | On the Mac Escape closes a dialog, a popover and an open drop-down list; at 59b6a817 it closed neither of the first two, because the window took the key and dropped it. Scripts hear keydown first and can keep it |
| Search suggestions as Chromium asks for them | 2026-12-24 15:30 |  |  | The address bar asks the search engine for suggestions as Chromium 162 does: per key, before anything is typed, and with a page of results; the addresses are those recorded from Chromium. A chosen row is told in oq and gs_lcrp, and the engine's warm-up page is asked for once per tab. On in chromium162; off in gomium162 (preference.search.suggest_enabled, search.warmup). Tested against an engine of the test's own, not against Google. Left: the new tab page's own requests (/async), rows shown before anything is typed, and results loaded ahead. Joined with main at b17b5282. |
| address bar text as in Chrome | 2026-12-24 09:55 |  |  | https:// is hidden at rest however the page was opened: the bar took its own change of the address for typing, which kept the long form after a link in a new tab or a page given on the command line. A test opens pages by typed address, link, link in a new tab, command line, new tab page tile, Back, Forward and reload; Gomium restores no tabs at start, so that way isn't tested. The size is right on the Mac since fc40a4f2; the hidden https:// is not run there yet. |
| autofocus and focus() take the keyboard | 2026-12-23 21:27 | n/a |  | A page that opens gets the window's keyboard, and so does a field that a script focuses: letters reach Google's email field without a click. Before, only the ring and caret showed (seen on the Mac at 8a9dcf01). Someone who types in the address, find or DevTools keeps it. The window test starts without focus on the page now. Not tried on the Mac yet. |
| click highlight ends on time | 2026-12-23 20:18 |  |  | The highlight of a click runs by the frames' clock from the first frame that shows it. It mixed that with the wall clock, so TestQuietPageLetsTheWindowRest failed on a busy PC (26 of 96 runs; now 0 of 480). Not seen on the Mac. |
| shortcuts of the new tab page | 2026-12-24 10:33 |  | 2026-12-24 13:33 | Shortcuts are never replaced by the default ones when the list can't be read in time, as on a busy computer; the page says that the new one wasn't saved. Tests pass on the PC. Not run on Parallels or the Mac. Mac, b64bc650, 12-24 13:37: added, renamed, kept after closing and opening Gomium, removed. |
| tabs apart as Chromium's processes | 2026-12-24 16:59 | n/a |  | Each tab, or the tabs whose scripts know each other, has a renderer: its context, counted goroutines, and what a panic ends (docs/gomium/TabSeparation.md). A crash shows Aw, Snap! only there, a closed tab leaves no goroutine, and shared and service workers belong to no tab. Tested on Windows. Go can't contain fatal errors of its runtime or the end of all memory. Not tried natively or with the race detector. |
| typing in the address while a page loads | 2026-12-23 22:11 | n/a |  | What is typed in the address stays, with its caret, until Enter or Escape: a page that finished loading, moved on by itself or changed its address had replaced it (seen on the Mac at b291cc43). Escape brings the page's address back. A page that opens leaves the keyboard with whoever is in the address. Window test with a slow local server. Not tried on the Mac yet. |

## `apps/initd`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| concurrent boot autorun | 2026-12-09 21:11 |  |  | Autorun is chains run at the same time (report+selftest, bt, wifi auto); the desktop and console shell no longer wait for them, so sleep 5/selftest/Wi-Fi don't delay the desktop. Drivers were already started in parallel with explicit Needs. Host test TestAutorunChains (race x50); both kernels build. Not booted yet: needs make parallels BOOTARGS=godeep.native and a native boot to confirm the desktop comes up early and selftest still reaches log.txt. |
| startup services | 2026-12-10 04:13 |  |  | New table startup_services in godeep.db (migration 19; name, run, after, delay_ms, enabled, note), seeded wifi (wifi auto) then tailscale (after wifi). init's startd runs it in waves once every autorun chain has finished; wifi auto left NativeAutorun. Shell 'startup' shows the order. Host tests: TestStartServices (boot, then wifi, then tailscale; disabled skipped), StartupOrder loops/missing deps. Both kernels build. Not booted yet: needs make parallels BOOTARGS=godeep.native and a native boot. |

## `apps/keybind`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| browser shortcuts reach Gomium | 2026-12-24 20:50 | n/a |  | In the macos profile a browser in front gets every shortcut Chromium has on a Mac, 20 more than before (downloads, close window, find next, page source, settings, tab left and right). A saved profile gets them once as it is read. On the Mac (3775abb5) the desktop still took them; not yet seen working there |
| keybinding profiles in godeep.db for Omarchy and GoDeep desktop | 2026-12-14 10:40 |  |  | Changed Super+Q in macos browser scope to close_app (closes all windows of the focused browser class gracefully via Hyprland window.close instead of synthetic Ctrl+Shift+Q which Chrome on Wayland ignored). Reapplied live on Omarchy (reloaded cleanly, 0 configerrors), host race tests x50 and nofakes passed; not yet tested on Parallels or native Mac boot. |

## `apps/sh`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| AI agents claude, grok, antigravity (Omarchy-style) | 2026-12-09 18:36 |  | 2026-12-19 09:27 | Boot agy-1797690359 (commit 38b4f90): TestAgy PASS natively on M1 Pro over Wi-Fi + TLS with GEMINI_API_KEY (secrets) and gemini-flash-lite-latest: internet 243ms, clock synced 14:27Z, streaming reply OK in 727ms, multi-turn read_file /proc/version tool call in 1.217s; claude/grok native boots still separate |
| AI agents: run_shell time limit | 2026-12-23 12:44 | n/a |  | run_shell takes timeout_seconds (default 60, max 1800) and says when a command was stopped by the limit, also if it printed nothing. Drafted by Qwen (local), reviewed and fixed by Claude. Host tests pass and the Mac image builds; not run natively yet. |
| About System: software, hardware and the Mac's device tree | 2026-12-23 13:07 | n/a | 2026-12-23 13:36 | Opens at once: the software shows first, then the tree and live statuses, and the saved device records are read from godeep.db in the background, so a busy disk no longer holds up the window. A read over 1 s is written to the log. Darian saw the window on the Mac 2026-12-23, slow to open while (probably) a kernel was being copied to the same disk. This fix: host tests and a Mac image build only; needs a native boot. Records are read once, when the window opens. |
| Appearance settings pane and command | 2026-12-19 21:21 |  | 2026-12-21 07:33 | Confirmed natively on M1 Pro (192.168.4.200, 3511f410): appearance builtin reports live theme/accent/wallpaper/corners/border/gaps/shadow/bar/density state from godeep.db |
| F5 speech-to-text dictation (dictate + Gemini API + aop.Mic) | 2026-12-21 07:43 |  |  | Implemented pure-Go 16kHz mono WAV encoder + Gemini generateContent speech-to-text transcription over cap.Net in apps/sh/dictate.go, dictate [SECONDS]/--file builtin, and MacBook F5 key toggle (press to record from aop.Mic, press again to transcribe + copy to clipboard); 5x host tests, nofakes, go vet, and applem1 build pass; pending native Mac mic + API key test |
| Files window | 2026-12-16 20:45 |  | 2026-12-16 23:47 | Boot 30: lists, moves a file by dragging it onto a folder, Cmd+Delete; pictures looked at. Fixed after it: a press right after a drag counted as a double click |
| GoDeep Ocean default wallpaper and Appearance wallpaper asset picker | 2026-12-22 14:16 |  | 2026-12-22 14:19 | Confirmed natively on M1 Pro (192.168.4.200, b:72397abf): GoDeep Ocean (godeep_wallpaper_ocean.webp) renders full-bleed through DCP on boot, appearance wallpaper ls reports built-in + godeep.db wallpapers, Settings -> Appearance keeps live state across polls with thumbnail cards and inline VFS asset/image importer, and Files supports Set as Wallpaper |
| POSIX shell polish (mkdir -p, which/type, grep -E/-i/-n/-v/-c/-l/-q) | 2026-12-20 22:55 |  |  | Added mkdir -p/--parents/-v (apps/sh/fscmds.go), which [-a] and type [-a][-t] builtins (apps/sh/which.go), and POSIX grep flags (-E/-F/-i/-n/-v/-c/-l/-q/-h/-H/-e + VFS file args + exit status 1 on no-match in apps/coreutils/text.go); 5x host tests, nofakes, go vet, and applem1 build pass |
| Settings panes open without waiting | 2026-12-17 18:01 |  | 2026-12-17 17:57 | A pane's values took 2.07 s before Wi-Fi joined (waiting for the network stack); now 72 ms, the Network pane says 'the network is still starting' (picture looked at). |
| Settings window | 2026-12-17 04:37 |  | 2026-12-17 05:22 | Panes are empty for seconds: their values took 2.97 s on the Mac (12-17 10:30), not the battery's, which take 1 ms. Every choice opened godeep.db again and fs/fat walked its whole cluster chain for each page. Now one read for all, and fs/fat remembers; neither has run on the Mac yet |
| Wi-Fi and Bluetooth menus | 2026-12-17 04:37 |  |  | What the menu's clicks do is tested (join, off and on, TestWiFi and TestBluetooth); clicking the menus themselves needs a person. |
| YouTube hardware video playback (youtube/yt + Gomium hook) | 2026-12-20 21:34 |  | 2026-12-20 21:38 | On the M1 Pro with 93dbe1f4 a click on a YouTube result opens the hardware player again, before the page sees the click (YouTube's script had canceled it and shown an offline page), and w3schools' plain video plays too: it is downloaded under Gomium's name, and a failure is a notification |
| YouTube player controls | 2026-12-17 09:21 |  |  | Fixed fullscreen volume/mute OSD reveal & 3s auto-hide in apps/sh/filmui.go: F10/F11/F12 volume and mute state updates now reveal the player controls bar immediately in fullscreen and auto-hide after controlsStay (3s), with TestFilmControlsVolumeOSDAutoHide 5x passing |
| audio shots | 2026-12-17 10:28 | n/a | 2026-12-17 10:30 | TestSound on the Mac: left 54 dB and right 56 dB over the room, six tones from 250 Hz to 8 kHz at 26 to 71 dB, a voice and music; 8 shots in audio_shots, their spectrograms looked at. A person hasn't listened to them; audioshot play not tried |
| camera: record video and sound | 2026-12-17 09:21 |  | 2026-12-17 09:31 | TestRecord passes (12-17 10:30): 5 s, 150 pictures, tone 47 dB over the room, played back with none left out, seek. 41.7 Mbit/s at QP 33 (128 at QP 24), mostly the sensor's noise; QP 36 not run on the Mac yet |
| curl -w times | 2026-12-23 13:14 | n/a |  | A step that happened shows at least 1 µs in curl -w; a local connection took less than one step of Windows' clock and showed as 0, which means the step didn't happen (TestCurl failed 39 of 60 runs that way). 440 runs pass on the PC. Not run natively yet. |
| desktop app menu | 2026-12-10 05:45 |  |  | Replaced by the modes' menus (docs/os/Modes.md): the System Panel, quit screen and hybrid key list are gone |
| desktop starts empty | 2026-12-10 11:55 |  |  | desktop defaults to -n 0 -a 0 and NativeDesktop no longer opens the Gio demo: nothing (terminal, notes/top/lsdev/dmesg, demo) is loaded ahead of time; pdlook opens the terminals a scenario wants in an already-running desktop. Host tests pass, kernel builds; not yet seen on Parallels or the Mac (needs make parallels / make native). |
| git merge and pull merge three ways | 2026-12-23 12:24 | n/a |  | Shell git merges diverged branches: text, SQLite databases row by row, conflicts left in the files with --abort and commit to end them. On the PC it remade this repository's merge commits: 47 of 49 like the installed git (databases compared by rows), the other two are renames, which it does not follow. It no longer moves the branch when a pull finds uncommitted changes. Not tested in godeep: needs a native boot |
| git on the host |  |  |  | Shell git resolved symlinks before working out its directory in the repo: under macOS /var -> /private/var it made ../../ paths and git add failed. TestGitRoundTrip passes 20x under -race; make test is green on macOS. |
| git over HTTPS: gh auth token in godeep.db (dev.git) | 2026-12-09 18:43 |  | 2026-12-21 07:34 | Confirmed natively on M1 Pro (192.168.4.200, 3511f410, up 8h28m): git clone https://github.com/octocat/Hello-World.git /ram/hwtest enumerated 13 objects, checked out README, and git log -n 1 returned 7fd1a60 |
| godev progress in the shell | 2026-12-23 13:29 | n/a |  | godev progress set, ls, message, commit and md work in a checkout on a volume, with the shell's git (internal/progress, shared with cmd/godev). Tested on a host directory; not run on the Mac yet |
| look key lets every key go | 2026-12-24 11:20 | n/a | 2026-12-24 13:33 | look key sends what a keyboard sends: modifiers down one by one, the key, then all up again. Super stayed down after look key super+l, so the next click opened its link in a new tab (seen on the Mac 2026-12-24 11:15). Host tests of the event order, run 50 times. Not run on the Mac yet. Mac, b64bc650, 12-24: super+t, super+[ and super+q, then plain clicks and letters: no key stayed down. |
| macOS-style top menu bar tray with commit ID | 2026-12-22 10:18 |  |  | Removed memory usage pill and Bluetooth device name from bar; reordered pills to macOS order (CPU, commit, Bluetooth, Volume, Wi-Fi, Battery with pct before icon) so commit stays visible past the notch; verified 50x with TestFormatTray/TestIconLabels/TestTrayMenus |
| media player | 2026-12-15 05:48 |  | 2026-12-21 07:33 | Confirmed natively on M1 Pro (192.168.4.200, 3511f410): player vol 55, mute/unmute, quiet (Do Not Disturb), and YouTube 60fps video transport all verified live on hardware Speakers + AVD |
| microphone settings, meter, recording | 2026-12-17 04:59 | n/a | 2026-12-17 05:29 | TestSettings: muted is exact silence, level 400% is four times the room's noise. How a recording sounds needs a person. |
| narrator | 2026-12-16 20:45 |  |  | Boot 29: Cmd+F5 and speak play on the speakers without error; a person has to hear whether it can be understood |
| notifications | 2026-12-16 20:45 |  | 2026-12-16 23:40 | Boot 29: posted, shown, kept in godeep.db; picture looked at. Clicking one isn't tested |
| on-demand demo and screenrecord, quiet default boot | 2026-12-21 15:43 |  | 2026-12-21 15:45 | Confirmed native on M1 Pro (slot-a, 656e13a4): 0 selftest lines on default boot, youtube_boot disabled, and live screenrecord captured 1664x1080 30-frame 2s H.264 MP4 (275K) via Apple ave0 |
| one app everywhere | 2026-12-09 21:13 |  |  | Skill one-app (.claude/skills, .agents/skills; CLAUDE/GROK/GEMINI rules): same app names on every target, no hosted apps, all logic and state in godeep.db, native UIs only render and send input. Removed UI-kept state: Mac/iOS UserDefaults+@AppStorage (SQL db/query/tab, files path, sidebar, run/shell history; now in-memory AppModel/@State), Windows shell_history.txt. build now registered on bare metal too (says it needs a host go). Swift and C# not compiled here (no swift/.NET SDK on Omarchy): needs make macui and a Windows build. Open: Focus hosts/firewall apply logic in mac-app and windows-app (HostsAdmin, FocusFirewall, HostsFile, focus.applied stamps). |
| pprof trace and mem's GC lines | 2026-12-24 03:26 |  |  | pprof trace SECONDS writes the runtime's execution trace (go tool trace), which shows what every goroutine waits for; mem also tells when the next collection comes, how much free memory the heap keeps and how long collections stopped everything. Not run on the Mac yet. |
| save screenshots to /Volumes/GODEEPDATA/Screenshots with shutter blink and full path toast | 2026-12-21 19:09 |  |  | Screenshots now auto-save as PNG files directly in /Volumes/GODEEPDATA/Screenshots (persistent SSD, never ram:), blink the screen briefly on capture, show the exact full path in the notification toast and Screenshots viewer header; verified 3x with TestShotsWindow |
| screen off when idle, lid, battery sleep | 2026-12-17 04:59 |  | 2026-12-17 05:29 | Confirmed natively on M1 Pro (b39133b8): closing the lid turned the screen dark (Dim 100, 15:39:01), opening it 24 s later lit it (Dim 0) and the Mac stayed up; battery sleep and waking by a key work too. SMC sent 72030100 and 72030001. Touch ID tap not tried yet. |
| screenshots | 2026-12-16 20:45 |  | 2026-12-16 23:40 | Boot 29: Shift+Cmd+3 whole screen and Shift+Cmd+4 region, kept as PNG in godeep.db. Window pick not tested |
| scroll direction setting | 2026-12-22 17:27 |  |  | Runs natively on M1 Pro (8e4368d0): mouse shows standard after the upgrade, and mouse direction natural and back are saved. Which way the page moves under a real wheel or two fingers, and the Settings row, need a person at the Mac. |
| search apps and files | 2026-12-16 20:45 |  | 2026-12-16 23:40 | Boot 29: Cmd+Space, typing finds an app; picture looked at; 12,731 names of GODEEPDATA indexed. A file hit in the window not seen yet |
| secrets (API keys) | 2026-12-10 07:49 |  |  | PRIVATE_DIR (default ../godeep-private) wired into make secrets / make native: loads secrets.env (newer-wins) and ai/{claude.credentials.json,grok.auth.json,antigravity.oauth_creds.json} (freshest expiry wins) into host godeep.db, GODEEPDATA godeep.db, and gitignored apps/sh/secrets/{secrets,ai_auth}.json (scrubbed by make toolchain). apps/sh seeds ai_auth.json on first use and supports Grok OIDC auth; pkg/settings grok_auth view redacts oauth. Verified: 50x -race on cmd/godev, apps/sh, pkg/settings; full make native built and installed to Mac latest slot with claude/grok/antigravity auth synced. Not tested on a live native boot yet; needs reboot into godeep and real API keys in godeep-private/secrets.env for long-lived CLI use. |
| self-tests for Wi-Fi, Bluetooth and settings | 2026-12-17 05:22 | n/a | 2026-12-17 05:29 | TestDesktop and TestSettings pass in one boot (2026-12-17 05:40); TestWiFi and TestBluetooth in the one before. |
| shell cd and globs on Windows | 2026-12-23 12:52 | n/a | n/a | cd into a subfolder and patterns such as /Volumes/* work in GoDeep's shell on Windows: the vendored mvdan-sh resolves paths with slashes on every host. The build tool now closes GODEEPDATA after reading its godeep.db, and tests outdated by the smaller title font and the web_history schema are corrected. All of apps/sh, cmd/godev and pkg/settings pass on the Windows PC; the Mac image builds. |
| show commit ID and boot slot in top menu bar | 2026-12-21 19:06 |  |  | Passed kernel.Commit through sh.Env into the desktop top bar as a compact commit pill (e.g. a:49fda93) with click-through commit/slot details; verified 3x with TestTray |
| ssh knows servers again | 2026-12-24 10:33 | n/a |  | ssh remembers a server's key in godeep.db on first use and shows its fingerprint, refuses a changed or revoked one, and reads the user's own .ssh/known_hosts; ssh -R HOST forgets. git over ssh already checked through go-git. Tested against a real SSH server in the test; not run on the Mac. |
| terminal typing | 2026-12-23 19:32 |  | 2026-12-23 19:47 | On the Mac a key reaches the screen in 70 ms alone and 54 ms with a video playing (medians of 30, over the network, whose pictures come every 25 to 31 ms). A key draws its row once instead of twice, and typing no longer waits for the compositor's frame. A key takes 0.2 ms from the terminal's input to its pixels at 3456x2160 on the PC, plus 0.6 ms to compose a whole window. Not timed on the Mac. |
| terminal wheel scrollback | 2026-12-09 20:30 |  |  | Fixed jitter: the wheel's own Invalidate fired Changed, which the desktop treated as new output and snapped back to the live screen, so each scroll drew and then jumped back. Now only Writes (vt.Term.Writes) return to live; table stripes follow the data rows, not the screen (they flipped every 3-line tick). vt test 50x race; both kernels build. Not yet seen on screen: needs make native or make parallels. |
| time zone and calendar | 2026-12-17 04:45 |  | 2026-12-23 01:28 | Every IANA zone with summer time, week start, clock formats; replaces the fixed EST. Web pages use the chosen zone too: on the M1 Pro with 940487b0 Date, Intl and Temporal say America/New_York (they said UTC). Changing the zone was not tried there |
| trash with restore | 2026-12-16 20:45 |  | 2026-12-16 23:47 | TestDesktop passes again; its trash step waits for the entry now. Before that, native since 2026-12-16 23:47. |
| unzip | 2026-12-23 12:35 | n/a |  | Shell unzip [-l] [-o] FILE.zip [-d DIR]: refuses the whole archive before writing if an entry is unsafe (.., absolute, backslash, colon, symlink) or a file exists without -o; a file that fails its checksum is removed. First drafts by Qwen (qwen3:8b, local), reviewed and fixed by Claude. Host tests on real zips pass 50 times (no race detector: this PC has no gcc); the Mac image builds; not run natively yet. |
| video playback | 2026-12-16 16:02 |  | 2026-12-16 16:17 | Boot 13, TestVideo: 239 of 240 pictures of a 1080p60 H.264 film shown in a desktop window, 0.03 ms late on average, paced by the sound; seeking works. H.265 and VP9 in MP4 and MOV use the same path; ProRes is decoded in Go on every target and not tried on a screen. No person has watched it. No WebM. |
| volume and brightness keys answer | 2026-12-24 21:21 | n/a |  | A volume, mute or brightness key shows a picture, a bar and the number near the bottom of the screen for 1.5 s, also above a window in full screen, without taking the focus. A new volume is heard as a short tap, and a held key goes on. Tests of the drawing and the tap pass on the PC. Not yet seen or heard on the Mac. The play, back and forward keys still go to the Player only, not to a video in Gomium |
| volume keys unmute speaker icon | 2026-12-21 16:57 |  |  | Fixed volup/voldown in apps/sh/player.go to clear d.muted when volume > 0 (matching macOS and vol:+N slider behavior) so pressing F11/F12 or tray Louder/Quieter unmutes and updates the speaker icon immediately; verified 3x with TestDeckVolKeysUnmute |
| wifi auto address | 2026-12-14 20:44 |  |  | wifi auto ignores the address it already had. The 2026-12-14 banner printed 169.254.15.15/16, the USB gadget link-local, as the Wi-Fi address. It now waits for a prefix the stack did not already have, and otherwise says it is waiting for DHCP. Host test TestFreshAddr passes (-race x20). Not booted. The stack still stays on the first NIC, so no lease is requested on wlan0 while the gadget holds the link. |
| wifi auto early boot connect (no selftest delay, no re-join) | 2026-12-21 10:05 |  |  | Added wifi auto as a concurrent NativeAutorun chain in kernel/autorun.go so Wi-Fi joins immediately when wlan0 finishes firmware boot (~1.4s) instead of waiting ~13s for sleep 5 + selftest; updated wifiAuto in apps/sh/wificmd.go to wait up to 10s for GODEEPDATA/wlan0 and skip re-scanning/re-joining if already associated with a saved SSID; 3x initd/sh tests, nofakes, go vet, and applem1 image build pass |
| windows from a desktop terminal | 2026-12-24 00:03 |  | 2026-12-24 00:42 | sqliter, open FILE.db, edit, doc and about typed in a desktop terminal open their windows again instead of printing text, and a Files window started with files can open files. Host test through the shell. Mac, 93a205cd: sqliter FILE, open FILE.db and gomium --gui FILE.db typed in a terminal open Sqliter's window, and a file opens from a Files window started with files. |

## `apps/sqliter`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| GoTable's place | 2026-12-24 02:46 |  |  | GoTable (apps/gotable, cmd/gotable) is gone; gotable opens Sqliter, on a host and in the shell. What GoTable could and Sqliter can't: keep more than 10,000 rows of a statement's result, keep a transaction or temporary table from one run to the next, open a file that doesn't end in .db, .sqlite or .sqlite3. Not seen on the Mac. |
| SQL, filter and editing | 2026-12-24 01:16 |  |  | The filter's caret stays where it is after Enter. A click on a cell shows its whole text under the table, and a name that isn't there can be made a new database. Filter, whole cell and SQL seen on the Mac (92d9dd11), the caret not yet. GoTable is still there. |
| SQLite tables in a window | 2026-12-23 23:04 |  | 2026-12-23 23:36 | Sqliter: the Banquet addresses and table view that were in Gomium, as an app with its own window, menu entry and shell command; Files, open, browse and gomium FILE.db lead there. Window test with a real input router (TestWindow). Not run in the desktop on Parallels; no race detector on this PC. GoTable's SQL box and filter are still to be folded in. Mac, 6e2afb83: .db and .sqlite opened from the desktop's Files; next page, sorting both ways and switching tables worked (0.7 to 2.4 ms); in the launcher. 93a205cd: it also opens from a terminal and from a Files window started with files. |

## `apps/sshd`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| killed session reports it | 2026-12-23 19:32 | n/a |  | A killed session sends exit-signal KILL instead of status 0, which made TestKillSshd fail now and then. 5,600 runs under load pass; the old code failed 1 of 1,200. |
| live SSH session window mirrored on GoDeep desktop | 2026-12-20 19:47 |  | 2026-12-20 20:19 | Confirmed natively on M1 Pro (192.168.4.39, 56c92544): SSH login via bin/ssh/id_ed25519 spawned live ssh1 mirror terminal under PID 82 desktop (GoBoot stage1=goboot-da5a9fe stage2=goboot-5e83389) |

## `apps/wasm`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| wasi | 2026-12-15 15:30 |  |  | Stage page draws the orbit raytracer from wasm_app in the Windows app (frame 157, 320x180). Host compiler; the interpreter is too slow for this scene. Not booted on Parallels or the Mac. |

## `board/applem1`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| CPU profile and top count short work | 2026-12-23 20:20 | n/a | 2026-12-23 21:02 | Mac, 8a9dcf01: with a spinner page top shows 2.5 to 2.8 of 10 cores busy and the 5 s profile has 12.5 s of samples, 79% under gioapp's painter; a still page 0.1 cores. selftest TestAIC passes. |
| EL2 VHE host mode (godeep.el2, HCR_EL2.E2H=1 TGE=1) | 2026-12-21 09:31 |  | 2026-12-21 09:34 | Made EL2 VHE host mode (HCR_EL2.E2H=1, TGE=1) the default on board/applem1 (with godeep.el1 opt-out fallback); 3x board/applem1 tests, nofakes, and go vet pass; running zero-bootargs hwloop remote TestSMP,TestAIC,TestMemBW,TestGoBuild on M1 Pro |
| Go heap over 4 GB | 2026-12-22 20:56 |  | 2026-12-23 12:50 | On by default: the heap gets all RAM the boot loader reports as usable and nothing has reserved, computed from the device tree at each boot, in up to 9 ranges that the runtime's sbrk moves through. da9175f7 on the Mac: 13.7 GB in 5 ranges, booted on the first try; engine checks and BBC News pass, and build image took 5052 MB from the system, so the second range is used. Firmware, display and boot areas keep 0.6 GB, GoBoot's own region 0.8 GB, the DMA and code regions 0.75 GB. godeep.heap4g keeps the old 4 GB. The last ranges have not been filled yet. |
| restart once after the panel firmware's crash | 2026-12-24 01:05 |  | 2026-12-24 03:14 | The kernel restarts the Mac by itself, once, when dcp0 leaves the crash report mprintf_pcc2d_ltm.c:370: only within 25 s, with a note in godeep.db that reads back, nobody typing, clicking or connected, and only if the next start is this same build (a build tried once asks for its try again). A good start clears the note; godeep.noselfrestart turns it off; the probe lines log the counter. Decision, note and build check tested on the PC; the restart itself is not tested on the Mac: needs a bad start (about 1 in 20).  Mac, e1f5200a, 2026-12-24 03:13: the display firmware crashed at a restart, godeep restarted once by itself and came up at 3456x2234 with the reason in the log; three normal starts had no restart: line. |
| whole machine stalls and resumes | 2026-12-23 06:24 |  |  | Cause found and fixed in the Go fork: when a P was taken for an M that couldn't be had (newm with every core's M in use), it went back on the idle list without its part in a safe-point round or a stop of the world that had begun meanwhile, so a garbage collection waited until some core happened to take that P. Seen on 61fd06c3 on 2026-12-24 for 710 s (the hang monitor named an idle P with no M), and it fits 02:38 to 05:26 on 2026-12-23. runtime.pidlereturn does the P's part first; TestReturnIdleP forces both cases on the PC, and hangs without the fix. No other place in the fork puts a P back. Needs: long runs on the Mac without a HANG line. Mac, 61fd06c3 (without the fix), 2026-12-24 02:10: froze at 46 s and resumed after 710 s when ssh connected; the log names an idle P without an M. e1f5200a has the fix: no HANG line so far. |

## `board/applem1/smp`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| 10 of 10 cores | 2026-11-27 11:37 | n/a | 2026-12-04 21:44 | smp: stable, TestSMP/TestSMPStress pass. Default on since 12-05. 12-09 18:34 boot ran 98 min; once (at 2850 s) stop-the-world took 2254 ms (HANG warning) - investigate. |

## `board/hosted`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| linux terminal | 2026-12-10 06:09 | n/a | n/a | A real Linux terminal is raw on input and still cooks newlines. Tab, arrows and ^C reach the line editor; OPOST\|ONLCR stay on so a plain newline does not stair-step; the window title is saved and restored; SIGWINCH updates the tty size. Pty test on this machine (go test -race -count=50); a pipe stays cooked. The tray daemon's stdin is /dev/null, so it does not take the terminal. |

## `board/speakers`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| sound on Windows | 2026-12-24 13:38 | n/a | n/a | A Windows call that fails leaves the page playing without sound, and the log says which call and its code. The calls to Windows have not run yet, not tested against a real sound device; needs a window that Darian opens. Host tests of converting samples and of the clock's arithmetic |

## `cmd/goboot`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| boot: ADT mapping check | 2026-12-11 22:49 | n/a | 2026-12-11 22:58 | Boot of d299b55 on 2026-12-11 22:58 (photo IMG_2464): the MMU refuses the ADT at 0x10005078000 with PAR 0x903 (address size fault, level 1); fix 1 (clean tables, TLBI ALLE2) still faults, fix 2 (no 1 GB blocks, pgtable SplitMemoryGB) works (PAR 0x4400010005078b00), and boot then reads boot_args and the ADT. Left: make fix 2 the default and drop the probe. |
| embedded kernel over 64 MB | 2026-12-23 19:58 | n/a |  | GoBoot read only 64 MB of the payloads in boot.bin, and godeep's Image is 76.8 MB packed: now up to 256 MB. Builds; not booted. |

## `cmd/godev`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| Embed 8-char commit hash in kernel.Commit | 2026-12-22 13:43 |  |  | Updated gitShortCommit in cmd/godev/build.go from 7 to 8 chars so GoDeep top bar commit ID matches git log --oneline character-for-character; verified by nofakes, go vet, and applem1 deploy |
| Remove stale modernc.org/libquickjs bare-metal overlay | 2026-12-22 12:19 |  |  | Removed modernc.org/libquickjs overlay from cmd/godev/build.go after deleting QuickJS in favor of Pure-Go V8; verified by applem1 bare-metal image build |
| check-signin | 2026-12-24 05:59 |  |  | One command before an install: the sign-in and web security tests of Gomium against local sites, in five parts side by side, about 40 s on the PC; the cookie test waits for each page now, 15 rounds passed. docs/Testing.md lists what they cover and the known differences from Chrome. |
| godeep-native and install slots | 2026-12-15 15:38 | n/a | n/a | make godeep-native prints and runs the exact GOOS=godeep applem1 go build → godeep-applem1.img (verified with NOFW=1). make deploy (renamed from install; no alias) sends via goboot push (ADDR) or local BOOTGODEEP Image.gz copy; slot modes dry-run unless CONFIRM=1/DRY=0. Net push end-to-end needs PR 11 Wi-Fi on the Mac; local copy needs mounted slots on the M1. |
| hwloop: unattended native tests |  |  |  | The loop remembers the directory its Claude session was started in and reopens it from there. |
| kernel commit in a worktree | 2026-12-23 07:28 |  | 2026-12-23 07:31 | Mac bar shows 493fd22e after the worktree build. godev reads a worktree .git file, so the kernel gets the 8-character commit instead of dev. |
| livecmp: Win11 Chromium vs live GoDeep Gomium comparison with synced state | 2026-12-22 11:42 |  | 2026-12-23 14:07 | Run with --no-sync against the Mac: a saved YouTube page went from 18.68% of pixels unlike Chrome (4e43b001) to 7.01% (63442bcc), page area only at 1728x993; livecmp itself compares the whole screen, so its own pictures differ in size and it gives no number. Added godev livecmp URL tool (tools/webref/livecmp.go, cmd/godev/livecmp.go) that captures Win11 Chromium via CDP, extracts cookies, localStorage, IndexedDB stores/records, and HTTP cache entries, syncs them into live godeep.db over GoOutside, launches Gomium fullscreen on the Mac, captures the live framebuffer, and outputs sidebyside.png/chrome.png/godeep.png/diff.png/state.json/report.json; verified end-to-end on facebook.com (identical QR code ZMO-BCC-FWKF on both Win11 Chromium and live Apple Silicon Gomium) |
| livenet: Win11 Chromium vs live GoDeep Gomium Network I/O comparison with synced state | 2026-12-22 11:59 |  |  | Added godev livenet URL (tools/webref/livenet.go, cmd/godev/livenet.go) mirroring livecmp: captures Win11 Chromium CDP Network.* waterfall + cookies/localStorage/IDB/HTTP cache, syncs state to live godeep.db over GoOutside, runs webterm --json on the live Mac, diffs matched/missing/extra URLs, status/Referer/Origin/bytes/latency divergences, and writes report.md/report.json/chrome_net.json/godeep_net.json/state.json. Also fixed livecmp to close existing Gomium and quote URLs. Verified 50x unit tests, go vet, nofakes, and live end-to-end on github.com/golang/go (Chromium 137 reqs vs Gomium 90 reqs, 83 matched, 52 missing, 32 divergences). |
| make goboot | 2026-12-15 07:07 | n/a |  | make boot is removed. make goboot builds bin/goboot/goboot.bin and the Mac kernel image and stops. make goboot install writes that image into the latest slot and reboots only when REBOOT=1. Host test TestGobootCommand passed 50x -race. The image was not built or installed. |
| make toolchain (GOROOT and godeep source on GODEEPDATA) | 2026-12-10 10:14 |  |  | toolchain-push ADDR=HOST:5640 writes the source archive and sends it to GODEEPDATA:/go/src.zip over GoOutside. Not run against the Mac yet |
| multi-agent fleet dashboard (Mac + Win11) | 2026-12-20 16:25 |  |  | A busy peer is no longer reported offline: 3 s to connect, 20 s to answer (was 3 s for both), and the page waits for one refresh before the next. With ten copies of the fleet test at once on the Windows PC, 0 of 10 passed before and 10 of 10 pass now. Client drafted by Qwen (local), reviewed by Claude. Earlier: Added live Antigravity/Claude session activity detection... |
| multi-agent resource leases | 2026-12-20 09:46 |  |  | Added Windows LockFileEx lease_windows.go and wired applem1/parallels leases into hwloop, parallels, and check-parallels; 5x Windows tests, nofakes, go vet, and applem1 kernel build pass on Win11; live Mac/Parallels contention not run yet |
| native app targets | 2026-12-10 06:24 |  |  | make launch linux\|macos\|win11 runs air (go tool air, a tool in go.mod) with .air.OS.toml: each build runs make OS then make stop OS (stops this user's godeep --tray and older windows), air starts the new window, ^C stops both. HOT=0 and make OS-run do it once. Every hot target (hot, hot-gomium, hot-hosted, gooutside-hot, logrecv-hot, win11-hot) is air now; godev's own hotLoop is deleted. Seen on Omarchy: launch linux reloaded only the window on a QML change, godeep and the window on a Go change, cleaned up on ^C; logrecv-hot ran under air. macos and win11 not run: no Swift or .NET here. |
| progress commit titles only new rows | 2026-12-23 13:05 | n/a | n/a | progress message and commit leave out rows that are already in git. Rows committed with plain git commit stay marked pending in the database (11 of the last 60 commits that changed it), and merges carried them into other threads' commit titles. Tested on a real git merge; the message of 8888b2d0, replayed, names its own row. |
| progress table (docs/progress.db) | 2026-12-09 05:00 | n/a | n/a | Replaces the frozen TargetMyMacProgress.log: set, ls, md, message, commit; seeded with 78 rows from NativeMac.md, GUIProgress.md and git history. Commit tested in a scratch repo. |
| sync-cookies CDP browser cookie sync to godeep.db | 2026-12-21 22:54 |  |  | Added godev sync-cookies (--target 192.168.4.200:5640 / --db / --auto-wait) pulling authenticated cookies via CDP Network.getAllCookies into Gomium web_cookies table without logging values; verified by go test -count=3 and nofakes |
| target names | 2026-12-15 07:41 | n/a | n/a | Canonical make targets are object-action and the old names stay as aliases. make check lists the check-* targets; check-parallels is the VM suite. godev help prints groups (build, Mac boot, Parallels, apps, watch, check, data) and says VAR=0 turns a flag off. Host test TestTargetNames passed 50x -race. Not run on Parallels or the Mac; the image was not built or installed. |
| unattended native test loop (hwloop) | 2026-12-15 16:48 | n/a | 2026-12-15 17:19 | Confirmed unattended Antigravity (agy) loop end-to-end on 2026-12-19 09:28 (boot agy-1797690359, TestAgy PASS): godeep-hwloop.service graded log.txt and resumed agy --mode auto --resume ID -i PROMPT automatically after reboot back into Omarchy |

## `cmd/gomium`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| a window of its own on a host | 2026-12-24 10:40 | n/a | n/a | gomium [URL] opens a window without the desktop. Used for a real session on Windows 11; not tried on macOS or Linux. |

## `drivers/apple/acio`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| Thunderbolt/USB4 routers | 2026-11-29 22:44 | n/a |  | Binds acio0..2; powers nothing without a USB4/TB cable. |

## `drivers/apple/admac`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| audio DMA | 2026-11-29 22:01 | n/a | 2026-12-15 05:29 | The heard Far.mp3 play submitted 6987 buffers and got 6987 DMA reports on tx1a channel 4. console.txt from the 2026-12-15 05:24 boot. |

## `drivers/apple/agx`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| AGX 3D capability graph & WebGL showcase demo | 2026-12-14 12:43 | n/a |  | Fixed all 0.7 FPS + 1980s-graphics causes from 2026-12-14 14:17 native capture (IMG_2489.MOV): rendered into cached write-back Go RAM at HiDPI 1728x1117 with 64-bit 2x Retina blit (3.68ms render + 4.57ms 3456x2234 blit = 8.25ms on M1 Pro CPU, ~150x faster than uncached DMA blit); upgraded to outward-wound 3456-tri per-pixel Phong+Fresnel iridescent torus knot, Xiaolin Wu AA lines, additive glow particles, radial backdrop, and notch-safe HUD; eliminated 224 KiB/frame AGX SubmitCompute DMA leak via cached shader binaries + reusable VM/ComputeQueue scratch buffers; 50x -race, vet, nofakes, and GOOS=godeep arm64 build pass; fixes not yet run on real Mac (needs next native boot) |
| Stage 5 3D tiler/vertex/fragment render pipeline (agx test3d) | 2026-12-21 07:51 |  |  | Implemented G13 v13_5 TA/3D microsequences (microseq_3d.go), TVB/Buffer Manager, tiling geometry, Mesa cmdbuf.xml-verified Scissor/DepthBias/PPP/VDM/PBE BGRA8888/USC EOT encoders (render3d.go), lazy RenderQueue, Clear3D, and opt-in agx test3d subcommand; 5x agx tests, nofakes, go vet, and applem1 image build pass; live M1 Pro agx test3d pending explicit run |
| UAT handoff, InitData, RTKit up | 2026-11-27 18:04 | n/a | 2026-12-07 20:24 | Ran about 54 s with no fault. On by default (godeep.noagx). |
| firmware init, first compute job | 2026-11-27 18:04 | n/a | 2026-12-14 12:09 | Confirmed native on M1 Pro via GoBoot (screens/IMG_2487.MOV): agx test -> PASS: nop 1.482ms (stamp 0x300), seq32 256 words verified 1.332ms (stamp 0x400, gpu dt 0 ticks); Stage 5 tiler/3D render next |

## `drivers/apple/aic`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| IRQ/FIQ exceptions, WFI idle | 2026-11-26 16:28 | n/a | 2026-12-15 19:45 | TestAIC passed: exceptions on 10 of 10 cores, every core sleeps in WFI, 1 ms sleeps 4.5 µs late (median). Core 0's stuck SError came from a read of the NVMe mailbox at 0x38f408114 before interrupts go on; it is cleared now, the reader is not found yet. |
| interrupt events (polled every 1 ms) | 2026-11-26 16:28 | n/a | 2026-11-26 |  |

## `drivers/apple/ane`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| Neural Engine | 2026-11-29 22:52 | n/a |  | The invented task queue at engine offset 0 is gone. Bring-up follows Aurora ane_tm_enable: after the FDT power domains read ACTIVE, the first engine access is TM_TQ_EN at +0x2000c (OR bit 12 onto the readback and keep every other bit, including bit 13), then the eight queue priorities and IRQ enables 0x4000000 and 0x6, then TM_STATUS and TM_ERROR1..3 are logged. The SET block at 0x28e08c000 is not mapped (that address is verified on the M1 Max; a non-decoding read hard-resets). No task is submitted. Host test TestEnableWrites passes (-race x50). Not tested against this M1 Pro; needs a native boot. |

## `drivers/apple/ans`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| SSD (ANS2) RTKit and NVMe queues | 2026-11-26 16:28 | n/a | 2026-12-05 12:37 | APPLE SSD AP0512R, 103 reads, 320 writes, 17 flushes. |
| faster reads and writes | 2026-12-23 13:40 | n/a |  | On hold until Gomium has Chromium parity: written, not on main, not tested on the real SSD. Baseline on 4ea7f036: 64 MB written at 5 MB/s, read at 95 MB/s. What the trial has to prove: docs/mac/DiskSpeed.md |

## `drivers/apple/aop`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| accelerometer, gyroscope | 2026-12-15 19:31 | n/a | 2026-12-15 19:45 | TestAOP passed: 50 reports a second each, 9.76 m/s² lying still, 0.007 rad/s. |
| coprocessor, lid angle sensor | 2026-12-15 18:57 | n/a | 2026-12-15 19:24 | TestAOP passed: RTKit v12, every service announced, lid angle 114° from live reports. |
| coprocessor, light and lid sensors | 2026-12-15 18:57 | n/a | 2026-12-15 19:40 | Light: with its factory calibration it sent 49 reports, all 0 lux; Linux reads 0 lux on the same Mac minutes later. Its response to light is not checked yet. |
| microphones | 2026-12-15 19:16 | n/a | 2026-12-15 19:24 | 12-17 10:30: with the boost a voice from the speakers peaks at -16 dB in the recording (a hand-made film peaked at -49 dB without it), the quiet room is at -56 dB |

## `drivers/apple/asc`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| RTKit boot: nvme0, smc | 2026-11-26 16:28 | n/a | 2026-12-05 12:37 | Endpoint-map LAST bug fixed 12-01. |
| RTKit boot: sio, dcp0 | 2026-11-26 16:28 | n/a | 2026-12-07 20:24 | Needed dma.Bus (the DART) for their buffers. |

## `drivers/apple/audio`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| headphone jack | 2026-12-15 21:08 | n/a | 2026-12-16 08:45 | Boot 12: TestHeadphones passed, 8186 of 8186 looped samples unchanged on the speakers' clock and I2S cluster. NCO channel 0 runs about 20 times too fast, reason unknown, so it isn't used. Sound and plug detection need a person. |
| speakers and mics | 2026-11-29 22:44 | n/a | 2026-12-15 19:24 | Speakers heard on the 2026-12-15 05:24 boot, microphones recorded on the 19:24 one; both pass again on 2026-12-17 09:31 (TestMic: 48,000 frames in 1 s, noise -83 dB). Details in the macaudio, aop and headphone jack rows. |

## `drivers/apple/avd`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| H.264 decode | 2026-12-16 15:08 | n/a | 2026-12-16 15:08 | Boot 7: 78 pictures of 5 clips (baseline, main, high, high 10-bit, 1080p) are exactly ffmpeg's, 1.72 ms per 1080p picture in the decoder. Explicit weights are right in 10 bits, where Linux's driver is wrong (it doesn't scale the offsets). Left: copying pictures out of uncached memory is slow (37 a second at 1080p), no program plays video yet, interlaced and 4:2:2 unsupported, recovery from a damaged stream not tried. |
| H.265 decode | 2026-12-16 15:19 | n/a | 2026-12-16 15:33 | All 90 pictures of 7 clips exactly software's; 1.21 ms per 1080p picture. Deblocking in streams without its parameters is right here and wrong in Linux's driver. 10 bits and tiles are written but untested: no encoder here makes them. |
| Reset of the decoder | 2026-12-24 04:04 |  |  | While the decoder is reset after a failed picture, nobody else may map or unmap its memory: the address unit in front of it is reset too, and freeing a video's pictures just then used it. Found by reading the code; the reset hasn't been run on the Mac with this change. |
| VP9 decode | 2026-12-16 15:44 | n/a | 2026-12-16 15:44 | All 242 pictures of 10 clips exactly software's, with 10 bits, tiles, segments, lossless and references of another size; 3.26 ms per 1080p picture. A damaged stream resets the decoder and the next one is right. Temporal segment prediction without new segment data has no clip. |
| pictures in cached memory | 2026-12-16 15:19 | n/a | 2026-12-16 15:33 | Picture buffers get their device addresses from a list of free ranges. They were made from the low 32 bits of the physical address, which two buffers can share now that the heap may use more than 4 GB: the second one was refused, so its picture wasn't decoded. All three codecs use this. The list has host tests; the driver builds, not yet run on the Mac with it. |
| recovery from damaged streams | 2026-12-16 15:35 | n/a | 2026-12-16 15:33 | A damaged H.264 and a damaged H.265 stream each stopped the decoder; it was reset after 500 ms and decoded every later clip exactly. The rest of the damaged stream is given up, not resumed at the next key picture. |
| sees only its own memory | 2026-12-24 02:38 | n/a | 2026-12-24 02:57 | The decoder's DART mapped the whole DMA region, so a scratch buffer that is too small (the sizes aren't documented) let it write into other drivers' rings and page tables. Now each buffer is mapped by itself, with 64 KB after it whose contents are checked when it is freed, then an unmapped guard. lsdev and dmesg tell of a buffer that is too small. Suspected cause of the two resets in VP9 on 2026-12-24, not confirmed. Host tests of the check only: needs the self test TestAVD and VP9 playback on the Mac. Mac, e1f5200a: selftest TestAVD passes, all H.264, H.265 and VP9 clips exact, 0 buffers too small, damaged streams end in a reset of the decoder only. e1f5200a: 8 turns of an H.264 and a VP9 page over two starts, 34,063 pictures, no reset of the Mac; not proof, as earlier builds passed the same order at times. |

## `drivers/apple/ave`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| H.264 encoding | 2026-12-16 20:08 | n/a | 2026-12-16 20:20 | TestAVE passed: three videos (640x480 Main, 1920x1080 High, 704x496 Baseline) byte-identical to what the same encoder writes under Linux; 1080p at 211 a second with the PMP asked for memory speed while the encoder is on (106 without; Linux 188 with the same pictures). Constant quality, key and P pictures; no HEVC, B pictures or bit rates; widths are multiples of 64. Nothing uses it yet but the test. |
| bit rate control | 2026-12-17 16:07 |  |  | The firmware's own rate control works natively (2026-12-17 17:10): mode 1 at 8 Mbit/s brought 1080p pictures from 44 to 14 KB in 2 s. rate.go (a QP for each picture) doesn't work: the firmware ignores it. Not used by the recorder yet. |
| cheap P pictures | 2026-12-17 16:07 |  | 2026-12-17 17:20 | Thrifty (Start 0xffa4 = 0x100): the recorder's 5 s 1080p30 film came to 4.3 Mbit/s natively (31 before); on saved camera film 6.9 Mbit/s at 40.6 dB vs 33 at 40.9. TestAVE still matches Linux. Nobody has watched fast movement with it yet. |
| restart after stuck firmware | 2026-12-17 16:55 |  | 2026-12-17 16:55 | TestEncoderWords: stuck or refused 17 times, restarted each time, 2260 videos in that boot. At most 3 times in a row. |

## `drivers/apple/cd321x`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| USB-C port controller | 2026-11-29 22:09 | n/a | 2026-11-26 |  |
| power-up to S0 | 2026-12-16 08:49 | n/a | 2026-12-16 08:50 | Boot 13: with SSPS sent at start, the port feeds and sees a headset that boot 12 missed. |

## `drivers/apple/cpufreq`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| memory speed as under Linux | 2026-12-16 16:21 | n/a |  | Not yet. With 45 drivers left out (godeep.only, boot 22) the fast cores still read 18 GB/s and copy 5 (Linux 46 to 49 and 32 to 36), so no driver causes it: the core kernel or the boot loader does. The efficient cores match Linux. Ruled out: SSBS, DIT, TSO, HID registers, cluster throttles, page size. |
| per-cluster memory bandwidth benchmark (TestMemBW) | 2026-12-20 20:40 |  | 2026-12-20 20:42 | Confirmed natively on M1 Pro via 1m23s Omarchy-free hwloop remote (boot membw-1797817292): clocks E 2.06 GHz / P 3.04 GHz, pmp mem 0x11120000000202, 1-core 32MB read 22.2/copy 13.6/clear 96.4 GB/s, E-cluster avg read 28.3/copy 17.9 GB/s, P-cluster avg read 31.6/copy 11.5 GB/s (every P-core pinned at 11.5 GB/s copy vs E-core 18.0 GB/s), 10-core aggregate read 119.5/copy 39.7 GB/s |
| power modes: low, auto, high | 2026-12-17 04:59 | n/a | 2026-12-17 05:22 | TestSettings: the same sums take 124 ms in low power and 79 ms in fast. |
| processor and memory speed on demand | 2026-12-16 16:17 | n/a | 2026-12-16 16:17 | Boot 13, TestCPUFreq: the fast cores go from 1.98 to 3.04 GHz (a chain of additions confirms it), 25 ms after work begins and back 0.5 s after it ends; slow from 95 C or without temperatures. The PMP raises the memory on request: a copy goes from 2.2 to 4.9 GB/s, still far from Linux's 28. No turbo steps. |

## `drivers/apple/dart`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| IOMMU for coprocessor buffers (dma.Bus) | 2026-11-26 15:48 | n/a | 2026-12-07 20:24 |  |
| t8110 DARTs | 2026-12-16 09:05 | n/a | 2026-12-16 09:05 | Boot 14: the ProRes engine read and wrote memory through one. AVD's and the scaler's now use the same code, but no job has run there. |

## `drivers/apple/dcp`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| HDMI monitor as a display of its own | 2026-12-16 20:45 |  | 2026-12-17 17:38 | TestHDMI: 60 frames of its own, 60 shown, slowest present 150 us, on the 1920x1080 ViewSonic. TestHDMISound passed on it too. |
| HDMI monitor that drops and comes back | 2026-12-16 14:05 | n/a | 2026-12-16 14:16 | TestHDMI passed on the 1920x1080 monitor that drops its link a few seconds after its first picture: on try 2, after the drop, 60 frames at 60.0 Hz and 61 of 120 panel frames mirrored. No picture for about 2 s while it comes back. Nobody has looked at the picture yet. |
| HDMI port (external display) | 2026-12-16 10:45 | n/a | 2026-12-16 11:03 | Boot 23, TestHDMI: 2560x1440@59.95 set, link 4 lanes at 5400 MHz, 60 frames at 60.0 Hz. Nobody has looked at the picture yet. Left: the desktop on it, hotplug after boot, the converter's service pulses (HBR3 modes). |
| HDMI resolution choice | 2026-12-17 04:59 | n/a | 2026-12-17 17:38 | TestDesktop: 640x480 picked through the displays setting, the desktop extends at 640x480, then back to 1920x1080. Needed a fix: mirroring the panel at 640x480 asked the scaler to shrink 5.4 times and the firmware refused (min 1/2); now only the middle of the panel is mirrored then. |
| IOMFB at boot, desktop waits for it | 2026-11-28 21:56 | n/a | 2026-12-08 22:14 | Boot 16 (2026-12-16 10:25), TestDCP: ready in 61 ms, was 681 ms; slowest callback answer 30 ms; a swap completes in 3 ms. The 09:20 boot's DCP crash came from console logging inside callbacks; its log lines now go through a queue (Device.LogQueue). |
| IOMFB start, display modes | 2026-11-28 21:56 | n/a | 2026-12-08 11:47 | IOMFB ready in 560 ms; 3456x2234 at 120/60/59.94/50/48/47.95 Hz. |
| RTKit up, firmware syslog | 2026-11-28 21:56 | n/a | 2026-12-07 20:24 |  |
| brightness (F1/F2, dcp brightness) | 2026-12-08 | n/a |  | The user reports (2026-12-16) that the brightness keys work and the screen changes. Which boot isn't known, so no native date yet. |
| desktop on the HDMI monitor (mirrors the built-in panel) | 2026-12-16 12:18 | n/a | 2026-12-16 12:18 | Boot 2, TestHDMI: 120 panel frames in 1.025 s, 60 of them on the 2560x1440 monitor (its full 60 Hz), 3456x2234 scaled to 2226x1440 by the display hardware. Nobody has looked at the picture yet. Left: the monitor as a desktop of its own, at its own resolution; unplugging and replugging. |
| desktop swaps through dcp0 | 2026-11-28 21:56 | n/a | 2026-12-08 11:47 | 43 swaps all complete, 12 ms each. 12-08 22:14: 392 frames. |
| hardware cursor plane | 2026-12-16 14:53 | n/a | 2026-12-16 14:55 | TestDCP: 240 pointer moves in 2 s through all four corners, one swap each, no pixels copied, no firmware complaint; then frames and pointer together. Also shown on the HDMI monitor. Nobody has looked at the arrow yet, and the desktop's own pointer on it needs the trackpad. |
| monitor says what it shows | 2026-12-17 20:30 |  |  | Settings and displays now report what the HDMI monitor really shows (extended or same picture), and say when that differs from the choice; the user saw 'extended' while it mirrored. Not tested against the real Mac yet; needs a native boot with a monitor, switching both ways. |
| panel firmware comes back after a crash | 2026-12-16 14:09 | n/a |  | Cause not proven. 8 of the 155 starts recorded from 2026-12-21 to 2026-12-23 18:46 got no HELLO, then two more on the evening of 12-23. The firmware's processor never reads the message, as after the crashes of 2026-12-16; hdmi0, which has no panel, never failed. Suspect: it crashes when the PMP takes the memory's speed over, before godeep wakes it. dcp0 now logs the firmware's state and any crash report before the PMP, before the wake-up and when it stays silent. enable dcp-restart then restarts its processor by hand; not tried on the Mac, and the picture may go dark. The new log lines ran on the Mac on a good start (2026-12-23 20:15): cpu status 0x2d at first, 0x2c before the wake-up. |
| vsync-paced presents (no tearing) | 2026-12-16 14:53 | n/a | 2026-12-16 14:55 | TestDCP: 120 frames, 8.33 ms apart at 120 Hz (shortest 8.24, longest 20.85 ms, so at least one came late), each waited for swap_complete, and the buffer on the panel is never drawn in. Nobody has looked at the glass for tearing. The HDMI monitor reads the panel's buffers, so fast motion can still tear there; a third buffer would fix it. |

## `drivers/apple/dp855`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| DP to HDMI bridge, external display | 2026-11-29 22:44 | n/a |  | Needs DCP. |

## `drivers/apple/dwc3`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| Type-C PHY DisplayPort mode | 2026-12-16 10:45 | n/a | 2026-12-16 11:03 | Boot 23: the HDMI port's PHY trained 4 lanes at 5400 MHz. The other link rates are only host-tested. |
| USB gadget CDC-NCM (dev station link) | 2026-11-26 15:48 | n/a | 2026-12-16 13:59 | TestUSBLink PASS with a Windows PC: it answered ARP after 3.5 s, 42 frames in, 24 out. The fix: the notification endpoint is a bulk one to the controller (a real interrupt endpoint stops it dead, under Linux too). Left: ssh and file pushes over it, speed. |
| USB host: keyboards, sticks, Ethernet | 2026-11-26 15:48 | n/a |  | Boot 13: first device on a USB-C port, a full-speed headset, enumerated and streamed. USB 3 fell back to USB 2 (PHY BIST, register 0x9c). Keyboards, sticks and Ethernet not plugged in yet. |
| USB-C ports waiting for a cable | 2026-11-26 15:48 | n/a | 2026-11-26 |  |

## `drivers/apple/fpwm`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| keyboard backlight | 2026-11-26 16:28 | n/a | 2026-11-26 | Ready on 11-26; kbdlight not exercised. |

## `drivers/apple/gpio`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| GPIO (keyboard, Wi-Fi power) | 2026-11-25 21:24 | n/a | 2026-11-26 |  |

## `drivers/apple/i2c`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| I2C (port controllers) | 2026-11-26 15:48 | n/a | 2026-11-26 |  |

## `drivers/apple/isp`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| calibration setfile | 2026-12-17 17:51 |  | 2026-12-17 17:51 | TestCamera, same room and boot, 1.5 s each: without luma 39, Cb 118.5 Cr 139.1 (reddish); with isp_1921_01XX.dat luma 85, Cb 121.7 Cr 133.5. The first frames of a cold start are dark (17) until exposure settles. Nobody has looked at the picture. |
| camera (ISP) boot | 2026-11-29 22:52 | n/a | 2026-12-16 09:20 | Native boot of 2026-12-16 09:20 (c105838e): isp0 ready, firmware booted, 7 IPC channels. The missing DAPF setup in GoBoot was the cause of the stage 1 hang. |
| camera (ISP) capture | 2026-12-15 15:40 | n/a | 2026-12-16 10:31 | Boot 18 (2026-12-16 10:31), TestCamera: two different 1920x1080 NV12 frames from the FaceTime camera, luma mean 110, deviation 29. No calibration setfile in the image yet (colours and lens shading uncorrected); nobody has looked at a picture: hw demo camera shows one. |
| camera stream, off after use | 2026-12-17 09:21 | n/a | 2026-12-17 09:31 | TestRecord's recording step: 150 pictures in 5.0 s, at most 45 ms between two, from firmware that was booted again after TestCamera. Left: that it is off after a recording (the test stopped before that check), the calibration setfile, a person's look at the picture. |

## `drivers/apple/jpeg`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| JPEG encoding | 2026-12-16 19:40 | n/a | 2026-12-16 19:51 | Both engines, 4:2:0 and 4:2:2. Boot 25: six files byte for byte what the same engines write under Linux, 278 and 289 1080p pictures a second, every job ended by its interrupt. Boots 23 and 24 failed because the DART names t6000 and t8110 and was driven as a t8110. Decoding isn't known. |

## `drivers/apple/macaudio`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| several sounds at once | 2026-12-23 18:18 | n/a | 2026-12-23 18:28 | selftest TestPageSound, TestSound and TestVideo pass on the Mac's speakers, heard by its microphone: a page video beside a muted one and a silent endless sound. Card.Play mixes what plays (pkg/mixer) in place of refusing a second sound, and no longer ends all sound after 20 minutes; only 20 minutes of silence do (a run past 20 minutes is not tried yet). HDMI and USB headsets still take one sound at a time |
| speaker playback | 2026-12-14 20:29 | n/a | 2026-12-15 05:29 | Far.mp3 played to the end on the 05:24 boot and was heard. play /Volumes/GODEEPDATA/Far.mp3 ran 4m58s, 6987 DMA submits and 6987 reports, six amps unmuted then shut down (GODEEPDATA:/godeep/console.txt). Far-2.mp3 started and the boot rebooted at about 85 s. |

## `drivers/apple/mca`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| audio output (MCA, ADMAC, amps, codec) | 2026-11-29 22:01 | n/a | 2026-12-15 05:29 | During the heard Far.mp3 play, cluster 1 TX came up (serdes status 0x1, running mask 0x2) and stopped cleanly when the file ended. 2026-12-15 05:24 boot, console.txt. |

## `drivers/apple/media`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| media engines | 2026-11-29 22:52 | n/a |  | Removed 2026-12-16: every engine has its own driver now (avd, ave, jpeg, scaler, prores). |

## `drivers/apple/nco`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| bit clock | 2026-12-14 20:29 | n/a | 2026-12-15 05:29 | During the heard Far.mp3 play, channel 1 locked at 12.288 MHz (divisor wrote 0xe51 and read back 0xe51) and turned off when the file ended. 2026-12-15 05:24 boot, console.txt. |

## `drivers/apple/pcie`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| PCIe links (Wi-Fi, Bluetooth) | 2026-11-28 10:30 | n/a | 2026-12-05 12:37 |  |
| t6000 init | 2026-12-14 14:51 | n/a |  | kernel applies the ADT tunables after power-on. GoBoot copies PHY, AXI and fuse bases plus the raw 24-byte records; the driver runs the T81XX sequence before the first port read. Host tests pass. Not booted, so bt0 is not confirmed. |

## `drivers/apple/pmgr`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| power domains | 2026-11-25 21:24 | n/a | 2026-11-26 | Unwrapped apple,t6000-pmp-v2-report-entry genpd wrapper nodes in FromFDT and Listed (unblocking dcp0, avd, jpeg, video-codec, scaler on newer Asahi board.dtb). Host-tested 50x -race; not yet tested against real Mac; needs native boot. |

## `drivers/apple/pmp`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| firmware, device use reports | 2026-12-15 19:50 | n/a | 2026-12-15 21:01 | Boot 7: TestPMP turned the scaler's report off and on, acknowledged in 0.11 and 0.41 ms; 335 values registered, 52 tunables given, 2 firmware buffers. One tunable isn't in the device tree (fast-die-ctrl-ce-map). Effect on speed or power not measured. |

## `drivers/apple/prores`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| ProRes encode and decode | 2026-12-16 09:05 | n/a | 2026-12-16 09:14 | Boot 15, TestProRes: 36 of 36 jobs finished by interrupt; 1080p 422 HQ encodes at 1583 a second, one at a time; decodes within 1 step of the software decoder, encodes 73-80 dB from the source. No interlaced frames, alpha or ProRes RAW; no player uses it yet. |

## `drivers/apple/sart`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| SART for the SSD | 2026-11-26 16:28 | n/a | 2026-12-05 12:37 |  |

## `drivers/apple/scaler`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| colour conversion | 2026-12-16 19:40 | n/a | 2026-12-16 19:40 | BGRA, NV12 and P010 at 1:1. Boot 23: five pictures byte for byte what the same engine makes under Linux, 552 1080p conversions a second, every job ended by its interrupt. How the scaling filters are set isn't known. |

## `drivers/apple/sio`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| HDMI audio | 2026-12-16 14:05 | n/a | 2026-12-16 14:05 | TestHDMISound passed in 3 boots (14:05, 14:13, 2026-12-16 14:16): all bytes reported sent, 48273 Hz measured. Nobody has listened yet. In the player it is the output named HDMI (that path not run yet). |
| SIO RTKit, shared buffer | 2026-11-29 22:01 | n/a | 2026-12-07 20:24 | SIO protocol v9. |

## `drivers/apple/smc`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| a power-button hold is confirmed before shutting down | 2026-12-23 12:30 |  |  | After 2 s without a release, the driver reads the SMC key bHLD (the button's state now, as in Asahi's macsmc-input) and shuts down only if it says held; either way it logs why. Fixes: at 11:48 on 2026-12-23 a start of 03892f84 shut itself down after 3.7 s, and nobody had pressed the button. Host tests only for the decision; not tested against the real SMC: needs a native boot, a read of bHLD and a real 2 s hold. Why a press was reported is not known. |
| battery health, time left, charge limit | 2026-12-17 04:59 | n/a | 2026-12-17 05:22 | TestSettings: health 81%, 482 cycles as under Linux; the limit set to 80% and back read back right each time. Not tested: that charging stops at 80%, needs hours on a charger. |
| battery, charger, lid, temperatures | 2026-11-26 16:28 | n/a | 2026-12-05 12:37 | lsdev: battery 100%, charger connected, lid open. |
| clean SMC reboot and PMU NVMEM boot-error counter clear | 2026-12-20 20:57 |  | 2026-12-20 21:05 | Confirmed natively on M1 Pro (192.168.4.39, 87e9f7f8): first boot logged 'smc-reboot: PMU logged 1 boot error(s) and 0 panic(s); clearing', then clean 'rebooting via smc' (MBSE rest -> clear PMU -> phra) rebooted back into GoDeep with 0 PMU boot errors and zero iBoot BootRecoveryAssistant screen |
| key reads | 2026-11-26 16:28 | n/a | 2026-12-02 22:21 | TB0T/Ts0P about 30 C, CLKM each second. |
| power button and lid events in the log | 2026-12-23 11:53 |  |  | Each press, release and lid change is logged with its raw event (host tests; in the native build f7da1f52, where nobody has pressed the button yet). Why: on 2026-12-23 at 11:48 the first start of 03892f84 powered off after 3.7 s because the power button read as held for 2 s, then the Mac started again. Not known: a real hold, or a release that was lost. Needs: a press on the real button. |
| power off, power button | 2026-11-26 16:28 | n/a |  | Sleep shut the Mac down: NTAP was never enabled, so SMC handled lid/Touch ID itself; any 0x7101 press powered off at once; fatal exits called PowerOffNow (wiped pstore). Now: NTAP=1 at start, real t6000 payloads decoded (0x720106xx button, 0x7203 lid), tap toggles light sleep, 2 s hold = clean shutdown, crashes no longer cut power. Host tests 50x pass; not yet confirmed on the Mac. |

## `drivers/apple/spi`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| SPI controller for the keyboard | 2026-11-25 21:24 | n/a | 2026-11-26 |  |

## `drivers/apple/spihid`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| internal keyboard (SPI-HID, polled) | 2026-11-25 21:24 | n/a | 2026-11-26 | 121/121 packets CRC-ok. screens/IMG_2342.JPG |
| tap to click | 2026-12-17 04:45 | n/a |  | One finger left, two fingers right; off by default. Host-tested. Not tested on the Mac; needs a native boot. |
| trackpad pointer | 2026-11-25 21:24 | n/a | 2026-12-17 20:23 | The user reports (2026-12-17) the trackpad has worked natively for a while; date is the latest boot they used it on. Tap to click is a separate row, still unconfirmed. |

## `drivers/apple/spmi`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| SPMI bus ready | 2026-11-26 16:28 | n/a | 2026-11-26 |  |

## `drivers/apple/tmp103`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| temperature sensors | 2026-11-29 22:01 | n/a |  | Can't run on this Mac: its three TMP103s are behind the panel's timing controller, disabled in the device tree. CPU, GPU and battery temperatures come from the SMC (confirmed 2026-12-05). |

## `drivers/apple/uart`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| debug UART | 2026-11-29 22:01 | n/a |  |  |

## `drivers/apple/wdt`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| armed by the first instructions | 2026-12-16 16:30 | n/a |  | An unattended test boot that hangs before the watchdog's driver now resets after 60 s instead of needing the power button; other boots turn it off. Never seen to bite. |
| restart after a fatal runtime error | 2026-12-23 12:53 |  |  | A fatal runtime error's text, with the goroutines' stacks and the end of the log, is written to godeep/crash.txt by the cores that still run, which then reset the Mac; nothing can be written to godeep.db from the error on. The watchdog runs out from the error's first moment, so it resets the Mac within 30 s if the saving hangs. Before the disk is up the text is on the screen, as before. Host tests for the keeping of the text; not tested on the Mac: needs crash fatal there. |
| watchdog, reboot | 2026-11-25 20:04 | n/a | 2026-11-26 |  |

## `drivers/arm/pl011`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| serial console | 2026-11-25 22:10 |  | n/a | Parallels date not recorded yet. |

## `drivers/arm/pl031`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| RTC | 2026-11-25 16:53 |  | n/a | Parallels has an ACPI time device, not a PL031. |

## `drivers/arm/pl061`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| GPIO | 2026-11-25 16:53 |  | n/a |  |

## `drivers/arm/smmuv3`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| SMMUv3 IOMMU | 2026-11-26 16:58 |  | n/a |  |

## `drivers/bluetooth/hci`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| encrypted HID mouse connection | 2026-12-03 08:38 |  | 2026-12-05 12:37 | 18:34 boot: MX Master 3S connected at 147 s, timed out at 1894 s, reconnected by itself at 2944 s. |
| mouse pointer motion | 2026-12-03 08:38 |  | 2026-12-17 20:23 | The user reports (2026-12-17) the Bluetooth mouse works natively; date is the latest boot. Right button events reach the windows but nothing in the UI answers them yet. |

## `drivers/broadcom/brcmfmac`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| Wi-Fi join (WPA) and DHCP | 2026-11-29 22:01 | n/a | 2026-12-05 12:37 | Rejoin stops after 3 tries. Connect was zeroing the count on every retry, so one link-down rejoined forever and wrapped log.txt (console 2026-12-14). Host test TestRejoinBudgetSurvivesRetry passes (-race x50). Not booted since the fix. Earlier native join still stands: wlan0 joined with CLM, TxCap and calibration, DHCP 192.168.4.44/22 on 2026-12-05 12:37. |
| joining while on another network | 2026-12-17 05:29 | n/a | 2026-12-17 05:29 | TestWiFi: a wrong password says so after 8 s, and the right one joins after it. |
| network scan (escan) | 2026-12-17 04:37 | n/a | 2026-12-17 05:22 | TestWiFi: 15 to 20 access points on both bands in 2.4 s, every record understood, also after the radio was off and on; joins, gets its address and reaches the internet. |

## `drivers/broadcom/btbcm`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| Bluetooth firmware boot (BCM4387) | 2026-11-29 22:44 | n/a | 2026-12-05 12:37 |  |
| firmware from macOS | 2026-12-11 20:25 |  |  | make btfw copies this Mac's BCM4387 Bluetooth firmware from macOS /usr/share/firmware/bluetooth (island, stepping, vendor from the Wi-Fi variant.txt: madagascar C2 USI) into btbcm's names, unchanged, as Asahi's installer does; make kernel runs it on macOS when the files are missing. These are macOS 20251210 builds, newer than the ones Omarchy's installer took: not tested on a native boot yet. |
| firmware in godeep.db | 2026-12-11 20:31 |  |  | Wi-Fi and Bluetooth firmware kept in godeep.db (cache table, ns firmware, key = repo path): make firmware restores missing files from GODEEPDATA's godeep.db (then the host's) and saves the checkout's; make kernel runs it. Saved this Mac's 7 files into GODEEPDATA's godeep.db from macOS; restore checked byte for byte after removing them. Cache.Keys added (host tests -race -count=50). Not yet used from Omarchy's native.sh build. |

## `drivers/hda`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| reset, capabilities, codec mask | 2026-11-29 20:07 | 2026-11-29 | n/a | No streams yet. |

## `drivers/nvme`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| GODEEPDATA mounted, SQLite on it | 2026-11-25 22:10 | n/a | 2026-12-05 12:37 | vfs: mounted nvme0p5 on GODEEPDATA; TestSQLite pass; logd wrote godeep/log.txt. |

## `drivers/pci`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| PCI bus scan | 2026-11-25 22:10 |  |  |  |

## `drivers/sdhci`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| SD card reader | 2026-11-26 16:42 |  |  | Empty slot no longer fails the reader. CMD55 timing out, with the card-detect bit set on an empty GL9755, used to restart the driver three times and mark mmc0 failed (console 2026-12-14). The driver logs it once and keeps waiting, so a card inserted later is probed. Host test TestNotSDCard passes (-race x20). Not booted. |

## `drivers/simplefb`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| boot screen: logo and progress bar | 2026-12-09 10:00 |  | 2026-12-09 16:03 | Boot 16 (2026-12-16 10:25): console lines no longer hold up the drivers. With the text hidden nothing is drawn, and the bar repaints 10 times a second at most (1.5 µs a line, was 3.8 ms, measured on this CPU under Omarchy). Left: drop the fake buttons and header from the boot console, title it GoDeep {version} {commit}. |
| framebuffer as gpu.Display for the desktop | 2026-11-25 17:39 | 2026-11-28 08:37 | 2026-12-01 14:47 |  |
| framebuffer text console | 2026-11-25 17:39 | 2026-11-27 | 2026-11-25 19:15 | screens/IMG_2341.JPG |
| pointer select and paste | 2026-11-25 17:39 | 2026-11-27 |  |  |

## `drivers/usb/xhci`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| USB headset (UAC1) | 2026-12-16 08:35 |  | 2026-12-16 08:50 | Boot 13: TestUSBHeadset passed on a Jabra Evolve2 30 SE: 1500 packets out in 1.506 s, none lost; microphone 48.00 samples a packet, none lost; it heard the 1 kHz tone 12 dB over the background. Nobody has listened yet; volume and call buttons have no driver. |
| USB headset microphone | 2026-12-17 04:59 |  |  | Recording with level and mute for the mic command and Sound pane. Not tested against a real headset's microphone: needs one plugged in. |
| xHCI host controller | 2026-11-26 09:51 |  |  |  |

## `drivers/usb4`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| USB4 tunnels | 2026-12-03 08:38 | n/a |  |  |

## `drivers/virtio/gpu`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| 2D scanout, damage flushes | 2026-11-27 11:37 | 2026-11-27 11:37 | n/a |  |
| display follows the window size, Retina | 2026-11-27 11:37 | 2026-11-29 | n/a |  |
| hardware cursor plane | 2026-11-27 11:37 |  | n/a | Device accepts the commands (12-01 16:45); not yet seen in the Parallels window. |

## `drivers/virtio/mmio`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| virtio-mmio transport | 2026-11-25 16:53 |  | n/a | Parallels date not recorded yet. |

## `drivers/virtio/net`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| network device | 2026-11-26 12:05 |  | n/a | Parallels date not recorded yet. |

## `drivers/virtio/p9`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| 9P file sharing | 2026-11-26 12:05 |  | n/a | Parallels date not recorded yet. |

## `drivers/virtio/pci`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| virtio-pci transport | 2026-11-27 21:18 |  | n/a | Parallels date not recorded yet. |

## `drivers/virtio/rng`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| entropy | 2026-11-26 12:05 |  | n/a | Parallels exposes no virtio-rng. |

## `drivers/xnufb`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| iBoot framebuffer fallback | 2026-12-04 22:56 | n/a |  |  |

## `fs/btrfs`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| read-only pure-Go Btrfs (zstd/zlib/LZO, subvolumes) | 2026-12-20 11:14 |  |  | Removed in-memory btrfsBuilder/sparseBuffer disk tests; pure-logic checksum/LZO/zstd tests pass -count=50. Not tested against a real Btrfs disk/partition; needs a real Omarchy Btrfs partition |

## `fs/fat`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| files found once for ReadAt and WriteAt | 2026-12-17 10:38 | n/a | 2026-12-17 17:54 | TestFiles: a page at the end of the 74 MB godeep.db in 15 us; 1500 random changes all read back right. TestSettings: one choice 1.4 ms, all 2.2 ms (2.97 s that morning). fsck of the partition not run. |
| free space in df | 2026-12-23 12:03 | n/a |  | df shows SIZE and FREE for FAT volumes, counted from the FAT in 1 MiB reads; the first write uses the same count. The counting has host tests. Not tested against a real disk: needs a native boot and df. Other filesystems show - |

## `goboot`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| boot_args entry, EL2/VHE, MMU, console | 2026-12-11 16:19 |  | 2026-12-11 22:58 | Native boot 2026-12-11 22:58 (photo IMG_2464): entry at EL2 (VHE), page tables, xnufb console at 3456x2234, boot_args v2 and ADT decoded (MacBookPro18,1, compatible [J316sAP MacBookPro18,1 AppleARM], t6000, 10 cpus). It then refused the Mac because the machine check compared /model (MacBookPro18,1) with J316sAP; fixed: the board is compatible[0] (Machine.Board), test fixture now shaped like the real ADT. Fix installed in the latest slot, not booted yet. |
| direct Linux & Omarchy boot menu | 2026-12-14 17:13 | n/a |  | The boot menu is painted once. Each countdown second rewrites only the two digit cells, so the screen is not cleared while choosing GoDeep or Omarchy. Host test TestCountdownPatchRewritesOnlyTheNumber passed 50 times. Not seen on a boot. |
| display policy and logo | 2026-12-11 18:33 |  | 2026-12-13 16:32 | Confirmed native 2026-12-13 16:32 (IMG_2478.JPG): panel already initialized 3456x2234 and 256x256 GoBoot payload logo drawn top-right. DCP mode set still not ported. |
| docs: README, porting map, links | 2026-12-11 19:02 |  |  | Added docs/os/TraditionalOSTerms.md (linked from docs/README.md) mapping GoBoot and GoDeep to standard OS terminology: SecureROM/iBoot1/iBoot2/GoBoot stage 1 & 2 chainloading, ARM64 privilege levels (EL0-EL3), SASOS vs. monolithic/microkernel architecture, kernel vs. user space, capabilities, and RTKit coprocessors. |
| hypervisor core: stage 2, MMIO decode, trace | 2026-12-11 19:01 |  |  | Phase 7 core built 2026-12-11: pkg/goboot/hv stage-2 tables in m1n1's 16 KB layout with trace/hook/proxy software entries and block splitting, data-abort decode (ISV and instruction emulation of LDR/STR/LDRS/LDUR/STUR/LDP/STP, vectors from llvm-mc), MMIO trace events matching hv_evt_mmiotrace; host-tested. Not built: EL2 guest entry/exit and lower-EL vectors, timer/IPI/AIC virtualization, vUART, vWDT, SPRR/GXF, run-guest host side. No guest can run yet; needs the Mac. |
| install: make install goboot | 2026-12-11 20:56 | n/a | 2026-12-13 16:32 | Removed m1n1 build/install dependency completely: embedded clean apple,j316s DTB (assets/dtb/j316s.dtb) into GoBoot, allowed '-' DTB in boot= and built-in DTB fallback for embedded kernels, added pkg/goboot/pack + godeep goboot pack + info -short, updated native.sh/godeep-partition.sh/nosudo.sh/godev/sh slot to pack GoBoot directly (4.4 MB vs 14.5 MB, zero /boot/efi/m1n1 reads, no duplicate applem1 build, stable/promote use GoBoot too). make test, 50x -race, make goboot, make image BOARD=applem1, and make install DRY=1 pass; built-in DTB & direct goboot pack not yet tested on real Mac (needs next native boot). |
| kboot: DART address filters (DAPF) | 2026-12-15 16:31 | n/a | 2026-12-16 09:20 | isp0's firmware boots under GoBoot with it (native boot 2026-12-16 09:20); it hung in stage 1 without. AOP and PMP run too. |
| kboot: DTB fixups and kernel hand-off | 2026-12-11 18:54 |  | 2026-12-13 17:01 | GoBoot no longer dies on the ISP reset-vector load. screens/IMG_2500.JPG (2026-12-15 14:58) panicked in mmio.Window.Read64 at kboot_hw.go, FAR 0x385050000 (isp 0x384000000 + 0x1050000), after the GPU fuse line. The version register is still a 32-bit load, as in m1n1. RVBAR and status are 32-bit loads inside recover, and apple,isp-rvbar is omitted when the window faults, so the kernel boots without that vector. Host tests: go test -race ./pkg/goboot/kboot/. GoBoot image built (commit e2c7aec base). Not booted on the Mac. |
| payloads, chainload, SSD storage | 2026-12-11 18:50 |  | 2026-12-13 16:32 | Confirmed native 2026-12-13 16:32 (IMG_2478.JPG) and 19:23 (GODEEPDATA:/godeep/log.prev.txt, log.txt): payload walk (139 DTBs, boot=, chainload=), SSD ANS/GPT/FAT32 read, chainload= handoff from stage 1 (goboot-da5a9fe) to stage 2 (goboot-da5a9fe) with clean ASC/PMGR teardown, and chunked kernel unpack in 768 MB RAM. |
| platform init: chickens, SMP, MCC, PMGR, cpufreq, WDT | 2026-12-11 18:10 |  | 2026-12-13 16:32 | Confirmed native 2026-12-13 16:32 (IMG_2478.JPG): 13 chicken/init edits, 3 MCC TZ carveouts unmapped, 4 MCC instances + SLC on, WDT off, PMGR 355 devices, cpufreq default p-states, all 9 secondaries in spin tables. |
| proxy protocol and host client | 2026-12-11 18:58 |  |  | Phase 6 built 2026-12-11: pkg/goboot/proxy (m1n1 framing, checksums, memory transfers, events; matches proxyclient's proxy.py), server with a GoBoot target (register/memory/boot_args/base/chipid/udelay/reboot), godeep goboot proxy client (serial raw mode or TCP); host-tested with a real client and server over loopback. Not reachable on the Mac: USB CDC-ACM gadget not ported, no exposed UART. Not tested against real Mac; needs install and the gadget. |
| raw image format and host tools | 2026-12-11 16:19 |  | 2026-12-13 19:23 | Confirmed native 2026-12-13 19:23 (GODEEPDATA:/godeep/log.prev.txt, log.txt): pkg/goboot/image + goboot wrap/rebase/info produced working stage-1 (booted by iBoot via kmutil --raw --entry-point 2048) and stage-2 (chainloaded) GoBoot images (goboot-da5a9fe). |
| stage 1: make goboot-stage1 and 1TR script | 2026-12-11 21:43 | n/a | 2026-12-13 19:23 | Confirmed native 2026-12-13 19:23 and 21:14 (GODEEPDATA:/godeep/log.prev.txt, log.txt): iBoot booted GoBoot stage 1 (goboot-da5a9fe), which chainloaded GoBoot stage 2 (goboot-da5a9fe) from BOOTGODEEP1 and handed off to godeep (10/10 cores, SMP stress, Display, VFS, SQLite passing; 110 min uptime). m1n1 is completely out of the godeep boot chain. |
| try_once one-shot candidate boot with auto-fallback | 2026-12-20 17:43 |  | 2026-12-20 20:31 | Confirmed natively end-to-end on M1 Pro (192.168.4.39, boot gobuild-1797816568, 2m14s total): Win11 godev hwloop remote uploaded try/Image.gz + try_once over GoOutside :5640, GoBoot stage2=goboot-5e83389 consumed try_once before entering candidate, TestGoBuild PASSED (3.944s/3.733s, ram: 320ms), and Mac auto-returned to stable GoDeep; fixed hwloop_remote.go to read log.prev.txt after logd rotation |

## `internal/progress`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| operating system feature list | 2026-12-24 21:41 | n/a | n/a | The platforms table lists what macOS and Linux both have, with a progress bar for each area: seen on the Mac, only in the code, partial, missing (godev progress platforms, docs/Progress.md). Judged from the code and the native dates of this table, not by trying each feature on the Mac |

## `kernel`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| NTP clock (ntpd) and SMC RTC | 2026-12-09 16:00 |  | 2026-12-09 18:34 | Quick retry runs on the Mac (2026-12-17): corrected at 29 s in a boot that joined Wi-Fi early, at 60 s in a test boot where the desktop joined it after its 45 s wait. The RTC is reset, so the clock shows 1976 until then. |
| commit id in proc:/version and UI version | 2026-12-23 08:44 |  |  | proc:/version, boot banner, sshd, and native UI ping now publish kernel.Release (version plus 8-char commit). Hosted and air builds stamp kernel.Commit. Host tests TestProc and TestHostIPCRemoteConn passed 50x. Native confirmation pending deploy. |
| kill-wait skill | 2026-12-23 08:45 |  |  | Added kill-wait skill for Grok, Claude, and Gemini: no waiting for shell or terminal; double time backoff; 3 rounds; then declare failure. |

## `kernel/debugd`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| photo quality | 2026-12-24 04:14 |  |  | A photo of the screen is the mean of all its pixels, so strokes of letters no longer look twice as thick as others: off by up to 0.19 pixels, 0.52 before. 19.8 ms a photo on a PC, 16.5 before. Not run on the Mac yet |

## `kernel/dev`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| driver log lines from before the kernel log | 2026-12-16 10:50 | n/a | 2026-12-16 10:50 | Boot 20: the first HDMI try's lines are in log.txt, marked with how much earlier they were. |

## `kernel/font`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| JetBrains Mono built in as the default face | 2026-12-17 06:13 |  | 2026-12-17 06:30 | Seen in pictures from the 06:30 boot |
| anti-aliased text, glyph cache | 2026-11-28 08:37 | 2026-11-28 08:37 | 2026-12-01 14:47 |  |
| color emoji | 2026-11-28 08:37 | 2026-11-29 00:06 |  |  |
| symbols the font has draw as text, not emoji badges | 2026-12-09 05:45 |  |  | ✓ in JetBrains Mono now text (was a colour badge). Badge only for emoji with a sprite or no glyph in any font. CJK still the replacement glyph: no CJK font. |
| terminal font from godeep.db (JetBrainsMono Nerd Font) | 2026-12-09 05:30 |  | 2026-12-09 | desktop waits for real non-memfs GODEEPDATA mount before loading style/fonts, logd polls every 100ms until disk mounts, and storedFont falls back across font namespaces so built-in godeep style loads JetBrainsMono Nerd Font; host and 50x race tests pass; not tested on native Mac boot yet |

## `kernel/gpu`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| vector toolkit, gpu demo | 2026-11-27 11:37 | 2026-12-01 16:14 |  | 129 fps at 1024x768 on 8 cores. |

## `kernel/input`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| Mac function keys | 2026-12-15 05:48 |  |  | 2021 MacBook Pro row: F1/F2 brightness, F3 window list, F4 system panel, F5 says the microphone is not ported, F6 quiet, F7-F9 previous/play-pause/next, F10-F12 mute and volume. Fn held keeps F1-F12 and turns the arrows into home, end and page. On the 2026-12-15 07:48 native boot (g915da981) brightness changed the screen and F3-F12 opened menus (Windows, System Panel, Dictation, Quiet, Player, Volume); the music did not change. F6 and F7-F12 now change the player and redraw the bar (Vol %, Muted, the track, Quiet) and do not open a menu. A click on the bar pill still opens it. F3, F4 and F5 still open those panels because that is the action they have. Host tests cover the mapping and which keys open a panel (go test -race -count=50). Not confirmed on a native boot after this change. Not seen on Parallels. |
| layouts with accents, repeat and Caps Lock settings | 2026-12-17 04:45 |  |  | German, French, Spanish, US accents, dead keys; one layout for terminals and Gio apps. Host-tested. Not tested on the Mac; needs a native boot. |

## `kernel/klog`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| console tape: 32 MB UTF-8, saved as console.txt | 2026-12-09 10:00 |  | 2026-12-09 16:03 | GODEEPDATA:godeep/console.txt and console.prev.txt written by the native boots of 12-09 16:03 and 18:34 (full console incl. shell sessions, read on Omarchy). Not yet seen on Parallels. |

## `kernel/pgtable`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| 16 KB L3 page mapping (godeep.l3pages) | 2026-12-21 07:37 |  | 2026-12-21 07:43 | Confirmed natively on M1 Pro via 1m19s hwloop remote (boot l3pages-1797856970, BOOTARGS=godeep.l3pages): 4 GB RAM mapped as 16 KB L3 pages booted cleanly; TestMemBW PASS (10-core read 107.5/copy 40.5 GB/s, E-cluster avg 41.4/17.9 GB/s, P-cluster avg 32.8/11.5 GB/s); rules out 32 MB L2 blocks as the P-core 11.5 GB/s copy cause (narrows to EL1 vs EL2 VHE) |
| 16 KB pages | 2026-12-16 16:30 | n/a | 2026-12-16 16:30 | Boots 16 and 17: the Mac runs on 16 KB pages, all cores, desktop, drivers and video as before. Whether they make memory faster is open: boot 16 read twice as fast as boot 15, boot 17 didn't, and the speed depends on the core that does the work. GoBoot and Parallels keep 4 KB. |

## `kernel/rtkit`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| OSLog buffer address | 2026-12-15 18:57 | n/a |  | The reply now carries the address >> 12, as Linux does and its recorded AOP boot shows; it was sent unshifted. Needs a native boot with a firmware that asks (AOP) |
| firmware crash reports decoded | 2026-12-16 10:59 | n/a | 2026-12-16 10:59 | Boot 22: dcpext0's own assertion read out of its report (AFKEndpointAdapter.cpp:512), with its version. That report had no register section, so registers are only host-tested. |

## `kernel/vfs`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| macOS-style / root and /Volumes/<NAME> default volume syntax | 2026-12-14 13:01 | n/a |  | Switched default drive/volume syntax from Win11-style VOLUME:PATH to macOS-style / root and /Volumes/<NAME> (vfs.IsRootVolume, vfs.MountPoint, vfs.FormatPath, vfs.Split); ls / shows Volumes/ + system root dirs (/ram, /proc, /sys, /Documents), ls /Volumes shows all mounted drives (/Volumes/GODEEPDATA, /Volumes/host, etc.), df displays MOUNTED ON paths, sqlite/mount9p/logd/completion and shell help/usage strings all default to /Volumes/... (legacy : kept only as quiet parser fallback); 50x -race VFS tests, apps/sh tests, go vet, and GOOS=godeep arm64 build pass |

## `kernel/vt`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| wrapped-line reflow on terminal resize | 2026-12-20 20:39 |  |  | Added per-row soft-wrap tracking (mainWrap/altWrap/histWrap) and primary-screen reflow on Resize() in kernel/vt/vt.go (joins wrapped logical lines across scrollback + screen, re-wraps to newCols, preserves cursor & hard newlines, pulls scrollback back on widen, leaves alternate screen unreflowed); 5x host tests, nofakes, go vet, and applem1 kernel build pass; pending native Mac boot |

## `kernel/wm`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| CycleFocus cross-workspace switch and full damage on fullscreen exit | 2026-12-21 18:02 |  |  | CycleFocus now switches to target.ws when cycling to a window on another workspace and damages m.all() so the menu bar and newly focused window redraw cleanly over a fullscreen window; verified 3x |
| bar and full screen clear of the notch in every mode | 2026-12-17 07:21 |  | 2026-12-17 10:30 | Added fitFull (non-notched scale-3 tray/menu trimming), fitLeft (left-of-notch menu trimming), and wm.State BarItems+Notch inspection; extended TestDesktop (rightclick, F6-F12 fnkeys + Now Playing, tray pill clicks) and TestSettings (macos scale-3 bar bounds check). Host 50x -race and applem1 build pass; not tested against the real Mac yet (needs next hwloop boot) |
| compact macOS chrome font sizing, Appearance font controls, and MacOSParity doc | 2026-12-21 16:52 |  |  | Added wm.ChromeFontSize (12.5dp base, clamped gentle scaling) and 50% TopBarH cap so window title bars and menu bar stay compact at Retina + 150% text; added Text size (85%-150%) and Title bar & menu bar font (Auto/Compact/Regular/Large) controls in Settings -> Appearance; added docs/mac/MacOSParity.md; host-verified 3x, deploying to M1 Pro |
| desktop: tiling, workspaces, bar, terminals | 2026-11-27 14:48 | 2026-11-28 23:20 | 2026-12-01 14:47 |  |
| display scale and text size | 2026-12-17 04:59 |  | 2026-12-17 05:22 | TestSettings: 140% text and scale 3 looked at in their pictures. In the macos mode at scale 3 the bar's clock runs off the right edge (2026-12-17 09:31); not fixed. |
| double-click on a title bar fills the screen | 2026-12-23 18:17 |  | 2026-12-23 18:28 | Seen on the Mac with Gomium: a double-click on a title bar fills the space under the menu bar, another brings the exact old size and place back, and dragging a filled window takes it out at its old size. Double tap on the trackpad by hand is not tried yet |
| drag and drop | 2026-12-16 21:35 |  | 2026-12-16 23:47 | Boot 30: within a window (file onto a folder). Dropping on another window is unproven: boot 30's check for it passed wrongly, and is fixed; needs another boot |
| extended desktop on a second monitor | 2026-12-16 20:45 |  | 2026-12-17 17:38 | TestDesktop on a 1920x1080 ViewSonic over HDMI: a workspace of its own, a terminal opened on it, the port extends the desktop. Nobody has used it by hand yet. |
| floating windows: title buttons, resize by edges, halves | 2026-12-17 07:21 |  | 2026-12-17 07:27 | Title buttons and the live switch to tiling seen in pictures of the 07:27 boot. Left: resizing by edges and halves by hand |
| fullscreen top-edge menu bar reveal and window switch | 2026-12-21 17:56 |  |  | Fixed kernel/wm barVisible() so top menu bar auto-reveals when moving pointer to top edge in fullscreen (macOS parity) and immediately reappears when switching focus to a non-fullscreen window like Doc; verified 3x with TestFullscreenBarRevealAndSwitch |
| house look: rounded windows, menus and notices as cards | 2026-12-17 06:13 |  | 2026-12-17 09:31 | Rounded windows, card menus and notices looked at in the 09:31 boot's pictures, in both modes. Left: what the corners cost when a full screen is drawn, not measured on the Mac. |
| menus hanging from the bar, searchable list | 2026-12-17 07:21 |  | 2026-12-17 07:27 | Window menu and Omarchy's Go list in pictures from the 07:27 boot. Left: a person's clicks |
| notices (toasts) | 2026-12-16 20:45 |  | 2026-12-16 23:40 | Boot 29, TestDesktop: shown and gone after 5 s; picture looked at |
| pointer and scroll speed, natural scrolling | 2026-12-17 04:45 |  |  | Natural scrolling is the default, as on a Mac. Host-tested. Not tested on the Mac; needs a native boot. |
| pointer shapes | 2026-12-24 04:35 |  |  | The mouse pointer has the shape that the app under it asks for (hand, text, resize arrows, grab, not allowed, wait, none), and is the arrow elsewhere and while something is moved; a move costs the same as before on a PC. Not run on Parallels or the Mac: the hardware pointer with these shapes needs both |
| right-click menus | 2026-12-17 20:43 |  |  | Right button or two-finger click opens a menu at the pointer: desktop (new terminal, files, wallpaper, settings), title bar (minimize, full screen, tile, close), terminal (copy, paste), Files (open, rename, copy, trash; put back and delete with a question), other Gio apps an Edit menu (cut, copy, paste, select all). Host tests for routing and placement. Not tested on the Mac yet; needs a native boot and a person to right-click each place. gomium left out (ChromiumGo will replace it). |
| scale-3 top-bar clock layout (notch-safe) | 2026-12-20 22:49 |  |  | Fixed scale-3 top-bar clock clipping and workspace overlap in kernel/wm/gdlbar.go (capped bar --font-size against TopBarH, added containerOverflows check to boxFits, added dropWorkspace fallback for bar-omarchy) + TestBarClockFitsAllScales across scales 1-3 on 3456x74 notched Retina; also added P-core HID5/SCTLR/TCR/MAIR readout and copy/off128/unroll64/align128 diagnostics to TestMemBW; 3x tests, nofakes, go vet, and applem1 build pass |
| second monitor on any side, rotated | 2026-12-17 04:59 |  | 2026-12-17 17:47 | TestDesktop: left, above and below each reached by moving the pointer off that edge of the panel; turned 90, 180 and 270 (pictures kept as 'selftest displays turned N'). Nobody has used it by hand yet. |
| style and wallpaper from godeep.db | 2026-12-08 22:58 |  | 2026-12-09 | User's report of a 12-09 native boot (docs/Wow2026-12-09.txt): 'visually gorgeous. I feel like I'm in Omarchy now'; boot time not logged. Not yet seen on Parallels. |
| style sheets (.gss) | 2026-12-02 |  |  | Host tests only; not yet looked at. |
| tap-to-click, right-click context menus, and tray.icon IPC | 2026-12-21 07:40 |  | 2026-12-21 07:54 | Confirmed natively on M1 Pro (192.168.4.200, slot-b, ca138d2c): tray set status 'GoDeep Ready' published live pill to desktop top bar via tray.icon IPC and tray list verified it; tap-to-click and expanded right-click context menus running natively |
| top bar in the style's font with Nerd Font icons | 2026-12-09 06:48 |  | 2026-12-09 | Seen on a 12-09 native boot per the user (docs/Wow2026-12-09.txt). Asked: remove Mavgo from the bar, keep the gopher lion; Super+` opens a System Panel with a menu. Not yet seen on Parallels. |
| tray menus | 2026-12-15 05:48 |  |  | Volume, now playing, quiet and the clock open from the bar; the Wi-Fi and Bluetooth menus have their own row. The pills are in the 2026-12-17 09:31 boot's pictures; no picture of an open tray menu from the Mac yet. Other programs can't add a tray icon. |
| wallpaper colors | 2026-12-24 04:38 | n/a |  | Lossy WebP wallpapers have their full colors: white was shown as 235 and black as 16. The Files preview and view use the same decoder now, pkg/pic, and so does the browser. Not tested on Parallels or the Mac. |
| wallpaper screen copy (fast decode) | 2026-12-09 05:30 |  |  | omarchystyle stores NAME.screen.webp (lossy q90) covering 3456x2234; desktop decodes it first: 115 ms vs 691 ms on Omarchy for 0-liftoff.webp. Not timed on the Mac yet. |
| window contents drawn without what they cover | 2026-12-16 16:09 |  | 2026-12-16 16:09 | Boot 12: 1.4 ms to draw a 1080p window's frame on the Mac. It used to paint the desktop and the frame's gradient under every window's contents first; big copies use all cores now. Same pixels as before (host test). |
| window overview (Mission Control) | 2026-12-16 20:45 |  | 2026-12-16 23:47 | Live windows and workspaces, picture looked at; the names under the last row, cut off on boot 30, are whole on the 2026-12-17 09:31 boot. |

## `linux-app`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| Notes page in the Banquet bar frame | 2026-12-10 17:07 |  |  | kernel/hostipc_notes.go + views/notes.qml: navigator of notes (newest first, filter), editor that saves as you type to godeep.db (same rows as the shell's notes), Banquet addresses notes/, notes/ID, notes?words; + New (Ctrl+N), Delete asks twice. Seen live on Omarchy via make linux-run; 18 Qt tests pass offscreen. Windows/macOS templates not written yet. |
| native window |  |  |  | Fixed the qt.qpa.services warning 'Failed to register with host portal: Connection already associated with an application ID': setDesktopFileName now comes before QGuiApplication is built, so Qt registers the app id with the portal before its theme's first portal call (Settings.ReadAll). Seen with dbus-monitor on Omarchy: Register is now the first portal call. |
| window | 2026-12-10 06:09 | n/a | n/a | The window has Files, Devices, a vitals strip and per-process goroutines. Pages are hub, shell, files, procs, devices, logs, focus. linux-app/bin/test: 17 passed against a real private-runtime daemon, including a volume click and back. godeep-ui is open on this Omarchy session. Monospace is an installed face (JetBrains Mono). |

## `mac-app`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| monospace menus with SF Symbols | 2026-12-10 11:55 |  |  | Every AppKit NSMenu (status item, app, Edit, Go, Window) gets monospacedSystemFont at the menu size and an SF Symbol per item; the stats view is monospaced; the SwiftUI window uses fontDesign(.monospaced); the Run page's History/Try menus have icons. Not compiled or run: written on Omarchy without Swift; needs make macos on the Mac. |

## `net/bluetooth`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| live scan, auto-load bonds, and Gio pairing UI | 2026-12-13 12:38 |  |  | Fixed MX Master 3S reconnect & visibility: GoBoot kboot/adt.go now locates /arm-io/apcie/pci-bridge0/{wlan,bluetooth} calibration blobs (as well as /arm-io/{wlan,bluetooth} + walk fallback); ScanStream holds keeper during active LE scan so BCM4387 doesn't collide with OpLECreateConn/syncResolving; btUseStore avoids pinning to temporary memfs while NVMe mounts and always upgrades on real GODEEPDATA; bt ui preserves keeper autoconnect when bonds exist; top-bar pill displays connected device name + battery (e.g. MX Master 3S 90%); 50x -race and GOOS=godeep arm64 build pass; not yet verified on real Mac (needs next native boot) |
| radio on/off and rename | 2026-12-17 04:37 |  | 2026-12-17 05:29 | TestBluetooth: 22 devices found, off and on, 21 found again; with a mouse connected in the boot before. Renaming isn't tested. |

## `net/netstack`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| DHCP, sshd listening | 2026-11-26 12:05 |  | 2026-12-05 12:37 | 18:34 native boot: sshd saw a TCP connection from 192.168.4.40 (no auth passed yet); no completed remote session yet. |
| fixed address and DNS per network | 2026-12-17 04:37 |  | 2026-12-17 05:35 | TestWiFi: the lease's address as a fixed one and back to automatic, other name servers and back, the internet reached each time. |
| loopback (localhost) | 2026-12-24 15:24 |  |  | 127.0.0.0/8, ::1, localhost and *.localhost reach this machine over TCP and UDP, for programs of godeep and for Go's net package, also with no network. gVisor drops what comes from outside for these addresses. Host test (TestLoopback); selftest TestLoopback checks it on the machine and is not run yet, nor was it tried from another computer. Left: IPv6 is for ::1 only, and a program that listens on every address isn't found at ::1. |

## `net/tailscale`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| tsnet on the Mac (control login) | 2026-12-09 15:17 |  |  | No longer started at boot: 'tailscale auto' left NativeAutorun because Up blocks until the control server answers (up to 15 s + login). Run tailscale auto by hand after boot. Earlier: native boots 12-09 16:03 and 18:34 reached the control server, state NeedsLogin. |

## `pkg/aac`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| AAC-LC decode | 2026-12-16 15:55 | n/a | n/a | Pure Go, every target. Equal to ffmpeg's decoder within 2e-6 on 13 streams (8 to 96 kHz, mono to 5.1) and the sound of phone and screen recordings; noise-coded bands are random by design and equally loud. HE-AAC plays its lower half only; no coupling channels. |
| AAC-LC encoder | 2026-12-17 09:21 |  | 2026-12-17 09:31 | The sound of a film recorded on the Mac at 09:34 decodes in ffmpeg without an error, 236 frames; it was nearly silent because of the microphones' level. On the host ffmpeg decodes a test signal at 34.9 dB, 1.5 ms a frame. Left: short blocks, stereo. |
| HE-AAC, versions 1 and 2 | 2026-12-24 09:52 | n/a |  | The high half of the spectrum (SBR) and stereo made of one channel (parametric stereo), told by the configuration or found in the frames. Checked sample by sample against Google Chrome's decodeAudioData: 135 dB on Chromium's two test files, and about as near on streams made at random for the rarer options, except the phases in the lowest bands, where Chrome departs from the standard, and the first frame's fade-in. The player in Gomium and the shell's video command use it, and canPlayType and isTypeSupported say so. Not on the Mac yet |

## `pkg/banquetframe`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| Banquet bar frame (shared Gio app window) | 2026-12-10 16:35 |  |  | One Model, two renderers: Gio (Frame) for godeep's desktop and QML (qml/frame.qml via View/Data/Input) for the Linux window. First user: the Notes view in godeep-ui (Ctrl+8). Qt test grabs it offscreen against a real daemon; seen running in make linux-run on Omarchy. Gio side not yet used by an app or seen on Parallels/Mac. |

## `pkg/bootslot`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| slot logos: lab coat on dev slots | 2026-12-11 19:50 |  |  | Dev slots (latest, slot-a, slot-b) draw the lab-coat gopher (assets/logo/m1n1-dev.logo from assets/labcoat.png, tools/mklogo); stable keeps the plain gopher. Wired into native.sh, godev native self-host and shell slot install; m1n1 and GoBoot both draw the payload. Payload checked by rendering it back on the host. Not seen on a native boot yet; needs the next make native. |
| slot-a <-> slot-b A/B boot slot ring | 2026-12-09 |  | 2026-12-21 07:54 | Full A/B ring verified natively on M1 Pro (192.168.4.200): booted legacy/latest -> slot install slot-a -> clean SMC reboot into running: a -> slot install slot-b (ca138d2c) -> clean SMC reboot into running: b (target: slot-a, active: slot-b) with 0 PMU boot errors |

## `pkg/cap3d`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| memory read speed measurement | 2026-12-23 13:01 | n/a |  | MeasureByteReadMBps reads for at least 10 ms and divides by that time, so a coarse clock (Windows) no longer gives 0 or a wild figure. The package's tests pass 50 times on the Windows PC and it compiles for godeep/arm64; not run natively yet. Drafted by Qwen (local), reviewed and fixed by Claude. |

## `pkg/compositor`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| night color and zoom | 2026-12-16 20:45 |  |  | Boot 29: both switch on and off on the Mac; the filter comes after the saved picture, so a person has to look at the panel |

## `pkg/denoise`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| film noise filter | 2026-12-17 16:07 |  | 2026-12-17 16:55 | Runs in the recorder on the Mac: 2.92 ms a 1080p picture on all cores, film 31.1 Mbit/s (34.7 to 41.7 before at a worse QP). On a saved film x264 at QP 24 goes from 96 to 4.6 Mbit/s. Nobody has looked for ghosts behind movement yet. |

## `pkg/flac`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| FLAC sound | 2026-12-24 11:09 |  |  | own decoder of all of RFC 9639's frames up to 32 bits, right by the MD5 that .flac, Ogg and MP4 files carry; plays from .flac (long ones in pieces, jumps by halves), Ogg, MP4, Matroska and MediaSource in MP4. On the PC 11 files and streams play, jump and end as in Chromium 162; damaged files give errors at most. FLAC of unknown rate changes isn't followed; not heard on the Mac yet |

## `pkg/gdl`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| state precedence: active over occupied | 2026-12-09 06:48 |  |  | Fixed: the active workspace (always occupied) was drawn as merely occupied and hover lost to every state; gdl.States is now weakest first. Test: TestStates with an active+occupied item. |

## `pkg/gioapp`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| Gio apps in Go Mono | 2026-12-10 11:55 |  |  | gioTheme (apps/sh/giodemo.go) and gotable's theme set material.Theme.Face = "Go Mono" (verified as gofont's typeface name); a style's own terminal font still wins in gioTheme. Host build and tests pass; not yet seen on a screen. |
| Gio apps in godeep windows (CPU-drawn) | 2026-12-09 09:17 |  | 2026-12-09 | The demo drew in a native desktop window on 12-09 (user report). Bug: typed text in the text field shows reversed. Not yet run on Parallels. |
| Gio demo by default at a native boot | 2026-12-09 09:36 |  | 2026-12-09 | Removed 2026-12-10 at the user's request: the boot loads nothing ahead of time (Cmd+D opens the demo). |
| a frame carries up to four separate areas | 2026-12-23 21:45 |  | 2026-12-23 22:06 | What a frame changes goes as up to four areas (gpu.Areas) down to the display driver. Mac, d6480f70: full mode, no driver errors that weren't there before; moving a window away and back and opening and closing a menu leave the same pixels in the surface; spinner in full screen 0.3 cores (0.8 before). Left: look png reads the surface, not the two scanout buffers, so flicker on the panel needs eyes |
| dragging inside Gio apps | 2026-12-16 23:46 |  | 2026-12-16 23:47 | Boot 30: a drag in Files works. Before, any drag in a Gio app made Gio's router panic and killed the app |
| draws only the part of a picture that changed | 2026-12-23 21:18 |  | 2026-12-23 21:49 | Mac, b291cc43: a spinner page keeps 0.8 of 10 cores busy, was 2.5 to 2.8; toBGRX and blit are 2% of the profile, memmove 41%. After typing, moving, hovering, scrolling and switching tabs the window equals the same window drawn whole. |
| draws only what a frame changes | 2026-12-23 18:17 |  | 2026-12-23 18:28 | On the Mac Gomium on a still page went from a full core (9.9 s of samples in 10 s) to 0.13 s, and a letter in the address bar shows after 56 ms (median of 20, seen over the desktop stream, whose frames come every 28 ms or more). Scrolling pkg.go.dev down and back gives the same picture to the pixel. A frame draws and presents only what differs from the last one, on several cores if it is large, and a frame that changes nothing draws nothing. Typing in terminals and page fields is not timed yet |
| letters typed right after a click or shortcut | 2026-12-24 04:08 |  |  | Letters that waited together with Cmd+L, a click or a caret key while a frame was slow went to where the focus was before, and were lost; the app now sees the first ones before them. Reproduced and fixed in a host test with Gio's own router and editor. It fits the address typed into a just opened window that never showed on the Mac; not seen there yet. |
| scrolling a page copies less | 2026-12-23 22:00 |  |  | The page's picture slides in a taller buffer instead of being shifted for each frame, and the painter draws in strips that fit a core's cache, with faster copy loops: 31 ms of processor time for a whole window at 3456x2100 down to 11.5. A steady scroll of Wikipedia's Go article on the PC: 146-168% of a core down to 103-123%. Left: four more whole-window copies on the way to the Mac's display; the page is laid out again when its table of contents marks another section. Not run on the Mac yet. |
| speed of whole-window frames | 2026-12-24 04:08 |  |  | The cores that draw a window's strips skip paths outside their strip, and comparing pixels goes four at a time: a frame of the Mac panel's size with a new page picture takes 2.2 ms on 4 cores of the PC, from 4.0. Same pixels in a host test of random shapes in strips. Not measured on the Mac. |

## `pkg/gooutside`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| discovery | 2026-12-09 12:25 |  |  | Peers on one host see each other (TestGoShareLoopbackDiscovery, -count=20; beacons also to 239.255.56.45). 12-09 native boots: gooutside listens on udp :5640 and goshare on :5644; no peer seen from the Mac yet. Not seen on Parallels. |
| discovery: two peers on one Mac |  |  |  | macOS needs SO_REUSEPORT for a second bind of DiscoveryPort (Linux keeps it off); with it both sockets get every multicast and broadcast (checked with a probe on this Mac). TestGoShareLoopbackDiscovery passes 20x under -race on macOS. Linux behaviour unchanged, not rerun on Linux. |
| host agent bridge and live secrets fetch | 2026-12-19 08:54 |  |  | StreamAgent (11) runs allowlisted host CLI (agy/claude/grok -p) and streams NDJSON text back to native godeep; StreamSecrets (12) syncs newer secrets/OAuth/config gated by mTLS Ed25519 key, same-user Tailscale, or loopback; TestAgentStream and TestSecretsStream pass 50x -race over real QUIC loopback; not tested from native Mac boot yet |
| injected keys reach terminals | 2026-12-23 19:32 |  | 2026-12-23 19:47 | On the Mac all 30 sent keys appeared in a terminal. Keys sent over GoOutside (Key, and the remote desktop's) also type their bytes, as a keyboard's do. Which bytes is host-tested; |
| input marked as a program's | 2026-12-24 15:19 |  |  | a desktop stream whose config says program (or a click in the viewer with program: true) counts for navigator.webdriver like look, and a person's remote input doesn't. Host tests on the stream and on what the desktop is given; not run on the Mac. Left: our test tools must set it. |
| native link | 2026-12-15 11:59 | n/a |  | TestNativeConnectivity dialed 192.168.1.61:5640 from this Windows dev station and read proc:/version: godeep 0.1.0 godeep/arm64 go1.27.4 GOMAXPROCS=10. go test -tags gooutside -run TestNativeConnectivity ./tests/gooutside/. A hosted peer is rejected. |
| remote desktop | 2026-12-09 19:25 |  |  | The GoOutside viewer (127.0.0.1:5645) shows StreamDesktop frames and sends a click back, scaled to the screen. Windows GoDeep Screen page connects and displays the frame. Host tests: a click is delivered over QUIC and the viewer scales it. Not shown against the Mac from this PC. Not run on Parallels or a native boot. |
| server keeps its key | 2026-12-24 12:58 |  |  | The key, file sharing's identity and its trusted devices are read once the real GODEEPDATA is mounted, never from the volume in memory that has its name before; the boot waits up to 0.5 s for a disk that is starting. Not run on the Mac since. Left: clients that remember the key. |

## `pkg/hostipc`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| protobuf | 2026-12-09 10:54 |  |  | Windows GoDeep.Checks built and ran here: 80 passed, including tty.open (the shell printed a command), proc.list, and vfs.read of a file just written. The iOS embedded kernel test opened a shell, listed processes, and read a file. Mac GoDeepChecks now does that vfs write and read; it was not built here. Not seen on Parallels or a native boot. |

## `pkg/jxl`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| JPEG XL | 2026-12-24 17:41 | n/a |  | JPEG XL decoder in Go: lossy and lossless, alpha, animation, HDR, patches, splines, noise, files cut off at their end. Shows in pages, in the picture element and through ImageDecoder. Of Chromium's 63 test files 61 look as in Chromium 162; left: the table of CMYK profiles, and a 16 bit file that Chromium shows as nothing. Damaged files give an error or a picture. Accept headers don't name it yet. Not seen on the Mac yet |

## `pkg/machw`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| M1 Pro 1-to-1 built-in hardware SQLite table and live boot sync | 2026-12-14 10:55 | n/a | 2026-12-19 09:27 | Native boot agy-1797690359 logged machw: updated 173 built-in hardware status rows in godeep.db; godev hardware pull synced 174 rows into docs/mac/hardware.db and docs/mac/Hardware.md (123 of 236 confirmed natively, 0 failed, 1 untested) |
| hw trace | 2026-12-14 15:26 | n/a |  | logd appends each driver d.Logf line to hw_trace (boot_id, t_ms, device, line) on the same flush as log.txt. A driver still starting stays starting, and last_boot_state is that last line. pcie0's first line records the ADT bases and tunable sizes. hw trace [device] prints the newest boot. Host tests pass. Not booted. |
| per-hardware Go tests and human-visible demos tracked in SQLite | 2026-12-14 12:48 | n/a |  | Deleted tests/native/hardware_test.go which replayed saved hardware.db confirmed statuses without checking the live boot log; real native boot verification lives in tests/native/native_test.go |

## `pkg/mp4`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| MP4 writer, fast start | 2026-12-17 09:21 |  | 2026-12-17 09:31 | A 5 s film recorded by hand on the Mac at 09:34: ffmpeg decodes all of it on the host without an error, 1920x1080 H.264 High with 150 pictures, and AAC. It also played to its end on the Mac. |
| MP4, MOV and M4A files | 2026-12-16 15:55 | n/a | n/a | Tracks, sample places and times, edit lists, rotation, decoder configurations; agrees with ffprobe on every sample of 41 files. No fragmented files. Not wired to the player yet. |

## `pkg/nfs3`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| pure-Go read-only RFC 1813 NFSv3/MOUNTv3 server | 2026-12-20 11:14 |  |  | passes loopback -race -count=50 + 5x live macOS kernel mount_nfs TestMacOSMount; read-only by design |

## `pkg/panel`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| house look for every Gio app | 2026-12-17 06:13 |  | 2026-12-17 06:30 | Settings' Wi-Fi pane and windows looked at in pictures from the 06:30 boot, and the user said it looks good |

## `pkg/pic`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| BMP | 2026-12-24 15:58 | n/a |  | Own BMP decoder: 1 to 32 bits, bit masks, alpha, RLE4, RLE8 and RLE24, OS/2 headers. Many files didn't show before. All 96 test files are the same as in Chromium 162. Color profiles in BMP are not read |
| pictures of moving files | 2026-12-24 15:06 | n/a |  | Decodes the pictures of GIF, animated WebP, PNG and AVIF one at a time from the file. Compared with Chromium 162's ImageDecoder on 61 of its test files: pictures, times and loop counts agree except one PNG with a damaged color table. GIFs whose first picture is smaller than the screen have the right size; animated WebP showed nothing before |

## `pkg/prores`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| software ProRes decode | 2026-12-16 09:05 |  |  | Go decoder for progressive 4:2:2 and 4:4:4; every sample within 1 of ffmpeg's on two frames, 1.2 million fuzz inputs. Not wired to a player yet; no interlaced frames or alpha. |

## `pkg/settings`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| config documents | 2026-12-10 08:46 | n/a | n/a | csv and txt are projected by doctree too (same shapes as mksqlite's: csv header row names the columns, txt one content row per line; all TEXT). mksqlite's converters package is no longer imported: it blank-imports modernc.org/sqlite, which has no GOOS=godeep port, and broke the bare-metal kernel build since 9b348ca1. doctree tests -race -count=50 pass; applem1 kernel builds again. Not run on Parallels or a native boot. |
| names of the browser's areas of settings | 2026-12-24 13:04 |  |  | The areas of browser_settings have names that say what they are: gomium_identity (Gomium's own name, before: own), browser_identity, client_hints, preference, site_permission, permission_answer, network_quality, compared_with. The table browser_areas and a column of the view chromium162_vs_gomium162 say what each is about. Changed values keep under the new names. Host tests only. |
| passwords of web sites | 2026-12-24 16:52 |  |  | web_secrets encrypted with a key that Windows protects (DPAPI) and that no longer goes into images or to other machines; form address, field names, last use and never-for-this-site beside it. A password kept with the old key is encrypted again on first use. On GoDeep nothing protects the key yet (no driver for the Secure Enclave). Host tests on Windows; not run on the Mac. |
| pictures in godeep.db are WebP | 2026-12-09 06:10 | n/a | n/a | Rule: convert only when no worse and smaller. WebP kept as is; PNG to lossless WebP when smaller (all 3 here); JPEG kept (lossless WebP 4.6x bigger). Encoder github.com/deepteams/webp, chosen by benchmark (docs/os/StyleSheets.md). Screen copies lossy WebP q90. |

## `pkg/speech`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| text to speech (formant synthesizer) | 2026-12-16 20:45 |  |  | Spelling rules and samples have host tests; nobody has heard it yet |

## `pkg/uiview`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| empty-ui-container | 2026-12-14 11:00 |  |  | Root app view (xaml/swiftui/qml) with sys event subscriptions; windows-app stripped to empty GoDeepView container and built+checked (34/34); mac-app stripped to empty GoDeepView container (not compiled on Windows) |
| native views from templates | 2026-12-10 04:39 |  |  | Files and Devices join Focus as views godeep renders for every native UI. All three markups render; the Qt host on Omarchy loaded both against a real daemon (a volume click changes the listing, Volumes returns, devices/ports/features render). WPF GoDeepView and SwiftUI DocView/ViewDoc are still not compiled here (no .NET or Swift); needs a Windows build and a Mac build. iOS has no Focus page yet. |

## `pkg/vp8`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| VP8 video | 2026-12-24 04:06 | n/a |  | A decoder in plain Go (key pictures from golang.org/x/image/vp8, prediction from earlier pictures added), which Gomium's pages play VP8 WebM with. Every picture of 11 libvpx clips is libvpx's own, checked by checksum. About 1 ms a 304x224 picture on the PC. Not tried on the Mac. Left: it decodes on one core |
| damaged pictures are refused | 2026-12-24 14:38 |  |  | Partitions that are empty, cut short or read past their end are an error as in libvpx and Chromium 162; before, a wrong picture was shown. The reference clips decode as before |
| encoder | 2026-12-24 17:01 | n/a |  | VP8 encoder in Go: intra and inter pictures with motion search, holds the bitrate, 1280x720 in 14 ms on the PC. Our decoder and Chromium 162 read it. Left: golden and altref pictures, more than one thread |

## `pkg/vp9`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| profiles 1 and 3 | 2026-12-24 22:33 |  |  | 4:2:2, 4:4:4, 4:4:0 and RGB with 8, 10 and 12 bits, in software. 16 test streams of Chromium decode to the same pictures as in Chromium 162, but 4:4:0 was not compared. Tested with damaged input |

## `pkg/vp9/soft`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| 1080p on the Mac | 2026-12-24 10:52 |  | 2026-12-24 13:33 | selftest TestVP9 measures it, silent and without the hardware decoder: the time of a 1080p picture on one core and on all, with the checksums, then a Gomium window in the mode chromium162 on the real display with 1080p at 30 and at 60 pictures a second, which fails below 95% of them. Not run on the Mac or Parallels yet. The same page on the PC, in a window of 1280x887: 630 pictures at 30 with 3 left out, 1260 at 60 with 13 left out Mac, b64bc650, 12-24 13:34: TestVP9 passes: 10.9 ms a picture on 1 core, 6.6 ms on 10; 30.1 and 60.0 pictures a second in a window, 0 left out. |
| VP9 in software | 2026-12-24 10:43 | n/a | 2026-12-24 13:33 | Profiles 0 and 2 on several cores, without unsafe code. Every picture of the ten clips, of Chromium's two test files with known sums and of 720p and 1080p clips encoded and decoded by Google Chrome is the same to the last bit; damaged streams give errors, never panics. On the PC a picture takes 10 ms (720p) and 26 ms (1080p) on one core, 3 and 7 ms on all. Gomium plays VP9 with it from files and MediaSource, in WebM and MP4, wherever the hardware decoder is missing or not to be used. Where that decodes H.264, sites are still told to stream H.264. Not on the Mac yet Mac, b64bc650, 12-24 13:34: TestVP9 passes, each picture's checksum right. |

## `pkg/web`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| 64 MiB HTTP subresource LRU cache, singleflight, 128-conn pool, and expanded tracker blocklist | 2026-12-21 17:59 |  |  | Added thread-safe 64 MiB / 1024-entry HTTP subresource LRU cache (FromCache=true, bypassing HTML/Set-Cookie/no-store/redirects), singleflight concurrent GET deduplication, 128/16/16/90s connection pool tuning, and expanded analytics/ad/telemetry blocklist in pkg/web/fetch (protecting Google/GitHub/YouTube auth & asset hosts); verified 3x across pkg/web/fetch and pkg/web/content |
| Blink UA stylesheet, logical CSS, and layout parity | 2026-12-21 16:05 |  |  | Aligned pkg/web/css/ua.go with Chromium Blink html.css, added CSS logical properties, border-color expansion, var() border width, font-size:0 collapse, intrinsicGridWidth for flex-grid buttons, table 100%-col & vertical-align, and block margin collapsing; verified against local Chromium webref: GitHub 24.63%->16.36%, Wikipedia 21.01%->18.37%, HN 9.92%->9.24% |
| Brotli/zstd/gzip decode, 64KB buffers, DNS cache, rel=preconnect, and idle-EOF retry | 2026-12-21 18:57 |  |  | Added Caddy-style stdlib net/http upgrades in pkg/web/fetch/transport.go: Accept-Encoding gzip+br+zstd auto-decompression, 64 KiB read/write buffers + tight TLS/header timeouts, 5-min DNS cache, HTML <link rel=preconnect/dns-prefetch> socket warm-up, and 1-shot retry on stale keep-alive EOF; verified 3x across pkg/web/fetch and pkg/web/content |
| CSS mask-image, SVG use/symbol, WebCrypto wrapKey/unwrapKey, and WebGL software rasterizer | 2026-12-22 10:33 |  |  | Implemented CSS mask-image/-webkit-mask-image alpha masking (Wikipedia Codex icons render cleanly), SVG defs/symbol/use expansion, SubtleCrypto wrapKey/unwrapKey with RFC 3394 AES-KW and AES-GCM, and WebGL 1.0 software rasterizer wired to canvas readPixels/toDataURL; all pkg/web tests pass |
| Chromium CSSOM (758 properties, CSS.supports) and subresource Referer parity | 2026-12-21 16:09 |  |  | Matched local Chromium's exact 758 element.style CSSOM properties and Blink -webkit- aliases (cssom_props.txt, cssom.go), value canonicalization, and full CSS.supports(not/and/or/selector/font-tech); added strict-origin-when-cross-origin Referer headers for stylesheets, scripts, images, modules, and iframes (HN Referer netdiff -> 0); verified 3x across pkg/web/js, fetch, content, and webref |
| Google accounts.google.com JS ordering, KeyboardEvent keyCode, and browser identity fidelity | 2026-12-21 17:40 |  |  | Fixed dynamic async=false script insertion-order execution (ReserveInOrder), KeyboardEvent keyCode/which/code for Enter submit, navigator.userAgentData/vendor, [native code] built-ins, window.chrome, Notification, and Intl timezone; accounts.google.com now loads with 0 jserrors and sends real batchexecute lookup on Next/Enter (server-side /v3/signin/rejected risk check still pending in pkg/web/fetch); verified 3x across pkg/web/js and pkg/web/content |
| Real Polymer/YouTube hydration (document.all, Custom Elements v1, TrustedTypes, CSS ::before/::after) | 2026-12-22 07:21 |  |  | Implemented HTMLAllCollection/document.all, Custom Elements v1 nested upgrade stack + attributeChangedCallback/importNode/ShadowRoot connectedCallback, W3C TrustedTypes sink introspection, CSS ::before/::after pseudo-element matching & layout boxes, 10s wall-clock settle budget, and removed un-decodable image/avif from Accept; real unmodified www.youtube.com & search hydrate Polymer m=late,app with thumbnails and 0 uncaught JS errors; verified by go test -count=3 and nofakes |
| default Accept-Language en-US (fix accounts.google.com zh_CN) | 2026-12-21 16:59 |  |  | Overrode imroc/req ImpersonateChrome/Firefox/Safari default Accept-Language: zh-CN to en-US,en;q=0.9 in pkg/web/fetch/fetch.go; verified accounts.google.com renders crisp English Sign-In (zero missing-glyph boxes) and 3x TestDefaultAcceptLanguageEnglish |
| element.style holds longhands, shorthands read and written as in Chromium | 2026-12-24 21:31 | n/a |  | A shorthand that a script sets is taken apart (cssomparts.go) and put together again for cssText and getPropertyValue. gapcheck suite shorthands: 2,908 of 2,920 answers as Chromium's, from 866. Not run natively. Left: mask-mode lists, grid auto-flow orders, animation-range 0 |
| event attributes (onclick=...) | 2026-12-22 21:04 |  | 2026-12-22 21:10 | On the M1 Pro the onclick light bulb on w3schools' JavaScript page turns on |
| pre keeps to HTML's first-newline rule | 2026-12-23 23:56 |  |  | The fast parser kept the newline after <pre> and carriage returns; it now drops the first and normalizes the others as x/net/html does. Unit test in pkg/web/dom |
| remove github.com/imroc/req/v3, switch to stdlib net/http everywhere | 2026-12-21 18:42 |  |  | Deleted github.com/imroc/req/v3 from go.mod, go.sum, pkg/web/fetch, apps/gomium, and apps/sh/browse.go; replaced with stdlib net/http + http.Transport (HTTP/2, 128/16 pool, English Accept-Language, SameSite cookies, LRU cache, and BlockTrackers=true in desktop Gomium); verified 3x across pkg/web/fetch and apps/gomium |

## `pkg/web/content`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| CSS animations in a newly opened window | 2026-12-23 22:18 | n/a | 2026-12-23 23:36 | Animations of a page with scripts begin in a window that was there while it loaded: the first picture was styled before the scripts had a runtime, and those animations were lost until a resize (seen on the Mac, 1 frame a second). They begin after the page's own scripts, which hear animationstart, once. Transitions had no such gap. Window test that draws from the start, as the Mac does. Mac, 6e2afb83: the animation moved at once in a new window that was not resized. |
| CSS stylesheet Referer, mask-image CORS & HTML preload scanner | 2026-12-22 14:14 |  |  | Tracked external stylesheet source URLs so CSS url(...) assets send stylesheet Referer under stylesheet Referrer-Policy (Wikipedia 0 Referer/Origin mismatches, 39/44 hops matched; HN 6/7 matched, 0 matched-hop diffs); added HTML preload scanner + URL-matched webref netdiff; verified by go test and nofakes |
| Changed text repaints only its part | 2026-12-24 03:56 |  |  | A script that writes other text into an element, such as a video player's time four times a second, has only what is around it laid out and painted again, if the rest of the page keeps its place. Before, the whole page was laid out and painted, 11-16 ms each time on the M1 Pro with a video open. 400 random pages give the same layout and picture as a full one. Seen on the PC only; not measured on the Mac. |
| Client redirect following (location.replace & meta refresh) | 2026-12-21 21:47 |  |  | LoadWithOptions follows up to 5 immediate JS location.replace/reload and meta refresh redirects preserving cookies (unblocks Google SearchGuard redirect); verified by go test -count=3 |
| ES module CORS Origin & network trace parity | 2026-12-22 07:32 |  |  | Routed ES module imports through fetchSubresource with CORS mode/Origin/Referer headers, recorded Origin on NetworkEntry, and wired Origin into tools/webref NetHop; verified via pkg/web/content and tools/webref tests. |
| ES module importer Referer propagation | 2026-12-22 10:08 |  |  | Tracked importing ES module URLs in esmImporter and passed them through fetchSubresourceWithReferrer using document Referrer-Policy so dynamic/static module imports send importer URL Referer. |
| First picture and length before playing | 2026-12-23 19:21 |  |  | Video and audio elements load their length and first picture when they appear (preload metadata, 4 MB at most), then rest without a decoder; preload=none waits, a poster stays until play, and the next <source> is tried when one fails. Host tests on the PC only; not tested against the Mac's decoder; needs a page with a video there |
| Frames in frames, and frames closed to scripts | 2026-12-23 20:58 |  |  | top is the outermost window in nested frames. Pages of another origin, after redirects too, and sandboxes are closed to scripts both ways (tests with two real origins). Hidden same-origin frames keep running, as in Chromium. A failed picture with a set size cuts off its text. Not seen on the Mac yet |
| Goroutine-backed Service Workers | 2026-12-22 10:51 |  |  | Service workers run as Chrome's do, each in its own worker: install, wait, activate, skipWaiting, claim, update and unregister, messages with ports, clients, importScripts, and fetches and frames of the pages they control. Pages and workers of an origin share one set of caches (Cache API), and the web's own rules for what matches a request hold. Host tests and the shared web tests, run on Windows; not run on Parallels or the Mac. Left: a page opened in a tab doesn't go through its service worker, registrations and caches last only while the browser is open, navigation preload keeps its settings but sends nothing, no push or background sync. |
| In-page video and audio (MediaSource) | 2026-12-22 21:06 |  | 2026-12-22 21:10 | On the M1 Pro with dd311d32 a page's play() showed a 320x176 H.264 clip decoded by AVD (251 pictures, 0 resets), with pause and seek; the speaker output ran while it played, but nobody listened to it. Pages are told H.264 yes, AV1 no. Heap about the same before and after |
| Long WebM, Ogg and MP3 files | 2026-12-23 20:26 |  | 2026-12-23 21:02 | Mac, 8a9dcf01: selftest TestPageFiles plays a 1,198 s MP3 in parts, begun 132 ms after it was opened. Long WebM and Ogg files not tried there. |
| MP3 and AAC without a container | 2026-12-24 08:56 | n/a |  | A page can feed MP3 (audio/mpeg) and AAC with ADTS headers (audio/aac) to a SourceBuffer: the frames go one after another, with ID3 tags, station headers and the encoder's note left out, as in Chromium's MPEGAudioStreamParserBase. .aac files play too. Buffered ranges, timestampOffset, mode and the answers of canPlayType and isTypeSupported for these types are the same as Chrome's. web-platform-tests media-source: 530 of 601, 514 before. AAC Main, MPEG 2.5 and MP2 aren't decoded. Not on the Mac yet |
| MP3 sound inside MP4 files | 2026-12-24 06:00 | n/a |  | An MP4 whose mp4a track holds MP3 (object types 0x69 and 0x6B) plays with sound; it was handed to the AAC decoder, which refused it. The frames of a remuxed file are those of the MP3 itself, and a page plays it (TestMP3InMP4, TestMediaFilesPlay). canPlayType and isTypeSupported name MP3 as Chrome does, but that mp4a.6b in lower case is taken too. Not tried with H.264 pictures or on the Mac |
| Media element loading and text tracks | 2026-12-24 05:34 | n/a |  | video and audio choose what to load, fail, reload and fire events in the standard's order, and have text tracks: <track> with WebVTT, cues, their events and pauseOnExit. web-platform-tests media-elements: 683 of the 786 subtests that Chrome passes on the same PC, was 454. A page with a captions track writes what it writes in Chrome (TestTextTracks). window.event is there too. Cues aren't drawn yet. Not tried on YouTube or on the Mac |
| Media in hidden frames | 2026-12-24 07:43 | n/a |  | A frame whose page may not play while it can't be seen (allow=media-playback-while-not-visible 'none') stops its videos when it is hidden or has no size, and refuses play() then, as in Chrome: framehidden.go. web-platform-tests of it: 75 of 76, 4 before. Not on the Mac yet |
| Media player before and between sources | 2026-12-23 22:43 |  |  | play() and currentTime before there is a source count, removeAttribute('src') and load() let go of the old MediaSource, onsourceopen-style handlers are called, duration is known before any data; expected values are Chrome's (TestMediaBeforeSource); not seen on the Mac |
| MediaRecorder | 2026-12-24 17:01 | n/a |  | MediaRecorder, BlobEvent, captureStream of canvases and of video and audio elements: VP8, Opus and PCM in WebM and Matroska, with Chromium 162's events, states and error texts. Chromium 162 plays the files to the end. Not tested with a real camera or microphone, needs the Mac. Left: VP9, AV1 and MP4 (isTypeSupported says no), a canvas's alpha, and Web Audio renders no sound, so a recorded graph is silent |
| MediaSource as in Chrome | 2026-12-24 04:25 | n/a |  | Checks, errors, event order, append windows, sequence mode, live ranges and durations of MediaSource and SourceBuffer follow the standard and Chrome: 445 of the 601 web-platform-tests of media-source that Chrome passes pass on the PC, up from 172. A segment whose tracks aren't those the type names is an error now. Not tried on the Mac. Left: MediaSource in workers, MP3 and AAC streams, and what needs H.264, which the PC has no decoder for |
| MediaSource in workers | 2026-12-24 06:37 | n/a |  | A dedicated worker can make a MediaSource, fill it and hand it to a video element of the page (MediaSource.handle, srcObject). web-platform-tests media-source: 515 of the 601 subtests that Chrome passes, 445 before; most of the rest need H.264, which this PC can't play in Gomium. Its messages and events are Chrome's on a page of our own but for the end after a decode error, where the seek to a shorter duration still finishes (TestMediaSourceInWorker). play() promises now settle even if the playing event pauses. Not tried on YouTube or on the Mac |
| Opus sound | 2026-12-23 19:32 |  |  | WebM and MP4 with Opus (one or two channels) play in the page through pion/opus, within 84 dB of libopus at most bitrates and never under 29 dB; canPlayType takes WebM, MediaSource still MP4 only. Host tests and fuzzing on the PC; not tested on the Mac's speakers; needs TestPageFiles there. WebM files over 32 MB don't play, and over 4 MB show no picture before play |
| Pages fetched ahead: prefetch links and speculation rules | 2026-12-24 20:24 |  |  | Pages can have others fetched ahead as in Chromium 162: link rel=prefetch, in the order of the document and under the page's policy, and speculation rules (lists and rules about links; at once, when the mouse is over a link, or when its button goes down). What came is used once by the tab's next navigation. Compared with Chromium on local servers: 2,337 facts the same. Left: building pages ahead for prerender rules, the header Speculation-Rules, Link headers, links that merely come into view, and prefetched files used again within 5 minutes.  Joined with main at b988cb5b. |
| Pictures of removed elements are freed | 2026-12-22 21:28 |  |  | The page's table of decoded images and canvases holds only elements in the document. A removed element's picture lives as long as the element does and comes back when it is put back. Checked on Windows and compiled for bare metal, no native boot; frees memory in real pages only once package js lets go of removed elements, which is in progress |
| Protected video is refused as in Chromium | 2026-12-24 06:00 | n/a |  | requestMediaKeySystemAccess, mediaCapabilities.decodingInfo with a key system, mediaKeys and setMediaKeys answer as a Chromium without a module for protected video, with Chrome's messages. decodingInfo said yes for WebM with any key system before. org.w3.clearkey is refused too, which Chromium supports by itself: nothing is decrypted here. Not tried on the Mac |
| Quality and format changes in a stream | 2026-12-23 22:55 |  | 2026-12-24 00:58 | changeType goes on in another container (MP4 to WebM and back), a new size is told when its picture is up, and seeking, waiting, canplay, progress and ended come in Chrome's order; one local page run in both gives the same events (TestMediaChangeType); with AV1 on the PC. Mac, H.264 and VP9, 61ac9fd8: MP4 to WebM by changeType, a jump, double speed (60 pictures a second, none left out), running dry and going on all passed on the small streaming page. |
| Refused video appends say why | 2026-12-24 04:33 | n/a |  | A refused append writes one line to the log and the page's console: the reason, the type the page named, and what the initialization segment has. Which segments are refused was compared with Chrome for 118 pairs of ffmpeg-made segments and types with other profiles and levels, as YouTube names them: the same, but that mp4a.67 is taken for AAC. Not tried with YouTube's own streams or on the Mac |
| Scripts across iframes, and document.write | 2026-12-23 20:52 |  | 2026-12-23 21:29 | Mac, d7d2374c: a page changes and reads a srcdoc frame, and document.write into a new frame shows text and runs its script (webterm, page from http). Left: from a page opened as a local file the same script does nothing. |
| Sound of videos in pages | 2026-12-23 18:18 |  | 2026-12-23 18:28 | selftest TestPageSound on the Mac: four beeps of a page video heard 59 ms after their pictures. Closed, replaced and muted videos let go of the speakers, which they held with silence so that the next video had none; failures are shown in the page's console; pictures wait for the speakers' 128 ms. Left: YouTube itself by ear on the Mac |
| Sound without a click | 2026-12-24 08:17 | n/a |  | A page may play sound by itself only as in Chromium: after a click or a key in it or in the page of the same site that led to it, in a frame with allow=autoplay, or on a site where the user, or by Chromium's own list people, often play media (pkg/web/engagement, scores in godeep.db). www.youtube.com is on that list, CNN isn't. Else play() is refused with NotAllowedError, videos without sound play while they can be seen, and an AudioContext starts suspended. Same as Chrome on four test pages. The Permissions-Policy header isn't read, and a frame that is scrolled out of view counts as seen. Not on the Mac yet |
| Speculation-Rules header | 2026-12-24 20:54 |  |  | The header Speculation-Rules loads the rule files that it names, as Chromium 162 (request, priority, order, warnings), and prefetches what they say. Compared on local servers: 2,515 of 2,516 facts the same; the other is a cookie's timing. The number of redirects before a page is told again where the terminal browser loads it. |
| Streamed WebM (MediaSource) | 2026-12-23 20:42 |  | 2026-12-23 21:02 | Mac, 8a9dcf01: selftest TestPageFiles streams a VP9 and Opus WebM, plays it and seeks. Not tried on YouTube. |
| Styles by how a video plays | 2026-12-24 08:43 | n/a |  | The selectors :playing, :paused, :seeking, :buffering and :muted ask what a video or sound does, at once for a script and in the styles; :stalled and :volume-locked are known and never match. Also: load() takes back the error of a source without an address, a MediaStream in srcObject empties currentSrc, and played covers the whole of a video that loops. web-platform-tests media-elements: 760 of 786, 753 before. Not on the Mac yet |
| Tab through frames | 2026-12-24 03:30 | n/a |  | Tab goes into a frame, through it and out again in both directions, as in Chrome on a test page; it never came out before. Not tried on the Mac. Left: focus() called inside a frame that hasn't the focus |
| VP9 in software in modes without H.264 | 2026-12-24 13:38 |  |  | Also beside a hardware decoder, which isn't given VP9 (the Mac): chromium162 offers VP9 there and software decodes it, a host test says so; TestVP9 passed natively (b64bc650), a page not seen on the Mac yet. The log says which decoder each video got |
| Video and audio files in the page | 2026-12-23 19:13 |  | 2026-12-23 19:28 | On the Mac selftest TestPageFiles passes (1080p60 film: 80 to 86 pictures, 7 left out), and a web MP4 and MP3 play, pause and seek in the page. <video src> and <audio src> play in the page from web and local pages in place of the separate player: MP4, MP3 and WebM (VP9 or AV1), read in 1 MB parts so films of any length start and seek at once; a failed file goes back to the play button and says why in the console; scripts can't fetch file URLs, as in Chromium. WAV and Vorbis have their own row |
| Video at other speeds | 2026-12-24 07:29 | n/a |  | The sound of a video keeps its pitch at speeds other than 1 (WSOLA, as Chromium does it: stretch.go; preservesPitch turns it off), and is in step within 30 ms after a change of speed. Before, it was resampled and got higher or lower. A playbackRate outside 0.0625 to 16 is refused as in Chrome. Not heard on real speakers or on the Mac |
| Video drawn on several cores | 2026-12-23 23:08 |  |  | Each picture is drawn in strips on up to 6 cores, straight to the page's pixel order; a new one has only the video painted again, also one in a line of text; no pictures left out at the start; 1080p to 2560x1440 took 28 ms on the PC and now takes 5; not measured on the Mac |
| Viewport resize dispatches matchMedia change and window resize | 2026-12-22 11:23 |  |  | Wired Page.SetViewport to update css.SetViewport and call __notifyResize (firing matchMedia change listeners and window resize event + flushing canvases) so responsive sites like Facebook mount/redraw desktop layouts on window resize/fullscreen; all pkg/web/content and pkg/web/js tests pass |
| WAV and Vorbis sound | 2026-12-23 19:53 |  | 2026-12-23 21:02 | Mac, 8a9dcf01: selftest TestPageFiles plays beep.wav and beep.ogg for 4 s each. |
| WHATWG bare-origin trailing-slash URL normalization | 2026-12-22 07:50 |  |  | Normalized bare http/https origin docURLs to trailing slash in LoadWithOptions; verified via webref diff https://example.com (netdiff 1 -> 0 divergences). |
| WebCodecs ImageDecoder | 2026-12-24 15:58 | n/a |  | ImageDecoder, ImageTrack and ImageTrackList for GIF, PNG, JPEG, WebP, AVIF and BMP, whole or as a stream, with Chromium 162's tracks, times, formats and error texts. All public image-decoder checks pass that pass in Chromium 162; compared on 60 files. Not seen on the Mac yet. Left: 10 and 12-bit AVIF comes as 8-bit RGB, JPEGs with another color profile come as sRGB and not YUV, CMYK profiles, XBM, JPEG XL, workers |
| WebCodecs sound: AudioDecoder, AudioData | 2026-12-24 13:06 |  |  | AudioDecoder, AudioData and EncodedAudioChunk for scripts, with the player's decoders behind them (Opus, Vorbis, FLAC, MP3, plain numbers; AAC where the mode has it). Same samples as the player's decoders in host tests; 165,000 damaged inputs fuzzed. Not compared with a running Chromium 162 yet; not in workers; Opus of more than 2 channels isn't decoded; video, pictures and encoders are missing |
| WebCodecs: VP9 profiles 1 and 3, AV1 profiles 1 and 2 | 2026-12-24 22:33 | n/a |  | VideoDecoder takes them, and scripts get 10 and 12 bits as they are. AV1 profile 2 was not compared with Chromium 162, which refuses the 12 bit stream that Gomium takes. Videos with 10 and 12 bits in a video element differ by 1 to 3 levels |
| WebCodecs: VideoDecoder and VideoFrame | 2026-12-24 14:38 |  |  | VideoDecoder, VideoFrame, VideoColorSpace and EncodedVideoChunk, with the VP8, VP9 and AV1 software decoders and the colors of libyuv. Of the public webcodecs tests that Chromium 162 passes on this PC all but 13 pass (8 need an encoder, 3 ImageDecoder, 2 a load event of SVG's image). isConfigSupported follows the mode. Damaged chunks fuzzed. Left: H.264 only with an avcC description and never run (needs the Mac's decoder); 10 bit comes out as 8 bit I420; VP9 profiles 1 and 3 and AV1 profiles 1 and 2; not in workers |
| WebCodecs: VideoEncoder and AudioEncoder | 2026-12-24 22:32 | n/a |  | VideoEncoder writes VP8 with one to three layers, AudioEncoder writes Opus in packets of 20 to 120 ms. 866 answers compared with Chromium 162: the same except for what is not written here, which is VP9, AV1, AAC and Opus packets of other lengths. AudioDecoder and VideoDecoder corrected on the way (time of the sound, size of odd pictures, 366 configurations). Tested with damaged input. Not in workers |
| WebM added in pieces | 2026-12-24 00:36 |  | 2026-12-24 00:58 | VP9 videos no longer stop where the page adds more: what is added makes the video longer than its WebM header says, and the picture after the last one of a piece isn't skipped when the guessed length of that one is too long; reproduced with AV1 on the PC. Mac, 61ac9fd8: the VP9 1080p60 page and the VP9 part of the small streaming page run to the end; both stopped on c91e87a0. |
| WebRTC by whole descriptions | 2026-12-24 15:05 | n/a |  | localDescription has the candidates once they are gathered, icegatheringstatechange is told to pages, and connections of one machine find each other by name without mDNS. The check page connects on Windows. Not run on the Mac. Left: sound from the audio graph in the track of createMediaStreamDestination, which is silent. |
| XHTML and SVG documents | 2026-12-23 23:49 |  |  | A document sent as XHTML is read as XML, not as HTML, so styles and scripts in CDATA work; an SVG file opened by its address, or in a frame, is a page with a picture and scripts, not its source. In the shared web tests many style tests compare with an XHTML page. Not done: text in SVG on several lines, percentages of an SVG page. Seen in Gomium's window code on the PC, not on Parallels or the Mac. |
| a mouse that rests over a page that changes | 2026-12-24 22:15 |  |  | Scripts and :hover learn what is under a resting mouse after each layout, as in Chromium: a player's controls that go, a preview that comes. Before, only when the mouse moved. 17 changes of a page give the same events in the same order as Chromium 162. Not yet seen on the Mac. |
| a small change repaints only what is around it | 2026-12-24 04:30 |  |  | A page whose scripts change classes or styles has only the parts around those elements painted again, before and after. The same pictures as whole repaints on 3,500 random pages. Whole still: more than 100 elements, html or body, backdrop filters, columns, another page height, hover and clicks. Also: lines that hang out of a box with a set height are no longer lost when the box itself is out of the window, and the reader's place is kept when only a part is laid out again. Scrolling Wikipedia on the PC: no gain that stands out from the noise. Not run on the Mac yet. |
| autofocus | 2026-12-23 20:27 | n/a | 2026-12-23 21:49 | Mac, b291cc43: Google's email field takes a letter typed without a click. Left: text typed in the address bar while a page loads is replaced by the page's address, and the caret goes to its start. |
| backgrounds with the file of an img | 2026-12-24 15:07 | n/a |  | A CSS background with the address of an img of the page never loaded if the page had scripts |
| blob addresses revoked at once | 2026-12-24 16:07 | n/a |  | Scripts, style sheets, frames, workers and XMLHttpRequest that began from a blob: address load it though the script revokes the address right after, as in Chromium 162; pictures don't, as there. |
| clicks on fixed and sticky bars | 2026-12-23 02:41 |  |  | Boxes that stay in the window (position fixed and sticky) take their clicks, and getBoundingClientRect gives their place, wherever the page is scrolled: once it was scrolled, clicks went to what lay under them. Tested on a local page at several scroll positions, not on YouTube or the Mac yet |
| closing a page while its scripts load | 2026-12-24 05:28 | n/a |  | loadScript and loadInlineModule keep the engine they began with, and Page.Waits asks under a lock: Close took the engine from the page while they read it. Found by the race detector; every other goroutine of the package was read for the same. No race run since the fix |
| compression streams | 2026-12-24 10:59 |  |  | CompressionStream and DecompressionStream give their data chunk by chunk instead of all at the end, and tell data that is cut short from junk after its end, as Chromium 162 does. Tests pass on the PC. Not run on Parallels or the Mac. |
| computed style without a layout | 2026-12-24 01:58 | n/a |  | On a page with container queries, a script that asks for a style gets a layout only if the element is in a container. Style questions on AP's saved copy take 1.2 s instead of 4.0 s of CPU on the PC. Not measured on the Mac yet. |
| console notes on password fields | 2026-12-24 17:21 | n/a |  | Password fields outside forms, missing autocomplete attributes and user names are told in Chromium 162's words, at DOMContentLoaded and load. Left: forms that scripts add later. |
| console notices of headers, links and frames | 2026-12-24 19:45 | n/a |  | What Chromium 162's console says of permissions policy headers, allow attributes, preload links, open sandboxes, document.domain, old app meta tags, entry types that only observers get, response headers that a script may not read and a timer's text is said, the same on a local page; document.featurePolicy has its 79 features. Left: Link headers, icons of manifests, media key and FedCM messages. |
| console texts of security policies | 2026-12-24 16:38 | n/a |  | What a Content Security Policy blocks is told in the console in Chromium 162's words, and blockedURI after a redirect is the address asked for. Left: the line and column, sourceFile of blocked imports, blocked WebAssembly. |
| cookieStore | 2026-12-24 06:18 |  |  | Pages and service workers read, set and delete cookies with cookieStore, and are told of changes, also those by document.cookie and answers. Host test and the shared web tests' sample; not run on Parallels or the Mac. |
| cursor and resize | 2026-12-24 04:30 |  |  | The mouse cursor that a page asks for, resizing a box by its corner, wrong CSS keywords dropped as Chromium 149 does; seen in tests on a PC. GoDeep's own desktop still draws only an arrow |
| deferred scripts | 2026-12-23 21:27 | n/a |  | Scripts with defer and modules run after the whole document, in its order, with document.readyState interactive; they had run in their place. GitLab's module reads what an inline script below it sets. Left: async scripts still run in their place. |
| dialogs and popovers | 2026-12-23 19:15 |  | 2026-12-23 20:15 | On the Mac both open, Escape closes both, and a popover closes on a click outside. Modal dialogs and popovers are over the page in a top layer with a backdrop, and also close by their buttons (popovertarget, commandfor) or a form of method dialog |
| document.fonts.ready | 2026-12-24 05:40 |  |  | The promise waits until the web fonts that the page's text needs have come, and status says loading meanwhile. FontFace objects made by scripts still don't load their file. The shared web tests' sample; not run on Parallels or the Mac. |
| document.write into frames and quirks mode | 2026-12-24 21:33 |  |  | A document that a script opens has a parser of its own that takes the text in pieces and stops behind each script; readyState, events and address as in Chromium 162. The mode of a document comes from its doctype as the standard says (old doctypes are quirks or limited quirks, empty frames are quirks). Not done: what a script writes while the page itself is parsed still goes in as whole tags. |
| downloads never read the document | 2026-12-23 02:08 |  |  | The test now reproduces the crash: 'concurrent map read and map write' on the old code in 3 runs of 3, none in 20 passes with the fix (the first version of the test, in 3ba4b0e4, passed on the old code too). Downloads get a copy made on the page's goroutine and no node; sessionStorage, shared with frames, has a lock. Not yet run on the Mac |
| drop-down lists | 2026-12-23 02:36 |  |  | A <select> shows its option and opens a list: mouse, wheel, arrow keys, typing, Enter and Escape, groups and disabled options, with input and change events. Lists with size or multiple show their options (a click chooses one; no Ctrl-click yet). Text boxes, text areas, check boxes and radio buttons have Chrome's sizes and look, within 1 px in 30 cases but for list boxes' scroll bars. selectedIndex is -1 until an option is chosen (js prelude). Seen on the PC only, not on the Mac |
| dropped elements are freed | 2026-12-24 14:31 |  |  | A page's tables of pictures, videos, styles, edits and wheel listeners no longer keep elements that its scripts dropped. Pinterest's saved page, in a load where React starts over again and again: 196 MB live after 12 s, 1,372 MB after 17 s before. Not confirmed natively. |
| editable areas: Enter and new lines | 2026-12-24 03:43 |  |  | Enter puts in a new line where the page shows them (white-space pre-line, too), breaks lines and not paragraphs in elements shown inline, and splits paragraphs in areas for plain text; queryCommandValue gives nothing for commands without a value. In the shared web tests' sample 10,127 of 10,742 checks on editing pass, from 8,651. Run on Windows; not run on Parallels or the Mac. Left: getComposedRanges, deleting around select elements, styles of inserted HTML. |
| elements as scripts see them | 2026-12-24 03:33 |  |  | Elements can extend built-in ones (customElements.define with extends, is=...). Some 200 attributes that were missing as properties are there, with Chrome's defaults and limits, and the elements that ARIA attributes name. The members of the browser's interfaces are listed (enumerable) as Web IDL says. Host tests and the shared web tests, run on Windows; not run on Parallels or the Mac. URLPattern is there. Left: scoped registries for custom elements, the number of arguments of some functions. |
| encodings and forms | 2026-12-24 01:26 |  | 2026-12-24 01:47 | Pages, scripts and style sheets that aren't in UTF-8 are read in their encoding (byte order mark, Content-Type, meta, the page around a frame, else windows-1252), and addresses and forms are written in it. Forms send their fields in the order of the page, with accept-charset, _charset_ and disabled fieldsets. The load event of a page comes after those of its frames. Host tests and the shared web tests for encodings, run on Windows; not run on Parallels or the Mac. Left: guessing an encoding that a page doesn't name (Chrome does), files in forms. Mac, 92d9dd11: a Shift_JIS frame says Shift_JIS and shows its text. |
| failed requests | 2026-12-24 00:00 |  | 2026-12-24 00:12 | Developer tools show the server's answer under a failed request, and the log gets its reason in standard words without values; binary answers stay whole through a service worker; tested against local servers. Mac, c91e87a0, own test server: the network list shows the server's words under a 400 and a 500, and the log has the status, with the reason when the answer is JSON. |
| file types of module scripts | 2026-12-24 22:52 | n/a |  | Modules, what they import, module workers and worklets take only JavaScript types, and JSON where the import asks for it; classic scripts keep the looser rule. 21 types, 8 ways to load, from blob: and data: addresses give the same as Chromium 162. CSS modules are not there: the engine refuses the type css |
| fonts that scripts load | 2026-12-24 06:49 |  |  | new FontFace really loads its file, from an address or bytes, and document.fonts adds, removes, lists, checks and loads fonts, those of style sheets too, with loadingdone and ready. Canvas text is drawn with the page's web fonts; before it never was. Host test (TestFontFace, 20 rounds); not run on the Mac yet. Left: changing the descriptors of a FontFace after it is made does nothing, and workers have no self.fonts. |
| forgiving data: URLs | 2026-12-24 01:10 | n/a |  | A stray %, spaces and missing padding in a data: URL no longer lose the picture. |
| frames shown while they arrive | 2026-12-24 05:22 | n/a |  | A frame shows its document while that comes in, for the page's own site and others, and the page's load event waits for its end. A site's own error page (404) shows in a frame. document.characterSet is right for documents that come in parts. Tested on Windows against local servers; not on the Mac |
| frames that ask for their size | 2026-12-24 01:18 | n/a |  | A frame without a size that has sent a message is no longer closed at the first layout: the saved page of Google's sign-in button gets its answer and asks for its size, so Continue with Google can appear on other sites. Not tested on a live site or on the Mac yet. |
| frames that go away while they run | 2026-12-23 19:57 | n/a |  | A page that hid a running frame crashed Gomium at the next step of its scripts (seen on Google's sign-in page); the frame now just ends. Not run on the Mac yet. |
| frames use their parent while loading; caret before a placeholder | 2026-12-23 22:35 |  | 2026-12-24 00:42 | Scripts of a frame of the same origin can call the page around it from their first line on, as in Chromium: they run in turns on that page's goroutine, piece by piece; the caret of an empty field is where text would begin, not after the placeholder. Tests on the host; not seen on Parallels yet. A frame's module scripts still hold the page up while they load. Mac, 93a205cd: srcdoc and ordinary frames called the parent while loading; the caret was right in plain, centred, text area and right-to-left fields. caret-color is ignored. |
| frames: a new src or srcdoc loads | 2026-12-24 14:38 |  |  | An iframe in the page whose src or srcdoc a script changes loads it, with the order of Chromium 162 for srcdoc, removal and a new fragment; before, it stayed on the old page. A frame knows its name (window.name) also after going elsewhere, and any number of messages at once between a page and a frame no longer stops both. Compared with Chromium 162 on a page of 16 steps; the load event still comes after the frame's own scripts' messages, not before |
| full screen of the player's own controls | 2026-12-24 12:52 |  |  | two clicks on the picture fill the screen and leave it, one pauses at once or plays after 0.3 s, the button leaves too and has its other icon; the controls and the mouse pointer go 3 s after the last move while a video plays, at once when the mouse leaves; controlslist=nofullscreen turns the button off. TestPlayerFullScreen has it. As in Chromium's source, not compared with a running Chromium 162 yet, not tried in the window or on the Mac. The controls don't fade |
| icons from a shared sheet | 2026-12-24 05:36 | n/a |  | What an svg <use> shows takes its colors, variables and size from where it is shown, not from the sheet: Tumblr's logo and icons were black. An svg in an svg is placed by its own size and viewBox. Same colors as Chrome at 64 places in a test. Not tested on Parallels or the Mac. |
| image load events | 2026-12-23 01:59 |  |  | Pictures in a page's own HTML fire load and error, so pages that wait for them go on (BBC's grey placeholders). Tested on Windows; the window's load event still doesn't wait for pictures. Not seen natively |
| import maps | 2026-12-24 04:31 |  |  | Import maps follow the HTML standard: they count from where they are among the scripts (a script before one made it ignored), with scopes, addresses as names, integrity, several maps in a page and Chromium's errors. A module whose download fails tells its script element. A base element that a script adds or changes counts at once. Host tests, and all import map tests of the shared web tests' sample; not run on Parallels or the Mac. |
| keys of the player's own controls | 2026-12-24 12:43 |  |  | with the focus on a video or sound with controls, left and right jump by a hundredth, Home and End to the ends, up and down change the volume by 5, as in Chromium's source; space and Enter played and paused already. TestAudioControls has them. Not compared with a running Chromium 162 yet, not tried in the window or on the Mac |
| late background pictures | 2026-12-24 05:40 |  |  | A page that comes without pictures now loads the background that a script sets later; it never did. Host test, and the shared web tests' sample; not run on Parallels or the Mac. |
| layout shifts | 2026-12-24 12:20 | n/a |  | PerformanceObserver tells of layout-shift entries with value, sources and hadRecentInput, by the rules of Chromium 162's LayoutShiftTracker; TestLayoutShift. Left: compare the numbers with Chromium on the saved sites; shifts while a button is held aren't kept back |
| lazy pictures and frames | 2026-12-24 15:33 | n/a |  | loading=lazy pictures and frames load once they come within Chromium 162's distances of the window (settings.json5, by connection speed), also in boxes that scroll and in frames, and sizes=auto takes the width they are laid out with; compared with a running Chromium 162, TestLazyLoading. Left: src set before loading=lazy in one task loads at once; not yet seen on the Mac |
| limits read from browser_settings | 2026-12-24 12:51 | n/a |  | Frames in a tab (1000, or a quarter of the memory at 10 MB each; they were 24, two deep), answers and downloads over 32 MB (a 16th of the memory; a longer one is an error, it used to be cut off without a word), socket messages, and the buffers of players come from limits.*. A page isn't loaded in itself a third time. 300 frames took 7 s and 3 GB on Windows. Left: a site's files and caches keep their own limits until old ones are thrown out by themselves. |
| link events | 2026-12-23 03:11 |  |  | A link whose href or rel changes after it is in the page loads what it names now, so preloads that turn into stylesheets apply; the value it already has loads nothing again. Host tests pass; not seen on the Mac yet |
| live connections | 2026-12-24 02:26 |  |  | EventSource connects, reads events as they come and connects again with the last one's id. Web sockets send in the order of the script, close as both sides agree, check what the server sends, keep its cookies and use the browser's own dialer. Web Locks are shared by the pages and workers of a site. A synchronous XMLHttpRequest has its answer when send returns, and XMLHttpRequest checks its arguments and tells of uploads as Chrome does. Host tests and the shared web tests, run on Windows; not run on Parallels or the Mac. Left: web sockets over HTTP/2 and 3, WebSocketStream, an event source doesn't go through a service worker. |
| load event waits for added scripts | 2026-12-23 18:15 |  |  | The window's load event waits for scripts and stylesheets that scripts add, and events show scripts only isTrusted; pkg.go.dev's cookie bar shows on Windows and it differs from Chrome in 4.3% of pixels (was 8.0%). Not run on Parallels or the Mac. |
| load event waits for pictures | 2026-12-24 09:55 |  |  | A page's load event comes after its pictures, as in Chrome; lazy and failed ones don't hold it, nor does one that never answers for more than a minute, and the page shows meanwhile. img.decode() waits for the picture. Not run on Parallels or the Mac. |
| load events of dropped iframes | 2026-12-23 08:42 |  |  | An iframe that a script removes while it loads no longer ends in Uncaught Error: no such node. Discarded elements are freed since d00d7264, and the load event was sent to an iframe by an id that nothing kept. A removed iframe now gets no load event, as in Chrome, and a loading script keeps its element. Ad code on bbc.com/news did this. Not run on Parallels or the Mac |
| loads without cut-offs | 2026-12-24 00:10 |  |  | Sheets, scripts, pictures and fonts are no longer cut off after 4 to 10 s: a load ends when the server or the user ends it, async scripts and preloads hold nothing up, and Escape or the stop button keeps what has come and leaves the page alive. Tested against local servers that never answer; not tested on the Mac |
| media elements as Chromium 162 | 2026-12-24 12:11 |  |  | segments cut in parts: a range begins with its segment, also for pictures that come in a later append, so such a video starts now; a seek to a cut end goes on when what is added there has its first picture late. TestMediaInParts has both; the web tests weren't run again yet. Against Chromium 162 they had 540 of 545 checks in media-source and 766 of 774 in media-elements. TestSoundStreamSpeeds tries again when the computer was too busy for its clock. Left: :cue rules in CSSOM, shared WebAssembly.Memory |
| media type answers | 2026-12-24 11:09 |  |  | Matroska files with sound as numbers (PCM) play too. canPlayType and isTypeSupported answer as Chromium 162 for all of testdata/mediatypes.txt, Matroska and Ogg video types included; Matroska files with VP8, Vorbis, FLAC, MP3 or PCM play as there. Left: in googlechrome159 HLS playlists and H.265 get no where Chrome says yes, and types above 1920x1080; big-endian PCM in Matroska |
| menu of the player's own controls | 2026-12-24 12:38 |  |  | the three-dot button of a video or sound with controls opens Chromium's menu: playback speed and captions, with the mouse, the wheel and keys (TestPlayerMenu). Sizes, icons and texts are from Chromium's sources; not compared with a running Chromium 162 yet, not tried in the window or on the Mac. Left: Download, picture-in-picture, the scroll bar of the list, how it fades in |
| messages between windows | 2026-12-24 15:00 |  |  | The target of postMessage is compared as an origin in all four ways to send: an address with a slash, a path, the port :443 or / was compared as text, and the message got lost without a word. A bad target throws. Of 91 answers on our own test page 85 are Chromium 162's, 47 before. Not confirmed natively. Left: names and number of the windows of a parent of another site. |
| mixed content | 2026-12-24 03:06 |  |  | A page over https has its pictures, sound and videos fetched over https, and no script request, web socket or redirect of it goes over http, as in Chrome. Host tests and the shared web tests (67 of 109 checked are as in Chrome with fetch and EventSource), run on Windows; not run on Parallels or the Mac. A redirect to http is upgraded where the site asks for that (the rest of upgrade-insecure-requests came with Content-Security-Policy). Left: worklets. |
| moving pictures | 2026-12-24 15:06 | n/a |  | GIF, WebP, PNG and AVIF pictures move in <img> and CSS backgrounds and masks. Timing, loop counts, one clock per picture and page, and a new start with a new src as in Chromium 162; still when out of sight, in a hidden tab and in canvas. Only their place is painted again. Seen in the window's code on Windows; not seen on the Mac yet. AVIF sequences over 48 MB stand still; files that are still loading show nothing yet |
| one download for a font file named by several rules | 2026-12-24 17:21 | n/a |  | A font file that rules for several weights or families name is asked for once, as in Chromium 162. |
| order of a page's requests | 2026-12-24 17:21 | n/a |  | Files are asked for in the order of the document, those with a low priority after the rest, as in Chromium 162 (side by side on a local page); pictures no longer wait for the style sheets. Left: Chromium's limit of two unimportant requests at a time while the head loads. |
| origin of frames without an address | 2026-12-24 20:56 | n/a |  | window.origin, blob: addresses and workers of an about:blank frame have the origin of the page around it, as in Chromium 162, so that workers started through such a frame run; a revoked blob: address starts none. Left: a Blob of another frame counts only in createObjectURL, not in Blob, Response or FormData; a worker whose frame was removed first still runs |
| page timing values as Chromium 162 | 2026-12-24 18:04 | n/a |  | performance's clock starts with the request for the page; navigation and resource entries have real connection, request and answer times, sizes and protocol; navigationId, confidence, blocking status, 4 ms paint times, largest text over flat pictures; long-animation-frame entries, whose scripts are left empty. Compared on a local page with Chromium 162 |
| pages that refuse to be framed | 2026-12-24 04:46 |  |  | X-Frame-Options is read after the HTML standard (several values, quotes, empty ones), and like frame-ancestors counts for every page around the frame, not only the nearest. Host tests, and the shared web tests' sample; not run on Parallels or the Mac. |
| performance entries | 2026-12-24 05:40 |  |  | PerformanceObserver tells pages of their downloads, load steps, first and largest paint, element timing, long tasks and visibility. Host tests, and the shared web tests' sample. Left: layout shifts, event timing, redirects of the navigation, media files, long tasks of frames; not run on Parallels or the Mac. |
| picture choice (srcset, sizes, picture) and img.decode() | 2026-12-24 21:07 |  |  | Pictures choose their file as Blink does, again when attributes or sources change, and decode() settles in Chromium's order. Chromium's picture tests: 1,571 of 1,915 (about 1,200 before); 1,780 with a media query reader after Blink's, which another change brings. Not done: decode() of SVG images, sizes=auto beyond the simple case, CSS zoom. |
| picture-in-picture | 2026-12-24 22:32 |  |  | requestPictureInPicture, its window and events, :picture-in-picture and the player's menu item, compared with Chromium 162: no difference in what scripts see. The pictures come from the player itself, so they go on when the tab is hidden. Events of media elements are trusted now. Window tests on the host only; not seen on Parallels or the Mac. |
| pictures added by scripts load once | 2026-12-24 16:07 | n/a |  | A picture whose src a script set before it put it in the page was loaded and reported (load, error) twice; now once. window.frameElement can't be overwritten any more, which stopped document.close in frames at target.com's saved page. |
| pictures follow the speakers' clock | 2026-12-24 13:35 |  |  | where the speakers have a clock (Windows) a film's clock goes up to 20% faster or slower until it is with the sound, and never jumps for it. Host test of the arithmetic; not seen with real speakers |
| pictures from blob: addresses | 2026-12-24 18:13 |  |  | A picture whose blob: address is revoked in a microtask or promise after src was set loads again, as in Chromium: since pictures choose their file when the script has ended, the check of the address must not wait once more. |
| pictures in several sizes (srcset, sizes, picture) | 2026-12-23 15:08 |  | 2026-12-23 15:14 | w3schools.com/js on the Mac now differs from Chrome in 23% of pixels (48% before) on 889bb92a at 1728x993: the green panel, menu arrows, right column and header room are there; the rest is mostly ads and the video box. An img takes the file that Chrome would for the window's width, and another one when the window changes; that change was not tried on the Mac. Style files and pages that begin with a byte order mark keep their first rule. Left: devicePixelRatio is always 1, so a Retina screen gets the smaller files |
| press, drag, release | 2026-12-23 19:07 |  | 2026-12-23 19:28 | On the Mac a slider follows a drag and the arrow keys, and text fields still take focus and typing by click. The mouse button goes down, moves and comes up as in Chromium: sliders follow it (and the arrow keys), pages can drag, setPointerCapture works, letting go elsewhere is no click, and a press moves the focus. |
| private files of sites (navigator.storage.getDirectory) | 2026-12-24 04:08 |  |  | Files and directories that a site's scripts keep, with writable streams and, in workers, handles that read and write at once; they are in godeep.db (web_files, view web_files_list), a site may keep 1 GB. Handles go to frames, workers and into indexedDB. Host tests, and all but two of the shared web tests' sample; not run on Parallels or the Mac. Left: FileSystemObserver, the file pickers' own handles, dropped files as handles. |
| pure Go and Chromium only | 2026-12-24 00:12 |  |  | Deleted script type application/wasm with data-canvas, a way to draw that only this browser had; WebAssembly in scripts stays. Checked that nothing the browser runs is cgo or another language's library (docs/os/NotChromium.md) |
| script types | 2026-12-23 02:13 |  |  | Pictures, sound, video and CSV that come through a script element aren't run, nor what a server marks nosniff without a script type, as in Chromium (BBC's tracking pixel). Not yet seen on the Mac |
| scripts for old browsers | 2026-12-24 15:16 | n/a |  | nomodule and for/event scripts neither run nor load, and the entries of IntersectionObserver and ResizeObserver have their attributes on the prototype, so pages load no polyfills; found by comparing requests with Chromium 162 on 47 saved sites, TestScriptsForOldBrowsers. Left: not yet seen on the Mac |
| scripts written with defer | 2026-12-24 04:15 | n/a | 2026-12-24 04:19 | A script that document.write adds with defer waits for the end of the document and keeps its place among the deferred ones, as in Chrome. Tumblr's saved copy fills in again. Tested on the PC only. Mac, bbfc9390 (e1f5200a with this and 6b445ecb): a script written with defer runs once the page is there, before the page's own deferred one. |
| security policies: attributes, eval and places | 2026-12-24 19:18 | n/a |  | A style attribute that style-src forbids no longer applies, while element.style and copies still do; violations of style and event attributes and of eval are reported, with the script or page, line and column as Chromium 162 gives them on a local page. Left: the places of fonts and background pictures, which in Chromium go by how far its parser is; the order of the reports. |
| site icons | 2026-12-24 12:06 |  |  | A page's policy keeps favicon.ico from being asked for without a message, several icons are tried from the last to the first, and other sites' icons pass the page's service worker by, as Document::IconURLs and MultiResolutionImageResourceFetcher of Chromium 162. HSTS and secure connections as for pictures. Host tests only. |
| storage of frames kept apart by top-level site | 2026-12-24 15:42 |  |  | A frame below another site has its own localStorage, sessionStorage, indexedDB, caches, files, service workers, locks, broadcast channels and shared workers, by its origin and the site in the address bar, as Chromium 162; a site's own pages keep their old key, so nothing saved moves. Clear-Site-Data clears only the partition it was asked in. Tested on the PC with local sites (TestStorageOfFramesIsKeptApart) and with copies of two older databases; not run on the Mac yet. |
| storage quota | 2026-12-24 14:10 |  |  | A site's files and its caches may each take 60 % of the disk as in Chromium, 1 GB or 1 % of the disk stays free, and godeep.db stays under 4 GB on FAT; free space is looked up once a minute. Open files stay under 1 GB in memory. Left: files, caches and indexedDB aren't counted together, indexedDB has no limit, and estimate() still says 0 used. Tested on this PC's disk, not on the Mac. Joined with main at 78e9f1d8. |
| streams sent between windows and workers | 2026-12-24 04:46 |  |  | postMessage and structuredClone transfer readable, writable and transform streams, which a port then joins to the ones left behind, as the Streams standard says. Upload events of XMLHttpRequest go only to who listened before send. Host tests, and the shared web tests' sample (reason, worker, late-upload-events); not run on Parallels or the Mac. |
| styles from scripts | 2026-12-23 01:43 |  | 2026-12-23 01:48 | Stylesheets that scripts write to work: insertRule and deleteRule, edited rules, adoptedStyleSheets, style elements whose text comes later or that are removed, disabled and media. BBC's menu is no longer drawn open. One added rule restyles only what it matches, 1.1 ms with 5,000 elements and 3,000 rules on Windows. Links with media=print that a script turns on still do nothing. On the M1 Pro with 6227396f BBC shows its front page |
| video of other proportions than its element | 2026-12-24 00:36 |  |  | Only the bars beside the video are painted black, by the goroutines that draw it, not first the whole picture by the one that decodes; 1080p in 3456x1986 takes 9.8 ms instead of 13.2 on the PC; not measured on the Mac |
| video while scripts run | 2026-12-24 00:17 |  |  | The window goes on with a page's videos while its scripts run, below the controls over them; on the PC with 720p60 AV1 and a script busy 150 ms twice a second, 36 of 480 pictures left out instead of 150 (Chrome almost none); not for videos in frames; not tested on the Mac |
| video: data race at the start | 2026-12-24 03:47 |  |  | The script's goroutine told a player to rest without its lock, when the decoder had begun already. Found by the race detector on Linux. Also: gomium --gui from a terminal reads the VP9 setting before its command ends, and opens database files after that. Tests pass on the PC; the race detector hasn't run on the fix yet. |
| volume slider of the player's own controls | 2026-12-24 12:48 |  |  | opens beside the mute button while the mouse is there and the media has sound; click, drag and wheel set the volume and unmute; the time line can be dragged too, paused meanwhile; buttons and sliders show the mouse, with sizes and colours from Chromium's source. TestAudioControls has it, picture looked at. It opens at once, without Chromium's 0.2 s wait and slide. Not compared with a running Chromium 162 yet, not tried in the window or on the Mac |
| web app manifest and refused files | 2026-12-24 16:24 | n/a |  | The manifest a page names is asked for as Chromium 162 asks (15 of 47 saved sites), and the console says when it failed and when another site refuses a script, style sheet, font, picture or manifest, in Chromium's words. Left: the icon of the manifest, warnings about what is in it. |
| windows of frames in frames | 2026-12-24 16:07 | n/a |  | A frame reaches every window above it: parent.parent, top, postMessage to and from them, named frames, and the SecurityErrors of a window of another site, as Chromium 162 (77 checks side by side on one PC). Ends the script errors of yahoo.com's saved page. Left: windows of an iframe of another site still show some of the page's own properties. |
| workers and closed windows | 2026-12-24 13:38 | n/a |  | What a page may ask the person ends with the page, so a worker or a database that stays doesn't keep its window in memory. A worker without a page can't ask: it has what the site was allowed before. Answers count at once in all windows of a profile. Host tests only. |

## `pkg/web/cookies`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| Chromium's cookie limits | 2026-12-24 08:55 |  |  | Past 180 cookies of a site 30 go, past 3300 in all 300, the longest unused first. Tested on the host; last use isn't kept over a restart. |
| Partitioned cookies (CHIPS) | 2026-12-23 18:40 |  |  | Kept by the top-level site and whether another site's frame is between, as in Chromium: sent back to embedded widgets and in a tab of their own, seen by document.cookie, saved in web_cookies_partitioned, imported by sync-cookies. Before they were stored but never sent, and lost their partition on a restart. Sites now follow the Public Suffix List, also for SameSite. Tests: TestPartitionedCookies (HTTPS server on the host), TestPartitionsAreSaved. Not run on the Mac |
| Priority, last use, source and Chromium's eviction | 2026-12-24 11:12 |  |  | web_cookie_jar holds what Chromium's Cookies database does; the two older tables are still written and their changes taken over, so builds from before it keep working on the same godeep.db. Eviction goes by priority and last use, a partition has 10240 bytes, another value makes a cookie new, and a host's cookie is apart from its domain's. Scheme and port are kept but don't tell cookies apart, as those features are off in Chromium 162. Not run on the Mac yet. |
| cookies after a page reloads itself | 2026-12-24 07:08 |  |  | location.reload() counts as the page's own site, so its Strict cookies go along, as in Chrome. Host tests and a shared web test; not run on the Mac. |
| cookies as Chrome reads them | 2026-12-24 06:18 |  |  | Cookies whose value has quotation marks or other characters that net/http drops, and those without a name, are kept and sent as they came. SameSite: a cookie that says nothing is Lax, and frames of other sites neither get, read nor set any but SameSite=None. Prefix rules of __Secure-, __Host-, __Http-. Host tests, a fuzz test and the shared web tests' sample. Left: a link from another site still brings Strict cookies; not run on Parallels or the Mac. |
| forgetting a site's cookies | 2026-12-24 08:30 | n/a |  | Clear-Site-Data: an answer that asks for it deletes the site's cookies, HttpOnly ones and those of its other hosts too, whatever its status, as in Chrome. With storage it deletes localStorage, sessionStorage, IndexedDB, caches, private files and service workers of that origin in all tabs. Compared with Chrome on a local server; host tests. Left: a cache that a page has open is empty afterwards, in Chrome it gives an error; what the HTTP cache has in godeep.db stays. Not run on the Mac. |
| tabs in cookies | 2026-12-24 09:58 | n/a |  | A tab inside a name, a value or an attribute refuses the cookie, tabs around them are left out, and a path keeps U+0085 and U+00A0. 195 cases of document.cookie as in Chromium 162; host tests; not run on the Mac. |
| which site gets which cookies | 2026-12-24 05:56 |  |  | As in Chrome: a frame or request of another site reads and sets only SameSite=None cookies; a cookie without SameSite goes with a cross-site POST for two minutes; none for a public suffix such as co.uk; http can't replace or set Secure ones; 4096 bytes and 400 days at most; sent in the order they were made. Tested with local sites on the PC (TestSecurityCookies), with tests for wrong certificates, HSTS, canvas and storage. Not run on the Mac yet; left: storage in frames of other sites isn't kept apart by the page around them. |

## `pkg/web/css`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| ::slotted() through nested slots | 2026-12-24 02:36 | n/a |  | A component's rules for what is in its slot now also reach elements that come through the slot of a component around it. Same answers as Chrome in a test; Microsoft's saved copy has its heading centered and its cards staggered. |
| :host::part() | 2026-12-24 02:59 | n/a |  | A component's rules for its own named parts (:host::part(x)) apply, and what is in a component is restyled when only rules like :host([open]) p ask for its attributes. Same answers as Chrome in a test; the gap below the tabs is right on Microsoft's saved copy. |
| :is() and :where() pass over unknown selectors | 2026-12-23 21:53 | n/a |  | One selector Gomium doesn't know in :is() or :where() no longer drops the whole rule, and a :has() inside another is refused, as in Chrome. Left: :nth-child(n of sel), ::first-letter. |
| @scope | 2026-12-24 05:52 | n/a |  | Rules in @scope (root) to (limit) apply, also nested ones, and of equally specific rules the one with the closest root wins. Notion and LinkedIn write many of their rules so; the app window on Notion's saved page now looks as in Chrome. Same answers as Chrome in 30 cases and after 8 changes in a test. Missing: @scope without a root in a style element of a part of the page. Not tested on Parallels or the Mac. |
| CSS Color 5 light-dark() and color-scheme parity | 2026-12-22 07:32 |  |  | Implemented color-scheme (normal/light/dark/light dark), dark Canvas/CanvasText system colors, and light-dark() in pkg/web/css + pkg/web/paint; verified via TestColorSchemeAndLightDark (50x) and webref diff https://example.com (pixdiff dropped 99.95% -> 6.15%). Not yet tested on Parallels or native Mac. |
| CSS Fonts 4 font shorthand expansion | 2026-12-22 07:50 |  |  | Implemented CSS font shorthand (style/weight/size/line-height/family) in pkg/web/css/parse.go; verified via TestFontShorthand (50x) and webref diff https://example.com (pixdiff 6.15% -> 4.47%, html/body exact match). |
| CSS logical border/radius properties and live Gomium Facebook test | 2026-12-22 11:18 |  |  | Expanded CSS logical border/radius properties (border-inline-*/border-block-*/border-start-*/border-end-*/border-top-left-radius etc.) and fixed StrokeRoundedRect scroll offset in paint.go; added TestNativeGomiumFacebook live GoOutside test; Facebook login page (QR card, inputs, pill buttons) now matches Chrome |
| a change restyles only what depends on it | 2026-12-24 01:58 | n/a |  | Names, states, sibling conditions and :has() on an element restyle only the elements below it that rules with that condition style; :has() is answered from its index while styling. 6000 random documents end as after a full restyle. AP's saved copy styles 16,000 elements instead of 42,000, CNN's 11,500 instead of 21,000. Not measured on the Mac yet. Mac, e1f5200a, middle of three: CNN 10.9 s (92d9dd11 13.9), AP 19.1 (28.8), Amazon 9.8 (8.9). |
| a class above restyles only what depends on it | 2026-12-24 01:45 | n/a |  | When an element gets or loses a class, only the elements below it that rules with that class style are done again, not everything below. 6000 random documents end as after a full restyle. Not measured on the Mac yet. Left: a rule for any element (.x *) still restyles all, and so do other attributes and ids. |
| a wrong value leaves the one before it | 2026-12-23 22:34 | n/a |  | color: red; color: new-function(...) stays red, and display: flex; display: -ms-flexbox stays flex. For position, display, colors, alignment and flex keywords. Left: the other properties. |
| animations of custom properties | 2026-12-24 07:49 |  |  | Keyframes move a page's own variables, by their registered type (length, angle, number, color) or switching half way, and every other property that they could not change before: z-index, clip-path, object-position, svg x and y, display and so on. Before, such keyframes did nothing. Host tests and the shared web tests' animation part; not run on Parallels or the Mac. Left: transitions of these (transition-behavior: allow-discrete), CSS.registerProperty, lists of different lengths, and moving svg geometry on screen. |
| animations that add to a value | 2026-12-24 07:33 |  |  | animation-composition and composite add and accumulate for lengths, numbers, transforms and shadows. Corner shapes move too. Scripts that run while a page loads see its animations on their way, not only their end, and an element that is animated before it is first drawn shows it. Host tests and the shared web tests' animation part; not run on Parallels or the Mac. Left: accumulate is the same as add, and the numbers of x, y and other svg geometry don't move. |
| calculated numbers | 2026-12-24 05:24 |  |  | calc(), min(), clamp(), sin(), pow() and the like work in every property that takes numbers, angles, times or percentages; 74 of 81 declarations have Chromium's computed value, the rest are shorthands, oklch() and three oddities. Not run on GoDeep yet |
| cascade layers and shorthands with variables | 2026-12-23 14:54 |  |  | @layer order, shorthands made of variables, mod(), round() and the like, and monospace text at 13 px. GitHub's colours and heading sizes are Chrome's. Not yet seen on Parallels or the Mac |
| clip-path path() | 2026-12-24 03:45 |  |  | clip-path takes path(), url(#id) of a clipPath in the page and the nonzero rule of polygon(); 12 shapes confirmed against Chromium 149 on a PC |
| colors kept, mixed and written as Blink does (oklch(), color(), color-mix(), from, alpha(), contrast-color()) | 2026-12-24 22:54 | n/a |  | shade.go, after Blink's Color and StyleColor: computed and specified texts, missing numbers (none), animations in oklab. WPT css-color: 11,516 of 11,781, from 6,363. Not run natively. Left: calculations written in Blink's order, colors in mixes that scripts set lose their hue |
| column-rule and text-align-last | 2026-12-24 03:24 |  |  | Lines between columns and the last line's own alignment. A box taller than its column doesn't go on in the next one, so no line is drawn then |
| computed values as Chromium writes them | 2026-12-24 17:20 | n/a | n/a | Computed styles of about 1,560 more declarations are Chromium 162's: flow-start, matrix() for a transform that moves nothing, transition and animation lists without a running one, transparent outlines, z-index beyond six digits, names of fonts, grid tracks in pixels, -webkit- names. display: -webkit-box is laid out as a flex box by its own old properties, and clamps lines only if vertical. gapcheck counts 20,561 of 34,223 (19,292 before); left: 10,709 invalid declarations taken, percentage gaps, old boxes with inline children |
| container queries | 2026-12-23 23:20 | n/a |  | @container with names, sizes, not/and/or and one in another, container-type and container-name, and lengths in cqw, cqh, cqi, cqb, cqmin and cqmax; 63 boxes are where Chrome has them. The page is laid out again when a container's room changes an answer. Left: style() queries, em in a query is always 16 px. |
| counter styles | 2026-12-24 03:52 |  |  | All 62 counter styles of Chromium and @counter-style: Hebrew, Georgian, Chinese and so on; 27 styles with 21 numbers each confirmed against Chromium 149 on a PC. CSSCounterStyleRule for scripts is left |
| cssRules leaves out unknown selectors | 2026-12-24 12:31 |  |  | rules whose pseudo-classes or pseudo-elements Chromium 162 doesn't know aren't in cssRules and can't be inserted, and :before is listed as ::before (KnownRule). The names come from Chromium's css_selector.cc; they weren't compared with a running Chromium 162 yet, which gave no answer while the PC was busy |
| custom properties that need others | 2026-12-23 07:09 |  |  | var() in a custom property is resolved where it is declared, and one that needs itself is dropped so the fallback applies: Wikipedia's icons have their full size. Compared with Chrome on Windows; not seen on the Mac yet |
| each page has a styling state of its own | 2026-12-24 16:52 | n/a |  | Styling no longer has one viewport and one lock for all pages (css.Screen is the page's). Beside a tab whose layout never rests, the shown tab's counter goes on 52 times a second as alone, before 4 to 5 (TestLayoutBesideAnotherTab, Windows). Not tried natively or with the race detector. |
| fill and stroke of svg shapes | 2026-12-23 07:09 |  |  | Rules, attributes and inheritance decide the paint of svg shapes, so YouTube's verified badge is grey and its heart red. Compared with Chrome on Windows; not seen on the Mac yet |
| font units | 2026-12-24 03:25 | n/a |  | ch, ex, cap, ic, lh and rlh are measured from the page's font, and styles follow when a web font arrives. Same widths as Chrome to half a pixel in a test. Not tested on Parallels or the Mac. |
| form field text | 2026-12-22 22:07 |  | 2026-12-23 01:31 | Fields and buttons no longer take the alignment, size and colour of the text around them: what is typed in GitHub's sign-in field starts at the left, on Windows and on the M1 Pro with 940487b0 |
| getComputedStyle | 2026-12-24 02:43 |  |  | scroll-margin and scroll-padding with several values are read again. Reading style sheets costs what it did before. 17 of 12,480 values differ from Chromium on one test page and 19 of 10,122 on another, 8,593 before. Not drawn yet: text-emphasis marks, vertical writing. |
| getComputedStyle of shorthands | 2026-12-24 05:39 |  |  | flex, font, border, background, grid-area and some 50 more are put together from their longhands; 176 of 177 answers are Chromium's. Not run on GoDeep yet |
| getComputedStyle values | 2026-12-22 21:26 |  |  | Page scripts get the computed value of custom properties and of every property Gomium styles with, in Chromium's format, and used sizes from layout; they got an empty string for all but 11 before. YouTube's scripts read such values to size the player. Checked on Windows with a local page, not on YouTube itself. transform is given as written, not as a matrix |
| gradient color spaces | 2026-12-24 03:34 |  |  | Gradients mix in every CSS color space and hue direction, as color-mix() does; confirmed against Chromium 149 on a PC |
| grid areas written without spaces | 2026-12-24 00:20 | n/a |  | Rows of areas that touch in a grid-template each keep their own size, as on Spotify, which had an empty strip below its banner. |
| grid-template with variables keeps its rows | 2026-12-23 23:43 | n/a |  | A grid-template that has a var() lost its row sizes. |
| incremental styles (only what changed), rem from the root | 2026-12-22 17:42 |  | 2026-12-22 19:45 | On the M1 Pro YouTube text is a normal size and results scroll. webterm load times there, 8e4368d0 to 2e2fd0ca: YouTube 7.2 to 4.6 s, GitHub golang/go 21.4 to 3.8 s, Wikipedia 19.6 to 2.6 s (all of the engine work together, not only this). Checked by a random differential test against full restyles; -race not run (no cgo here). Left: JS freezes, icons, rounded corners |
| inherit, initial, unset and revert | 2026-12-23 02:13 |  |  | Every property takes CSS's own keywords, as Chrome computes them. 'font-family: inherit' was read as a font's name, so buttons that ask for their parent's font got another one since form fields have fonts of their own. Not yet seen on the Mac |
| lab, lch, oklab, hwb, color(), color-mix and colors made from others | 2026-12-23 22:59 | n/a |  | Every way of CSS Color 4 and 5 to write a color, with calc(), none and currentcolor inside; 63 colors as Chrome makes them. Pages made with Tailwind 4 had lost their colors, as they use lab() where the browser says it knows it. Left: getComputedStyle gives rgb() where Chrome gives lab(); wide colors are cut to sRGB. |
| lazy calc/viewport units, dynamic @media, font fallback lists | 2026-12-20 16:08 |  |  | UnitCalc lazy evaluation with real containing-block percentBase, dvh/svh/lvh/dvw/vmin/vmax/ch units, dynamic viewport-reactive @media rules in RuleSet/RefreshStyles, full comma-separated font-family fallback; 5x host tests, nofakes, go vet, and applem1 kernel build pass; not tested on Parallels or native Mac yet |
| light-dark() in SVG | 2026-12-24 03:24 |  |  | fill and stroke go by the color scheme, which MDN's logo needs in dark mode |
| media queries, sizes and MediaList | 2026-12-24 21:07 |  |  | Being rewritten after Blink's parser in another change; sizes= still uses the old reader and moves to the new one when it is here. |
| nested style rules | 2026-12-24 00:20 | n/a |  | A style rule can hold others, with and without &, and @media, @supports, @layer and @container; they were ignored and their declarations leaked into the rule around them. 35 boxes are where Chrome has them. Left: & outside of a rule, @scope. |
| numbers from calc and media features it doesn't know | 2026-12-23 22:59 | n/a |  | line-height, opacity, z-index, order, flex-grow and flex-shrink take calc() and percentages: line heights of Tailwind 4 were lost. A media feature that is unknown or not so of a screen no longer matches: Pinterest's pictures were inverted by (inverted-colors). |
| parts of form fields that a page styles | 2026-12-24 17:54 |  |  | ::file-selector-button, the track and thumb of sliders, the swatch of color fields and the bar and value of progress follow a page's rules as in Chromium 162 (pictures of two test pages compared). Left: parts of meter, search and number fields, a color field's black border without the browser's look. |
| progress(), clamp() with an open side, lengths held to Blink's range | 2026-12-24 22:29 | n/a |  | Chromium's own tests: progress-computed 15 of 24 (from 0), clamp-color-computed 6 of 15 (from 1), large-numbers 96 of 101 (from 71). Not run natively. Left: progress() of em and lh lengths where a number is wanted |
| quirks mode | 2026-12-24 22:06 |  |  | Old pages in quirks mode as in Chromium 162: lengths without a unit and colors without #, Blink's quirks.css, html and body as high as the window, heights in percent through boxes without a height. Left: class and id selectors in any letter case, scrolling by the body, cursor: hand, heights of table cells with box-sizing. |
| registered properties and env() | 2026-12-23 20:50 | n/a | 2026-12-23 21:02 | Mac, 8a9dcf01: tailwindcss.com (Tailwind 4) shows its borders and lines. |
| restyling only what a change touches | 2026-12-23 21:53 | n/a |  | Conditions inside :is() and :not() of several parts, which is what CSS nesting makes, are traced now: one such rule made every change restyle the whole page (7 of 20 saved sites). Elements try only the :has() rules that name them, and look below themselves only if something is there. CNN's saved copy loads in 15 s instead of 38, AP's in 17 instead of 36, on the PC; the rest is scripts. Checked against a full restyle on 4000 random pages. Not timed on the Mac yet. |
| restyling siblings of what is added | 2026-12-23 23:01 |  |  | When an element is added, taken away or changed, only the siblings for which a condition about siblings (:last-child, a + b) comes out differently are restyled, not all it could be about: apnews.com restyled its 10,000 elements some 45 times for scripts added to its body and loads in 14.9 s instead of 20.5 s (saved copy, this PC, three rounds each). 6,000 random documents match a full restyle. Tests on the host; not seen on Parallels or the Mac |
| same custom properties shared | 2026-12-23 23:14 |  |  | Elements that declare the same large set of custom properties over the same ones share one set: a rule for * gives each element of nytimes.com the same 182, which were worked out and stacked anew for each. Styling that page takes 0.41 s instead of 0.72 s, five times in a load (saved copy, this PC). Tests on the host; not seen on Parallels or the Mac |
| scroll animations, contain, photo colors | 2026-12-24 01:56 |  |  | Animations that follow scrolling (scroll-timeline, view-timeline), caret-color, contain and content-visibility, SVG lengths, transforms and path measures for scripts, ICC color profiles in photos, and photos scaled the way Chromium does. Against Chromium 1280x900 on saved pages: React 2.8% to 2.2% of pixels differ, Spotify 4.3% to 1.4% clearly differ, Wikipedia 16.2% to 15.5%. Left: content-visibility auto doesn't skip what is off screen; contained boxes are only rounded vertically; not tested on Parallels or the Mac |
| shapes of clip-path and shape-outside | 2026-12-24 20:25 | n/a | n/a | circle, ellipse, inset, rect, xywh, polygon and path are written, mixed and added up as Chromium does, and clip-path takes places from the right and the bottom. Chromium's shape tests: 1,116 of 1,373, from 851. Host only, not run on Parallels or the Mac. Left: ch units of a font that is still loading, shapes from pictures. |
| sheets added later | 2026-12-23 23:26 |  |  | A sheet with :has() or :empty that is added later restyles what its rules match, not the document (three times in a load of nytimes.com, twice for cnn.com). Its rules about :hover and other states, and about siblings, are followed when those change, which was missed. 3,000 random sequences match a full restyle. Tests on the host; not seen on Parallels or the Mac |
| shorthands mean the same as their longhands | 2026-12-24 21:31 | n/a |  | white-space-collapse and text-wrap-mode, position edges with offsets, offset, columns, font-variant, flex with the basis first, grid lines: 21 of 1,970 shorthands differ from their parts, from 145; suite css 31,239 of 34,223. Not run natively. Left: border spacing longhands, border-area, mask-mode lists |
| siblings styled again only when needed | 2026-12-24 01:10 | n/a |  | Which conditions about siblings hold is noted when an element is styled, not at the first change after it: AP's saved page has 42,000 elements styled instead of 193,000 while it loads. Not measured on the Mac yet. Left: a class change on html or body still styles the whole page. |
| start and end of a line in right-to-left text | 2026-12-24 22:03 | n/a |  | padding-inline-start and the like compete only with the side that they are where text runs to the left. Host tests; not run natively. Left: vertical writing modes |
| styles after a change | 2026-12-23 06:29 |  |  | Rules with :has() keep an index of the elements they look for, so a change no longer searches the page: styling after changes takes 0.4 s of YouTube's video page, from 1.9 s, and the page settles after 14 s, from 17 (one live load each on the PC). :has(:empty) still misses a change of text. Not seen on the Mac yet |
| transitions of every property, as Chromium 162 | 2026-12-24 19:35 | n/a | n/a | z-index, background-size, clip-path, border-spacing, aspect-ratio and about 25 other properties move in transitions, animated gaps move, lengths with percentages mix as Chromium writes them, border widths are whole pixels, allow-discrete is known. gapcheck -suite motion: 1,703 of 2,138 answers are Chromium's, before 1,463. Host only, not run on Parallels or the Mac. Left: border width with style none, percentages in gap and letter-spacing, translate/rotate/scale as own values, scrollbar-color. |
| translate, rotate and scale move on their own | 2026-12-24 20:25 | n/a | n/a | Each has its own transitions and animations next to transform; before, all four were mixed as one list. rotate-interpolation passes 360 of 360 of Chromium's tests, from 32. Host only, not run on Parallels or the Mac. |
| values without spaces between them | 2026-12-24 01:10 | n/a |  | A part of a value may follow a closing bracket or quote directly, as minifiers write it; margins, grids, flex, borders and fonts written so were dropped. 31 boxes are where Chrome has them, and CNN's saved front page has its columns. |
| wrong keywords | 2026-12-24 04:40 |  |  | A declaration with a word that its property doesn't have is dropped, for 20 properties with the words of Chromium 149; list-style and overflow give each of theirs its own word |

## `pkg/web/debuglog`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| debug log of the browser | 2026-12-24 10:40 |  |  | gomium --debug-log=FILE logs requests, cookies, caching, storage, scripts, loading and the console; off by default and without private values unless --debug-log-secrets. Seen working on Windows 11, not run in godeep on Parallels or the Mac yet. |
| uncaught errors, messages and workers | 2026-12-24 16:11 |  |  | The log has each uncaught error with place, type, name, message, stack and keys, each message between windows with its fate, and the start of workers; the console shows errors of frames. Members that a page asks for and Gomium lacks aren't logged. Host tests only. |

## `pkg/web/dom`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| documents with templates | 2026-12-24 22:05 |  |  | DOMParser and Document.parseHTMLUnsafe on markup with a template and a script no longer end the browser: marking the scripts as ones that don't run followed the document of the templates, which has itself, without end. Checked by a host test of pkg/web/dom. |

## `pkg/web/fetch`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| Accept-CH high-entropy Client Hints & iframe headers | 2026-12-21 20:50 |  |  | RFC 8942 per-origin Accept-CH/Critical-CH, Chrome/136 UA preset, iframe Sec-Fetch-Dest: iframe + Referrer-Policy, subresource Sec-Fetch/CORS headers; verified by go test -count=3 and live authcheck google |
| Client hints by document and permissions policy | 2026-12-24 10:58 |  |  | Accept-CH of the page in the address bar gives its requests pixel ratio, viewport, memory, colour scheme and the rest of Chromium's list; other sites and frames get them by Permissions-Policy and allow. Workers and Gomium's own name have none. Missing: width of images with sizes, delegate-ch in a meta element, ACCEPT_CH in the TLS handshake, keeping them over a restart. 427 of 1922 local facts differ from Chromium 162. Not run on the Mac yet. |
| Cross-origin reads (CORS) | 2026-12-23 21:11 |  | 2026-12-23 21:29 | Mac, d7d2374c: a test page on one address can't read another's answer without permission by fetch, XMLHttpRequest, redirect or canvas, and can with it, cookies and preflight included; the same page read it in 8a9dcf01. Eight usual sites have no blocked request. Left: contentDocument of another site's frame is an empty document where Chrome gives null. |
| Fetch §4.4 redirect Referer preservation | 2026-12-21 21:26 |  |  | Added CheckRedirect in buildClient preserving original request Referer across 302 redirects instead of Go net/http synthesizing intermediate Referer; verified by TestRedirectPreservesOriginalReferer and nofakes |
| HTTP/2 with a given clock | 2026-12-24 14:59 |  |  | Found from a search on the Mac that went over HTTP/1.1: where the browser is given its clock, as in GoDeep, https to public sites offered no HTTP/2, since 29f85dbc (11:10 today). A test asks for the offer in every case. Not confirmed on the Mac yet. |
| HTTP/3 QUIC Alt-Svc transport, RFC 9218 Priority, and Chrome Accept parity | 2026-12-22 10:08 |  |  | Implemented RFC 7838 Alt-Svc parser + per-origin HTTP/3 (quic-go/http3) upgrade with automatic HTTP/2 fallback and failure backoff (http3.go), RFC 9218 Priority headers on subresources/fetch (u=0/u=1/u=1, i/u=4, i), and image/avif in ChromeNavAccept. Verified with 50x pkg/web/fetch tests, nofakes, and live authcheck google (priority header diff eliminated). |
| HTTP/3 after Alt-Svc | 2026-12-24 11:05 |  |  | As Chromium: HTTP/2 goes on while the QUIC connection is made, a request without a connection takes the first that is ready, and a failed handshake turns HTTP/3 off for five minutes only if TCP works. Tested on local servers. Missing: h3 from HTTPS records of DNS, other hosts in Alt-Svc, and knowing after a restart that QUIC works here. |
| HTTP/3 early data (0-RTT) | 2026-12-24 19:25 |  |  | GET, HEAD, OPTIONS and TRACE go with the handshake at a server that was asked before (row http3.early_data), are sent again if it refuses or answers 425. Tested with local quic-go servers that take, refuse and postpone it. Chromium 162 at a local server does the same: GET early, POST after the handshake. Not tried against a real site. |
| HTTP/3 in the window | 2026-12-24 17:49 |  |  | Requests over QUIC work in the window: over the network that the program was given (tested on the host's and on GoDeep's own stack), no local addresses, servers that have it are remembered in godeep.db, http3.allowed turns it off. The hello, transport parameters, limits and header order are Chromium 162's, compared with what it sends; TLS sessions go on over TCP and QUIC. AudioContext has the device's rate, and servers are told of JPEG XL. Not tested against a real site or on the Mac; QPACK's table and early data aren't there.  Joined with main at 8c609836. |
| HTTP/3 table for headers (QPACK) | 2026-12-24 19:16 |  |  | HTTP/3 keeps QPACK's dynamic table, sends priorities in frames and reserved values as Chromium 162 (rows http3.table_bytes, table_streams, reserved, priority_frames). Encoder's bytes were the same as Chromium's for the 11 requests recorded from it; tests with a local server that keeps a table. Not tried against a real site. |
| Network I/O parity: CSP3, SRI, HSTS, CORS preflight/check, Mixed Content, CHIPS cookies, ES-module Referer, sendBeacon, stylesheet/wire-byte telemetry | 2026-12-22 13:07 |  |  | Closed Chromium vs Gomium Network I/O gaps: added CSP3 parser/matcher, W3C SRI (sha256/sha384/sha512) verification, RFC 6797 HSTS store with automatic http->https upgrade, WHATWG CORS preflight/response checks, and active Mixed Content blocking (pkg/web/fetch/security.go, wired into fetch.go and content/render.go); added CHIPS Partitioned cookie isolation (pkg/web/cookies/cookies.go); fixed ES-module Referer to inherit document URL matching Chromium (content/esmodule.go); fixed navigator.sendBeacon Blob/URLSearchParams/TypedArray/Content-Type encoding (30_bom.js); logged parallel stylesheets into Page.NetworkSnapshot and added Protocol/FromCache/WireBytes telemetry to fetch.Response, content.NetworkEntry, and godev livenet. Verified 50x stress tests + full pkg/web/{fetch,cookies,content,js} and tools/webref suites, go vet, and nofakes. |
| Origin and Referer of modules | 2026-12-24 10:47 |  |  | Every element that asks with CORS sends Origin, also to its own site; an imported module's Referer is the module that imports it, under the policy that one came with, and import() has that of its script. Tested on local servers; not yet against the 54 Cloudflare requests of 2026-12-24. |
| Priority as Chromium's | 2026-12-24 11:31 |  |  | Late, async and deferred scripts, pictures, sheets that don't match, preloaded fonts, fetch priority hints, beacons and preflights have Chromium 162's Priority, from the mode table; also Accept-Encoding for HEAD, Pragma for EventSource, restricted ports, and Chrome-Search-Capabilities-Version for Google's sites (not where Gomium uses its own name). Tested on local servers, not on the Mac. Left: a picture that comes into view while its request waits for a connection. |
| Sec-Fetch-Storage-Access and Sec-Fetch-User | 2026-12-24 10:47 |  |  | The first goes to other sites whose cookies come along, the second only when a click, a key or the address bar began the navigation. 468 of 1922 local facts still differ from Chromium 162. Not yet run on the Mac. |
| cache by Chromium's rules | 2026-12-24 13:21 |  |  | Pages, JSON and all else are kept by Chromium's rules (freshness, Vary by the request's own headers, ETag and date), not only scripts, styles and pictures. Reload and the same address typed again ask with max-age=0, Back takes what is kept, a form sends max-age=0; a window test checks these. Left: redirects (301) aren't kept, stale-while-revalidate asks first. Tested against a server on this PC, not on the Mac. Joined with main at 43da261d. |
| closed pages leave memory | 2026-12-24 03:34 |  |  | A page's memory goes as soon as it is closed: Go's HTTP transport kept the context of the request that asked for a connection, and with it the whole page, until the idle connection ended 90 s later. Requests are sent with a context of their own now. On the PC, nine loads of CNN, AP and Amazon one after the other left 3340 MB in use after they were closed, now 297 MB, and took 6.2 GB from the system, now 2.0 GB. Expected to end the slow video after heavy pages on the M1 Pro (19 pictures a second); not run there yet. Mac: runs without a new fault, but no gain seen there. After nine loads of CNN, AP and Amazon 3.4 GB taken from the system, 3.3 without it; heap in use 0.7 to 1.6 GB while video plays, with and without. |
| preconnect | 2026-12-24 12:06 |  |  | rel=preconnect opens a TCP connection and sends no request any more; the first request takes it. TLS ahead of the request, as in Chromium, comes with the new sending |
| refused requests in the console | 2026-12-24 13:27 | n/a |  | the console says why another site's answer can't be read in the words of Chromium 162's cors_error_string.cc, for fetch and XMLHttpRequest; TestRefusedRequestsInConsole. Left: manifests, compression dictionaries; not yet compared on the saved sites |
| resend | 2026-12-23 23:35 |  |  | A request whose HTTP/3 connection breaks goes out again over HTTP/2 with its whole body (it was empty), and a POST is resent like Chrome when a reused connection drops before an answer; failed page requests are logged without addresses; tested against a local HTTP/3 server; not tested on the Mac |
| several content types | 2026-12-24 06:18 |  |  | An answer with two Content-Type headers is what the last valid one says, as in Chrome; before the page stayed empty of scripts. Host test; not run on Parallels or the Mac. |

## `pkg/web/forms`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| form validation | 2026-12-23 21:13 |  |  | Forms with wrong fields are not sent; :valid, :invalid, :user-invalid, :in-range and :read-only match; the message bubble looks like Chromium's in light and dark (compared on this PC); outlines can be dashed, dotted and double. Not run on the Mac yet |

## `pkg/web/html`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| attributes in the order of the markup | 2026-12-24 01:10 | n/a |  | Links and bold, italic and font elements that a script parsed had their attributes sorted by name, so pages built with Lit put values in the wrong ones (archive.org's menu had no styles). pkg/web/html is golang.org/x/net/html v0.63.0 with that one change. |

## `pkg/web/idb`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| IndexedDB | 2026-12-24 00:50 |  | 2026-12-24 01:17 | The databases that sites keep in the browser work as in Chrome: versions, indexes, cursors, key ranges and transactions that undo what they did, shared by the pages and workers of a profile and kept in godeep.db (web_indexeddb). What an older godeep has kept is carried over when a site makes its database again. Of 28 shared tests outside service workers 25 pass in full; before, 7% of the area. Not done: service workers, sandboxed frames. A database is held in memory while a page uses it. Seen in Gomium's window code on the PC, not on Parallels or the Mac. Mac, 9b2c157a: a record was there after the browser was closed and opened again (http page). |

## `pkg/web/js`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| A frame's nodes in the page around it | 2026-12-24 03:38 | n/a |  | Scripts can put nodes made in a same-origin frame into the outer page and back; they stay the same objects and keep their listeners, as in Chrome on test pages. Not tried on the Mac. Left: nodes of a frame that was removed before they were taken out of it, and such a node is an instance of the page's HTMLElement, in Chrome of the frame's |
| BluetoothUUID | 2026-12-24 21:11 |  |  | Names of Bluetooth's services, characteristics and descriptors as UUIDs, from Chromium 162's own tables. Asked all of its names and 22 odd values each, Gomium and the Chromium 162 build on the PC give the same answers and errors. Pages still find no Bluetooth device. Not run on Parallels or the Mac. |
| Calls on what isn't a node | 2026-12-24 03:30 | n/a |  | They throw a TypeError as in Chrome instead of a nil pointer error from Go; new Document() works, and Node's mutators work on a frame's nodes. Reddit logs that error from a Lit element's updated(); whether this was its case isn't known, as Reddit isn't loaded by machine. Left: putting a frame's node into the page around it |
| Canvas 2D pixel buffer & W3C BOM standards | 2026-12-21 20:50 |  |  | Real Go RGBA pixel-backed Canvas 2D (fillRect/strokeRect/paths/fillText/getImageData/putImageData/toDataURL PNG+JPEG/measureText), W3C performance User Timing, Screen/VisualViewport, Navigator.prototype, MediaQueryList, detached img.src fetch; verified by go test -count=3 |
| Canvas2D bitmap sync, SVG Path2D, Porter-Duff composite ops, and FontFaceSet.load | 2026-12-22 11:04 |  |  | Fixed Facebook QR code rendering: synced __canvas2d/WebGL bitmaps to Page.Replaced (canvasSync), parsed SVG path strings in new Path2D(d), implemented Porter-Duff globalCompositeOperation (source-in/destination-in/destination-over/destination-out/source-atop/copy), and made document.fonts.load resolve with a loaded FontFace; verified live on facebook.com and 20x with TestCanvas2DPath2DSVGAndCompositeOps |
| Cheaper DOM searches and observer checks | 2026-12-22 20:47 |  |  | Corrects the figures in 8b6560a4, which came from one run before and two after: over five alternating runs of each build, a YouTube results page keeps the page thread busy for 12.7 s on average (11.1 to 13.9) instead of 15.9 s (14.9 to 18.4) on this PC. Left: script call overhead and garbage collection. Not run on Parallels or the Mac |
| Chromium WebIDL API surface parity (authcheck google: 2780 -> 3 gaps, 0 missing functions) | 2026-12-22 09:39 |  |  | Closed all standard Web API gaps on authcheck google (2780 -> 3 remaining Google page-script expandos; 0 missing functions): subclass-aware WebIDL brand checks on EventTarget handlers/Element/HTMLElement/HTMLInputElement/HTMLIFrameElement/HTMLCanvasElement/CanvasRenderingContext2D/WebGLRenderingContext/BaseAudioContext/AudioContext/OfflineAudioContext, W3C ARIA 1.2 ARIAMixin reflection, HTML Sanitizer/Geometry methods, HTMLBodyElement window-forwarding error handlers, Document/Navigator/Window standard BOM surface, Intl.DurationFormat/v8BreakIterator, WebCrypto subtle methods, WebGL RGB8/RGBA8, and standard WebIDL interface constructors. Verified with nofakes, go vet, all 16 web/gomium/webref packages, and live authcheck google (0 console errors, 0 jserror POSTs). |
| Clean window namespace, iframe realm isolation & WebGL | 2026-12-21 21:47 |  |  | Eliminated all leaked __* globals from Object.getOwnPropertyNames(window), added cross-realm iframe.contentWindow constructors/prototypes, WebGL/WebGL2 contexts, and updated Gomium/authcheck callers to Runtime.Call; bgRequest 2261B vs Chromium 2311B; verified by go test -count=3 |
| Cut over js.Runtime to Pure-Go V8 only and delete modernc.org/quickjs | 2026-12-22 12:18 |  |  | Replaced modernc.org/quickjs with pkg/web/v8.Isolate as Gomium's sole JS engine; deleted TryMirrorV8 double-execution, pkg/web/js/keep.go, and modernc.org/quickjs from go.mod/go.sum; added async/await suspension, ES module linking, UTF-16 strings, and full Proxy support; verified across pkg/web/{v8,js,content} and apps/gomium/{,gomiumgio}, go vet, and nofakes |
| Discarded elements are freed | 2026-12-22 21:29 |  | 2026-12-22 21:38 | On the M1 Pro a page that adds 300 rows every 100 ms and drops old ones holds 340 MB live after a minute with d00d7264, and the memory taken from the system stays at 811 MB; on 93dbe1f4 it held 1.58 GB (that run began with memory left from earlier windows). A long Wikipedia list stayed under 950 MB while scrolling |
| Form controls share one live state with Gomium | 2026-12-22 20:40 |  |  | input/textarea value, checked and selected set by a script now show in the page and in the form data, and scripts see what the person types; before, el.value = x stayed in the script's own state. Host tests cover typing, scripts and the submitted form. Known gaps: form.reset() from a script only fires its event, and after a script has set a value, setAttribute('value') also changes the shown text. Not run on Parallels or the Mac |
| Frame-paced observers and a timer budget | 2026-12-22 20:34 |  |  | ResizeObserver/IntersectionObserver are checked once at the end of a frame instead of in a microtask after every DOM change, and overdue timers run for at most 12 ms before the window may draw. Host tests pass (js, content, gomium) and youtube.com loads in webterm with 0 console errors. No speed figure: load times on this PC vary more than the change. Not run on Parallels or the Mac |
| Interfaces of Chromium 162: Observable, Sanitizer, HID, USB, Ink | 2026-12-24 16:16 |  |  | Observable, Subscriber and EventTarget.when, HID, USB and Ink (as a Chromium in which nobody chooses a device), and Sanitizer with setHTML, parseHTML and their relatives, ported from Chromium 162 and run against its copy of web-platform-tests: Observable 231 of 249, abort 37 of 38, Sanitizer 2501 of 4383 (what fails is nearly all Trusted Types options for parsers, createParserOptions). setHTML took markup unchecked before; now it is cleaned, and xlink attributes are found, set and removed by their namespace. Also: order of headers after a redirect, the timing of the page itself, WebP from canvas, getHighEntropyValues in Chromium's order, chrome.runtime by match patterns, and the answers of navigator.permissions for all 33 names. Left: scoped custom element registries, Trusted Types parser options, streamHTML shows its markup at the end and not part by part.  Joined with main at e31022ee. |
| Presentation API | 2026-12-23 06:52 |  |  | PresentationRequest can be made, as in Chrome, and says that there are no displays; navigator.presentation is there. YouTube's cast_sender.js most likely stopped at that constructor (Illegal constructor): found by reading, not yet seen on the live page. new URL of a web address without a host throws. |
| Pure-Go V8 4-tier pipeline integration (v8host, script mirroring, DevTools :v8/:v8stats) | 2026-12-22 11:13 |  |  | Integrated pkg/web/v8 Isolate into pkg/web/js.Runtime (v8host.go: EvalV8, CallV8, TryMirrorV8 on Runtime.Eval, V8Stats with ARM64/AMD64 codegen sizes, clean __v8 prelude stripping with zero globalThis leak) and pkg/web/content.Page (EvalV8, V8Stats, DevTools Console :v8 and :v8stats commands wired into Gomium F12 DevTools). Verified 50x integration tests plus full pkg/web/{v8,js,content} and apps/gomium/{,gomiumgio} suites, go vet, and nofakes. Not yet tested on Parallels/native Mac. |
| Range and Selection | 2026-12-23 07:18 |  |  | Ranges compare, extract, clone, insert, surround and give their text as DOM §5 says, and getClientRects gives a rectangle per line of text and per element, as in Chrome (it was empty). getSelection keeps what scripts select. Ranges don't follow other changes to the tree yet, and what the user selects is not in the selection. |
| Scripts in inserted markup | 2026-12-23 22:24 |  |  | innerHTML, insertAdjacentHTML, outerHTML and DOMParser no longer run the scripts in their markup, as in Chromium; new Text, Comment and DocumentFragment make nodes. Not run on the Mac yet |
| Streams, fetch and XMLHttpRequest | 2026-12-22 21:37 |  | 2026-12-22 21:46 | Readable, writable and transform streams, compression, and request and response bodies follow the web standards, and an error status with an empty body no longer looks like a lost connection, the likely reason YouTube said it was offline when a video opened in place. 42 cases tested on the host, some against a real local server. A response still arrives whole, not piece by piece. On the M1 Pro: YouTube results, BBC News, GitHub and Google sign-in pages load through it; YouTube's in-place watch page not checked |
| TextEncoder and TextDecoder | 2026-12-22 21:43 |  |  | Done in Go: decoding 625 KB takes under 1 ms on Windows, and took 4 s in script with the page frozen. All the web's encodings, characters split between two pieces, and invalid bytes as the standard says, fuzzed. Compiled for bare metal, not run there |
| URLs and a page's location | 2026-12-24 13:57 |  |  | URLs come out as in the Chromium 162 build on the PC: hosts by its IDNA rules, its own schemes, what each part escapes, URLSearchParams. Asked about 4,659 addresses and changes of them, both give the same but for its Windows file paths and some 15 others. location.search, pathname, host, hostname, port and protocol can be set, and an address that can't be is a SyntaxError. Not run on Parallels or the Mac. |
| URLs read again | 2026-12-23 22:38 |  |  | URL keeps the last few hundred addresses it has read: nytimes.com reads its own 75,000 times while loading, and loads about 10% sooner (saved copy, this PC). Tests on the host; not seen on Parallels or the Mac |
| V8 Error.stack, WebIDL brands, chrome.runtime & Intl parity | 2026-12-21 22:56 |  |  | Added V8 Error.prototype.stack/captureStackTrace/stackTraceLimit, WebIDL HTMLDocument/Location/History/Performance/Permissions/NetworkInformation/Intl brands, [native code] accessor names, window.chrome.runtime; bgRequest 2283B vs Chromium 2325B (42B delta); verified by go test -count=3 and nofakes |
| W3C Cache and CacheStorage (window.caches) | 2026-12-22 10:08 |  |  | Implemented spec-compliant Cache (match/matchAll/put/add/addAll/delete/keys) and CacheStorage (open/has/delete/keys/match) wired to window.caches. |
| WebGL 1.0 full constants/methods and Performance eventCounts/interactionCount | 2026-12-22 07:50 |  |  | Added full Khronos WebGL 1.0 constants/methods on WebGLRenderingContext.prototype and performance.eventCounts/interactionCount/onresourcetimingbufferfull; verified via webref authcheck google (JS API gaps 2609 -> 2392, 388 total closed). |
| WebIDL Event/Node brand checks, Element HTML methods & OfflineAudioContext DSP | 2026-12-22 07:32 |  |  | Added WebIDL Illegal invocation brand checks on Event.prototype and Node.prototype getters, legacy Node constants, Element.getHTML/setHTMLUnsafe/webkitRequestFullscreen/moveBefore, and BaseAudioContext + OfflineAudioContext pure-JS Web Audio DSP renderer; verified via TestEventNodeBrandChecksAndOfflineAudioDSP and webref authcheck (JS API gaps reduced 2780 -> 2609; GitHub login passes; Google MI613e still rejected by BotGuard despite Go HTTP/2 --via-go acceptance). |
| XML and SVG documents | 2026-12-23 14:56 |  |  | DOMParser, XMLHttpRequest and createDocument make real XML documents (namespaces, capitals, parsererror, XML output) where they used to parse everything as HTML. SVG names keep their capitals (linearGradient, viewBox), every SVG element has its own class, and getElementsByTagNameNS follows the namespace. Checked against Chrome |
| a style property set to nothing is removed | 2026-12-23 23:08 | n/a |  | setProperty('--x', '') removes a custom property, as React does for one without a value; it had stayed empty and turned Spotify's icons black. |
| atob and btoa | 2026-12-23 08:08 |  |  | Done in Go instead of a script loop; 32 cases give Chrome's answers. Not run on the Mac yet |
| calls of page functions checked as in Chromium 162 | 2026-12-24 12:33 |  |  | over 2,000 functions, setters and constructors checked at their entry against a table that tools/idlgen makes from Chromium 162's interface files (missing arguments, types, Illegal invocation, name in front of errors); 385 wrong calls compared: 423 of 770 texts and places differed, now 14; TestCallsAsChromium; host tests of js, dom and part of content; left: functions written in Go (video), dictionary members, getters |
| canvas paint: gradients, patterns, shadows, dashes and blending | 2026-12-24 09:55 |  |  | Canvas 2D paints gradients, patterns, shadows, dashes and all blend modes, and answers isPointInPath: 2,854 of the 3,471 canvas web tests pass, 2,094 before. Left: ctx.filter, very wide arcs, color spaces, transferred OffscreenCanvas. Not run on Parallels or the Mac. |
| canvas pictures | 2026-12-22 21:57 |  | 2026-12-22 22:02 | drawImage draws images, canvases, bitmaps and video frames (it did nothing), and OffscreenCanvas and createImageBitmap work, so fonts.google.com's page fills in, on Windows and on the M1 Pro with c9bc82c5. Pictures of other origins can't be read back, and a page's canvases hold 512 MB at most. Video into a canvas has no test. Gradients and patterns are still one colour |
| canvas shapes and long element lists | 2026-12-23 14:14 |  |  | Filling a canvas shape looks only at the sides that cross each line, and gives the same pixels as the plain method on 3,000 random shapes: the Chart.js app of Speedometer 3.1 takes 20% less time on the PC. A list from getElementsByTagName with more than 16 elements is read without running script for each element. Not run on Parallels or the Mac |
| canvas text of several letters | 2026-12-24 17:00 | n/a |  | Text on a canvas showed parts of its last letter in place of the others, no 45 as 55 55: the font draws each letter in the same mask, which is copied now. Not seen on the Mac yet |
| canvas: Display P3 | 2026-12-24 14:38 |  |  | A canvas with colorSpace display-p3 converts colors, pictures, patterns, getImageData and putImageData as Chromium 162 does (compared on 20 cases). Left: color(display-p3 ...) outside sRGB is cut to sRGB, and saved files have sRGB colors without a profile |
| cheaper DOM changes | 2026-12-23 08:08 |  |  | A change asks only the mutation observers above it instead of all of them, in Chrome's order, and changes or measurements of elements outside the page no longer lay it out. YouTube's video page did 9.8 s of work instead of 11.5 with the first part, one run each on Windows. Nodes taken out of a watched tree are not watched until the task ends, as Chrome does; not run on the Mac yet |
| classes of a page as in Chromium 162 | 2026-12-24 12:58 |  |  | Parents, lengths and constructor errors of a page's classes come from Chromium 162's interface files (pkg/web/js/classes.go): of 965 classes 4 have another parent (268 before) and 1 another length (195 before); 22 are missing on purpose. Tested on Windows, not run on Parallels or the Mac |
| clicks on checkboxes and radio buttons | 2026-12-23 14:19 |  | 2026-12-23 14:33 | Mac, 460355e9: in Gomium's window, ticking an item of TodoMVC's React app greys it out and lowers the count; no line through the item was seen, not compared with Chrome. A click changes the box before the click event's listeners run and without going through the checked property, takes the change back if a listener cancels it, and sends input and change events after it. A click on a label sends the box a click of its own. In React and Angular apps ticking a box now has an effect; the eight TodoMVC apps of Speedometer 3.1 end like in Chrome. Not run on Parallels or the Mac |
| console text for the log | 2026-12-24 14:44 | n/a |  | the debug log has the text that Chromium 162 keeps of a console call (V8ValueStringBuilder) and of uncaught errors; errors renamed after they were made show their name and message; media failures no longer call the page's console.error; TestConsoleForLog. Left: Proxy objects |
| console.groupEnd | 2026-12-24 19:18 | n/a |  | Logs its arguments as Chromium 162 does. |
| constructors that pages use | 2026-12-23 21:27 | n/a |  | MediaMetadata, TaskController, scheduler priorities, VTTCue, text tracks, QuotaExceededError, Highlight and 22 events can be constructed: saved copies of Airbnb and Spotify fill in instead of stopping. What Gomium can't do (URLPattern, SharedWorker, MediaRecorder, WebCodecs, ScrollTimeline) is absent now, so pages take their other way. Not tried on the Mac yet. |
| custom elements and DOM calls | 2026-12-23 08:21 |  |  | Custom elements follow the HTML standard more closely and Polymer lists are created about 32% faster: template contents are inert until imported (this caused Polymer's couldn't decode Array as JSON warnings), elements in shadow trees get connectedCallback and disconnectedCallback, observedAttributes is read once in define, one DOM call to insert a node, and a cache for property lookups by shape and name. mjsunit 4,413 of 4,463. Not tested on Parallels or the Mac; adoptedCallback is never called |
| data of drag, copy and paste | 2026-12-24 17:37 |  |  | DataTransfer, its lists of items and of files are ported from Chromium 162's core/clipboard; the data of a paste is empty after the event, as there. input.files takes files from a script and FormData sends them. Not seen on the Mac yet; dragging itself isn't there. |
| document title | 2026-12-23 14:23 |  |  | The title is the first title element of HTML, for scripts and for the tab, not one inside an SVG picture; setting it no longer renames the picture. Seen in the news site (Next.js) of Speedometer 3.1, which now ends with as many elements as in Chrome. Not run on Parallels or the Mac |
| document.NAME | 2026-12-24 12:09 | n/a |  | Forms, pictures, frames, embeds and objects with a name are properties of the document, as they were of the window. Microsoft's sign-in pages send themselves with document.fmHF.submit(): on the saved bing.com the background sign-in now goes on as in Chromium 162. Not as in Chromium: a name that a document has anyway, such as cookie, isn't taken over. Not run on the Mac yet. |
| drop-down selection | 2026-12-23 02:41 |  |  | A drop-down with no selected attribute reports its first enabled option in selectedIndex, selectedOptions, option.selected and FormData, as Chrome does; a script can still choose none. js and content tests pass on a clean export of main plus this change. Host only. |
| element and attribute names | 2026-12-23 02:15 |  |  | createElement and setAttribute take every name Chromium takes, such as _ and a quoted attribute name; a BBC script failed on createElement('_'). Host tests only. |
| element offsets and scroll sizes | 2026-12-23 07:23 |  |  | offsetParent, offsetLeft and Top, client and scroll sizes give Chrome's numbers, so YouTube's "more" is in its place; scroll bars take no room. Compared with Chrome on Windows; not run on the Mac yet |
| element.style in quirks mode documents | 2026-12-24 23:01 | n/a |  | el.style.width = "100" is 100px and color = "ff0000" a color in documents without a doctype, as in Blink, with css.QuirkyValue. Not run natively |
| elements as window properties | 2026-12-23 01:29 |  | 2026-12-23 01:39 | An element's id, and the name of a form, image, frame, embed or object, is a global and a window property, as in Chrome. Own globals and assignments win. On the M1 Pro with bb67ff82 a page draws on a canvas through its id and finds a form by its name |
| event classes as Chromium 162 | 2026-12-24 13:31 |  |  | All 111 kinds of events have Chromium's fields, values and old init functions (TestEventsAsChromium; 51 differed). A mouse event of a script works out pageX, offsetX and layerX itself, a pen's lean and angles go together, el.click() makes a PointerEvent, touches are a TouchList. The browser's own key events keep keyCode; a script's have only what it says. Not run on Parallels or the Mac yet; an animation's events don't name the animation |
| event timing | 2026-12-24 12:17 | n/a |  | PerformanceObserver tells of event and first-input entries with interaction ids, performance.eventCounts and interactionCount count, as Chromium 162; TestEventTiming. Left: layout-shift, long-animation-frame, soft-navigation, interaction-contentful-paint; composition events have no interaction |
| files and blobs in pages | 2026-12-24 10:59 |  |  | Blob, File and FileReader follow Chromium 162's core/fileapi: every way of reading, the events and their order, abort, and what may be a part of a blob. Of the suite's 408 checks 406 pass on the PC, and Chromium fails the other 2 as well. Not run on Parallels or the Mac. |
| focus() and what can have the focus | 2026-12-24 21:11 |  |  | focus() from scripts follows Chromium 162's source: only what can have the focus gets it (rendered, not inert or disabled, with a tabindex, editable, a scroller and so on), it scrolls there unless preventScroll, a shadow tree with delegatesFocus passes it on, activeElement names the host, and :disabled follows fieldsets, optgroups and lists. TestFocus has 98 answers of the Chromium 162 build on the PC, all the same. Left: an element that stops being able to have the focus keeps it. Not run on Parallels or the Mac. |
| form fields by name and handler scopes | 2026-12-24 15:14 |  |  | Handlers in attributes see their element, form and document, and errors name page and line; form.name, form[0], select[0], select.options that can be written, input form=, labels, location.ancestorOrigins: 40 of 43 and 38 of 42 answers equal Chromium 162's. Not seen on the Mac yet |
| form.elements by name | 2026-12-23 20:50 | n/a |  | form.elements is an HTMLFormControlsCollection: namedItem(), fields as properties by id and name, RadioNodeList with its value, no image buttons. Fields outside of the form that name it with form= are not in it yet. Not tried on the Mac yet. |
| frames of a page by number | 2026-12-23 20:33 | n/a |  | window[0], window.frames[0] and window.length: the same windows as iframe.contentWindow, and as in Chrome a script may put something else there. Left: a frame's own frames, seen from the page around it, count as none; what an iframe's document holds. Not tried on the Mac yet. |
| handlers of the body | 2026-12-24 06:18 |  |  | document.body.onload and the other window handlers of a body or frameset are the window's, as properties and as attributes. Host test; not run on Parallels or the Mac. |
| headers, requests and responses in pages | 2026-12-24 11:53 |  |  | Headers, Request and Response are written after Chromium 162's core/fetch: headers a page may not set are dropped, answers' headers can't be changed, requests with bad options are refused with Chromium's messages, a request made from another takes its body, and a page's own then can't see a body being read. In the suite's files for them, 1,167 of 1,349 checks pass on the PC without the suite's server; most of the rest need that server, and the others fail in Chromium too. Not run on Parallels or the Mac. |
| iframe.contentWindow, userAgentData, DST timezone, NavigatorPlugins & PushManager | 2026-12-21 21:24 |  |  | Fixed iframe.contentWindow Window globals (bgRequest 2893B->2187B, generate_204 fires), byte-identical userAgentData GREASE/arch, Go-backed DST timezone (OTZ 18B->30B), NavigatorPlugins, PushManager (browserinfo [1,1,null,1]), img load/error events; verified by go test -count=3 and live authcheck google |
| indent in an editor writes its margin as Chromium does | 2026-12-24 19:51 | n/a | n/a | TestExecCommand failed on main since the style attribute of a quote was written through element.style; it is set as text again, still past the page's policies. |
| internal names hidden from pages | 2026-12-24 15:39 |  |  | What the prelude keeps on objects has hidden keys that nothing lists; DOMRect, CSS, customElements, permissions and plugins have their members where Chromium has them. 237 of 265 answers about what objects list equal Chromium 162's, 208 before; left: named properties of lists, computed style indices, document.all, console and CSS members. Host tests only. |
| lists of elements with wrapped members | 2026-12-24 08:10 |  |  | Asking a list's prototype for a name it doesn't have (HTMLCollection.prototype.forEach, as core-js does) no longer goes round until the stack is full. That stopped Stripe's scripts since 1813a736. Lists, attributes, getHTML and setHTML also no longer go through public members, which a page may wrap. Seen on the saved copy of Stripe on the PC: no errors, its fonts and lines as in Chrome. Not run on Parallels or the Mac. |
| lists of words (classList) by number | 2026-12-24 22:05 |  |  | classList[0], for (const c of el.classList), [...classList] and forEach give the words again: they gave undefined since the lists got Array's own iterators earlier the same day. Doubled words count once and are written once, as in Chromium 162. A doctype named HTML in capitals is no reason for quirks mode. |
| members of classes as Chromium 162 | 2026-12-24 17:18 |  |  | Objects such as navigator.geolocation, document.fonts, AudioListener and Plugin have their members on their classes, as in Chromium; words of preload, popover, enctype, method, crossOrigin and others as there; lists by number walk as arrays do. Of 11,456 members 2,153 are missing (3,587 before); by gapcheck 30,603 of 39,528 answers are Chromium's (25,676 before). Left: WebGL2, ElementInternals, typed CSS, XPath, members of devices and services. |
| messages to the window itself | 2026-12-24 01:39 |  |  | window.postMessage(message, [port]) no longer throws Invalid target origin, which stopped scripts on Pinterest and Spotify: an object there is the options, as in Chrome. Not seen on the Mac yet. |
| modern SPA DOM APIs (AbortController, Mutation/Intersection/ResizeObserver, blob fetch, dataset) | 2026-12-21 07:49 |  |  | Wired AbortController/AbortSignal into fetch() & XHR via Go context.WithCancel (fetchAbort), upgraded MutationObserver/MutationRecord, layout-backed IntersectionObserver & ResizeObserver with scroll/resize transitions, structuredClone, URL.createObjectURL + fetch(blob:...), classList.toggle WebIDL coercion, and DOMStringMap dataset; 3x js/content tests, nofakes, go vet, and applem1 build pass |
| observers of what comes into view and changes size as Chromium 162's | 2026-12-24 19:48 |  |  | margins, scrollMargin, delay, trackVisibility, targets in frames, clips, ResizeObserver boxes and its loop error; 350 of the 417 observer tests of Chromium pass, 224 before; no transforms in SVG by animation, zoom or writing-mode |
| pages that wrap the DOM | 2026-12-23 21:27 | n/a |  | Gomium's own attribute writes don't go through a page's Element.prototype.setAttribute: OneTrust's cookie script looped without end. XMLHttpRequest's fields and HTMLCollection's length are on their prototypes, setImmediate is gone, HTMLCollection is no NodeList. Left: getAttribute inside Gomium's getters. |
| performance.measure | 2026-12-23 01:45 |  | 2026-12-23 01:53 | measure(name, {}, endMark) works as in Chromium: options without any of their members count as not given; this stopped BBC's dotcom-bootstrap.js. On the M1 Pro with 41455116 BBC no longer reports the error; the script now runs, so BBC loads 98 scripts instead of 63 and takes 13 to 19 s there |
| places and sizes of SVG shapes and text for scripts | 2026-12-24 19:48 |  |  | getBoundingClientRect, getBBox, getCTM and the text measures compared with Chromium 162 on a page of our own; transform-box is missing |
| properties of elements | 2026-12-23 18:09 |  |  | Pages can redefine checked, type, value, files, sheet, width and all other properties of element interfaces, and those show up in for-in, as in Chrome. YouTube got 'Cannot redefine property: checked'; not yet seen gone on YouTube itself |
| ranges that follow changes | 2026-12-24 13:57 |  |  | A change of the page visits only the ranges with an end in what it changes. dom/ranges/Range-mutations-dataChange.html of the web platform tests ran out of time with 1,877 of its 2,808 checks not reached; now all are reached and pass. A refused insertion moves no range, a node replaced by itself does as in Chromium, and normalize() no longer fails on an empty text after another. Not run on Parallels or the Mac. |
| regular expressions in pages | 2026-12-23 14:43 |  | 2026-12-23 15:07 | Text search in pages is over 200 times faster on the Mac: the regular expression job of the speed page takes 2.9 ms on cfc8aa6c and took 642 to 685 ms on 20b7bfad; the whole page takes 0.2 s instead of 0.9 s. exec and test over long text no longer check the whole text again on every match. The old shortcut also matched ^ and word starts in the wrong place |
| relative addresses in workers | 2026-12-24 20:32 | n/a |  | new Request, new WebSocket and sendBeacon take relative addresses in workers, which have no document: Gomium threw, so that service workers of Workbox failed while installing. On the saved page of open.spotify.com the addresses that only Chromium 162 asks for went from 118 to 4. Left: files that a page has loaded are fetched again for a worker's CORS request, as the cache keeps those apart |
| secure contexts | 2026-12-24 15:01 | n/a |  | pages, frames, popups and workers are secure contexts by Chromium 162's rules (https, 127.0.0.0/8, localhost, file; frames only in secure pages); the others lack all that Chromium's interface files mark SecureContext (secure.txt, made by tools/idlgen -secure), and are denied permissions; compared with a running Chromium 162, TestSecureContexts. Left: popups were not compared; not yet seen on the Mac |
| speed of adding and removing elements | 2026-12-24 06:31 |  |  | Fewer steps per change: the live lists of a node's own children are only looked after once a script has read one, and document.body no longer makes one. On a PC, microseconds before and after: append and remove 5.5 to 3.5, document.body 3.3 to 2.1, setAttribute 1.9 to 1.5, className 2.6 to 2.0 (Chromium: append and remove 0.4). Not run on Parallels or the Mac |
| speed of element.style | 2026-12-24 06:33 |  |  | Setting a style property copies the declarations once instead of three times, and remembers what a property is called. On a PC 6.2 microseconds, from about 8. Not run on Parallels or the Mac |
| start of a page's scripts | 2026-12-24 18:17 |  |  | the engine's own scripts are compiled once per process and only the prelude's classes are finished, in Go: about 25% less memory for an empty page. Left: the prelude itself, 25 ms. |
| start-up script | 2026-12-24 02:25 |  |  | The browser's own scripts are parsed and compiled once per process, and every page, frame and worker runs a light copy with its own feedback, optimized code and objects. Marking the built-in functions as native code is done by the engine. An empty page with a script: 95 ms and 44 MB before, 17 ms and 14 MB now, on the PC. What every reachable built-in prints, its name and its keys are the same before and after, except that Function.prototype.toString has lost a prototype property that Chrome doesn't have either. Not seen on the Mac yet |
| streams | 2026-12-24 10:59 |  |  | Streams are written anew after the Streams standard and Chromium 162's core/streams, with byte streams that fill a page's own buffer, piping, tee and backpressure, and without what Chromium lacks (ReadableStream.from, a transformer's cancel). 1,093 of the suite's 1,160 checks pass on the PC; of the rest, 4 need WebAssembly memory that refuses to be transferred, and the others fail in Chromium too or need what it lacks. Not run on Parallels or the Mac. |
| tables, attributes and ranges for scripts | 2026-12-24 07:08 |  |  | Scripts can ask a table for its rows, cells and parts and add or delete them, which gave nothing before. Attributes are nodes that stay the same, lists answer by id and name, and ranges and the selection follow changes to the page. Also setHTMLUnsafe with shadow roots, clonable shadow roots, input.list, wholeText and the errors that Chrome gives. Host tests and the shared web tests' DOM part; not run on Parallels or the Mac. Left: nodes for processing instructions, getComposedRanges, custom element registries. |
| tree walkers and node iterators | 2026-12-24 17:18 |  |  | TreeWalker leaves out what is in a node that the filter rejects, NodeIterator has its own class and follows nodes that leave the tree. 213 of 214 answers are Chromium 162's. |
| uncaught errors and rejections | 2026-12-23 07:39 |  |  | window.onerror and error listeners now get every uncaught error, also those of scripts themselves, once, with Chrome's message (Uncaught TypeError: ...), file, line and column; scripts of other origins loaded without CORS only give Script error.; unhandledrejection and rejectionhandled are sent; a rethrown value keeps its place; frames of godeep's own prelude are not in stack traces. import defer: then, async cycles; for-in under a proxy or namespace named keys twice. V8's message tests, new in tools/v8conf (-suite message/fail): 143 of 269. A script that is redirected to another origin is not muted yet. Not tested on Parallels or the Mac. |
| unload listeners | 2026-12-24 13:33 | n/a |  | turned away with Chromium 162's console message, unless the page's Permissions-Policy asks for unload; onunload = null says nothing. TestUnloadListeners. Left: a frame's allow attribute isn't looked at |
| walk of changing URLSearchParams and FormData | 2026-12-23 22:24 |  |  | A walk (forEach, for of) follows the list as scripts change it, as Chromium: core-js tests that and put its own slow URL in place of ours, Target loads in 9.9 s instead of 13.1 s (saved copy, this PC); FormData.forEach; the graph's code is one flat list. Tests on the host; not seen on Parallels or the Mac |
| web storage | 2026-12-24 08:23 | n/a |  | localStorage and sessionStorage hold as much as Chrome's, 5 million characters each, and refuse more with QuotaExceededError; calls without their arguments are errors, a cookie without a name can't have an = in it, document.lastModified has the standard's form. cookieStore still gives only a cookie's name and value, where Chrome gives its path, expiry and so on too. Compared with Chrome on 82 local cases. Not tested on Parallels or the Mac. |
| webkitRequestFileSystem | 2026-12-24 22:17 |  |  | The old file system: webkitRequestFileSystem and webkitResolveLocalFileSystemURL with entries, readers and writers, in pages and in workers (Sync too). 581 of 581 of Chromium's fast/filesystem tests that Chromium passes (2 of 35 files before). Files are in godeep.db beside the site's other files, under /temporary and /persistent. Not there: entries of files dropped from other programs, since those can't be dropped yet. Not seen on the Mac. |
| whole sizes | 2026-12-23 23:35 |  |  | innerWidth/Height, outerWidth/Height, screen sizes and mouse positions are whole numbers as in Chrome (compared at scales 1.1, 1.25, 1.5 and 2); fractions there most likely made YouTube answer 400 and show its offline page; not tested on the Mac or live YouTube |
| window.navigation (Navigation API) | 2026-12-24 21:11 |  |  | window.navigation after Chromium 162's source, on one list of entries with history and the tab's Back; frames have a history of their own, joined to the page's. Three pages with about 90 kinds of steps, in the page and in a frame, hear the same as in the Chromium 162 build on the PC but for three lines that TestNavigation names; pages kept for Back keep their entries (TestNavigationEntries). Of the suite's own checks 353 of 508 passed in a small harness without windows or its server. Left: other windows, links and forms with a target, meta refresh, scrolling on reload, the tab's Back button for a frame's steps. Not run on Parallels or the Mac. |
| windows of other pages | 2026-12-24 16:11 |  |  | Windows of other sites answer as in Chromium 162: frames by number and name, SecurityErrors, own keys (291 of 307 answers, 115 before). Frames of one site send each other messages with ports and buffers through the page around them (36 of 41, 12 before); that threw a DataCloneError. Host tests only; whether it was what stopped Google's human check isn't proven, needs a try by hand on the Mac. |
| windows of removed frames | 2026-12-24 12:17 | n/a |  | a frame that a script takes out is gone at once, as in Chromium 162: its window says closed, its timers never fire, fetch is refused, and what scripts took from it goes on working; put back, it gets another window. TestTakenFromARemovedFrame |
| writing HTML into elements of adopted shadow trees | 2026-12-24 19:48 |  |  | the setter of ShadowRoot is one that adopted nodes borrow, which ended the page before |

## `pkg/web/layout`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| 3D transforms | 2026-12-24 03:24 |  |  | perspective, preserve-3d, backface-visibility and matrix3d are drawn as Chromium does: 15 boxes with a cube and flip cards look the same side by side. Not seen on Parallels or the Mac yet; animating between unlike 3D transforms is still flat |
| Button content centred | 2026-12-22 21:21 |  |  | Boxes, icons and text sit in the middle of a button whose height comes from height or min-height, and the text's baseline moves with it; only text lines were moved before. Checked on Windows, not on YouTube itself |
| CSS Grid alignment & HTML Quirks Mode layout parity (Google & HN 0px root delta) | 2026-12-22 14:14 |  |  | Implemented justify-items/justify-self/place-items/place-self/grid-template-rows/grid-row/2D grid-area/auto-margin alignment (Google homepage logo exact 504,128 272x92 matching Chrome to 0px) and <br> empty line-boxes + Blink quirks.css form margin + Quirks Mode 3.4 line-height (HN html exact 1280x1249 matching Chrome to 0px); zero regressions on GitHub/Wikipedia; verified by go test and nofakes |
| Initial containing block (ICB) viewport height | 2026-12-22 07:32 |  |  | Passed viewport height as ICB cbH for root html layout so html/body height:100% resolves against viewport; verified via TestRootInitialContainingBlockHeight (50x) and webref diff https://github.com/login (html and body now match 1280x720). Remaining: nested column-flex grow redistribution for footer. |
| Nested column-flex height/grow, line-height units, and block-in-inline | 2026-12-22 07:50 |  |  | Propagated definite cbH into column-flex items, re-laid out grown flex items, added em/rem/% line-height strut units, and laid out block-in-inline boxes; verified via TestNestedColumnFlexGrowAndHeightPercent (50x) and webref diff https://github.com/login (pixdiff 17.08% -> 3.56%). |
| a small change lays out only what is around it | 2026-12-23 23:00 |  |  | When classes, styles or animations change a page, Gomium lays out the box around the change as before and keeps the rest if that box's size, margins, baselines and asked widths stay the same; else it tries the next box out, or the whole page. Wikipedia's Go article marking a section of its contents: about 30 ms down to 1 to 3. Compared with whole layouts on 6,000 random pages and 389 changes to that article. A changed z-index now restacks. Left: the page is still painted whole after such a change; text and DOM changes still lay out all of it. Not run on the Mac yet. |
| absolute and fixed boxes | 2026-12-23 01:59 |  |  | Boxes with position absolute or fixed go where Chrome puts them: margins, centring with auto margins, stretching between two edges, the place in the flow when no offset is set, inline and transformed containers, and containers that are made higher later. They no longer break the line they stand in. 30 of 31 cases compared with Chrome on Windows match; fit-content sizes don't. Not seen natively |
| anchor positioning | 2026-12-24 05:48 |  |  | anchor(), anchor-size(), position-area, position-try, anchor-scope and popovers by their button; 80 of 80 boxes are where Chromium puts them, also in boxes that are out of the flow. Anchors in scrolled boxes, flip-start and position-visibility are left. Not run on GoDeep yet |
| box-decoration-break | 2026-12-24 04:00 |  |  | box-decoration-break: clone gives each line of an inline element all of its border, padding and round corners, with Blink's line breaks; a test page has no pixel that differs from Chromium 149 on a PC. Not for boxes cut by columns yet |
| boxes where Chromium has them | 2026-12-24 17:45 | n/a |  | gapcheck's 1,500 small pages: 1,313 have every box in Chromium's place, 918 before. Inline elements with nothing in them or with blocks in them have their places and edges, a word too long for a narrow box widens it, justify-self and justify-items place blocks, br ignores its style, buttons and fields with display inline or table-row are boxes of their own, height: stretch fills, pictures on lines keep all four limits, fields go by the widest letter of a web font, inline blocks stand on the bottom of a last box that scrolls. Left: vertical writing, table-caption outside tables, 1/64 px rounding, justify-items: legacy. |
| br clear | 2026-12-24 03:45 |  |  | A br with clear goes on below the floats and the box is as high; confirmed against Chromium 149 on a PC |
| broken pictures | 2026-12-23 18:54 |  |  | A picture that fails to load shows Chromium's icon and its alt text, or a frame when it has a size and no text; a short word now fits beside a float. Colour difference on 16 cases: 1.59 to 0.43 million. Not seen on Parallels or the Mac |
| caret of an empty field | 2026-12-24 04:38 | n/a |  | It is as high as a line in the font of the field, whatever font the placeholder needs, as in Chrome. Tested on the PC only. |
| empty-cells | 2026-12-24 04:52 |  |  | Cells with nothing in them are hidden where the page asks; the same cells as in Chromium. Not run on GoDeep yet |
| field-sizing | 2026-12-24 05:24 |  |  | Form fields as wide and high as their text; 15 sizes equal to Chromium's. Not run on GoDeep yet |
| fixed tables share out their columns as Blink does, tables stand on their first row | 2026-12-24 22:16 | n/a |  | tablefixed.go after Blink's SynchronizeAssignableTableInlineSizeAndColumnsFixed; baseline of a row without text. Chromium's tests with table in the name: 118 of 129, from 98. Not run natively. Left: width: min-content on a fixed table, tables in vertical text |
| flex items shrink by their own size, before their limits | 2026-12-24 19:56 | n/a | n/a | An item with max-width or min-width shrinks by the size its content asks for, as Chromium does; before it was counted at its limit, so its neighbours came out too wide. Chromium's flex-base-size test passes. Host only, not run on Parallels or the Mac. Left: pictures in columns whose height is stretched keep their width. |
| flex row sizes | 2026-12-23 01:34 |  | 2026-12-23 01:48 | Items of a row take their widths by the standard's steps: flex grows them past a width, minimum and maximum widths hold, and nothing shrinks below its longest word. BBC's search field fills its row. Columns don't shrink their items yet. On the M1 Pro with 6227396f GitHub's latest-commit row is whole and YouTube search looks right. ecstuning.com's header links wrap onto two lines there with 41455116; cause not looked into |
| flex-basis in columns | 2026-12-24 05:39 |  |  | Columns without a height go by their items' flex-basis, and flex: 1 is a basis of 0%; 11 containers sized as in Chromium. Not run on GoDeep yet |
| float/clear, atomic inline-block/flex, Grid/Flexbox, Media L4, opacity | 2026-12-20 22:16 |  |  | Systemic pkg/web rendering upgrades verified against live Chrome (godev webref): Wikipedia pixdiff dropped 35.74% -> 20.94% (-41.4% relative, largest box 109,120px -> 1,242px, full 3-column Vector 2022 + floated infobox); GitHub height error cut 88.3% (+1148px -> +134px, full 2-column repo split); added CSS Media L4 not/or/calc(), float/clear + line wrapping, atomic inline-block/flex/table/grid + button/input, Flexbox margin:auto/align-self/contents, Grid multi-row areas/minmax/min-content, and paint opacity propagation; 3x pkg/web + apps/gomium tests, nofakes, go vet, and applem1 image build pass |
| floats within lines | 2026-12-23 07:09 |  |  | A float met in a line of text stands beside that line or below it, and what doesn't fit beside floats goes below them. Compared with Chrome on Windows; min-content widths and margins of a cleared element still differ; not seen on the Mac yet |
| form controls like Chromium's | 2026-12-23 18:31 |  |  | Drew date, colour, file, range, progress and meter controls, legends on field sets, focus rings, summary triangles, dark mode fields and buttons, rules (hr) by their attributes, half-checked boxes, accent-color. Colour difference from Chromium's screenshots, 60 controls: 2,902,833 to 1,024,432 (part of it from asking Chrome for grey text edges); 60 more cases: 2,864,117 to 1,563,053. Host only, not seen on Parallels or the Mac. Left: media controls, broken pictures, iframe borders, dragging a slider |
| grid items over several tracks | 2026-12-24 06:12 | n/a |  | What an item over several columns or rows still needs goes first to tracks below their limit, and items of the same span are weighed together, as in CSS Grid. Automatic tracks with an upper limit now keep to it. IKEA's picture tiles have Chrome's heights on its saved page. Same sizes as Chrome in 93 grids in a test. Not tested on Parallels or the Mac. |
| grid names | 2026-12-23 23:53 |  |  | Items of a grid go to lines and areas by name, grid-template reads strings without spaces between them, and a part of a stretched column's height counts. 33 made-up grid items and 22 boxes in columns are placed as in Chrome; the saved Spotify page went from 23.5% clearly different pixels to 4.3% |
| grid track sizes | 2026-12-23 06:45 |  |  | Columns and rows of a grid are sized as CSS Grid says: auto, min-content, max-content, fit-content, minmax, fr with a least size, repeat with several tracks, auto-fit, items over several tracks, justify-content. Items skip cells that are taken, text in a grid shows, and min-height counts. Items of flex boxes and grids keep their floats to themselves. 28 of 29 test grids measure as in Chrome on the PC (the last differs by 1 px); BBC's LIVE label and pkg.go.dev's details are in place. No grid-auto-flow, grid-auto-rows, align-content or named lines yet. Not seen on the Mac yet |
| grids: elements out of the flow, baselines, gaps in percent | 2026-12-24 19:51 | n/a | n/a | What is positioned absolutely in a grid goes into its grid area and is aligned there; align-items: baseline works in grids; gaps can have percentages; justify-self counts from the right in text that goes that way, left and right don't. Chromium's grid and alignment tests in gapcheck: 456 of 567, before 346; small random pages 1,767 of 2,000. Host only, not run on Parallels or the Mac. Left: vertical writing in grids, align-content: baseline. |
| height limits by content | 2026-12-24 20:33 | n/a | n/a | max-height and min-height take min-content, max-content, fit-content and stretch, also for items of a flexbox, and can be animated and transitioned to. With transition-behavior: allow-discrete, words, counters and shapes change after half the time as in Chromium. 2,169 of 2,422 of Chromium's tests of these, from 2,133. Host only, not run on Parallels or the Mac. Left: stretch next to margins that join. |
| inline SVG room and whitespace beside blocks | 2026-12-23 06:34 |  |  | An inline <svg> takes its room even when it draws nothing, sized from its viewBox; whitespace at the end of an inline run next to a block is dropped. TestInlinesNextToABlock passed 50x on the host; not checked on a live page. |
| inline boxes and vertical-align | 2026-12-23 02:28 |  |  | Inline elements (code, badges, highlighted text) have backgrounds, borders and shadows on each of their lines. Text, pictures, buttons and inline blocks stand on their line's baseline or where vertical-align puts them; they were centred on the line. Pictures on a line have their margins. Within a pixel of Chrome in nearly all of 12 test rows, but for the height of a code span and for form fields. Background pictures of inline elements aren't painted yet. Not yet seen on the Mac |
| inlines next to a block | 2026-12-23 06:35 |  |  | Spaces between words, links and icons stay when a block is beside them, and an svg that draws nothing keeps its room, as in Chrome. An svg in a box of another shape follows preserveAspectRatio instead of being stretched (YouTube's verified badge). Compared with Chrome on test pages on the PC; not seen on the Mac yet |
| layout speed | 2026-12-23 07:23 |  |  | Text is split and measured once per layout, and widths are worked out again only when they go by the box around them: the saved BBC page is laid out in 4.2 ms, from 9 since the new grids (under 3 before them), with every box in the same place on seven saved pages. Measured on Windows; not run on the Mac yet |
| line breaks at hyphens | 2026-12-23 02:13 |  |  | Lines break after a hyphen between digits too (phone numbers), and an inline element's margin is no longer part of its box. ecstuning.com's phone number stays beside its icon; 'Sign In' wraps at 1280 px in Chrome too, on a page with the same styles. Not yet seen on the Mac |
| line breaks by UAX #14 and line-break | 2026-12-24 22:03 | n/a |  | Words with other than ASCII characters break by Unicode's rules with ICU's changes for loose, normal, strict, Chinese and Japanese: Chromium's css-text-line-break-zh-cj-strict passes 51 of 51, from 23. Not run natively. Left: Thai, Lao, Khmer and Burmese need a dictionary |
| lists shared between layouts | 2026-12-24 02:59 | n/a |  | Lines and words are put together in lists that layouts hand on to each other. AP's saved copy allocates about 620 instead of 1250 MB in layout on the PC. Not measured on the Mac. |
| lists, columns, tabs, counters and quotes | 2026-12-23 14:54 |  |  | Text is as wide as in Chrome to a fraction of a pixel, with its line breaks. In saved copies Wikipedia's Go article has 114 of 5,956 elements in another place than Chrome (5,582 before), GitHub 8 of 1,045, pkg.go.dev 193 of 5,177. Not yet seen on Parallels or the Mac |
| margins that touch | 2026-12-23 02:54 |  |  | The margins of a box and of its first and last blocks become one, as in Chrome, and so do those of empty boxes: 24 boxes of a test page are where Chrome has them. What is bigger than the flex box it is centered in sticks out on both sides, as YouTube's clear-search button does. display: flow-root and space-evenly work. Tables have no spacing between cells and no rowspan yet. Seen on the PC only, not on the Mac |
| named grid lines | 2026-12-23 23:43 | n/a |  | Lines with names in a grid's template, also in repeat(), and of its areas; items go by names, counts, spans and ends in any order as Chrome puts them (57 boxes). grid-row, grid-column and grid-area set the lines, so the last one said counts. Left: lines before the grid, subgrid. |
| paint order of positioned flex and grid items | 2026-12-23 19:57 | n/a |  | A positioned item of a flex or grid box is painted at its place in the document, not over everything after it. The simple sign-in page that Google sends to a browser it doesn't know was drawn almost blank because of this; a saved copy of it now draws in full. Not run on the Mac yet. |
| parts of flex items | 2026-12-24 04:38 | n/a |  | Inline SVGs shrink in a narrow flex row, and boxes in a line of a stretched item may be as high as the item gets: menu links are centered and icons are not too big. Same places as Chrome in 25 cases in tests. Not tested on Parallels or the Mac. |
| percent heights in stretched items | 2026-12-23 02:48 |  |  | A box whose height is a percentage of a stretched flex or grid item now gets that height, as in Chrome: YouTube's search box was 26 px high instead of 40. Seen on the PC against live YouTube, not on the Mac |
| percent heights in stretched links | 2026-12-24 08:45 |  |  | a link that is a flex or grid item passes its stretched height on to what is sized in percent, as a block does: the logo in the top bar of a saved CNN page is at 326 pixels as in Chrome, from 317; not yet run on GoDeep; an SVG's width from such a height is still missing |
| percent heights inside limited heights | 2026-12-24 06:47 | n/a |  | What is sized in percent goes by the height its box gets after max-height and min-height, not by the one it was set to, also in items of flex columns that grow; and content taller than its block stays at the top with align-content, unless that says unsafe. On the saved pages Figma's top part appears, which was missing, and Bing's search box has its plus sign and its icons in place. Same answers as Chrome in 191 cases in a test; growing columns inside growing columns were only checked on Substack's saved page. Missing: align-content: last baseline in blocks, percent heights in columns without a height. Not tested on Parallels or the Mac. |
| percent margins and paddings | 2026-12-24 07:22 | n/a |  | Margins, paddings and offsets in percent of an item in a row of a flex box are parts of the whole box and no longer of the item's own place, and in a box that is as wide as its content they count as nothing, like percent limits there. IKEA's top strip is where Chrome has it on its saved page. Same answers as Chrome in 272 cases in a test. Missing: limits in percent of pictures in a box with width: min-content. Not tested on Parallels or the Mac. |
| percentage-wide pictures | 2026-12-23 08:49 |  |  | A picture or a box on a line whose width is a part of its room no longer holds a grid column or a table open: BBC News is 1280 wide again in a 1280 window, from 3792. documentElement.scrollWidth counts what sticks out, as in Chrome. Not run on Parallels or the Mac yet |
| pictures with a shape but no size | 2026-12-24 01:10 | n/a |  | An svg in an img that has only a viewBox takes the width there is; without that too it is 300 by 150. 31 boxes are where Chrome has them. Left: such a picture that is absolutely positioned. |
| position: relative in lines | 2026-12-23 07:23 |  |  | left, top, right and bottom move text, pictures and inline boxes, and floats and items at the end of a column keep their offset. Compared with Chrome on Windows; not seen on the Mac yet |
| position:fixed pinning, positioned ancestor CB, column flex-grow | 2026-12-20 16:08 |  |  | Fixed position:fixed viewport containing block and scroll pinning in paint, position:absolute nearest positioned ancestor CB (skipping static wrappers), and column-flex flex-grow distribution; 5x host tests, nofakes, go vet, and applem1 kernel build pass; not tested on Parallels or native Mac yet |
| pretty lines, joined texts, svg sizes | 2026-12-24 00:47 |  |  | text-wrap: pretty breaks 59 of 60 paragraphs as Chrome does; texts with a comment between them are one item of a flex box or grid; svg width and height are hints and keep the shape of viewBox; @media inside @media; border-inline-* and border-block-* pairs. Left: paragraph 22 of the test, which Chrome breaks one word later |
| reversed flex rows and columns | 2026-12-23 18:29 | n/a |  | row-reverse and column-reverse begin at their far end, and each line of a wrapped reversed row is reversed by itself: Google's Next button is at the right. |
| room on lines, captions and rows without a table, aspect-ratio of pictures | 2026-12-24 23:13 | n/a |  | Boxes and pictures in an element with a taller line, what ends after a line break, heights of row groups, as in Blink: 1,777 of 2,000 small pages, from 1,768. Not run natively. Left: vertical writing modes, zoom on margins |
| ruby, dashes, img hints | 2026-12-23 18:57 |  |  | Readings stand above their text (ruby, rt), dotted and dashed underlines have Chromium's spacing, img border, hspace, vspace and align work. A reading wider than its text takes its own room; Chromium lets it hang over. Not seen on Parallels or the Mac |
| set heights | 2026-12-23 01:30 |  | 2026-12-23 01:39 | A box keeps its set height when its content is taller, and what it hides can't be clicked or lengthen the page: w3schools' menu bar no longer covers a third of the page. Seen on Windows, and on the M1 Pro with bb67ff82, where w3schools, Wikipedia and BBC scroll to their footers. Boxes that should scroll still grow, as nothing scrolls inside a box yet |
| shape-outside | 2026-12-24 04:19 |  |  | Lines go along the shape of a float: circle, ellipse, inset, polygon and the boxes with round corners, with shape-margin; all 67 lines of 8 test blocks begin where Chromium 149's do on a PC. Not for the shape of a picture yet |
| sizes and places as in Chromium | 2026-12-23 13:52 |  |  | Widths by content, percent sizes in grids, baselines, transforms (also in SVG), letter spacing, capitals and sides from variables: on a saved YouTube video page 13 of 3,234 elements are in another place or size than in Chrome, 766 before. Boxes that scroll by themselves are still laid out at full length. Not run on Parallels or the Mac yet |
| soft hyphens | 2026-12-24 03:34 |  |  | A word breaks at &shy; and shows the hyphen there; same line breaks as Chromium 149 on a PC |
| stacking contexts | 2026-12-23 08:49 |  |  | What is on top is Chrome's order: z-index, opacity, transform, isolation, fixed and sticky make stacking contexts, for painting and for clicks, and absolute boxes are clipped only by what holds them. elementFromPoint works. Compared with Chrome at 2000 points of a test page: the same but for inline boxes under later blocks with negative margins and clicks on cut-off round corners. Not run on Parallels or the Mac yet |
| subgrid | 2026-12-24 04:52 |  |  | Grids in grids share the columns and rows of the outer one, nested ones too, with its line names, own gaps and insets; boxes equal to Chromium's in 14 of 14 measured. Not run on GoDeep yet |
| svg sizes in units | 2026-12-23 22:59 | n/a |  | svg width=1em, 2rem and other units in the attributes; such icons were as large as the page (react.dev). |
| table borders (collapse) | 2026-12-24 03:56 |  |  | Merged table borders have their styles (dashed, dotted, double, groove, ridge, hidden), meet as in Blink and are right in tables that run to the left; 13 tables compared with Chromium 149 on a PC |
| tables | 2026-12-23 07:09 |  |  | Tables are laid out as CSS Tables says: column widths from min, max, given and percent widths, rowspan and colspan, captions, vertical-align, border-spacing, merged borders, table-layout: fixed. 25 of 26 test tables measure as in Chrome on Windows (the other by 0.1 px); not seen on the Mac yet |
| text in flex boxes | 2026-12-24 04:38 | n/a |  | Text right in a flex box no longer takes over the align-self and auto margins of the box, which put labels of buttons too high or to one side. Same places as Chrome in seven cases in a test. Not tested on Parallels or the Mac. |
| text in shadow trees | 2026-12-23 18:15 |  |  | Text with no element around it in a shadow tree has the host's style, links around web components can be clicked, and buttons have Chrome's own look; compared with Chrome on Windows. Not run on Parallels or the Mac. |
| text wrapping | 2026-12-22 22:07 |  |  | YouTube's titles wrap onto two lines and end in an ellipsis: pre-wrap and pre-line wrap, -webkit-line-clamp, text-overflow, overflow-wrap, word-break, nowrap spans, no-break spaces, and breaks after hyphens and between Chinese and Japanese characters. Seen on a local page on Windows, not on YouTube yet. Compiled for bare metal, not run there; Thai has no breaks |
| text-emphasis | 2026-12-24 04:06 |  |  | Emphasis marks at letters (text-emphasis, its color and position), with the room between lines that Blink makes for them; 11 line heights equal Chromium 149's on a PC. Small marks from other fonts are smoother than Chromium's |
| text-indent hanging and each-line | 2026-12-24 05:24 |  |  | Lines begin where Chromium's do in 6 cases. Not run on GoDeep yet |
| text-wrap: balance and text-indent | 2026-12-23 23:08 | n/a |  | Headings with text-wrap: balance have lines of the same length, up to six, and the first line of a block is moved by text-indent; where Chrome puts the words. Left: pretty and stable wrap as auto does, hanging and each-line. |
| width from height and shape | 2026-12-24 07:53 | n/a |  | A box with aspect-ratio gets its width from its height, also in rows, columns and grids and where a box asks how wide its content is; Figma's menu is where Chrome has it on its saved page. Boxes in the middle or at the end of a column keep their margins, and those too wide for it stick out. 482 of 531 cases of a test give Chrome's answer; the test lists the other 49, 40-odd of them an inline element with a margin around a block, which has a line of its own in Chrome. Not tested on Parallels or the Mac. |
| width of boxes with floats | 2026-12-22 21:48 |  | 2026-12-22 21:53 | A box as wide as its content counts floats side by side, so w3schools' top menu is one row and no longer covers the page. On the M1 Pro: with bc09258e the top menu of w3schools.com/js is one row and no longer covers the page |

## `pkg/web/mode`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| A script's referrer and referrerPolicy | 2026-12-24 10:28 |  |  | fetch and Request obey them, and refuse what Chromium refuses; before, the page's address went out even with no-referrer. |
| Chromium 162 beside Gomium | 2026-12-24 12:29 |  |  | The view chromium162_vs_gomium162 in godeep.db shows what Chromium 162 does beside what Gomium does today, differences first, with the measured ones. Host tests only |
| Chromium's own settings (pref.*) in the table | 2026-12-24 12:14 | n/a |  | the 206 settings of chrome://settings that Gomium lacks are rows of browser_settings with Chromium 162's defaults, the file that registers each and why it isn't used yet; tests of the table pass. Three defaults that the list had wrong are corrected. None is read by Gomium yet. |
| Modes chromium162 and googlechrome159 | 2026-12-24 10:37 |  |  | chromium162 is the default: Chromium 162.0.8227.0 built from source, so no H.264, HEVC or AAC anywhere (rows media.h264, media.aac). googlechrome159 is Google Chrome 159.0.8154.113 with them. Each has its own measurement from its own browser (pkg/web/mode/measured), and a saved choice of chromium carries over. A file opened by its address with type audio/aac is still shown, not saved. Not yet run on the Mac. |
| Old fixed values from the table | 2026-12-24 10:27 |  |  | DNS, HTTP/3 and cache times, WebGL and network values, YouTube's browser name and nytimes.com's own-name rule come from the mode or are gone. Rows search.* are written down only: the window still asks DuckDuckGo. |
| One readable table of settings | 2026-12-24 15:41 |  |  | The rows of back_forward have a test of what they do (TestRowsOfKeeping), as every row in use must. |
| gomium162, a mode of what Gomium does today | 2026-12-24 12:36 |  |  | 380 settings with the values that Gomium uses today and its own User-Agent; 121 are as in chromium162, 259 not. Pages see the same in both modes (host test). The view chromium162_vs_gomium162 compares the two modes |
| one table of settings | 2026-12-24 12:06 |  |  | 379 settings in each mode: 55 used, 30 partly, 286 not used yet, 8 fixed. Every one marked used or partly has a test that changes its row and sees the effect. Chromium's 206 preferences, 69 site settings and its limits are in with its defaults. Tested on the PC, not on the Mac |
| the same settings for every site, and gomium162 at launch | 2026-12-24 13:12 |  | 2026-12-24 13:55 | No setting and no code for single sites any more: every site gets the values of the chosen mode, accounts.google.com and nytimes.com too. Gomium starts in gomium162, with its own name for every site, H.264 where there is a decoder, and AAC; --mode=NAME is for one launch. What --choose-mode keeps isn't used for now. Host tests only; no sign-in tried. Mac, 43da261d, 12-24: a launch without arguments is gomium162, though googlechrome159 had been chosen before, and a page hears Gomium's own user agent. |
| values of the computer | 2026-12-24 12:29 |  |  | Memory, system version and size of the disk are asked on Windows, macOS and Linux (board/computer), and the memory on bare metal. Seen on Windows 11 only; not tested on a Mac. Network quality is still fixed |

## `pkg/web/paint`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| Corner radius and border of each side | 2026-12-22 21:19 |  |  | Each corner has its own radius, and a rounded border may leave out a side or color each one, so YouTube's search box and like/dislike buttons are round on one side as in Chromium. Checked on Windows with a page made of the same CSS, not on YouTube itself. Elliptical corners are drawn round |
| Subtitles over a video | 2026-12-24 05:51 | n/a |  | The cues of text tracks that show are drawn over a video as Chromium does: size by the video, lines, position, size and align settings, bold, italic and underline, above the controls, none over another. On a test page they are where Chrome has them; its lines are 22 pixels high and ours 20, as the font is another. A video without controls keeps the picture's shape (object-fit: contain). Not done: ::cue styles, regions, vertical text, ruby. Not tried on the Mac |
| ambient light behind a video | 2026-12-24 22:13 |  |  | Canvases that only a transform enlarges are drawn right where they are shown, and gradients on several cores. A video picture on a page like YouTube's in the dark theme at 3456x2000: 507 ms before, 32 ms now, the whole page 912 and 45 ms, on a PC. The same as Chromium 162 but for text and edges. Not yet timed on the Mac. |
| background size, place and repeat | 2026-12-23 02:44 |  |  | background-size, -position and -repeat, for pictures and gradients, also from the background shorthand and with variables, and on inline elements: 27 boxes look as in Chrome. A later background shorthand clears the picture and color of an earlier one. SVG pictures from files are drawn at the size they are shown, so they stay sharp. Only one layer is painted, and background-clip, -origin and -attachment are ignored. Seen on the PC only, not on the Mac |
| backgrounds fixed to the window | 2026-12-24 00:45 |  |  | background-attachment: fixed places a background in the window, also while scrolling. Left: in a turned or transformed box it scrolls, as does what is painted ahead for smooth scrolling |
| border-image and oval corners | 2026-12-24 03:24 |  |  | border-image with gradients and pictures, corners with two radii, and dashes that follow them look the same as Chromium's on two pages of 27 boxes. A border-image of an SVG without a size is not tested |
| borders in all styles | 2026-12-23 15:08 |  |  | Dashed, dotted, double, grooved, raised and sunken borders, and sides of several colours cut at their corners, are drawn as Chrome draws them. Seen in Gomium on Windows beside Chrome, not yet on Parallels or the Mac. Left: collapsed table borders are always solid |
| dark mode (prefers-color-scheme), z-index, linear-gradient, box-shadow, SVG transforms | 2026-12-20 22:51 |  |  | Added per-Page/RuleSet prefers-color-scheme:dark\|light + live window.matchMedia change events (github.com/golang/go pixdiff vs Chrome dropped 91.58% -> 24.58%, -67pp; youtube.com 6.12%), z-index stacking order, linear-gradient with rounded-corner clipping, outer/inset SDF-Erfc box-shadow, and inline SVG <g transform>/viewBox/preserveAspectRatio/CSS sizing; 3x pkg/web + tools/webref tests, nofakes, go vet, and applem1 build pass |
| filters, shadows and outlines | 2026-12-23 13:52 |  |  | filter, backdrop-filter, text-shadow, outline, opacity of a whole group, one large round corner, and turned boxes; compared by eye with Chrome's pictures of test pages. Clip in one direction and blend modes are not done. Not run on Parallels or the Mac yet |
| focus ring of outline: auto | 2026-12-23 18:38 |  |  | Drawn as Chrome does: 2 pixels of #101010 on the edge of the element with a white line around it, white in dark for color-scheme: dark; pixels compared with Chrome's screenshot. Gomium's own test asserts it. The dark one is from Chromium's source, not compared. Same-settings numbers for the form controls: 60 controls 2,792,429 to 1,024,432, 60 more cases 4,638,027 to 1,563,053 |
| mix-blend-mode | 2026-12-24 03:25 | n/a |  | All 16 modes and plus-lighter are drawn, also inside isolated, faded and turned groups: 204 colors as Chrome shows them in a test. Left: more than six blended boxes that overlap in a chain, background-blend-mode. Not tested on Parallels or the Mac. |
| object-fit and object-position | 2026-12-23 23:08 | n/a |  | contain, none and scale-down keep the shape of a picture, which was pulled to its box, and object-position moves it; ten cases as Chrome has them. Left: a video that says nothing should be contain. |
| page background | 2026-12-24 03:34 |  |  | The background of html or body fills the window behind z-index -1 layers, pictures and gradients too; confirmed against Chromium 149 on a PC |
| round corners | 2026-12-23 01:30 |  | 2026-12-23 01:39 | Round corners cut off all of a box's content, not only a picture directly inside it: YouTube's thumbnails have round corners on the M1 Pro with bb67ff82 |
| scaled boxes that hide what doesn't fit | 2026-12-23 20:27 | n/a |  | Their text was lost if the box itself painted nothing: the label in the selected field on Facebook's and Instagram's login. Not tried on the Mac yet. |
| scrolling | 2026-12-23 08:30 |  |  | Scrolling moves what is painted and paints only the new strip and the fixed and stuck boxes, letters are kept, rounded sides go row by row, no copy per frame. Gomium window on Windows at scale 2: median frame about 5 ms on BBC, 2 to 5 on Wikipedia and w3schools, from about 22; p95 25 to 61 ms. Same pixels as a full paint (TestScrollIsLikePaintingAll). Not run on Parallels or the Mac yet; z-index still only orders siblings |
| underlines, clip-path, hidden and faint text | 2026-12-23 14:54 |  |  | Lines along text in all styles, leaving room for letters; clip and clip-path; opacity and visibility of inline elements; shadows blurred exactly. Live pages, pixels that differ from Chrome at 1280x800: GitHub 5.4% (17.9% before), Wikipedia 9.6% (14.8%). Left: borders of two colours meeting at a corner, dashed borders, areas that scroll inside a page |
| video and audio controls | 2026-12-23 18:46 |  | 2026-12-23 19:28 | On the Mac play, pause, mute and the time line answer clicks, for a web MP4 and an MP3. Drawn as Chromium draws them (sizes and icons from its sources). Colour difference on 14 players: 5,233,938 to 213,901. Left: full screen, the menu, the volume slider |
| wavy and double text lines | 2026-12-24 03:24 |  |  | The wave, the second line and the overline are where Chromium has them, and make room for letters |

## `pkg/web/raster`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| AVIF images (gav1d) | 2026-12-22 20:39 |  | 2026-12-22 20:46 | YouTube results show their thumbnails in the Gomium window on the M1 Pro (2e2fd0ca), about 20 s after opening. YouTube sends AVIF whatever the Accept header says. About 2 ms each on the PC |
| Japanese, Chinese and Korean text | 2026-12-23 02:18 |  |  | Noto Sans CJK Regular (Open Font License, 16.5 MB, from notofonts/noto-cjk) is in the image for systems that bring no such font: bare metal and Linux. It is parsed when a page first needs it (0.7 MB of memory). Drawn right on the PC with the system's fonts taken out; not yet seen on the Mac |
| SVG colours | 2026-12-23 01:30 |  |  | SVG pictures take every CSS colour (names, rgb(), hsl()), where seven names and hex worked. Windows only so far |
| SVG preserveAspectRatio | 2026-12-23 06:34 |  |  | An SVG drawn into a box of another shape keeps its proportions and is placed by preserveAspectRatio (meet or slice, xMin/xMid/xMax and yMin/yMid/yMax). TestSVGInABoxOfAnotherShape passed 50x on the host; not checked on a live page. |
| SVG stroke/currentColor and system font fallback | 2026-12-20 16:08 |  |  | Added SVG stroke/stroke-width/stroke-opacity/currentColor rendering across rect/circle/ellipse/line/polyline/polygon/path and comma-separated font-family fallback resolution; 5x host tests, nofakes, and applem1 build pass; not tested on Parallels or native Mac yet |
| Web fonts (@font-face, WOFF2) | 2026-12-22 21:15 |  | 2026-12-22 21:30 | On the M1 Pro with 93dbe1f4 YouTube draws in Roboto, and w3schools in its own font with its icons. Still wrong there: ecstuning.com's phone, chat, search and cart icons are empty boxes |
| Windows Verdana and Arial system font loading | 2026-12-22 07:50 |  |  | Loaded native Windows arial.ttf and verdana.ttf families in sysfont_windows.go; verified via pkg/web/raster (50x) and HN/Wikipedia webref diffs. |
| blending and gradients as Skia | 2026-12-24 00:45 |  |  | See-through colors round as Skia does and gradients are dithered with its 8 by 8 pattern; React's start page went from 18.6 to 2.8 percent of pixels with any difference. A gradient takes up to twice as long to paint (1280x800 slanting: 15 to 23 ms). Left: edges of letters, dithering in canvas and SVG |
| corner-shape | 2026-12-24 05:59 |  |  | Squircle, bevel, scoop, notch, square and superellipse() corners for backgrounds, borders, outlines, shadows and clipping; 30 boxes look like Chromium's. Clicks and shape-outside still take corners as round. Not run on GoDeep yet |
| emoji and Arabic fonts in GoDeep | 2026-12-23 19:57 |  | 2026-12-23 20:15 | Seen on the Mac: emoji in colour, Arabic letters drawn. GoDeep and Linux have Noto Color Emoji and Noto Sans Arabic (regular, bold) built in, 10.7 MB, with their OFL licences; Windows and macOS use their own |
| fallback fonts | 2026-12-23 02:16 |  |  | A character that a page's fonts lack comes from another font: on every godeep the terminals' font (arrows, check marks and other symbols: w3schools' Home and Next buttons), on Windows and macOS also the system's symbol, Japanese, Chinese and Korean fonts. Joiners and variation selectors draw nothing. Same characters as Chrome on Windows; not run on macOS. Bare metal still has no Japanese, Chinese or Korean font: that needs a font file in the image |
| font features | 2026-12-24 00:45 |  |  | font-feature-settings, font-variant-numeric and font-variant-ligatures reach the font. 21 text widths and 12 computed values are Chrome's. Left: menus of select, canvas text, font-variant-alternates, -position and -east-asian |
| fonts of Chromium's widths | 2026-12-23 13:52 |  |  | On Windows each named font is the one Chrome takes; without system fonts (godeep) Liberation Sans, Serif and Mono, as wide as Arial, Times and Courier; light text on dark as strong as Chrome's. Not run on Parallels or the Mac yet |
| icon fonts | 2026-12-22 21:48 |  | 2026-12-22 21:53 | Icons that a page writes as a word (Material Symbols: search) are drawn with the font's own picture, and font names written with a backslash (Font Awesome 5) are found: ecstuning.com's phone, chat, search and cart icons show on Windows. On the M1 Pro: with bc09258e ecstuning.com shows its phone, chat, search and cart icons; fonts.google.com not rechecked |
| kerning | 2026-12-22 22:07 |  |  | Pairs such as To and AV stand as far apart as the font says, also in web fonts, and are measured as they are drawn, so words have no odd gaps. x/image gave the kerning in font units whatever the size. Windows only so far |
| outlined text | 2026-12-24 04:52 |  |  | -webkit-text-stroke draws the line along the letters, hollow text too; compared with Chromium by eye in five lines. Not run on GoDeep yet |
| pictures and clip paths in svg | 2026-12-23 18:29 | n/a |  | <image> with a data: URL and clip-path are drawn: Google's logo was missing. A clipPath in objectBoundingBox units doesn't cut yet. |
| pictures kept at the shown size | 2026-12-23 06:24 |  |  | A picture shown twice at one size is scaled once: painting YouTube's video page takes 8 ms, from 19 (median, one live load each on the PC). The copies take 64 MB at most, the oldest go first, and they go with their picture. Not seen on the Mac yet |
| shaping plans kept per font | 2026-12-24 02:36 | n/a |  | A font keeps the plans it shapes text with, for each of its variations; they were made again for every measurement. A short accented word takes 2.0 instead of 12.5 microseconds on the PC. Not measured on the Mac. |
| slanted text without an italic font | 2026-12-24 02:36 | n/a |  | Italic text in a font that has no italic is leant by a quarter, as in Chrome; it was drawn upright. Web fonts, installed fonts and fallbacks. Seen on Microsoft's saved copy on the PC. Left: font-synthesis is ignored. |
| svg masks | 2026-12-24 03:25 | n/a |  | Mask elements, percentages, and text placed by its baseline in the page's fonts are drawn in inline SVGs, compared with Chrome in a test. Stripe's Sign in button shows its text. Left: masks in units of the shape. Not tested on Parallels or the Mac. |
| symbol and maths fonts | 2026-12-23 21:22 |  | 2026-12-23 22:06 | GoDeep's pages have DejaVu Sans, Noto Sans Symbols 2 and others for symbols, maths and rare letters. Mac, d6480f70: thirteen of them in a page (U+A792, contour integral, aleph, Mercury and so on) are drawn, none as a box |
| text direction, shaping and emoji | 2026-12-23 19:36 |  | 2026-12-23 20:15 | Seen on the Mac: Arabic letters join, and emoji are in colour. Hebrew and Arabic pages run from the right (direction, dir, bdo, bdi, unicode-bidi; all 91,707 cases of Unicode's BidiCharacterTest pass), marks sit on their letters, and emoji sequences work where the system has a font for them |
| text widths and line heights as in Chromium | 2026-12-23 19:51 |  |  | 336 of 355 text samples are as wide as in Chromium (291 before) and 350 as high: the font library's glyph filter dropped kerning for small letters, also in web fonts; fonts join fi and ti; small capitals of the font itself; lines grow with the other fonts on them; font: menu; more Windows fonts. Left: font-stretch, font-size-adjust, font-kerning, Sitka, Symbol. Not seen on Parallels or the Mac |
| webp colors | 2026-12-24 03:25 | n/a |  | Lossy WebP pictures have their full colors: white was shown as 235 and black as 16. Same colors as Chrome in a test. Not tested on Parallels or the Mac. |

## `pkg/web/share`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| fair shares and a memory limit for each tab | 2026-12-24 16:59 | n/a |  | Scripts of tabs behind rest when they would fill more than three quarters of the processors: beside 64 endless workers the shown tab counts about 50 times a second, before about 10. Scripts may hold half of the memory, at most 4 GB, as in Chromium (limits.script_memory_megabytes); then their tab shows Out of Memory. Decoded pictures and layout are not in that count. Not tried natively. |

## `pkg/web/tls`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| Chromium 162's TLS hello | 2026-12-24 17:02 |  |  | A connection starts as Chromium 162's: ciphers, groups, key shares, signature algorithms, extensions, GREASE, a false ECH, application settings, compressed certificates and trust anchors, from the mode's table, for pages and WebSockets; tls.hello Go is the way back. pkg/web/tls is a copy of Go 1.27.5's crypto/tls and has to follow its fixes. Go's own TLS tests pass on it, and it speaks with BoringSSL's test server. Left: resumption, early data, another try with a server's trust anchors, HTTP/3's hello  Joined with main at 7f73323d. |

## `pkg/web/v8`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| Chromium V8 parity: BigInt, Float16Array, SAB/Atomics, ES2022-ES2026 & Intl, private class fields, async generators, Maglev/Turboshaft inlining & Float64 Phi unboxing, ARM64/AMD64 FP+bitwise codegen | 2026-12-22 14:32 |  | 2026-12-22 17:13 | 8e4368d0 natively on M1 Pro: TestLiveV8 passes 13 of 13; GitHub, YouTube, Wikipedia and Hacker News load with 0 console errors (GitHub had 5 before real modules). Left: GitHub takes 21 s (74 scripts), and Wikipedia about 20 s when its page comes with 13 scripts instead of 11 (3.3 s). Which tier ran the code, and async generators, were not checked on the Mac. |
| Chromium conformance (V8's own mjsunit suite) | 2026-12-22 15:36 |  | 2026-12-22 18:24 | 4,339 of 4,410 mjsunit tests pass. Creating an Error no longer scans its receiver's properties; anonymous functions in stack traces are named after what they were assigned to, as in V8. Left: d8-only APIs, memory limits, timeouts. Host tests pass. Race detector not run: CGO unavailable. |
| Functions that never run and optimized code take less memory | 2026-12-22 21:47 |  |  | A function that has not run no longer holds an empty bytecode record, Maglev nodes that optimizing left unused are dropped, and Maglev code goes when Turboshaft replaces it. Live memory is 0 to 11% lower on five saved web apps at the same speed on a PC. Not run on Parallels or the Mac |
| Handle empty statements (nil AST Stmt) in Ignition compiler | 2026-12-22 12:37 |  |  | Fixed compileStmt(nil) returning unsupported statement <nil> on minified JS empty statements (;); verified by go test -count=3 ./pkg/web/v8/... and authcheck all |
| Intl in every language | 2026-12-23 01:59 |  | 2026-12-23 01:53 | Language, region and time zone aliases and likely subtags from ICU's own tables, option checks, Turkish case mapping; V8's intl suite 236 of 287 on the PC. The language formats of 41455116 were seen right on the Mac; this change was not run there. Left: short date ranges, zone names, other calendars, collation, DurationFormat. |
| Intl.DurationFormat | 2026-12-23 03:06 |  |  | Intl.DurationFormat with format, formatToParts and resolvedOptions, following V8's own code and each language's data; Temporal.Duration's toLocaleString uses it. V8's Intl suite 242 of 287. Host only. |
| Memory: unused functions keep only their source | 2026-12-22 21:06 |  |  | Functions a script has not called two seconds after it starts lose their syntax tree and are parsed again if called, as V8 does. In heap profiles of a YouTube results page the trees went from about 190 MB to 15 MB; parsing again cost about 0.1 s. The live heap went from 868 MB to 776 and 681 MB, but that page varies between loads. Left: objects, closures and environments, and whether the heap grows on an open page. Not run on Parallels or the Mac |
| Milestone 1: Go host-func bridge, try/catch/finally, class/extends, descriptors, closures & builtins | 2026-12-22 11:28 |  |  | Implemented RegisterHostFunc/SetGlobal/GetGlobal + syncV8HostFuncs binding __dom/__host/__console/__now/__timer/__webapi, try/catch/finally + V8 Error.stack, class/extends/super, Object.defineProperty getters/setters, lexical closures, Array/String/Function/JSON/Math/Map/Set; verified 3x against real dom.Node mutation + Turboshaft tier-up and nofakes |
| Milestone 2: All 5 Gomium DOM/BOM prelude files boot natively on Pure-Go V8 | 2026-12-22 11:49 |  | 2026-12-22 15:08 | Confirmed natively on M1 Pro (192.168.4.200, b:b39133b8) through webterm: example.com, Wikipedia and Hacker News load with 0 console errors, DOM queries answer. GitHub (5 console errors) and YouTube (2) still hit parser and builtin gaps. |
| Pure-Go V8 4-tier pipeline (Ignition, Sparkplug, Maglev, Turboshaft + ARM64/AMD64 codegen) | 2026-12-22 11:04 |  |  | Implemented pure-Go zero-unsafe 4-tier JS execution pipeline in pkg/web/v8: ast lexer/parser, tagged Value + Hidden Classes (Shapes) + FeedbackVector/ICs, Tier 0 Ignition accumulator bytecode compiler & interpreter with OSR, Tier 1 Sparkplug single-pass peephole baseline compiler, Tier 2 Maglev feedback-specialized CFG/SSA compiler with exact deoptimization back to Ignition, Tier 3 Turboshaft SSA optimizer (Loop Phi unboxing, constant folding, algebraic simplification, GVN/CheckMaps elim, LICM, Escape Analysis scalar replacement, DCE), and ARM64/AMD64 machine code lowering. Verified 50x host tests, benchmarks (Ignition 70.7us -> Turboshaft 29.8us, 2.38x), go vet, and nofakes. Not yet wired into pkg/web/js DOM prelude or tested on Parallels/native Mac. |
| Small methods are inlined | 2026-12-22 21:50 |  |  | A call of a method that is always the same one and only computes from its arguments and this no longer makes a call: 193 to 35 ms for a million on a PC. Loop variables move without a buffer, and unused ones not at all: simple loops take about 25% less time. Methods with branches or that write are still called. Not run on Parallels or the Mac |
| Smaller values, objects and functions | 2026-12-22 21:42 |  | 2026-12-22 21:46 | Value 80 to 48 bytes, Object 192 to 96, Function 288 to 144: one reference instead of a field per type. Live memory is 11 to 19% lower on five saved web apps with the same number of objects, and engine benchmarks are the same or up to 20% faster on a PC. Not run on Parallels. On the M1 Pro: with 20169c36 one signed-in YouTube results page has 757 MB live in the heap profile, 1171 MB with 93dbe1f4 (other memory changes are in between) |
| Temporal | 2026-12-22 21:59 |  | 2026-12-23 01:28 | Scripts can use Temporal: all eight types, Temporal.Now, Date.toTemporalInstant and formatting by Intl.DateTimeFormat; mjsunit 4261 of 4410. On the M1 Pro with 940487b0 Temporal.Now gives the right local time and zone in a page. Left: text in calendars other than Gregorian (Intl.DateTimeFormat refuses them), Intl.DurationFormat, test262 not run |
| WeakMap, WeakSet, WeakRef and FinalizationRegistry are weak | 2026-12-22 21:14 |  |  | They kept everything put in them for as long as the page lived; now keys, and values only reachable through their keys, are collected, WeakRefs empty and FinalizationRegistry callbacks run. A WeakMap that dies before its keys leaves its values with them until they join more maps. Not run on Parallels or the Mac |
| WebAssembly on the engine's own values | 2026-12-24 13:24 |  |  | The interface of WebAssembly is in the engine: the buffer of a memory is the module's own bytes, and memories (also shared), tables, globals, tags and functions go between modules. A call takes 0.17 us, 1,060 before, when each copied the memory twice. 3 of 1,030 results of Chromium's wasm/jsapi tests differ (old exception instructions); TestWasmAsChromium has 136 answers of Chromium 162. Not run on Parallels or the Mac yet; what is missing: docs/os/NotChromium.md |
| a limit on optimizing one function | 2026-12-24 14:32 |  |  | At most 40 times each, as a safety net, and a frame in older code no longer throws newer code away. It was not what made Pinterest slow: there about 70 functions are compiled 6 times or more, in milliseconds. |
| base64 read and locale variants | 2026-12-23 07:03 |  |  | Uint8Array base64 counts trailing whitespace in read, rejects a leftover character when the output buffer is full, and walks UTF-16. Intl.Locale rejects a variants string longer than 179. mjsunit base64-streaming-chunk-boundaries and regress-557076207 pass. Host tests 50x. Race detector not run: CGO unavailable. Not run on the Mac yet. |
| calls between optimized functions | 2026-12-23 02:31 |  |  | Optimized code calls optimized code directly: a small call takes 93 ns, from 140. typeof tests, === and object literals are cheaper too. The saved BBC News page loads in about 3.05 s on the PC; before today's work it took about 4 s. mjsunit unchanged at 4342 of 4410. Host only. |
| closed pages are freed | 2026-12-23 02:14 |  | 2026-12-23 02:13 | Confirmed on the Mac at 96987ba2 and dcb6b98c: BBC News opened and closed repeatedly, memory from the system stayed at 1.6 GB or less where 41455116 climbed to 4 GB and restarted the Mac; a closed YouTube page was freed too (323 MB live). A page that used FinalizationRegistry or drew on a canvas had been kept for good. |
| d8 Realm | 2026-12-23 08:30 |  |  | d8 Realm.create, createAllowCrossRealmAccess, global, detachGlobal, navigate and dispose. Private fields on a foreign or detached global throw TypeError no access. Host TestD8RealmPrivateAccess passed 50x; mjsunit regress-crbug-1321899 and 1339722 pass 8 of 8. Not confirmed on a native boot of this change. |
| d8 Worker | 2026-12-23 07:21 |  |  | d8 Worker runs each worker on a goroutine with its own isolate. postMessage, getMessage, terminate, SharedArrayBuffer and Atomics work across workers. Host tests 50x. mjsunit Worker tests in the default suites and mjsunit/d8 pass; wasm Worker tests stay skipped. Not confirmed on a native boot. |
| d8 realms | 2026-12-23 14:20 |  |  | The conformance runner knows --allow-unsafe-function-constructor, which lets a script use the Function constructor of a realm it has no access to. V8's own mjsunit tests: 4,496 of 4,555 pass |
| date ranges per language | 2026-12-23 03:03 |  |  | formatRange and formatRangeToParts write what two dates share once, as Chrome does (Jan 10 – 20, 2007), from Chrome's own patterns for each language. New tests also check that scripts that never end stop when their page closes and don't hold up the garbage collector. mjsunit 4345 of 4410, no regressions. Host only. |
| deferred evaluation stack overflow | 2026-12-23 07:50 |  |  | A stack overflow at the start of deferred module evaluation is recorded as the module error, so defineProperty throws RangeError. modules-import-defer-stack-overflow-on-sync-eval passes. Host tests 50x. regress-559893859 still fails. Not confirmed on a native boot script. |
| deferred module namespaces | 2026-12-23 07:43 |  |  | Deferred namespace then is absent and does not run the module. A deferred import waits for an async cycle whose member has finished while the root is still awaiting. for-in does not repeat a key that an empty prototype hid. modules-import-defer-sync-eval-async-cycle, regress-564879562, regress-577601306 and regress-import-defer-for-in-prototype-cache pass. Host tests 50x. Stack overflow on sync eval still fails. Not confirmed on a native boot script. |
| deferred module stack traces | 2026-12-23 07:36 |  |  | modules-import-defer-stack-trace passes. in and instanceof point at the operator, await has a source position, a top-level async frame prints async plus the location, and v8conf no longer prefixes bundled modules with a newline. Host tests 50x. Other deferred-module failures remain. Not confirmed on a native boot script. |
| document.all passes for undefined | 2026-12-24 17:18 |  |  | typeof, == null and conditions take document.all for undefined in all tiers, so pages that test for old browsers don't take their old way. It can also be called. |
| endless WebAssembly can be ended | 2026-12-24 16:59 | n/a |  | On GoDeep WebAssembly is interpreted, not compiled, and wazero's interpreter never looked whether to stop during calls: wasmstop test ran for minutes on the Mac (3775abb5). It counts loops and calls now, as compiled code does (third_party/wazero). wasmstop test names its steps, fits its work to the machine and gives up after 40 s. Tested on Windows, compiled and interpreted; needs wasmstop test on the Mac again. In compiled code eight JetStream programs take between 4% less and 6% more time. |
| error messages and places | 2026-12-23 07:55 |  |  | Errors are worded and placed (line and column) as in Chrome: 254 of V8's 269 message tests, was 119. The names of things in messages (x.y is not a function, f is not a function or its return value is not iterable) come from parsing the expression again as V8's CallPrinter does; syntax, import and export errors point where Chrome points; stores, operators, await and yield have their own places. Module link errors name the place in the importing module. Left: 5 JSON.stringify places, two module tests that d8 reports itself, single cases. Page load and memory on a saved BBC page unchanged within noise. Not tested on Parallels or the Mac. |
| errors as in Chromium 162 | 2026-12-24 10:49 |  |  | text, line and column of uncaught errors compared with Chromium 162 on 1,488 small scripts: 37 still differ, mostly DOM messages without 'Failed to execute', JSON.parse places and accessor fields; lines count from the start of the document; strict code can't set an undeclared name in a page; unhandledrejection comes after waiting timers and messages; test262 not yet run with this; not yet run on GoDeep |
| for-in and frame reuse | 2026-12-23 06:52 |  |  | for-in keeps the enumerable names per hidden class: 6x faster on small objects (PC). Finished calls in Ignition give their frame to the next one, which saves an allocation per call. mjsunit unchanged. |
| functions with closures reach Maglev and Turboshaft | 2026-12-23 02:23 |  |  | Any function whose variables an inner function uses had stayed in Sparkplug; now it is optimized like others. Methods of strings, numbers and arrays are cached at the call, common built-ins such as charCodeAt skip the stack frame, registers are shared between blocks, and each page script is parsed once, not twice. A saved BBC News load runs about 10% faster on the PC. mjsunit unchanged at 4342 of 4410. Host only. |
| host calls into a running script | 2026-12-23 08:53 |  |  | A script no longer stops partway with context canceled after Go code calls Runtime.Call, Eval or EvalModule while it runs (drawing a canvas during layout did): the script goes on with its own context. The promise callbacks that wait now stay waiting until no script runs, as HTML says. Not run on Parallels or the Mac |
| less memory while loading | 2026-12-24 05:24 |  |  | Loading CNN and Target allocates 8 to 17% less; load times stay the same within the noise; test262 unchanged at 52,700 passes. Not run on GoDeep yet |
| long texts after a reload | 2026-12-24 00:25 |  |  | Reading a long text with other than ASCII characters one unit at a time no longer compares the whole text on every read when an equal copy was read before, as after a reload. Fails without the fix: 20,000 reads of a copy of 3.4 MB took 2.4 s, now under 0.2 s. Not seen on the Mac yet; left: two pages that read equal copies in turn still compare them |
| loops with two ways in, optimized | 2026-12-24 11:07 |  |  | Turboshaft's hoisting took the first way into a loop for the only one: pako failed on correct data with 'incorrect data check' (since at least c2ed58dd), React error 462 on Yahoo and Vercel. Fixed; functions with values used where they may not have been computed now run unoptimized; packing and hashes compared with Go's libraries, 400 random programs with the plain engine; not yet run on GoDeep |
| machine code for number loops | 2026-12-23 13:10 |  | 2026-12-23 13:26 | Mac, 63442bcc: jsjit test 5000 also passes while w3schools scrolls. On by default for every page since the native test passed; shell command jsjit turns it off and on (godeep.db, for pages opened afterwards). ac88af5f on the Mac: jsjit test 5000 passes, five of the six loops run 10 to 25 times faster (lcg: no gain, no loop with machine code), and 5000 random scripts agree. BBC, GitHub, Wikipedia, Hacker News, pkg.go.dev and w3schools load in about the same time with it on and off, with the same console errors. Needs: the test while a page is open and scrolling; hours of use; Math.imul and what else real pages spend time on |
| more functions reach the optimizing tiers | 2026-12-23 06:37 |  |  | Functions with destructuring, object and call spread, for-in, arguments, delete, super and derived constructors are now optimized by Maglev and Turboshaft (OpRuntime calls the interpreter's own helpers); they stayed in Ignition and Sparkplug before. PC microbenchmarks: destructuring 2x faster, derived classes and spreads 1.2 to 1.4x. mjsunit and Intl unchanged. Static count in YouTube's saved scripts only; the live page is not measured. Left: try/catch, for-of, async functions. |
| number keys and a faster optimizer | 2026-12-24 08:57 |  |  | a number as the key of a plain object is made a string once: a million such reads take 67 ms, from 88; the optimizer drops needless phis in one pass over a function, not one for each, about 0.1 s less on a saved Best Buy; not yet run on GoDeep |
| optimized code and objects of many shapes | 2026-12-23 14:06 |  |  | A function that meets objects of new shapes is no longer kept out of the optimizing tiers for good: each property access gets general code after two misses, the whole function after eight. In 14 apps of Speedometer 3.1 on the PC the script steps take 8% less time in total (best of 12 runs; the PC was busy). Also: a function of another realm is no longer inlined. Not run on Parallels or the Mac |
| optimized code layout | 2026-12-23 07:08 |  |  | Optimized code runs from a flat list of instructions with their registers next to each other, instead of following a pointer per operation, and calls reuse their scratch registers instead of clearing 450 bytes. The saved BBC page loads 5 to 10% faster than with the build before it (PC). mjsunit 4,347 of 4,410. |
| other calendars in dates | 2026-12-23 06:27 |  |  | Intl.DateTimeFormat writes the 16 other calendars of Chrome (Japanese, Buddhist, Chinese, Dangi, Hebrew, Islamic, Persian and more) with each language's names and patterns, and Thai and Persian use their own calendar by default. 268 of V8's 287 Intl tests pass. Host tests only, not run on Parallels or the Mac |
| page load speed on the Mac | 2026-12-23 07:35 |  | 2026-12-23 07:33 | At 74369b13, webterm loads live bbc.com/news 6 times out of 6 in 5.0 to 5.8 s, with no script errors and at 1280 px wide; at b9758fe4 it took 17.5, 17.1 and 12.3 s. github.com/golang/go loads in 4.4 s. The engine checks pass. The 'no such node' error and the 3792 px width seen at 00d58c1c have not come back since a4c81d69. Pages in a Gomium window are not checked yet. |
| passing on arguments, and optimizing once | 2026-12-24 08:34 |  |  | optimizing once is back: the fault it showed on Yahoo and Vercel (React error 462) was in Turboshaft's hoisting, which took the first way into a loop for the only one when the loop goes round through a catch block; fixed, and every optimized function is now checked for values that are used where they may not have been computed, and runs unoptimized if there are any: none on 7 saved pages; Yahoo 8 of 8 and Vercel 6 of 6 loads clean; not yet run on GoDeep |
| places and texts of thrown errors as in Chromium 162 | 2026-12-24 12:11 |  |  | 671 scripts with Chromium 162's own answers are a test (testdata/throws.txt), 9 of them marked as still different; the first instruction of a statement has the statement's place, as in V8; not yet run: all of test262 and the page tests with this change |
| script memory | 2026-12-23 07:11 |  |  | Regular expressions are compiled when they are first run, property caches are 56 instead of 184 bytes, and bytecode keeps no spare room: the saved BBC page has 258 MB in use instead of 318, of which 60 MB are the saved files (PC). mjsunit 4,348 of 4,410, language tests unchanged. |
| script speed: fewer steps | 2026-12-23 15:24 |  |  | The optimizer does common pairs of steps as one, branches without computing the opposite first, and lets values that are not needed at the same time share a register: React's to-do app 330 to 296 ms on the PC, Angular 290 to 271. V8's own tests pass as before; test262 not rerun with this yet |
| script speed: loops and small functions | 2026-12-24 06:25 |  |  | A long loop moves to Turboshaft code while it runs, and small functions with branches or stores become part of their callers, also other closures of the same function. On a PC, 2 million calls: empty 120 to 28 ms, two numbers 190 to 47, methods 170 to 55, closures 117 to 53 (Chromium 12, 2, 2, 6). Adding and removing page elements is only slightly faster. Tests in osr_test.go and inline_branch_test.go; not run on Parallels or the Mac |
| script speed: reads in loops | 2026-12-24 07:27 |  |  | Shape checks, property reads and number checks that nothing in a loop changes are done once before it, and lengths and elements are read without a general call. On a PC: 3 million property reads 54 to 2 ms (Chromium 1.4), 2 million array reads 59 to 36 (3.6), 2 million empty calls 28 to 1 (12). Tests in hoist_test.go; not run on Parallels or the Mac |
| separate global environments (realms) | 2026-12-23 13:44 |  | 2026-12-23 14:07 | Mac, 63442bcc: the live engine checks pass and BBC, GitHub, Wikipedia, Hacker News, pkg.go.dev and w3schools load with the console errors they had before. Each realm has a global object and built-ins of its own, and code runs with those of the realm it was made in, in every tier. test262: 52,676 of 52,850 pass (from 52,413), 24 fail only here and mostly on Unicode data; mjsunit 4,487 of 4,555. Not used by iframes yet; not run on Parallels or the Mac |
| sorting and capitals per language | 2026-12-23 07:28 |  |  | Intl.Collator and localeCompare sort by the full Unicode method with ICU's rules for every language Chromium has (package collate): root order checked with GODEEP_ICU against Unicode's conformance files, 206,268 strings in order, 2 of 227,779 shifted ones out of order (U+FFFE); ICU's own rule tests: 43 of 1,281 comparisons differ (artificial rules). Greek and Lithuanian capitals; lists without empty parts. V8's intl tests 279 of 287 (3 of the 8 others need non-default flags), mjsunit 4,349 of 4,410. Not tested on Parallels or the Mac. |
| stack size and register frames | 2026-12-23 08:16 |  |  | Calls charge registers and arguments against a slot stack; --stack-size scales it. Parser call chains count toward nest depth. Module linking checks the body frame, so a half-linked cycle throws RangeError. Host tests passed; mjsunit regress-559893859, regress-485267831, regress-588911908 and regress-577749896 pass. Not confirmed on a native boot of this change. |
| test262 | 2026-12-23 14:54 |  |  | The last 24 tests that Chrome passes and we failed are fixed; split takes its fast path only when reading the limit cannot run code. The full test262 run follows |
| test262: Intl | 2026-12-23 12:30 |  |  | Intl passes test262 but for 10 tests that need realms: 3,395 of 3,421 (V8 lists the other 16 as failing in Chrome). Fixed: canonical names in -u- and -t- extensions, Locale options and region rules (rg, sd), legacy constructor symbol, plural rules of languages without other data, symbols of other numbering systems, Azeri and Turkish lower case. Not run on Parallels or the Mac. |
| test262: language and built-ins | 2026-12-23 12:13 |  |  | About 150 language and built-in bugs that test262 showed are fixed (early errors, private methods as one function, super and finally order, BigInt comparisons, revoked proxies, sparse arrays, Atomics.wait refused in a window). mjsunit 4,469 of 4,555. Left: separate intrinsics per realm (about 230 tests), Intl (about 65). Not seen on Parallels or the Mac |
| text matching in long strings | 2026-12-23 13:54 |  |  | A regular expression, trim or String() on a long ASCII string no longer reads all of it to see if it is ASCII: matching at 4,000 places of 200 kB takes 2 ms, from 190. The CodeMirror app of Speedometer 3.1 ran over 60 s and now takes 0.6 s; Chrome takes 0.05 s. Not run on Parallels or the Mac |
| time zone names per language | 2026-12-23 03:14 |  |  | Time zone names (short, long, generic and offset) follow ICU's rules with Chrome's own names in each language; Date's text uses the same names. 255 of V8's 287 Intl tests pass. Host tests only, not run on Parallels or the Mac |
| try and for-of in optimized code | 2026-12-23 06:47 |  |  | Functions with try, catch, finally, for-of and array patterns are now optimized by Maglev and Turboshaft; an exception goes on in Ignition at its handler with the state at that point. PC microbenchmark: try 2x faster, for-of the same. The saved BBC page loads no faster (best 2.6 s before and after); YouTube not measured. mjsunit also passes with all functions optimized after 3 calls. Left: async functions and generators stay in the lower tiers. |
| value layout | 2026-12-23 02:50 |  |  | A value takes 16 bytes, from 48, without unsafe code. The saved BBC News page loads in about 2.6 s on the PC, from 3.1 s, and allocates 1.7 GB, from 2.0 GB; many script benchmarks run 1.3 to 2 times as fast. mjsunit 4344 of 4410 and Intl 236 of 287, no regressions. Host only. |

## `pkg/web/v8/maglev`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| classes in optimized code | 2026-12-24 08:10 |  |  | functions that create classes, and define fields and private methods, are optimized; before, they stayed in Sparkplug; test262 without new failures; no measurable gain on Best Buy; not yet run on GoDeep |

## `pkg/web/v8/turboshaft`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| known fields | 2026-12-24 07:46 |  |  | this, shape checks and fields are fetched once along a way through a function: a hash written as a class takes 48 ms, from 77 (Chromium 3); test262 without new failures; not yet run on GoDeep |

## `pkg/web/v8/words`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| words without spaces | 2026-12-23 03:09 |  |  | Intl.Segmenter finds the words of Chinese, Japanese, Thai, Lao, Khmer and Burmese with ICU's word lists, 1.5 MB packed; before, it cut after each character. Intl.v8BreakIterator is new. Chrome may use a trained model for Thai and Burmese, so a few breaks can differ. V8's Intl suite 253 of 287. Host only. |

## `pkg/web/webrtc`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| calls: transceivers, senders and receivers as in Chromium | 2026-12-24 11:51 | n/a |  | addTransceiver, addTrack, removeTrack, track and negotiationneeded events, descriptions made by themselves: two connections of one page connect with audio offered (host test). Whether a transceiver receives can't be changed later (Pion). Sound sent and heard in a call not tested; not run on the Mac. |
| hardware media bridge (Camera/Mic/Speakers/VideoSink) | 2026-12-20 22:46 |  |  | Added capability interfaces (CameraSource, MicSource, AudioSink, VideoSink) matching drivers/apple/{isp,aop,macaudio} and pkg/web/playback plus supervised MediaBridge (NV12/YUV->NRGBA, 3-ch downmix, 48k<->8k resample, G.711 u-law, VP8 RTP depacketizer, AudioRing, Manager.BindMedia, zero bare go); 5x host tests, nofakes, go vet, and applem1 build pass; pending live native call test |

## `pkg/web/wire`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| Requests as Chromium sends them | 2026-12-24 08:58 |  |  | On by default in chromium162 and gomium162; connection.sender go is the way back. Tried on this PC with the saved files of 3 sites over HTTP/1 and HTTP/2: 35172 answers each way, none wrong, as fast as Go's own, the 3 pages the same; 100 MB both ways. Not run on the Mac. Left: after a redirect Chromium sends the hints last; TLS is still Go's. Headers without a place in the table have one fixed order. The comparison with Chromium also runs as GoDeep's desktop runs Gomium: with its clock and dialer, at a public address. |

## `pkg/web/xpath`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| document.evaluate | 2026-12-24 19:48 |  |  | parser and evaluator with Blink's answers: 437 of 438 of a table the same as Chromium 162's and nearly all of its XPath tests; processing instructions and CDATA sections are nodes of their own |

## `pkg/webaudio`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| Web Audio | 2026-12-24 22:32 | n/a |  | Web Audio in Go: all nodes, automation, AudioWorklet with processors in a runtime of their own, decodeAudioData, media elements and streams as sources, live contexts at the rate of the sound device. 146 channels of OfflineAudioContext compared with Chromium 162: 80 identical, the others within 6e-6; what scripts see compared too. Left: renderSizeHint other than 128, chained Ogg files, MP3 comes with 16 bits. Never heard from a device yet: every test is muted; needs a try by hand on the Mac and on Windows |

## `pkg/webm`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| pure-Go WebM/MKV EBML demuxer for hardware AVD playback | 2026-12-21 07:39 |  |  | Added streaming pure-Go EBML/Matroska/WebM demuxer (pkg/webm) supporting VP9/H.264/HEVC/AAC, Xiph/fixed/EBML lacing, and unknown-size clusters, wired into apps/sh/video.go (openMediaIndex) so .webm and .mkv play natively via hardware AVD + speakers; 5x pkg/webm + 3x sh tests, nofakes, go vet, and applem1 build pass; pending native .webm/.mkv playback test |
| writer | 2026-12-24 17:01 | n/a |  | WebM and Matroska files, whole with length and index or in parts as they come. Read back by our reader and by Chromium 162 |

## `pkg/yuv`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| reused picture memory | 2026-12-24 04:45 |  |  | Playing a video makes less waste: decoded pictures, the drawing of video, the outlines of a window's shapes and the screen copies for remote viewing now reuse their memory. On the Mac these four were 83% of about 500 MB taken anew each second (profiles of 2026-12-24 04:14 to 04:17). Unit tests on the PC; the change itself not yet run on the Mac. |
| video drawing | 2026-12-24 00:51 |  |  | Turning decoded pictures into pixels takes about a fifth less time when a video is shown larger than it is (1080p to 3456x1944 on one core of the PC: 24 to 30 ms, was 29 to 35), with the same picture but for rounding; not measured on the Mac |
| video pictures to the screen | 2026-12-16 16:02 | n/a | 2026-12-16 16:17 | Boot 13: 5.7 ms per 1080p picture inside the player, 9.7 ms on one core. NV12 and P010 to BGRA, scaled and turned, BT.601/709/2020. Only 8-bit BT.709 unscaled was shown natively. |

## `tests/gooutside`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| host tests on Windows | 2026-12-23 13:17 | n/a | n/a | Two pkg/web/content tests no longer depend on timing: TestParallelScriptsRunInDocumentOrder and TestSPAAbortControllerAndFetchSignal wait on server handshakes, 600 loaded runs each without a failure. The browser's script order was never wrong. Full go test ./... passes on the PC. |

## `tests/weboauth`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| nofakes web-driver checks + loopback OAuth/OIDC PKCE | 2026-12-20 09:46 |  |  | Completed remaining OAuth/Auth bugs #1 (tab-scoped sessionStorage across cross-origin redirects), #3 (same-origin BroadcastChannel + window.open WindowProxy), #5 (localStorage Proxy enumeration hydration), #9 (SameSite Strict/Lax/None+Secure enforcement + Sec-Fetch/Origin/Referer stripping), and #10 (url.search/searchParams sync, location.hash hashchange, location.replace); added phase2_oauth_test.go over 127.0.0.1:0; 3x tests, nofakes, go vet, and full goboot.bin + applem1.img builds pass on Win11; not tested on native Mac yet |

## `tools/anylinuxfs`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| pure-Go anylinuxfs CLI + macOS NFSv3 mounter | 2026-12-20 11:14 |  |  | Removed generated FAT32/GPT disk image tests (makeTestFAT32, block.MakeGPT, TestCLIBrowseAndCopyRealFAT32AndGPT); pure-logic plist/probe/alignment/socket tests pass -count=50. Not tested against a real FAT32/GPT/Linux partition; needs real macOS diskutil/device run |

## `tools/gapcheck`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| Chromium's own tests, and counts by date | 2026-12-24 18:15 | n/a | n/a | Suite blink runs Chromium's web_tests from its source in both browsers: 1,023 of the 1,384 tests that Chromium passes in 97 files pass in Gomium (73.9%). Full runs are kept in godeep.db and -history prints them. Left: the run of about 1,000 files, and fixing what it finds. |
| differences from Chromium found by machine | 2026-12-24 16:57 | n/a | n/a | CSS declarations, members of interfaces and boxes of random pages asked in Chromium 162 and Gomium. 2026-12-24: css 19292 of 34223, members 25676 of 39528, boxes 910 of 1500 small pages the same. Left: Chromium's own web_tests, counts by day. |
| values on their way in transitions and animations | 2026-12-24 19:35 | n/a | n/a | Suite motion asks both browsers for every property a quarter of the way between two values. Pages are opened with motion shown, which the blink suite lacked: about 390 of its failures were that. blink.txt lists failures by how many saved sites use what fails. |

## `tools/macround`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| a commit onto the Mac in one program | 2026-12-24 16:10 | n/a |  | idle counts on where the last look stopped, so a watcher next to the tests saves the install its wait; build and test take one of the PC's places for heavy jobs; wasmstop tries the end of endless WebAssembly on the Mac and turns it off if it fails. Input waits for 15 unused minutes when somebody used the Mac since the program's own last input. Run against the Mac on 15f365ae: status, exec, shot, gomium, do, save, idle; on Windows: build, test, check. backup, install, restart, watch and wasmstop not run yet. |

## `tools/mainguard`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| tests of each push to main on GitHub | 2026-12-24 17:03 | n/a | n/a | Tests of touched packages and their importers on Windows; names the push that broke one. First run on GitHub not seen yet. |

## `tools/modecheck`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| Only Chrome 159.0.8154.113 | 2026-12-24 09:12 |  |  | No longer the target: see Only Chromium 162.0.8227.0. |
| Only Chromium 162.0.8227.0 | 2026-12-24 09:50 |  |  | FindChrome, webref and modecheck take only the local build of Chromium's own source, 162.0.8227.0, and never Google Chrome. The table is still 159's; its values come from 162 next. |
| a test for every used setting | 2026-12-24 13:54 |  |  | Every row marked used names a test of its effect again: 15 new ones had none named, and three of their effects (search engine, new tab, length of WebSocket messages) had no test. |
| compare the logs of Chromium and Gomium | 2026-12-24 10:40 | n/a | n/a | modecheck -logs opens a page in Chromium 162.0.8227.0 and in Gomium and lists where their logs part; -session records a person's session in Chromium, with local storage read from its profile (session storage only if Chromium left it there); -compare takes two logs. Used on Windows 11 with five made-up pages; the storage part came after the first real session and has been seen with a local page only. |
| compare the logs on whole saved sites | 2026-12-24 12:09 | n/a |  | A relay of WebRTC no longer leads to the local server: Chromium 162's network service ended itself over it on dropbox.com and homedepot.com, and its network log began anew without the page's requests. A log after such a crash is now an error. Both sites have whole logs since (dropbox 238 requests, homedepot 239). |
| loading times of saved sites in both browsers | 2026-12-24 18:01 | n/a | n/a | modecheck -speed loads saved sites in Chromium and in Gomium's window, in turns and from this computer: first picture, DOMContentLoaded, load, files and busy time; -profile writes CPU profiles. Tried on go.dev and github.com on Windows. Also: TestServiceWorkerOutlivesPage gives its worker a minute of rest until that is what it tests, as a busy computer took longer than 300 ms. |
| sign-in on practice sites | 2026-12-24 16:41 | n/a | n/a | go test -tags signin ./tools/modecheck (make check-login): Chromium 162 and Gomium as chromium162 sign in, every byte of both is recorded by tools/wiretap and compared. Both signed in on a site of this computer; at three practice sites only the sign-in pages were opened. A part for GitHub takes its account from web_secrets; it has not been run. Found: Gomium doesn't load @import of style sheets; its TLS hello is Go's. |

## `tools/nofakes`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| Ban site-specific fake HTML replacements | 2026-12-21 23:19 |  |  | Deleted apps/gomium/gomiumgio/youtube_browse.go, youtube_browse_test.go, pkg/youtube/account.go, and RenderBrowseHTML*; removed renderYouTubeBrowsePage interception in webview.go; added reSiteHTMLOverride ban and unit tests in tools/nofakes; verified by go test -count=3 and nofakes |
| ban external-service httptest stand-ins and purge fake OAuth/GitHub/AI/Git server tests | 2026-12-21 19:21 |  |  | Deleted tests/weboauth/ (3 files), apps/sh/ai_agent_test.go, apps/sh/git_https_test.go, and fake GitHub/AI httptest tests in webview_test.go, interact_test.go, fetch_test.go, and ai_test.go; tightened tools/nofakes to reject httptest servers standing in for OAuth/OIDC, GitHub, AI APIs, or Git remotes; OAuth/Google/GitHub login is now explicitly marked untested against real services |
| ban saved-status native replay, in-memory/generated disk images, and fake DARTLookup | 2026-12-21 23:23 |  |  | Deleted tests/native/hardware_test.go, in-memory Btrfs disk builder tests in fs/btrfs/btrfs_test.go, generated FAT32/GPT disk image tests in tools/anylinuxfs/anylinuxfs_test.go, and synthetic DARTLookup handoff test in pkg/goboot/kboot/handoff_test.go; updated tools/nofakes scanner and no-fakes rules in CLAUDE.md, GEMINI.md, GROK.md, SKILL.md, and docs/Testing.md |
| security audit log | 2026-12-24 09:25 | n/a | n/a | docs/SecurityAuditLog.md lists what an audit has to look at (unsafe, old packages and ciphers, weaknesses copied from Chromium); nofakes warns of a file that imports unsafe without an entry. Left: the audit itself, after parity. |

## `tools/sqlite-merge`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| sqldiff git merge driver for SQLite DBs | 2026-12-14 12:33 | n/a | n/a | Git's temporary names (.merge_file_*) no longer read as sqlite3 dot commands, which made every merge of progress.db conflict on the Windows PC. Events are merged by what they say, not by id: each is kept once, duplicates from earlier merges go, committed on either side stays committed. Same in internal/sqlmerge (the shell's git). Both give the same rows on three real merges of this repository |

## `tools/v8conf`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| wasm module URLs | 2026-12-23 07:55 |  |  | v8conf rejects a module URL that ends in .wasm, the way d8 does, so import and import.defer of data:text/javascript,//.wasm fail. regress-572815316 passes. Not confirmed on a native boot script. |

## `tools/videosession`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| Long video session compared with Chrome | 2026-12-24 07:29 | n/a |  | A page with a small player of its own changes the quality while it plays, jumps 60 times, plays at 0.25 to 2, plays 30 minutes at 8 times the speed with old parts removed, fills the buffer until an append is refused, has a slow and a broken connection and changes to another video. With VP8, AV1, Vorbis and Opus on Windows Gomium says the same as Chrome in all of it, but leaves out about 4 of 295 pictures at 60 a second. With ?kind=mp4 it uses H.264 and AAC: run in Chrome only, needs the Mac |

## `tools/webref`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| Reference browser by mode | 2026-12-24 10:39 |  |  | webref.FindFor takes the browser of the mode's own version and brand, and no other. |
| authcheck Google/GitHub login-to-password automation + WebCrypto/Canvas/ClientHints/ReferrerPolicy parity | 2026-12-21 20:06 |  |  | Built godev webref authcheck (Gomium vs local Chromium + --via-go proving Go stdlib net/http is accepted by Google); added WebCrypto ECDH/HKDF/PBKDF2, Canvas 2D gradients/patterns/TextMetrics/DOMMatrix (BotGuard now produces real 2896-byte token), byte-identical Sec-Ch-Ua client hints, Referrer-Policy + <base href> fix, deflate decoding, inline-block button layout boxes, trusted click/input events, and Gomium preventDefault fix; GitHub reaches password prompt cleanly, verified 3x across all 5 packages |
| differential oracle (netdiff/boxdiff/pixdiff) | 2026-12-20 09:46 |  |  | Added live Chrome CDP capture (cdp.go), PureGo pkg/web capture (purego.go), and godev webref diff\|boxdiff\|pixdiff\|netdiff CLI; live webref diff against real Chrome on Win11 verified on example.com and local 127.0.0.1:0 test server |
| local Chromium build auto-detection | 2026-12-21 15:52 |  |  | FindChrome now checks GODEEP_CHROME/CHROME_BIN and local ~/Documents/chromium_project/chromium/src/out/{Default,Release}/chrome.exe; verified live webref diffs against local Chromium (HN 9.92%, Wiki 21.01%, GitHub 24.63%, ECSTuning Modernizr audit) |

## `tools/wptrun`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| Gomium against Chrome on the shared web tests | 2026-12-23 23:50 | n/a | n/a | Opens a fixed sample of the web-platform-tests (from a Chromium checkout, not in this repository) in Gomium's real window code and in headless Chrome, and reports by area what Gomium passes of what Chrome passes. go run ./tools/wptrun -list MANIFEST -out DIR -in chrome, then gomium, then report. Runs on the PC. |
| same result as Chromium | 2026-12-24 10:33 | n/a | n/a | The report also counts what Chromium fails: one number for the same result, passes and failures together, and by area which failures Gomium shares, with the same message or another, and which checks it passes. Tests that can open windows of the system (passkeys, payment, file pickers) or reach real devices are left out in both browsers and counted as not measured. A tool of the PC. |

## `web/content`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| contenteditable | 2026-12-23 21:36 |  | 2026-12-23 22:06 | Editable parts of the page: caret, keys, clicks, undo and execCommand. Mac, d6480f70: typing, Cmd+A, Cmd+B, copy and paste, undo, Cmd+Up/Down in a text area (also with Shift), the bubble on an empty required field. Left: pasting text copied from a page, which Darian or a later check should try |
| form reset | 2026-12-23 21:54 |  |  | Reset (button or form.reset()) brings back what the page first had; getAttribute, defaultValue, defaultChecked, cloneNode and outerHTML tell the page's value from the typed one, checked against Chromium; a label's click gives a check box the focus. Left: CSS attribute selectors on value and checked still see the live value |
| frames and scripts | 2026-12-23 21:47 |  |  | A frame that failed, refuses or is too deep gives scripts null and no address; what a page writes into a frame is its own on file pages too; functions taken from a frame work on the page's own objects. Left: inline scripts of a frame can't reach parent while it loads |

## `web/css`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| presentational attributes | 2026-12-23 21:42 |  |  | font, body, align, bgcolor by HTML's color rules, list types, table rules and frames, nowrap, br clear, blocks in <center> and div align, and text-align justify (Chinese too) as in Chromium. Not seen on the Mac yet |

## `web/v8`

| Capability | Started | Parallels | Native | Notes |
|---|---|---|---|---|
| sort and locale compare speed | 2026-12-23 22:09 |  |  | Array sort asks the comparison function the same questions in the same order as Chromium (12 lists checked), so lists nearly in order take one pass; localeCompare has a short way for plain ASCII. A saved copy of CNN loads in 8.5 s, 13.0 s before |

## Platforms

What macOS, a Linux desktop and Windows 11 provide, and whether godeep does. `yes`, `partial` or `no`. When the three are `yes`, godeep should be too. **On the Mac** is the day it was first seen working there; `yes` without a day is only in the code. Change a cell with `godev progress platform set CAPABILITY --godeep yes|partial|no --native YYYY-MM-DD`. The seed is `INSERT OR IGNORE`, so a set value stays.

Features that macOS and Linux both have: █ seen working on the Mac, ▓ in the code but not seen there, ▒ partial, ░ missing.

| Area | Progress | On the Mac | Only in the code | Partial | Missing | Features |
|---|---|---|---|---|---|---|
| accessibility | `██▓▓▓▓░░░░░░░░░░░░░░` | 1 | 2 | 0 | 7 | 10 |
| apps | `██▓▓▓▓▒▒░░░░░░░░░░░░` | 2 | 3 | 2 | 11 | 18 |
| boot | `████████▓▓▓▓▓▒▒▒▒▒░░` | 5 | 3 | 3 | 1 | 12 |
| desktop | `██████████▓▓▓▓▒░░░░░` | 12 | 4 | 1 | 6 | 23 |
| display | `███████████▓▓▓▒░░░░░` | 7 | 2 | 1 | 3 | 13 |
| files | `████▓▒▒▒▒▒▒▒▒▒░░░░░░` | 4 | 2 | 9 | 7 | 22 |
| hardware | `████████▓▓▓▓▒░░░░░░░` | 11 | 4 | 2 | 9 | 26 |
| kernel | `████████▓▓▓▒▒▒▒░░░░░` | 6 | 3 | 3 | 4 | 16 |
| keys | `█████████▒▒▒▒▒▒▒▒▒▒▒` | 3 | 0 | 4 | 0 | 7 |
| media | `████████████████████` | 3 | 0 | 0 | 0 | 3 |
| network | `████████▓▒▒▒▒░░░░░░░` | 7 | 1 | 4 | 6 | 18 |
| power | `███████████▓▓▓▒▒▒▒▒▒` | 4 | 1 | 2 | 0 | 7 |
| security | `▓▓▒▒▒▒░░░░░░░░░░░░░░` | 0 | 1 | 2 | 7 | 10 |
| settings | `████▓▓▓▓▓▓▓▓▓▓▒▒░░░░` | 3 | 7 | 1 | 3 | 14 |
| terminal | `███████▓▓▓▓▒▒▒▒▒░░░░` | 5 | 3 | 3 | 3 | 14 |
| tray | `█████████████▓▓▓▓▒▒▒` | 8 | 2 | 2 | 0 | 12 |
| all | `███████▓▓▓▓▒▒▒░░░░░░` | 81 | 38 | 39 | 67 | 225 |

| Area | Capability | macOS | Linux | Windows 11 | GoDeep | On the Mac | Notes |
|---|---|---|---|---|---|---|---|
| accessibility | bigger pointer | yes | yes | yes | no |  |  |
| accessibility | flash the screen for alerts | yes | yes | yes | no |  |  |
| accessibility | high contrast | yes | yes | yes | no |  |  |
| accessibility | larger text | yes | yes | yes | yes | 2026-12-17 |  |
| accessibility | less motion | yes | yes | yes | no |  |  |
| accessibility | move the pointer with the keyboard | yes | yes | yes | no |  |  |
| accessibility | on-screen keyboard | yes | yes | yes | no |  |  |
| accessibility | screen reader | yes | yes | yes | yes |  | Speaks windows, menus and notifications. A person has to judge it. |
| accessibility | sticky and slow keys | yes | yes | yes | no |  |  |
| accessibility | zoom the screen | yes | yes | yes | yes |  | Switches on and off on the Mac. A person has to look at it. |
| apps | PDF viewer | yes | yes | yes | no |  |  |
| apps | app store | yes | yes | yes | no |  | Every app is compiled in. |
| apps | calculator | yes | yes | yes | partial |  | Cmd+Space does sums. No calculator window. |
| apps | calendar with events | yes | yes | yes | no |  | The clock menu shows a month without events. |
| apps | camera app | yes | yes | yes | yes | 2026-12-17 | Records film with sound. |
| apps | clocks, alarms and timers | yes | yes | yes | no |  |  |
| apps | contacts | yes | yes | partial | no |  |  |
| apps | disk tool | yes | yes | yes | no |  |  |
| apps | install and remove apps | yes | yes | yes | no |  |  |
| apps | mail | yes | yes | yes | no |  | On hold until Gomium matches Chromium. |
| apps | maps | yes | yes | partial | no |  |  |
| apps | notes and documents | yes | yes | yes | yes |  | doc. Not recorded on the Mac. |
| apps | photo library | yes | yes | yes | no |  |  |
| apps | picture viewer | yes | yes | yes | yes |  | view and Files. Not recorded on the Mac. |
| apps | sound recorder | yes | yes | yes | yes | 2026-12-17 | mic record. |
| apps | task manager | yes | yes | yes | partial |  | top in the terminal. No window. |
| apps | text and code editor | yes | yes | yes | yes |  | edit, with tabs, search and undo. Not recorded on the Mac. |
| apps | weather | yes | yes | yes | no |  |  |
| boot | boot screen with progress | yes | yes | yes | yes | 2026-12-09 | Logo and progress bar. |
| boot | clock set from the internet | yes | yes | yes | yes | 2026-12-17 | Set over NTP within a minute of the start. |
| boot | clock that keeps time while off | yes | yes | yes | partial |  | The hardware clock is read, but it was reset, so the date is wrong until NTP answers. |
| boot | crash report after a restart | yes | yes | yes | yes |  | crash.txt holds a fatal error's text. Not seen on the Mac: crash fatal waits for a person there. |
| boot | install a system update | yes | yes | yes | partial |  | A new version can be sent over the network or built on the machine. Nothing looks for updates. |
| boot | installer | yes | yes | yes | no |  | GoDeep is put on the disk from a dev machine or from Linux. |
| boot | recovery or safe start | yes | yes | yes | partial |  | A new version is tried once and the next start goes back to the stable one (Mac, 2026-12-20). There is no recovery screen to repair or reinstall from. |
| boot | restart | yes | yes | yes | yes | 2026-12-20 | A clean restart through the power controller. |
| boot | shut down | yes | yes | yes | yes |  | halt, the menu and the power button. The fixed power button hasn't been pressed on the Mac. |
| boot | start from the internal disk | yes | yes | yes | yes | 2026-12-20 | GoBoot starts GoDeep from the Mac's own disk, beside macOS. |
| boot | start-up services | yes | yes | yes | yes |  | A table in godeep.db says what starts, in which order. Not seen on the Mac yet. |
| boot | system log | yes | yes | yes | yes | 2026-12-09 | dmesg, and log.txt and console.txt on the disk. |
| desktop | accent color | yes | yes | yes | yes | 2026-12-21 |  |
| desktop | app menu | yes | yes | yes | yes | 2026-12-17 | The system panel lists every app. |
| desktop | change keyboard shortcuts | yes | yes | yes | yes |  | keybind, no window for it. Not recorded on the Mac. |
| desktop | clipboard | yes | yes | yes | yes |  | Copy and paste, including the host clipboard when one is connected. |
| desktop | clipboard history | yes | yes | yes | no |  |  |
| desktop | dark mode | yes | yes | yes | yes | 2026-12-21 |  |
| desktop | desktop widgets | yes | yes | yes | no |  |  |
| desktop | dock or taskbar | yes | yes | yes | no |  | The menu bar shows workspaces and menus. There is no row of running apps. |
| desktop | emoji picker | yes | yes | yes | no |  |  |
| desktop | file manager | yes | yes | yes | yes | 2026-12-16 | The Files window (Cmd+E): volumes, folders, drag, trash with put back. Native 2026-12-16 23:47. |
| desktop | icons on the desktop | yes | yes | yes | no |  |  |
| desktop | keyboard backlight | yes | partial | no | partial |  | kbdlight and the battery menu. The 2021 function row has no backlight keys. Not confirmed on this boot. |
| desktop | minimize, fill and full screen | yes | yes | yes | yes | 2026-12-23 |  |
| desktop | move, resize and stack windows | yes | yes | yes | yes | 2026-12-17 | Dragging an edge by hand hasn't been recorded. |
| desktop | right-click menus | yes | yes | yes | yes | 2026-12-21 |  |
| desktop | screen recording | yes | yes | yes | yes | 2026-12-21 | H.264 film. |
| desktop | screen saver | yes | yes | yes | no |  |  |
| desktop | screenshots | yes | yes | yes | yes | 2026-12-16 | Whole screen and region. |
| desktop | snap a window to half the screen | yes | yes | yes | yes |  | Not tried by hand on the Mac. |
| desktop | switch windows with the keyboard | yes | yes | yes | yes |  | Cmd+Tab and Alt+Tab. Not recorded on the Mac. |
| desktop | terminal | yes | yes | yes | yes | 2026-12-01 | The shell in a window. |
| desktop | wallpaper | yes | yes | yes | yes | 2026-12-22 |  |
| desktop | web browser | yes | yes | yes | partial |  | Gomium. It is not a full browser. |
| desktop | workspaces | yes | yes | yes | yes | 2026-12-01 | Ten workspaces, from the bar or Super+number. |
| display | Chinese, Japanese and Korean text | yes | yes | yes | no |  | No font for them in the system. Web pages bring their own. |
| display | HDR | yes | yes | yes | no |  |  |
| display | arrange and rotate monitors | yes | yes | yes | yes | 2026-12-17 |  |
| display | choose the resolution | yes | yes | yes | yes | 2026-12-17 |  |
| display | color emoji | yes | yes | yes | yes |  | Seen on Parallels, not recorded on the Mac. |
| display | color profiles | yes | yes | yes | no |  |  |
| display | install more fonts | yes | yes | yes | partial |  | A terminal font can be kept in godeep.db. No font manager. |
| display | night color | yes | yes | yes | yes |  | Switches on and off on the Mac. A person has to look at the colors. |
| display | second monitor as more space | yes | yes | yes | yes | 2026-12-17 |  |
| display | second monitor with the same picture | yes | yes | yes | yes | 2026-12-16 |  |
| display | size of everything and text size | yes | yes | yes | yes | 2026-12-17 |  |
| display | smooth 120 Hz picture | yes | yes | yes | yes | 2026-12-16 | No tearing. |
| display | smooth text | yes | yes | yes | yes | 2026-12-01 |  |
| files | FAT disks | yes | yes | yes | yes | 2026-12-05 | Read and write. |
| files | back up and restore the whole system | yes | yes | yes | no |  | Like Time Machine or Déjà Dup. |
| files | copy, move, rename and delete | yes | yes | yes | yes | 2026-12-16 | In the Files window and the shell. |
| files | default app for each file type | yes | yes | yes | partial |  | open picks the app by type. You can't change the choice. |
| files | drag files between windows | yes | yes | yes | partial |  | Dragging inside one window works. Between two windows it isn't proven. |
| files | edit partitions | yes | yes | yes | no |  |  |
| files | eject a disk | yes | yes | yes | partial |  | umount in the shell, no button. |
| files | encrypted disk | yes | yes | yes | no |  |  |
| files | exFAT disks | yes | yes | yes | no |  | Most big USB sticks and SD cards use it. |
| files | file system that survives a power cut | yes | yes | partial | partial |  | The main disk is FAT, which doesn't. The SQLite file system does, but isn't the main one. |
| files | format a disk | yes | yes | yes | partial |  | Only GoDeep's own SQLite file system. |
| files | free space on a disk | yes | yes | yes | yes |  | df for FAT disks. Not run on the Mac yet. |
| files | make zip archives | yes | yes | yes | no |  |  |
| files | network drives | yes | yes | yes | partial |  | mount9p mounts a 9P share. No SMB or NFS drives. |
| files | open zip archives | yes | yes | yes | yes |  | unzip. Not run on the Mac yet. |
| files | owners and permissions on files | yes | yes | yes | no |  |  |
| files | quick preview of a file | yes | yes | partial | partial |  | Space shows text and pictures in the Files window, no other kinds. |
| files | read and write the internal disk | yes | yes | yes | yes | 2026-12-05 | GoDeep's own partition only. It never touches macOS's. |
| files | search inside files | yes | yes | yes | partial |  | grep and the code editor's search. Cmd+Space doesn't look inside files. |
| files | symbolic links | yes | yes | yes | partial |  | Read on Linux disks. FAT can't hold them. |
| files | trash with put back | yes | yes | yes | yes | 2026-12-16 |  |
| files | what takes up space | yes | yes | yes | no |  | No du and no storage view. |
| hardware | 3D graphics on the graphics chip | yes | yes | yes | partial |  | Compute jobs run on the Mac since 2026-12-14. The desktop and WebGL are still drawn by the processor. |
| hardware | Bluetooth headphones | yes | yes | yes | no |  | No Bluetooth sound. |
| hardware | Bluetooth keyboard | yes | yes | yes | yes |  | Same driver as the mouse. Not tried with a real one on record. |
| hardware | Bluetooth mouse | yes | yes | yes | yes | 2026-12-17 | MX Master 3S. |
| hardware | SD card reader | yes | yes | yes | yes |  | The driver is there. No card has been tried since the last fix. |
| hardware | Thunderbolt devices | yes | yes | yes | no |  | The ports are found, but no device can be used. |
| hardware | USB camera | yes | yes | yes | no |  | No driver. |
| hardware | USB headset | yes | yes | yes | yes | 2026-12-16 | Sound both ways on a Jabra headset. |
| hardware | USB keyboard and mouse | yes | yes | yes | yes |  | The driver is there. None has been plugged into the Mac yet. |
| hardware | USB sticks and disks | yes | yes | yes | yes |  | The driver is there. None has been plugged into the Mac yet. |
| hardware | automatic brightness | yes | yes | yes | no |  | The light sensor starts, but reads 0 lux. |
| hardware | built-in camera | yes | yes | yes | yes | 2026-12-16 | 1080p. |
| hardware | built-in keyboard | yes | yes | yes | yes | 2026-11-26 |  |
| hardware | fingerprint reader | yes | yes | yes | no |  | Left out on purpose: it needs the Secure Enclave, which also guards macOS. |
| hardware | game controllers | yes | yes | yes | no |  | They are recognized by name in a Bluetooth scan, nothing more. |
| hardware | headphone jack | yes | yes | yes | yes | 2026-12-16 | TestHeadphones. A person hasn't listened yet. |
| hardware | microphone | yes | yes | yes | yes | 2026-12-15 | With level and mute. |
| hardware | monitor over HDMI | yes | yes | yes | yes | 2026-12-16 | Up to 2560x1440 at 60 Hz seen, with sound sent. |
| hardware | monitor over USB-C | yes | yes | yes | no |  |  |
| hardware | printing | yes | yes | yes | no |  |  |
| hardware | scanning | yes | yes | yes | no |  |  |
| hardware | speakers | yes | yes | yes | yes | 2026-12-15 | All six. |
| hardware | trackpad | yes | yes | yes | yes | 2026-12-17 | Pointer, two-finger scroll and right-click. |
| hardware | trackpad gestures | yes | yes | yes | partial |  | No pinch, and no three-finger swipe between workspaces. |
| hardware | video decoding in hardware | yes | yes | yes | yes | 2026-12-16 | H.264, H.265 and VP9. |
| hardware | video encoding in hardware | yes | yes | yes | yes | 2026-12-16 | H.264. |
| kernel | a busy program can't freeze the rest | yes | yes | yes | yes | 2026-12-15 | 10 ms time slices from the timer interrupt. |
| kernel | a crashing app doesn't stop the others | yes | yes | yes | yes |  | A fault or panic ends only its own program. A library's own goroutine or a fatal runtime error still stops everything. |
| kernel | add a driver without rebuilding | yes | yes | yes | no |  | Every driver is compiled into the image. |
| kernel | force quit any program | yes | yes | yes | partial |  | kill works at the program's next blocking call (TestKill). Go can't stop a goroutine that never makes one. |
| kernel | limits on memory, time and files for a program | yes | yes | yes | yes |  | restrict: memory, time, goroutines, network, volumes. Not recorded on the Mac. |
| kernel | memory protection between programs | yes | yes | yes | partial |  | Go's memory safety stands in for hardware protection. All programs share one address space, by design. |
| kernel | pipes between programs | yes | yes | yes | yes |  | Shell pipelines. Not recorded on the Mac on their own. |
| kernel | processor sleeps when idle | yes | yes | yes | yes | 2026-12-15 | Every core sleeps until an interrupt. |
| kernel | processor speed follows the load | yes | yes | yes | yes | 2026-12-16 | 2 to 3 GHz, 25 ms after work begins. |
| kernel | program priorities | yes | yes | yes | no |  | Nothing like nice. |
| kernel | run many programs at once | yes | yes | yes | yes | 2026-12-17 | TestSpawn. Each program is a group of goroutines. |
| kernel | run programs made elsewhere | yes | yes | yes | partial |  | Programs are compiled into the image. WebAssembly programs run too. |
| kernel | swap to disk | yes | yes | yes | no |  | When memory runs out, there is nowhere to put it. |
| kernel | use all the memory | yes | yes | yes | yes | 2026-12-23 | The heap gets all memory that nothing has reserved. |
| kernel | use every processor core | yes | yes | yes | yes | 2026-12-04 | 10 of 10 cores. |
| kernel | virtual machines | yes | yes | yes | no |  | macOS and Linux both have a hypervisor built in. |
| keys | brightness keys | yes | yes | yes | yes | 2026-12-16 | F1 and F2 set the panel's backlight; the user reported on 2026-12-16 that they work. Fn keeps them as F-keys. |
| keys | dictation key | yes | partial | yes | no |  | F5 opens the microphone's settings. The microphones work (2026-12-15 19:24), but nothing turns speech into text. |
| keys | fn chooses F-keys | yes | partial | no | yes |  | Fn held leaves F1–F12 as F-keys and turns the arrows into home, end and page. macOS does this; Windows does not. |
| keys | media next | yes | yes | yes | partial |  | F9 calls the player. The player was not in the 2026-12-15 image. MP3 playback via play was heard on that boot. |
| keys | media play pause | yes | yes | yes | partial |  | F8 calls the player. The player was not in the 2026-12-15 image. MP3 playback via play was heard on that boot. |
| keys | media previous | yes | yes | yes | partial |  | F7 calls the player. The player was not in the 2026-12-15 image. MP3 playback via play was heard on that boot. |
| keys | search | yes | yes | yes | yes | 2026-12-16 | Cmd+Space or F4: apps, files and sums. Native 2026-12-16 23:40 for apps; a file hit hasn't been seen in the window yet. |
| keys | volume keys | yes | yes | yes | partial |  | F11 and F12 change the software volume. The keys were not in the 2026-12-15 image. MP3 playback via play was heard on that boot. |
| keys | window overview | yes | yes | yes | yes | 2026-12-16 | Ctrl+Up or F3: every window live, and the workspaces. Native 2026-12-16 23:47. |
| media | media player | yes | yes | yes | yes | 2026-12-21 | Music and films in one player, with YouTube's controls. |
| media | music playback | yes | yes | yes | yes | 2026-12-15 | play /Volumes/GODEEPDATA/Far.mp3 was heard on the Mac on 2026-12-15 05:24 (4m58s, completed). Far-2.mp3 was cut off by a reboot. The player command uses the same card and was not in that image. |
| media | video playback | yes | yes | yes | yes | 2026-12-16 | H.264 in MP4, decoded by the Mac's own decoder at 1080p60, paced by the sound. Native 2026-12-16 16:17. H.265 and VP9 take the same path; WebM and MKV don't play. |
| network | IPv6 | yes | yes | yes | no |  | Only for the machine itself. |
| network | VPN | yes | yes | yes | partial |  | Tailscale is built in and reached the sign-in step. No other VPN. |
| network | automatic address | yes | yes | yes | yes | 2026-12-05 | DHCP. |
| network | be seen and used from another computer | yes | yes | yes | yes | 2026-12-23 | The desktop is watched and typed on over the network. |
| network | company Wi-Fi with a user name | yes | yes | yes | no |  | WPA enterprise. Settings says it can't join. |
| network | find computers nearby | yes | yes | yes | partial |  | Finds other GoDeeps only, not printers or shares. |
| network | firewall | yes | yes | yes | no |  | focus blocks chosen sites, but nothing filters what comes in. |
| network | fixed address and own DNS | yes | yes | yes | yes | 2026-12-17 | For each network. |
| network | join Wi-Fi | yes | yes | yes | yes | 2026-12-17 |  |
| network | log in from another computer | yes | yes | yes | yes | 2026-12-20 | SSH. |
| network | log in to another computer | yes | yes | yes | yes |  | ssh, with known servers. Not run on the Mac yet. |
| network | pair Bluetooth devices | yes | yes | yes | yes | 2026-12-05 |  |
| network | proxy settings | yes | yes | yes | no |  |  |
| network | rejoin known networks | yes | yes | yes | yes | 2026-12-17 | About 8 seconds from the start. |
| network | send files over Bluetooth | yes | yes | yes | no |  |  |
| network | share files with other computers | yes | yes | yes | partial |  | SFTP and GoShare. No shared folder that other systems see. |
| network | share the connection as a hotspot | yes | yes | yes | no |  |  |
| network | wired network | yes | yes | yes | partial |  | A USB-C cable to another computer works. USB Ethernet adapters haven't been tried. |
| power | battery health | yes | yes | partial | yes | 2026-12-17 | 81%, 482 cycles, as Linux reads it. |
| power | energy use by app | yes | yes | yes | partial |  | top shows processor time by program, not energy. |
| power | keep awake | yes | yes | partial | yes |  | caffeinate. Not recorded on the Mac. |
| power | low power and high power modes | yes | yes | yes | yes | 2026-12-17 |  |
| power | screen off when idle | yes | yes | yes | yes | 2026-12-17 |  |
| power | sleep when the lid closes | yes | yes | yes | partial |  | The screen goes off and the processor slows (seen on 2026-12-17). It isn't a real sleep, so the battery keeps draining. |
| power | stop charging at 80 percent | yes | yes | partial | yes | 2026-12-17 | The limit is set and read back. Nobody has watched a charge stop there. |
| security | ask before changing the system | yes | yes | yes | no |  | Any program you start can change settings. |
| security | ask before using camera or microphone | yes | yes | yes | no |  | Only web pages are asked about. |
| security | keep an app in a sandbox | yes | yes | yes | yes |  | Programs get only the capabilities they are handed; restrict narrows them. Not recorded on the Mac. |
| security | limits for children | yes | yes | yes | partial |  | focus blocks sites for a time. No screen time or child accounts. |
| security | lock screen | yes | yes | yes | no |  |  |
| security | only run signed software | yes | yes | yes | no |  |  |
| security | password store | yes | yes | yes | partial |  | Gomium keeps site passwords encrypted on Windows. On the Mac there is no hardware key for it. |
| security | password to log in | yes | yes | yes | no |  |  |
| security | secure boot | yes | yes | yes | no |  |  |
| security | user accounts | yes | yes | yes | no |  | One person, no users. |
| settings | about this computer | yes | yes | yes | yes | 2026-12-23 |  |
| settings | choose the microphone | yes | yes | yes | yes |  | Not recorded on the Mac with a headset. |
| settings | choose the sound output | yes | yes | yes | partial |  | Speakers, headphones and HDMI are there. HDMI in the player hasn't been run. |
| settings | choose what starts at login | yes | yes | yes | yes |  | startup, no window for it. Not seen on the Mac yet. |
| settings | key repeat | yes | yes | yes | yes |  | Not tested on the Mac. |
| settings | keyboard layouts | yes | yes | yes | yes |  | US, German, French, Spanish. Not tested on the Mac. |
| settings | natural scrolling | yes | yes | yes | yes |  | The setting is saved on the Mac. Which way the page moves needs a person. |
| settings | online accounts | yes | yes | yes | no |  | No place for mail, calendar or cloud accounts. |
| settings | pointer and scroll speed | yes | yes | yes | yes |  | Not tested on the Mac. |
| settings | settings app | yes | yes | yes | yes | 2026-12-17 | 12 panes. |
| settings | system language | yes | yes | yes | no |  | English only. |
| settings | tap to click | yes | yes | yes | yes |  | The setting is saved. Tapping hasn't been confirmed on the Mac. |
| settings | time zone and clock format | yes | yes | yes | yes | 2026-12-23 | Changing the zone hasn't been tried on the Mac. |
| settings | type Chinese, Japanese and Korean | yes | yes | yes | no |  |  |
| terminal | C compiler | yes | yes | partial | no |  |  |
| terminal | Python or another script language | yes | yes | partial | no |  | Shell scripts only. |
| terminal | SQLite | yes | yes | partial | yes | 2026-12-05 |  |
| terminal | build programs | yes | yes | yes | yes | 2026-12-16 | Go only. |
| terminal | download from a web address | yes | yes | yes | yes |  | curl and get. Not recorded on the Mac on their own. |
| terminal | find what makes a program slow | yes | yes | yes | yes | 2026-12-23 | pprof and top. |
| terminal | git | yes | yes | partial | yes | 2026-12-21 | clone and log on the Mac; merge and pull not yet. |
| terminal | history and tab completion | yes | yes | yes | yes |  | Not recorded on the Mac on their own. |
| terminal | manual pages | yes | yes | partial | partial |  | help lists every command with one line of usage. |
| terminal | run something at a set time | yes | yes | yes | no |  | Like cron or launchd. |
| terminal | several terminals | yes | yes | yes | yes | 2026-12-01 |  |
| terminal | shell with scripts | yes | yes | yes | yes |  | A Bash-like shell. Scripts aren't recorded on the Mac on their own. |
| terminal | the usual file commands | yes | yes | yes | partial |  | ls, cp, mv, rm, mkdir, cat. No ln, chmod, touch, du or tar. |
| terminal | the usual text commands | yes | yes | partial | partial |  | grep, sort, head, tail, wc, less. No sed, awk, find, cut, tr or diff. |
| tray | battery | yes | yes | yes | yes | 2026-12-05 | Percent, charge and lid, from the SMC when it is up. |
| tray | bluetooth menu | yes | yes | yes | partial |  | Connects and disconnects devices. What a click does passes TestBluetooth; clicking the menu itself needs a person. |
| tray | calendar | yes | yes | yes | yes |  | The clock menu draws the month, Monday first, with today marked. |
| tray | clock | yes | yes | yes | yes | 2026-12-17 | The bar draws the time. Clicking it opens the clock menu. |
| tray | do not disturb | yes | yes | yes | yes | 2026-12-21 | F6 toggles quiet, which holds back banners and is kept in godeep.db. |
| tray | mute | yes | yes | yes | yes | 2026-12-21 | In the volume menu and on F10, kept in godeep.db. |
| tray | network menu | yes | yes | yes | partial |  | Lists the networks in range and joins them. What a click does passes TestWiFi; clicking the menu itself needs a person. |
| tray | notifications | yes | yes | yes | yes | 2026-12-16 | Banners, and a list in the clock's menu, kept in godeep.db. Native 2026-12-16 23:40. Clicking one isn't tested. |
| tray | now playing | yes | yes | yes | yes | 2026-12-17 | A player pill while something is loaded. Seen in pictures of the 2026-12-17 boot. |
| tray | power menu | yes | yes | yes | yes |  | Shut down, restart, and leave the desktop. |
| tray | tray icons | yes | yes | yes | yes | 2026-12-21 | Pills for godeep's own devices. Other programs cannot add an icon. |
| tray | volume | yes | yes | yes | yes | 2026-12-21 | The menu, the keys and the Sound pane share one level, kept in godeep.db. |

98 of these are on macOS, Linux and Windows 11 and not yet `yes` in godeep.
