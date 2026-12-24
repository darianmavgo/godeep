# The browser's modes

Gomium takes what it tells sites, and its limits, from a table. Each mode is a
set of those values, and they can be compared.

| Mode | What it is |
|---|---|
| **chromium** (the default) | Chromium's own default values |
| **native** | what Gomium said and did before 2026-12-24 (Chrome 136 on a Mac, 16 connections to a host, …) |
| **dev** | for work on Gomium: its own name, and no cache |

(The desktop's modes, macos and omarchy, are something else: [Modes.md](Modes.md).)

## Comparing them, and choosing one

```
gomium --modes                        # the modes; * is the one in use
gomium --compare-modes                # where chromium and native differ
gomium --compare-modes=chromium,dev
gomium --mode-gaps                    # what Gomium does not do as the table says, and what was measured
gomium --mode=native URL              # that mode, this once
gomium --choose-mode=native           # from now on
```

In godeep.db the same is there for SQL (`settings sql`):

| Table or view | Rows |
|---|---|
| `browser_modes` | the modes and which one each builds on |
| `browser_keys` | each value's meaning: the area, the source file of Chromium, whether Gomium follows it (`yes`, `partly`, `no`, `fixed`) and what is missing |
| `browser_values` | the values, by mode, key and platform |
| `browser_measured` | every difference between Chrome and Gomium that was measured |
| `browser_mode_values` | each mode's values with those it inherits |
| `browser_mode_diff` | two modes side by side, only where they differ |
| `browser_gaps` | the keys Gomium doesn't follow, or not entirely |

`pkg/web/mode/modes.txt` is where the build's rows come from; they are written
again when that file changes. Rows with `own = 1` are the user's, and win. A new
mode is one line there, with the few values that differ from its parent.

## Two things no mode changes

- At the hosts of `pkg/web/fetch/ownname.go` (accounts.google.com is one)
  Gomium says its own name. `TestOwnNameInEveryMode` checks it.
- `navigator.webdriver` tells the truth when a program drives the browser. It
  is not a value that can be set.

They are in the table as `fixed`.

## Where the values come from, and how they are checked

From the source of Chromium 159.0.8154.113, whose files the table names; not
from memory. `go run ./tools/modecheck` then compares a real Chrome with Gomium:
both open the same made-up pages from a server on this computer, which writes
down each request, the TLS and HTTP/2 handshakes, the cookies and what scripts
see. Chrome runs without a window or sound, in a profile of its own. Its
`-logs` compares what both log of their work (`BrowserLogs.md`). With
`-write` the differences go to `pkg/web/mode/measured.txt`, whose first lines
name the browser they were measured against.

The tools take only a build of the Chromium project's own source, 162.0.8227.0
(`webref.ChromiumVersion`), and not Google Chrome: on Windows that of
`Documents/chromium_project/chromium/src/out/Default`, beside the source it was
made from. `-write` refuses any other version. The version is the target until
somebody decides on another; a newer Chromium doesn't change it.

Where Chromium and Google Chrome differ, Chromium's source decides: the brand
"Google Chrome" is the one such row so far, so it always shows as a difference
when measured against Google's browser.

## What still differs

`gomium --mode-gaps` is the list. The large ones: the TLS handshake (Go's, not
BoringSSL's), icons that webterm doesn't ask for, client hints about the screen
and memory, and interfaces that scripts don't find (WebGPU, WebCodecs, WebUSB,
WebHID).

Requests go out through `pkg/web/wire`: Go's net/http does the work, and the
package gives headers Chromium's order and letters and HTTP/2 its settings,
windows, compression and priorities. `connection.sender` set to `go` leaves all
of that to net/http.
