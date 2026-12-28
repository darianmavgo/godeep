# Gio, as godeep uses it

[Gio](https://gioui.org) v0.10.3 (Unlicense OR MIT, see LICENSE), copied in
2026-12-09 and used through `replace gioui.org => ./third_party/gioui` in
godeep's go.mod. **Apps are Gio; the desktop's chrome is GDL**
(docs/os/GUI.md §9).

Bare-metal godeep has no Metal, Vulkan or OpenGL, and Gio's `app` and `gpu`
packages need one (and cgo for windows). Gio's `layout`, `widget`,
`widget/material`, `op`, `text` and `io` packages are pure Go and build for
`GOOS=godeep` unchanged. What godeep added:

| Change | Why |
|---|---|
| `cpurender/` (new) | Draws a frame (`op.Ops`) on the CPU into an `*image.RGBA`: the op walk of `gpu.drawOps.collectOps`, Gio's own path and stroke decoding, fills by `golang.org/x/image/vector`. Inside the module because the op list's decoder is `internal/ops`. Blends in sRGB, not linear light; an opacity layer scales each paint in it instead of compositing the group. Tests: `go test gioui.org/cpurender` (run by `make test`) |
| `io/key/mod_godeepos.go` (new), `io/key/mod.go` (build tag) | On godeep `key.ModShortcut` is Command, as on darwin: it runs on Apple keyboards. Not named `mod_godeep.go`: a host toolchain that doesn't know GOOS godeep would build it everywhere |
| `op/paint` `ImageOp.Changed`, `internal/ops/image.go` (new) | An image says which part of it changed, or which parts, so `cpurender` `Damage` is those and not the whole image (a spinner in a page) |
| `widget/editor.go` `Editor.PaintSelected` | Selected text in a color of its own, as in browsers |
| `app` `Aside`, `FrameEvent.Unseen`, `shape.go` (new) | A window in the corner of the screen that keeps its shape and does not take the focus (picture in picture); and frames, undrawn, for a window of Windows that is minimized, so that its pages go on |
| `io/input` `emptied`, `Router.forget`, `forget_test.go` (new) | The router lets go of tags that are no longer in a frame. Its reused slices kept old ones behind their end, and with them a closed tab with its page |
| `flake.nix`, `flake.lock` removed | Nix files of upstream's own development |

The window side is godeep's `pkg/gioapp` (input, resize, present). Upgrading
Gio: copy the new version over this one, then put back the rows above.
