# Style sheets: the look of godeep as data

A godeep style sheet (`.gss`) describes how the desktop looks: the window manager's colors, borders, gaps and bar, and the terminals' font and palette. Before 2026-12-02 each look was Go code (`wm.Omarchy`, `wm.Night` and the palette globals in `apps/sh/desktop.go`). Now a look is a text file. It can be captured from a real desktop, edited by hand, and picked per run.

- **Parser:** `kernel/style`. Pure logic, with host tests (50× under the race detector) and fuzzing (`FuzzParse`).
- **Built-in sheets:** `kernel/wm/styles/*.gss`, embedded in the image. `wm.Style(name)` parses one, and `wm.FromSheet(sheet, scale)` makes a `wm.Theme`. The desktop also reads the `terminal` rule for its terminals.
- **Using one:** `desktop -s NAME`. With no `-s`, the desktop uses the style godeep.db names (`desktop.style` key `current`), else `godeep`. A sheet stored in godeep.db wins over a built-in one of the same name.
- **Capturing one from Omarchy:** run `godeep-hosted omarchystyle` (or `go run ./cmd/godeep omarchystyle`) on Omarchy, inside its Hyprland session. It stores the sheet **and every picture of the theme** in godeep.db (below) and makes it the desktop's style; `-o FILE.gss` writes only the sheet to a file, as before.

## Styles and pictures in godeep.db

Since 2026-12-08 a captured style lives in godeep.db (`pkg/settings`, schema 12), so the desktop on Parallels or the Mac picks it up without a rebuild:

| What | Where | Read with |
|---|---|---|
| the sheet (`.gss` text, source, theme, when) | namespace `desktop.styles`, key `omarchy-THEME` (`settings.StyleSheet`) | view `desktop_styles` |
| which style the desktop uses | namespace `desktop.style`, key `current` | `desktop_styles.current` |
| pictures (backgrounds, previews, lock screen pictures), **all WebP**: a WebP file byte for byte, a PNG or JPEG converted lossless (`6-oma-cityscape.jpg` → `6-oma-cityscape.webp`) | table `images`, namespace = the style's name, key = file name | view `images_usage`; `st.Images(name).Get` |
| a screen-sized lossy WebP (quality 90) of each picture larger than the Mac's panel (`NAME.screen.webp`, scaled to cover 3456x2234 without cropping) | table `images`, beside the original | `wm.RenditionName`, `wm.Rendition` |
| the terminal font's files (foot's `font=` family, regular and bold, found with `fc-match`) | table `fonts` (schema 13), namespace = the style's name, key = `regular`/`bold` | view `fonts_usage`; `st.Fonts(name).Get` |
| the same font for the top bar, as Omarchy's bar is in the terminal font | `wm.Theme.BarFont`/`BarFontBold` (`apps/sh` `newStyle`) | with a Nerd Font (JetBrainsMono Nerd Font here) the tray and power button are icons (`wm.HasNerdIcons`, `apps/sh` `iconLabels`); with the built-in fonts they stay words |

`omarchystyle` writes to `/mnt/godeepdata/godeep/godeep.db` when GODEEPDATA is mounted, else the host's (`-db PATH` picks another, `-use=false` stores without switching). A recapture replaces that style's pictures. The desktop decodes the sheet's `background-image` from the `images` table, its `.screen.webp` copy first (on Omarchy: 115 ms instead of 691 ms for the 8192x4608 `0-liftoff.webp`), (`wm.DecodePicture`: WebP, JPEG, PNG up to 8192×8192) and scales it to cover the screen (`wm.CoverBGRX`, Hyprland's "cover"). A stored style that doesn't parse, or a picture that doesn't decode, is reported and the desktop starts with the built-in style or a solid background.

```
sqlite3 /mnt/godeepdata/godeep/godeep.db 'SELECT * FROM desktop_styles; SELECT * FROM images_usage'
```

### Pictures: WebP unless converting would be worse

