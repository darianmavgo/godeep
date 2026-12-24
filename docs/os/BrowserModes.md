# The browser's modes

Gomium takes what it tells sites, and its limits, from a table. Each mode is a
set of those values, and they can be compared.

| Mode | What it is |
|---|---|
| **chromium162** (the default) | Chromium 162.0.8227.0, built from its source: no H.264, HEVC or AAC, as there |
| **googlechrome159** | Google Chrome 159.0.8154.113: with those formats, and its own name |
| **native** | what Gomium said and did before 2026-12-24 (Chrome 136 on a Mac, 16 connections to a host, …) |
| **dev** | for work on Gomium: its own name, and no cache |

(The desktop's modes, macos and omarchy, are something else: [Modes.md](Modes.md).)

## Comparing them, and choosing one

```
gomium --modes                        # the modes; * is the one in use
gomium --compare-modes                # where chromium162 and native differ
gomium --compare-modes=chromium162,googlechrome159
gomium --mode-gaps                    # what Gomium does not do as the table says, and what was measured
gomium --mode=native URL              # that mode, this once
gomium --choose-mode=native           # from now on
```

The choice is kept in the godeep.db of that machine, so it is one for each
machine, and installing a new godeep doesn't change it. `chromium`, the name before
modes had versions, is taken as `chromium162`.

In godeep.db the same is there for SQL (`settings sql`):

| Table or view | Rows |
|---|---|
| `browser_modes` | the modes and which one each builds on |
| `browser_keys` | each value's meaning: the area, the source file of Chromium, whether Gomium follows it (`yes`, `partly`, `no`, `fixed`) and what is missing |
| `browser_values` | the values, by mode, key and platform |
| `browser_measured` | every difference that was measured between a mode and the browser it is named after |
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

From the source of Chromium 162.0.8227.0, whose files the table names; not from
memory. `go run ./tools/modecheck` (`-mode NAME` for another) then compares the
mode with the browser it is named after: both open the same made-up pages from a
server on this computer, which writes down each request, the TLS and HTTP/2
handshakes, the cookies and what scripts see. The browser runs without a window
or sound, in a profile of its own. With `-write` the differences go to
`pkg/web/mode/measured/NAME.txt`, whose first lines name that browser. Its
`-logs` compares what both log of their work (`BrowserLogs.md`).

The rows `pinned.source` and `identity.brand` say which browser that is, and the
tools take no other version:

- chromium162: a build of the Chromium project's own source. On Windows that is
  `Documents/chromium_project/chromium/src/out/Default`, beside the source.
- googlechrome159: Google Chrome of that version, from
  `Documents/chrome-for-tests/VERSION`, or the installed one while it still is.

A newer browser changes neither. For one, add a mode with its own number and
measure it. A plain build also runs the experiments of
`testing/variations/fieldtrial_testing_config.json`, so it can differ from what the
source says is the default; what was measured decides.

## What still differs

`gomium --mode-gaps` is the list. The large ones: the TLS handshake (Go's, not
BoringSSL's), icons that webterm doesn't ask for, client hints about the screen
and memory, and interfaces that scripts don't find (WebGPU, WebCodecs, WebUSB,
WebHID).

Requests go out through Go's net/http. With `connection.sender` set to `chromium`,
`pkg/web/wire` gives headers Chromium's order and letters and HTTP/2 its settings,
windows, compression and priorities; it becomes the default after more tests.
