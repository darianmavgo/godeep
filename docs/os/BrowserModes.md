# The browser's modes

Gomium takes what it tells sites, and its limits, from a table. Each mode is a
set of those values, and they can be compared.

| Mode | What it is |
|---|---|
| **gomium162** (Gomium starts in it) | what Gomium really does today, under its own name: with H.264 and AAC |
| **chromium162** (what it is to come to) | Chromium 162.0.8227.0, built from its source: no H.264, HEVC or AAC, as there |
| **googlechrome159** | Google Chrome 159.0.8154.113: with those formats, and its own name |
| **native** | what Gomium said and did before 2026-12-24 (Chrome 136 on a Mac, 16 connections to a host, …) |
| **dev** | for work on Gomium: no cache |

(The desktop's modes, macos and omarchy, are something else: [Modes.md](Modes.md).)

## Comparing them, and choosing one

```
gomium --modes                        # the modes; * is the one in use
gomium --compare-modes                # where chromium162 and gomium162 differ
gomium --compare-modes=chromium162,googlechrome159
gomium --mode-gaps                    # what Gomium does not do as the table says, and what was measured
gomium --mode=native URL              # that mode, for this launch
gomium --choose-mode=native           # kept, but not used for now
```

Without `--mode`, Gomium starts in `gomium162`, from the desktop too, with the values
that the table has then. What `--choose-mode` keeps in godeep.db doesn't change that
for now. Comparisons with Chromium name `chromium162` (`tools/modecheck` does by
itself).

In godeep.db, everything is in one table that any SQLite tool opens, and Gomium
runs from it:

| Table or view | Rows |
|---|---|
| **`browser_settings`** | **every setting of every mode**: `mode`, `area`, `setting`, `platform` (`any`, or one row each for windows, macos and linux), `value`, `default_value`, `used`, `chromium_name`, `source` (the file of Chromium that says it), `note` |
| `browser_settings_compared` | the same with a column for each mode; `same` says whether they differ |
| `chromium162_vs_gomium162` (view) | the mode `chromium162` beside `gomium162`, what Gomium does today: `setting`, `platform`, `chromium162`, `gomium162`, `same`, `note`. What differs comes first; a setting that is only partly used isn't the same, whatever its value. Notes that begin with `measured` are what `tools/modecheck` saw on pages |
| `browser_areas` | what each area is about (the first part of a setting's name), and how many settings it has |
| `browser_measured` | every difference that was measured between a mode and the browser it is named after |

`used` is one of `used`, `partly`, `not used yet` and `fixed` (no mode can change
it); for the last three, `note` says why.

The mode `gomium162` has the values that Gomium uses today, and `none` for what it
lacks; `chromium162` has those that it is to come to. Both behave alike
(`TestEveryRow`). They are in `pkg/web/mode/gomium162.txt`: when Gomium comes to do
something as Chromium does, its line there changes in the same commit.

To change a setting, change its `value`. The next window that opens runs with
it, and a new godeep leaves it alone. Setting it to `default_value` undoes that.
A mode of one's own is a row with a new name; what it lacks is added from
chromium162's.

```sql
UPDATE browser_settings SET value = '3' WHERE mode = 'chromium162' AND setting = 'connection.per_host';
SELECT * FROM browser_settings WHERE value <> default_value;
SELECT * FROM browser_settings_compared WHERE same = 'no';
INSERT INTO browser_settings (mode, setting, value) VALUES ('mine', 'connection.per_host', '3');
```

Any godeep program that opens the database fills the table. The defaults come
from `pkg/web/mode/modes.txt`, which is also what Gomium uses where there is no
database. `browser_modes`, `browser_keys` and `browser_values` are the form before
2026-12-24: nothing reads them, and they are empty.

## The same for every site

No setting and no code is for a single site: each gets the values of the mode.
Gomium's own name is that of the mode `gomium162`, as its `browser_identity` values
(`TestOneNameForAllSites`). What Chromium itself does for some sites stays, as the
header for Google's (`request.search_capabilities`).

`navigator.webdriver` tells the truth when a program drives the browser, in every
mode. It is in the table as `fixed`.

## Where the values come from, and how they are checked

From the source of Chromium 162.0.8227.0, whose files the table names; not from
memory. `go run ./tools/modecheck` (`-mode NAME` for another) then compares the
mode with the browser it is named after: both open the same made-up pages from a
server on this computer, which writes down each request, the TLS and HTTP/2
handshakes, the cookies and what scripts see. The browser runs without a window
or sound, in a profile of its own. With `-write` the differences go to
`pkg/web/mode/measured/NAME.txt`, whose first lines name that browser. Its
`-logs` compares what both log of their work (`BrowserLogs.md`).

The rows `compared_with.source` and `browser_identity.brand` say which browser that is, and the
tools take no other version:

- chromium162: a build of the Chromium project's own source. On Windows that is
  `Documents/chromium_project/chromium/src/out/Default`, beside the source.
- googlechrome159: Google Chrome of that version, from
  `Documents/chrome-for-tests/VERSION`, or the installed one while it still is.

A newer browser changes neither. For one, add a mode with its own number and
measure it. A plain build also runs the experiments of
`testing/variations/fieldtrial_testing_config.json`, so it can differ from what the
source says is the default; what was measured decides.

## What still differs

`gomium --mode-gaps` is the list. The large ones: the TLS handshake (Go's, not
BoringSSL's), and interfaces that scripts don't find (WebGPU, WebUSB, WebHID).

Requests go out through Go's net/http, with `pkg/web/wire` below it: that gives headers Chromium's order and letters and HTTP/2 its settings,
windows, compression and priorities. `connection.sender` = `go` is the way back to what
Go sends by itself.

### Confirmed Chromium 162 parity ratchet

`pkg/web/mode/gomium162_test.go` (`TestParityRatchet`) locks in the current
Chromium 162 vs `gomium162` gap ceiling on every `go test ./pkg/web/mode/` run
so closed settings cannot regress:

- **210 / 437** mode keys `used` (**227** `not used yet`, **271** `gomium162.txt` delta notes).
- **Confirmed on host (50× `-race`, `nofakes`, `go vet`, `gomiumgio` `TestSettingsPage`/`TestSitePages`; native Mac deploy pending)**:
  - Preferences & privacy: `enable_do_not_track`, `universal_optout.enabled` (Sec-GPC), `https_only_mode_enabled`, `webkit.webprefs.encrypted_media_enabled`, `webkit.webprefs.minimum_font_size`, `ntp.shortcust_visible`, `browser.show_forward_button`.
  - Site permissions & `chrome://settings/content/*`: `images`, `notifications`, `mixed-script`, `autoplay`, `cookies`, `automatic-fullscreen`, `auto-picture-in-picture`, `durable-storage` (`navigator.storage.persist()`/`persisted()`), `storage-access` (`document.hasStorageAccess()`/`requestStorageAccess()`), `window-placement` (`window.getScreenDetails()`), `speaker-selection` (`HTMLMediaElement.setSinkId()`), `local-fonts` (`window.queryLocalFonts()`), `idle-detection` (`IdleDetector`), `keyboard-lock` (`navigator.keyboard.lock()`), `pointer-lock` (`requestPointerLock()`/`exitPointerLock()`/`pointerLockElement`).
  - Web APIs: Screen Wake Lock (`navigator.wakeLock`, `WakeLockSentinel`, `permission_answer.screen-wake-lock`), WebCodecs (`VideoDecoder`/`VideoEncoder`/`AudioDecoder`/`AudioEncoder`/`ImageDecoder`), `AudioWorklet`, `OffscreenCanvas`, `SharedArrayBuffer`, `BroadcastChannel`, `WebSocket`, `IndexedDB`, `ServiceWorker`, and video Picture-in-Picture.