The rule (2026-12-09): **convert a picture only when the result is no worse in quality and better in size.** `omarchystyle` keeps a WebP as it is. It encodes a PNG or JPEG as lossless WebP (every pixel kept, checked by decoding it back) and keeps the WebP only if it is smaller; otherwise the file stays as it came. So PNGs become WebP (`preview-unlock`: 662 KB → 210 KB, same pixels) and JPEGs stay JPEG: a lossless copy of a JPEG's decoded pixels is several times bigger (`6-oma-cityscape`: 1375 KB JPEG, 6347 KB lossless WebP), and lossy WebP would lose detail a second time. `Images.Put` takes WebP, PNG or JPEG (`PictureMIME`); `wm.DecodePicture` decodes all three. Screen copies are always lossy WebP (quality 90): they are made again from the original on each capture, and WebP is smaller than JPEG at the same quality (795 KB against 1217 KB).

The encoder is **`github.com/deepteams/webp`** (MIT, no dependencies, no cgo; arm64/amd64 assembly and some `unsafe`, which is why it is used only by the host tool and never compiled into the kernel). Chosen 2026-12-09 from a benchmark on this theme's pictures, every output decoded by `golang.org/x/image/webp` and lossless ones compared pixel by pixel:

| Encoder | PNG 2560x1440 lossless | JPEG 3160x1778 lossless | screen copy 3972x2234 lossy q90 | Notes |
|---|---|---|---|---|
| **deepteams/webp** | **223 KB**, 430 ms | **6347 KB**, 950 ms | **795 KB**, 471 ms | best pure-Go sizes, fastest lossy |
| gen2brain/webp | 192 KB, 283 ms | 5869 KB, 4.6 s | 818 KB, 633 ms | libwebp compiled to WASM (wazero): a large runtime dependency |
| HugoSmits86/nativewebp | 295 KB, 353 ms | 6503 KB, 2.0 s | — | lossless only |
| linzeyan/webp-go | 317 KB, 258 ms | 6489 KB, 1.7 s | 1391 KB, 389 ms | lossy files much larger |
| mayahiro/go-webp | 490 KB, 796 ms | 10428 KB, 1.7 s | 836 KB, 3.6 s | slowest, largest lossless |
| kolesa-team/go-webp v1.0.6 | — | — | — | cgo (libwebp): excluded |

All were exact when lossless. Lossy PSNR against the source was within 0.6 dB across encoders (libwebp's own included).

| Sheet | What it is |
|---|---|
| `godeep` | **The default.** Text in the gopher's blue-green (`#00bcd7`, sampled from the gopher's face in `assets/logo/godeep-1024.png`) on charcoal grey (`#2b2d31`). The desktop picture is `godeep_wallpaper_ocean.webp`. Tiling, with a top bar. |
| `godeep-light` | Light-mode companion to `godeep`: porcelain surfaces (`#f4f5f7`), charcoal ink (`#1c1e24`), deeper gopher cyan accent (`#008ca3`), over `godeep_wallpaper_ocean.webp`. |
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
| `desktop` | `background` (one color, or two for a top-to-bottom gradient), `background-image` (`godeep_wallpaper_ocean.webp`, `godeep_isometric.webp` and `mars-sunrise` are drawn; any other name is kept and the desktop stays the solid color unless that picture is in godeep.db), `hint` (text at the bottom), `hint-color` |
| `window` | `layout` (`tile` or `float`), `gaps-in`, `gaps-out`, `cascade-step`, `border-width`, `border-color`, `corner-radius` (0 is square; anti-aliased, the border and the contents follow it, none in full screen), `background` (behind content), `title-height` (0: none), `title-background`, `title-color`, `font-size` (title and bar text), `shadow` (`none` or `4px #08090e`) |
| `window:focus` | `border-color` (one or two colors: a gradient), `title-background`, `title-color` |
| `close-button` | `display` (`show` or `none`), `background`, `color` (the ×) |
| `close-button:hover` | `background` |
| `bar` | `display`, `position`\*, `height`, `background`, `border-color` (the line under it), `color`, `accent`, `accent-2`, `muted`, `alert` (tray text for Wi-Fi down and a low battery) |
| `terminal` | `font-family`\*, `font-size`, `padding`, `color`, `background`, `cursor-color`, `selection-color`, `selection-background`, `color-0` … `color-15` |

