---
name: look
description: See godeep's screen in Parallels and find visual bugs yourself. Use after changing anything visual (wm, desktop, terminals, kernel/vt, kernel/font, simplefb, bar, overlays), when the user reports something looks wrong, or to verify a GUI fix.
---

# Visual check of godeep on Parallels

`make parallels` rebuilds, reboots the VM and then runs `tools/pdlook`: it plays a scenario on the desktop and writes
`bin/parallels/look/latest/report.md`. Each shot has:

- `NN-NAME.host.png`: what Parallels shows (`prlctl capture`)
- `NN-NAME.guest.png`: what godeep composed (`look png` over ssh)
- `NN-NAME.state.json`: what godeep believes it drew (window rects, every terminal cell)
- `NN-NAME.crop-K.png`, `*.present-diff.png`, `*.golden-diff.png`: evidence for findings

## Loop

1. `make parallels` (~15 s plus the build). `SCENARIO=smoke` for a quick check. To look
   again without rebooting: `go run ./tools/pdlook -scenario tools/pdlook/scenarios/desktop.look`, or as part of the Parallels test suite: `go test -tags parallels -run Look ./tests/parallels/ -args -reuse` (`docs/Testing.md`).
2. Read `report.md`. Then **Read the PNGs** (at least every shot with findings, and
   skim the rest). The automatic checks only cover what they can measure; your
   eyes catch the rest (wrong colors, misaligned borders, ugly spacing).
3. Fix the cause, rerun, and compare. Exit status 1 = findings or a failed step.

## Checks (tools/pdlook/look/checks.go)

blank / fault-screen frame; `present` (guest frame ≠ Parallels capture: damage or
presentation bug); `layout` (off-screen, overlapping tiles, covering the bar,
surface smaller than its slot); `focus`; `text-missing` (a cell has a char but no
ink); `text-stray` (a blank cell has ink: wide glyph overflow, stale pixels);
`text-clip` (terminal grid larger than its window); `bar`; `expect` (a scenario's
`expecttext:` not on screen); `golden` (changed from an approved frame); panics
on the serial console.

## Scenarios

`tools/pdlook/scenarios/*.look`, one step per line. The step list is in the
`tools/pdlook/look/run.go` header. Add a scenario (or steps) that reproduce the bug
you're fixing, with an `expecttext:` for what should appear. In the guest,
`look key|type|click|state|png` drives and inspects the desktop by hand
(`make ssh-parallels CMD='look state'`).

Golden frames: `make parallels APPROVE=1` makes the current guest frames the reference.
Only approve when the user agrees the screens look right.
