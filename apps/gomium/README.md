# Gomium

Gomium is godeep's web browser.

## Install (as easy as Google Chrome)

**Windows 11** (PowerShell — installs to `%LOCALAPPDATA%\Gomium`, registers as a Windows web browser, no admin prompt):

```powershell
irm https://raw.githubusercontent.com/darianmavgo/godeep/main/tools/install-gomium.ps1 | iex
```

**macOS & Linux**:

```sh
curl -fsSL https://raw.githubusercontent.com/darianmavgo/godeep/main/tools/install-gomium.sh | sh
```

**From this repo** (Windows, macOS, or Linux):

```sh
make gomium-install      # build + install + register as desktop browser
make gomium-uninstall    # remove binary, shortcuts, and OS browser registration
```

## Import bookmarks and settings

Bring bookmarks, settings, search engine, and browsing history from **Google Chrome**, **Microsoft Edge**, **Brave**, **Chromium**, **Vivaldi**, **Arc**, or any **Bookmarks HTML file** (Firefox/Safari/Chrome export):

- **In Gomium**: open `chrome://settings/importData` (or Settings → Appearance → *Import bookmarks and settings*).
- **From the command line**:
  ```sh
  gomium --list-import-sources              # show detected browser profiles
  gomium --import                           # import from your default browser
  gomium --import-from=chrome               # or edge, brave, chromium, or a profile path
  gomium --import-bookmarks=bookmarks.html  # import a Netscape bookmarks HTML file
  ```
- **Passwords**: import or export CSV files in `chrome://password-manager/settings`.

## In the desktop: a window

In the godeep desktop, `gomium [URL|PATH]` (and `open`, `browse`, the
App Menu's Gomium) opens a Gio window (`gomiumgio/`), laid out like Chromium (sizes and colors measured from Chromium 162, `chrome.go`):

| Part | What it is |
|---|---|
| Tab strip (40 dp) | one tab per page, each with its own history and loads (tabs in the back keep loading). ⌘T new tab, ⌘W closes one (the last closes the window), ⌃Tab / ⌃⇧Tab next and previous, ⌘1–⌘8 pick, ⌘9 the last, ⌘-click a link opens it in a tab behind, ⌘⇧-click in front; new tabs go right of the shown one in the order opened, as Chromium |
| Toolbar (47 dp) | back, forward, reload, the address field, account, ⋮ (history, bookmarks, zoom, find, developer tools, settings). ⌘L focuses it, ⌘R reloads, ⌘[ ⌘] go back and forward, Esc stops a load |
| New tab page | Chromium's (`ntp/start.html`): logo, search box (it searches with the engine chosen at chrome://settings/search, Google at first as in Chromium), shortcuts kept in godeep.db |
| Content | an HTML page, an image or text; SQLite files open in Sqliter (`apps/sqliter`) |

The address is a URL, a path (`ram:site/index.html`) or a domain
(`example.com` becomes `https://example.com`).

Without a window (a script, ssh, a host's terminal) it takes Chromium's
headless switches: `gomium --headless --dump-dom URL` prints the page's
document after its scripts ran, and `--screenshot=PATH` saves a picture
(`--window-size=W,H`). `webterm` is a terminal on a page with its console.

An answer that isn't HTML is shown as Chromium shows it: text, JSON and
scripts in one `<pre>`, a picture on a dark page (`pkg/web/content/document.go`).
Anything else is saved. A tab that loads has Chromium's spinner
(`gomiumgio/throbber.go`).

## The engine

`pkg/web`, for every page: the parser and DOM (`dom`), styles (`css`),
`layout`, `paint`, `raster`, scripts (`js`), the network (`fetch`) and
the page that joins them (`content`). What the browser still has that
Chromium doesn't is listed in `docs/os/NotChromium.md`.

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

