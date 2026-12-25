# Watching Chromium and Gomium do the same thing

Gomium's Chromium mode is to do what Chromium does (`BrowserModes.md`). `tools/modecheck` compares what sites can see
of the two. This compares their insides: both open the same page and log what they do, in the same words, and the first
places where they part are listed.

```
go run ./tools/modecheck -logs                    # all made-up pages (loading cookies scripts cache fetch), about 40 s
go run ./tools/modecheck -logs cookies            # one of them
go run ./tools/modecheck -logs C:/saved/page.html # a saved page, or a folder with one
go run ./tools/modecheck -logs C:/sites/*          # whole saved sites, with their other servers
go run ./tools/modecheck -logs http://localhost:8080/
```

It takes the browser that Gomium's mode is named after, of that version alone (`-mode`; Chromium 162.0.8227.0 for the
default), and says so if there is none; `-chrome` names another program and `-any-version`
allows it. Each log begins with the exact name and version of its browser. Chromium runs without a window, muted, with a new profile, and twice: what its two runs don't agree on is
chance and is not counted. The logs and `differences.txt` are in `bin/logs/PAGE/`. A program opens only pages of this computer.

The list has four parts, most important first: what a page or site can tell at once (requests, statuses, scripts, errors,
cookies), what can lead to that (cache, storage, order), how requests look (headers), and how much work it was. A
difference that is a default value belongs in the mode table (`pkg/web/mode/modes.txt`).

## A person at the window

For real sites, a person uses the browser and nothing drives it:

```
go run ./tools/modecheck -session FOLDER          # Chromium in a window, logged until it is closed
gomium --debug-log=FILE --debug-log-secrets       # Gomium's window
go run ./tools/modecheck -compare CHROMIUM.jsonl,GOMIUM.jsonl
```

On a host, `gomium` has a window of its own, without the desktop.

`-session` uses a new profile, which is deleted afterwards, and no switch that a site could notice. FOLDER gets Chromium's
network log, trace and own log, and `chromium.jsonl` with what pages had in local storage at the end (and in session storage, if Chromium left that), which is what `-compare` reads, all compressed (`-compare` reads them so). They have
cookies and whole addresses: FOLDER belongs in a private place, never in this repository. `-private` has Chromium leave
the cookies out. Signing in to the browser itself brings extensions and settings along, and the log is then no longer of a plain browser.

## Gomium's log

`gomium --debug-log=FILE`, with or without `--headless`, writes a line of JSON for each event (`pkg/web/debuglog`):

| `what` | `where` | from |
|---|---|---|
| `request`, `response` | method and address; headers, status, where to | `pkg/web/fetch` |
| `cache`, `connection` | an answer that came without a server; a host | `pkg/web/fetch` |
| `cookie`, `cookie-out` | kept or refused; sent or held back, with Chromium's word for the reason | `pkg/web/cookies` |
| `load`, `script`, `console`, `storage`, `style`, `layout` | what the page did | `pkg/web/content` |

It is off unless asked for, and then costs a nil check. Without `--debug-log-secrets` it has no values of cookies or
storage, no bodies, and of sites that aren't on this computer only the names of parameters and the length of what could
be a secret. In godeep it ends at 64 MB.

What Chromium's logs don't have, and so isn't compared: cookies that a script set and that were refused, and values in
storage. Chromium names no cookies that it can't read. The order is compared within one of Chromium's logs only, as their
clocks don't agree to the millisecond.

The order of headers and what TLS offers are in neither log: `go run ./tools/modecheck` without `-logs` measures both at the server.

## Whole saved sites

A folder with an `index.jsonl` (or an `arch` folder with one) is a saved site: a
line for each answer, with `Method`, `URL`, `Status`, `Header` and, in `Body`, the name
of the file with its body. Both browsers open it under its own addresses, and
every host name leads to this computer, so nothing is asked of the real sites. What isn't
saved is answered with 504 for both. With more than one page, `by-sites.txt` in the
folder with the logs has the differences by how many sites have them. The sites
run one after another; about 30 seconds each.

## How long they take to load

`go run ./tools/modecheck -speed C:/sites/go.dev C:/sites/github.com` has both browsers load saved sites in turns
(`-runs 3`), each time with a new browser that has nothing in its cache. It prints the middle of the runs, as the page's own
`performance` has them: the answer's first byte, the first picture with content, DOMContentLoaded and load, with the
number of files and how long Chromium's main thread and all threads of Gomium were busy. Gomium is its window, which isn't
shown: only the last step, the graphics processor's, is missing. `-profile` writes what Gomium's time goes to, `SITE.pprof`
in the folder of `-out`. Measure while nothing else runs.

Not in these times: WebAssembly on GoDeep. wazero makes no machine code for `GOOS=godeep` and interprets it there
(`third_party/wazero/README.godeep.md`). On a Windows PC the interpreter took about 100 times as long as machine code for a
loop of two instructions, and about 30 times for a tree of calls (`wasmstop test`, 2026-12-24). Machine code there would need
memory from the kernel that can be executed, as the scripts' own machine code (`pkg/web/v8/native`) has.
