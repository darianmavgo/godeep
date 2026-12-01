# GoFar

GoFar is godeep's web browser. It has two parts:

- **`gofar.go` / `ui.go`**: the browser that ships today. It flattens
  HTML into styled text lines (`parseHTML` → `[]Line`) and draws them with
  `RenderText` / `RenderDisplay`. It also opens images, PDFs, SQLite files and
  plain text. `--gui` (`cmd/gofar`) serves `ui/index.html`.
- **`engine/`**: a new rendering engine in pure Go, still in progress. It
  turns HTML into a DOM, runs the CSS cascade, lays out boxes and paints
  pixels. Once it works, it will replace the text-line renderer for HTML pages.

## Test suite

The engine is tested against the **CSS 2.1 reftests from
[web-platform-tests](https://github.com/web-platform-tests/wpt)**
(`css/CSS2`), plus **Acid2**. WPT is the cross-browser suite that Chromium,
Gecko and WebKit all run.

A reftest has a test page and a reference page that uses simpler markup
(`<link rel="match">`, or `rel="mismatch"` for pages that must differ). The
test passes if both pages render to the same pixels. Tests that need
JavaScript (`<script>`, testharness.js) are out of scope and get skipped.

### Getting it

The suite is a sparse, shallow checkout in `bin/wpt` (gitignored). Its
directories are `css/CSS2`, `css/support`, `fonts/` (which has Ahem, the test
font most CSS2 tests use), `acid/` and `images/`. The current checkout is
commit `a5fdc519`.

### What is available

The checkout has **5,968 script-free reftests** in `bin/wpt/css/CSS2`:

| Chapter | Reftests | | Chapter | Reftests |
|---|---:|---|---|---:|
| normal-flow | 740 | | lists | 155 |
| margin-padding-clear | 684 | | bidi-text | 105 |
| positioning | 513 | | box-display | 86 |
| borders | 504 | | ui | 52 |
| selectors | 468 | | visufx | 49 |
| text | 388 | | pagination | 43 |
| backgrounds | 336 | | visudet | 37 |
| syntax | 275 | | cascade | 32 |
| tables | 250 | | visuren | 31 |
| floats-clear | 211 | | zindex | 29 |
| generated-content | 205 | | abspos | 25 |
| linebox | 191 | | values | 25 |
| css1 | 164 | | sec5 | 23 |
| fonts | 159 | | colors | 19 |
| floats | 118 | | box, media | 17 each |
| | | | css21-errata, csswg-issues, stacking-context, cascade-import, zorder | 9, 3, 3, 1, 1 |

Acid2 is in `bin/wpt/acid/acid2/` (`test.html`, `reference.html`).

**Target:** at least 90% pass on the core chapters (box model,
margins/padding/borders, normal flow, floats, positioning,
colors/backgrounds, fonts/text, tables, lists, selectors), and Acid2
rendering correctly.

## What has passed so far

**No WPT reftests have been run yet, so none have passed.** The engine
builds, but it cannot render a page yet:

| Piece | State |
|---|---|
| CSS tokenizer/parser (`csstoken.go`) | written |
| Selectors + specificity (`selector.go`) | written, unit-tested |
| Property parsing and shorthands (`values.go`, `colors.go`) | written |
| Cascade and computed values (`style.go`) | written |
| HTML/XHTML parsing, stylesheets, `@import`/`@media` (`dom.go`) | written |
| Fonts, `@font-face`, Ahem registration (`fonts.go`) | written |
| Box tree, anonymous boxes, generated content, counters (`box.go`) | written |
| Block layout, margin collapsing, floats, clearance (`layout.go`) | written |
| Inline layout (line breaking, `vertical-align`, `text-align`) | **not yet**. `layout_types.go` has placeholder stubs so the package compiles |
| Tables, intrinsic widths, absolute positioning | **not yet** |
| Painting (backgrounds, borders, text, stacking order) | **not yet** |
| Public `Render` API | **not yet** |
| Reftest harness `tools/wptrun` | **not yet** |

These Go unit tests pass today:

```
go test ./programs/gofar/...
  engine:  TestAttrSkipsForeignID, TestParseNth   PASS
  gofar (text-line renderer, UI handler)          PASS
```

## How the reftests will run (planned)

- `tools/wptrun` will find every reftest, render the test and its reference
  at 800×600, compare the pixels (honoring `<meta name="fuzzy">`), and print
  a pass table per chapter. Results go to `bin/wpt/out/report.json`, and each
  failure gets `test.png`, `ref.png` and `diff.png`.
- `tools/wptrun/baseline.txt` will hold the set of passing tests, so the run
  can flag any test that used to pass and now fails. `-update-baseline`
  rewrites it, and `-run <glob>` runs only matching tests.
- `make hot-gofar` will use air to rerun the suite on every save. Right
  now `.air.gofar.toml` still hot-reloads the `--gui` server, and will be
  switched over once the harness exists.

This file will be updated with real per-chapter pass rates after the first
suite run.
