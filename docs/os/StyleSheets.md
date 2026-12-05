# Style sheets: the look of godeep as data

A godeep style sheet (`.gss`) describes how the desktop looks: the window manager's colors, borders, gaps and bar, and the terminals' font and palette. Before 2026-12-02 each look was Go code (`wm.Omarchy`, `wm.Night` and the palette globals in `apps/sh/desktop.go`). Now a look is a text file. It can be captured from a real desktop, edited by hand, and picked per run.

- **Parser:** `kernel/style`. Pure logic, with host tests (50× under the race detector) and fuzzing (`FuzzParse`).
- **Built-in sheets:** `kernel/wm/styles/*.gss`, embedded in the image. `wm.Style(name)` parses one, and `wm.FromSheet(sheet, scale)` makes a `wm.Theme`. The desktop also reads the `terminal` rule for its terminals.
- **Using one:** `desktop -s NAME`. With no `-s`, the desktop uses `godeep`.
- **Capturing one from Omarchy:** run `go run ./tools/omarchystyle` on Omarchy, inside its Hyprland session.

| Sheet | What it is |
|---|---|
| `godeep` | **The default.** Text in the gopher's blue-green (`#00bcd7`, sampled from the gopher's face in `assets/logo/godeep-1024.png`) on charcoal grey (`#2b2d31`). The desktop picture is `mars-sunrise`. Tiling, with a top bar. |
| `omarchy-tokyo-night` | Captured from Omarchy 4.0.0.alpha on this Mac on 2026-12-02: theme `tokyo-night`, Hyprland 0.56.2, foot. |
| `godeep-night` | The old `wm.Night`, written as a sheet: floating windows with title bars and a close button, no bar. |

## Syntax

The syntax is a small subset of CSS:

```css
/* comments */
@name "godeep";                 /* at-rules: metadata (@name must match the file name) */
:root { --gopher: #00bcd7; }    /* custom properties, only in :root; may use var() */
window { border-width: 2px; }
window:focus { border-color: var(--gopher) #5ee0ef; }
bar, terminal { background: #2b2d31; }   /* selector lists */
```

It differs from CSS in four ways:

- **Fixed selectors and properties.** The selectors and their properties are a fixed list (`style.Schema`). An unknown selector or property, or a value of the wrong type, fails the parse with its line number. A typo is an error, never a rule that silently does nothing.
- **No specificity.** A later declaration overrides an earlier one, and that's the whole cascade.
- **States fall back to their base.** `window:focus` uses `window`'s value for anything it doesn't set.
- **Fixed units.** Lengths are `px` (logical pixels: the display's scale multiplies them, ×2 on Retina) or `pt` (= 4/3 px), or a bare `0`.

**Values:**
- **Colors:** `#rgb`, `#rgba`, `#rrggbb`, `#rrggbbaa` or `transparent`. godeep's displays have no alpha, so a translucent border is blended over the desktop background.
- **Strings:** quoted.
- **Keywords:** each property's own words.
- **`var(--name)`:** can nest up to 16 deep. Cycles are errors.

## Selectors and properties

| Selector | Properties |
|---|---|
| `desktop` | `background` (one color, or two for a top-to-bottom gradient), `background-image` (`mars-sunrise` is drawn; any other name is kept and the desktop stays the solid color), `hint` (text at the bottom), `hint-color` |
| `window` | `layout` (`tile` or `float`), `gaps-in`, `gaps-out`, `cascade-step`, `border-width`, `border-color`, `corner-radius` (0 is square), `background` (behind content), `title-height` (0: none), `title-background`, `title-color`, `font-size` (title and bar text), `shadow` (`none` or `4px #08090e`) |
| `window:focus` | `border-color` (one or two colors: a gradient), `title-background`, `title-color` |
| `close-button` | `display` (`show` or `none`), `background`, `color` (the ×) |
| `close-button:hover` | `background` |
| `bar` | `display`, `position`\*, `height`, `background`, `border-color` (the line under it), `color`, `accent`, `accent-2`, `muted`, `alert` (tray text for Wi-Fi down and a low battery) |
| `terminal` | `font-family`\*, `font-size`, `padding`, `color`, `background`, `cursor-color`, `selection-color`\*, `selection-background`\*, `color-0` … `color-15` |

\* **Recorded, not drawn yet.** These parse and are kept, so a capture loses nothing, but godeep doesn't draw them yet:
- `background-image`: `mars-sunrise` is drawn (a butterscotch sky, a blue halo around a low sun, a dark dune line). Any other name, including a wallpaper file captured from Omarchy, stays the solid `background`.
- `position`: the bar is always at the top.
- `font-family`: godeep has only Go Mono and Go Regular.
- `selection-color` and `selection-background`: selection is drawn inverted.

`wm.FromSheet` returns a note for each one of these whose value godeep can't show, and `omarchystyle` prints those notes.

A sheet doesn't have to set everything. `wm.FromSheet` starts from `wm.Omarchy`, and the terminals start from Tokyo Night.

## Capturing Omarchy

`tools/omarchystyle` reads:
- the current theme: `~/.local/state/omarchy/current/theme`, specifically `colors.toml` (the palette, which becomes `:root`) and `shell.toml` (the bar)
- `~/.config/omarchy/shell.json` (where the bar is)
- `~/.config/foot/foot.ini` with the theme's `foot.ini` over it (the terminal's font, padding and palette)
- Hyprland's live options, through `hyprctl getoption`: gaps, border width and colors, rounding, shadow and layout

It writes `kernel/wm/styles/omarchy-THEME.gss`, but only after the sheet parses. Its parsers and its conversion to a sheet are pure functions with host tests. The capture itself runs against the real session.

Switch Omarchy's theme and run the tool again to capture another one.

**Not yet seen on screen.** As of 2026-12-02 none of these sheets has been looked at on Parallels or the Mac: they were written on Omarchy, which can't build the bare-metal image without the godeep toolchain. Next step: `make parallels` on macOS. It starts the desktop with `godeep`, and `desktop -s omarchy-tokyo-night` shows the capture.
