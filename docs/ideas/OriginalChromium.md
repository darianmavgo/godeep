# Running the original Chromium on GoDeep

An idea from 2026-12-24. Nothing is decided or started. This comes from general
knowledge; none of it has been tried on GoDeep.

GoDeep runs no code that isn't Go, except WebAssembly. Is there a way to run
Chromium itself on it? Yes, but not directly, and not through WebAssembly: no
wasm build of Chromium is known, and it needs processes, threads and its own
script compiler, which wasm doesn't provide well.

There are three real ways:

- **Run it on the PC and show it on GoDeep.** By far the least work. The real
  Chrome runs on Windows, and GoDeep shows its window and sends the mouse and
  keys. Google sign-in should work there, because it is real Chrome. It needs the
  PC on and connected.
- **A virtual machine on GoDeep.** The Mac's chip supports it. GoDeep would run a
  small Linux with Chromium inside, and GoDeep itself stays pure Go. It is a big
  project: virtual disk, network, screen and input, probably without fast
  graphics at first.
- **Teach GoDeep to run Linux programs.** The most work, because Chromium uses a
  huge part of Linux. It would also end the Go-only rule.

Gomium's parity with Chromium comes first. For a Google account on GoDeep before
that is done, the PC is the way to take. The virtual machine is the one to pick
if Chromium must run on the Mac itself.