\* **Recorded, not drawn yet.** These parse and are kept, so a capture loses nothing, but godeep doesn't draw them yet:
- `background-image`: `godeep_wallpaper_ocean.webp` (the default), `godeep_isometric.webp`, and `mars-sunrise` (a butterscotch sky, a blue halo around a low sun, a dark dune line) are drawn, and so is any picture stored in godeep.db. Any other name stays the solid `background`.
- `position`: the bar is always at the top.
- `font-family`: drawn when the style is stored in godeep.db with its font files (`fonts` table; `font.MonoFrom`, with the built-in face behind it for missing glyphs). Any other sheet's is only recorded, and it gets the built-in face: JetBrains Mono (`kernel/font/jetbrains/`, SIL OFL), with Go Mono behind it. Symbols in the emoji ranges that the font has (✓ in JetBrains Mono) draw as text; only those with a sprite, or that no font has, draw as color sprites.

`wm.FromSheet` returns a note for each one of these whose value godeep can't show, and `omarchystyle` prints those notes.

A sheet doesn't have to set everything. `wm.FromSheet` starts from `wm.Omarchy`, and the terminals start from Tokyo Night.

## The house look

Everything godeep draws looks like its Settings window: a page in the style's background, rounded cards with a thin edge, tinted buttons, bold titles, small muted headings in capitals, one typeface. `kernel/style/look.go` is the one definition: the measures (`CardRadius`, `PageInset`, ...) and `LookOf(page, text, accent)`, which works every shade out from a style's three colors, dark or light. A new style needs no extra colors.

Who draws with it:

- **Gio apps**: `pkg/panel` (theme, sidebar, rows, cards, titles, buttons, fields, switches). Settings, Bluetooth, Files, Search, Screenshots and Sqliter are made of it; Doc and Gomium take their colors from `panel.Look`. A new app uses `pkg/panel`; it doesn't define its own colors or buttons. (Web pages in Gomium keep a proportional face and plain text color: they aren't godeep's UI.)
- **Menus** (`kernel/wm/menu.go`: System Panel, the bar's menus, quit, screenshot, cheat sheet): `Manager.SetMenu(ctx, title, lines, hot)`. An empty line starts another card, a tab splits a line into two columns, a line ending in a colon is a heading, and `hot` lines are tinted under the pointer. Menus too tall for the screen go to two columns.
- **Notices** (`toast.go`) are cards.
- **Terminals**: table headers, stripes, rules and the selection.

To see it without a desktop: `WM_PNG=DIR go test ./kernel/wm` and `DESKAPPS_PNG=DIR go test ./apps/sh` write pictures.

## Capturing Omarchy

`tools/omarchystyle` reads:
- the current theme: `~/.local/state/omarchy/current/theme`, specifically `colors.toml` (the palette, which becomes `:root`) and `shell.toml` (the bar)
- `~/.config/omarchy/shell.json` (where the bar is)
- `~/.config/foot/foot.ini` with the theme's `foot.ini` over it (the terminal's font, padding and palette)
- Hyprland's live options, through `hyprctl getoption`: gaps, border width and colors, rounding, shadow and layout

It writes `kernel/wm/styles/omarchy-THEME.gss`, but only after the sheet parses. Its parsers and its conversion to a sheet are pure functions with host tests. The capture itself runs against the real session.

Switch Omarchy's theme and run the tool again to capture another one.

**Not yet seen on screen.** As of 2026-12-02 none of these sheets has been looked at on Parallels or the Mac: they were written on Omarchy, which can't build the bare-metal image without the godeep toolchain. Next step: `make parallels` on macOS. It starts the desktop with `godeep`, and `desktop -s omarchy-tokyo-night` shows the capture.
