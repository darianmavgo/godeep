# Tabs apart from each other

In Chromium a tab is a process of its own, and so are frames of other sites. In
Gomium everything is one Go program, so a tab has a **renderer** instead
(`apps/gomium/gomiumgio/renderer.go`): a context, all goroutines that its pages
start, and a share of the processors and the memory (`pkg/web/share`).

| Chromium 162 | Gomium |
|---|---|
| a process per tab | a renderer per tab; every goroutine of its pages, frames and workers starts through it and is counted |
| tabs that may script each other share a process | they share a renderer (`window.open` without `noopener`) |
| closing a tab ends its process | its context ends, and with it its goroutines; service workers, and shared workers that other pages use, go on |
| a service worker or shared worker has a process that is not a tab's | it has a group of its own with the same memory limit; if it crashes or is ended, no tab is, and a tab that crashes does not take it along |
| a crash shows "Aw, Snap!" in the tab | a panic does, on a goroutine of the page or while the window draws it; Reload starts a new renderer |
| tabs behind have a lower priority | their scripts sleep between slices when more of them run than three quarters of the processors, with the same share for each tab |
| V8's heap has a limit: half of the memory, at most 4 GB | the same, for each page or worker (row `limits.script_memory_megabytes`), then "Aw, Snap!" with "Out of Memory" |
| styles, screen and fonts of a page are its process's | each page has its own `css.Screen`; nothing is locked while a page is styled |
| `chrome://crash`, `chrome://kill` | the same |

## What goroutines can't give

- **A fatal error of Go ends the whole browser**: a map used by two goroutines at
  once, a stack over its limit, a deadlock of the runtime. `recover` doesn't see
  these. Against it: state has one owner, and scripts have a limit to their depth.
- **Memory is one.** Only what scripts and the document hold is measured, and only
  while a script runs. Decoded pictures, layout, and what closures of the browser
  hold are not in it. If the program runs out before a tab reaches its limit, all
  tabs end. Against it: pages kept for Back are closed when the memory gets short,
  and over three quarters of the memory each page may have a quarter of it.
- **There is no wall against an attacker.** A process and the system's sandbox stop
  code that has broken out of the engine. Here only Go's memory safety does.
- **A goroutine can't be ended from outside.** Scripts look every 128 to 1024 turns
  of a loop whether they are to end or to rest. A long step of the browser itself,
  such as the layout of a huge page, goes on to its end, and WebAssembly
  looks every 16384 turns or calls (`third_party/wazero/README.godeep.md`).
- **Frames of another site** have a runtime of their own, but share the renderer of
  their tab: a crash there takes the whole tab, where Chromium loses the frame.
- **Garbage collection is one**: a tab that makes much garbage costs all a little.
