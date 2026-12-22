# GDL: the desktop's UI as data in godeep.db

The desktop's structure is described in documents (`.gdl`) whose rows live in godeep.db. The look comes from the style sheet (`.gss`, [`StyleSheets.md`](StyleSheets.md)). The plan behind it, and how it is meant to use the Mac's framebuffer, DCP and AGX, is in the GDL plan (2026-12-07, summarised under "Where it goes" below).

Status 2026-12-07: the top bar is drawn from the desktop mode's document, `bar-macos` or `bar-omarchy` ([Modes.md](Modes.md)). Host tests pass. **Not yet seen on a screen**: it needs `make parallels` (macOS) or a native boot.

## Pipeline

```
godeep.db ui_* rows ─ settings.UIDoc ─▶ gdl.Doc ─ gdl.Expand (list rows) ─▶ layout.Layout ─▶ boxes
                                                                                   │
            kernel/wm drawBar ◀── raster.Draw (CPU: kernel/gpu, kernel/font) ◀── paint.Paint (display list)
```

| Package | What |
|---|---|
| `pkg/gdl` | documents: parse/format `.gdl`, strict schema (`Kinds`, `States`, `Signals`, `Events`), rows (`ToRows`/`FromRows`), `Expand`, `Text`, `Node.Set`. Fuzzed (`FuzzParse`) |
| `pkg/gdl/layout` | flex row/col/stack/list: grow, shrink, gap, justify, align, padding, margin, min/max; `Hit` |
| `pkg/gdl/paint` | boxes → display list (`Fill`, `Shadow`, `Text`, `Icon`), with states (`:hover`, `:active`, …) and opacity resolved; when several states hold, the later in `gdl.States` wins (weakest first: `:occupied` < … < `:active` < `:hover` < `:press`) |
| `pkg/gdl/raster` | the CPU rasterizer of that list. A GPU (AGX) one is to take the same list |
| `pkg/settings` `ui.go` | migration 8: `ui_doc`, `ui_node`, `ui_bind`, `ui_action`, view `ui_tree`; `UIDoc`, `SaveUIDoc`, `SeedUIDoc`, `DeleteUIDoc` |
| `kernel/wm` `gdlbar.go`, `docs/*.gdl` | built-in documents; the bar's signals (workspaces, tray, focus, clock, power: an icon when the bar's font has Nerd Font icons, else "Power"), click actions (`menu`, `power`, `pill ID`, `workspace N`) and hover |
| `apps/sh` `ui.go`, `desktopdoc.go` | the `ui` command; the desktop seeds `bar` and re-reads it every second |

## The language

```
@doc "bar";
bar: row { align: center; background: var(--bar-bg);
  ws: list { bind: signal(workspaces); item: "ws-pill";
    ws-pill: row { width: 22px; radius: 5px; on-click: "workspace {n}";
      :active { background: var(--bar-accent); }
      ws-label: text { bind: item.label; }
    }
  }
  clock: text { bind: signal(clock); format: "Mon 15:04"; shrink: 0; }
}
```

- A node is `[id:] kind { declarations children }`. Unnamed nodes get the id `kind-N`. Ids are unique in a document.
- **Kinds:** `row col stack box spacer text icon image list surface`. `ui kinds` lists each kind's properties.
- **Strict typing.** An unknown kind, property, state, signal or event is an error with its line, or with its node when it was read from rows. So is a value of the wrong type.
- **Lengths** are logical px, multiplied by the display's scale. **Colors** and `var(--x)` use the `.gss` syntax. The bar's variables are the theme's colors (`--bar-bg`, `--bar-accent`, …) plus `--font-size`.
- `bind:` takes one of:
  - `signal(NAME)[.FIELD]`: `clock`, `workspaces`, `tray`, `focus`, `wifi`, … (`ui kinds`)
  - `item.FIELD`: a field of the list row
  - `sql("SELECT …")`: read-only; checked, not evaluated by the bar yet
- `format:` is a Go time layout for the clock. For anything else it is a template in which `{}` stands for the value.
- `:state { … }` overrides properties while that state holds:
  - `hover` and `press` follow the pointer, and hovering a node also hovers its ancestors
  - `active`, `occupied`, `alert`, … are true when the item's field is set
  - when several hold, the later one in `States` wins
- `on-click: "workspace {n}"`: `{field}` is filled in from the item.

## Editing

`ui` lists documents. `ui show bar-macos` prints one, `ui set bar-macos clock color #f7768e` changes one declaration, and `ui import GODEEPDATA:/my/bar.gdl` stores a file. `ui reset bar-macos` brings the built-in back. Plain SQL works too, through `settings sql -w`. The desktop re-reads within about 1 s.

Each read goes through the same checks as a file. A document that fails keeps the last good one on screen and logs why. A user's document is never overwritten by a newer image; the built-in one is.

## Not done yet

- launcher, cheat sheet, OSD and notifications as documents
- `sql()` binds evaluated
- transitions and the `layer: own` → DCP plane mapping
- `surface`
- the AGX rasterizer

## Where it goes

1. **Framebuffer (now).** The CPU rasterizes, and the compositor shows one plane.
2. **DCP.** IOMFB on endpoint 0x37 gives a multi-plane `compositor.DisplayBackend` with vsync. `layer: own` nodes (cursor, bar, launcher) become their own planes, so moving one costs no rasterizing.
3. **AGX.** Compute-only rasterization of the same display list, in the style of Vello. It needs a small USC assembler in Go. Its output is checked against this CPU rasterizer on the Mac.
