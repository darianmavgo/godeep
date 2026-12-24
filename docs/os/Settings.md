# Everything godeep keeps is in SQLite

godeep keeps **one** database: `GODEEPDATA:godeep/godeep.db`. Wi-Fi networks, Bluetooth bonds, environment variables, config files and every package's own data are all stored in it. godeep has no other config files, JSON state files or dotfiles. Code: `pkg/settings`.

| What | Namespace | SQL view | Go | Shell |
|---|---|---|---|---|
| Wi-Fi networks | `wifi.networks` | `wifi_networks` | `settings.Of[brcmfmac.Network](st, settings.WiFiNetworks)` | `wifi save`, `wifi auto`, `wifi export`, `wifi import` |
| Bluetooth bonds (LE keys, link keys) | `bluetooth.bonds` | `bluetooth_bonds` | `settings.Of[bluetooth.Bond](st, settings.BluetoothBonds)` | `bt pair`, `bt import`, `bt forget`, `bt export` |
| Environment variables | `env` | `env` | `st.Env`, `st.SetEnv`, `st.UnsetEnv` | `setenv NAME VALUE`, `setenv -u NAME`. A first boot seeds `HOME=/`, `EDITOR=edit`, `DOCUMENTS=/Documents` and the XDG paths (`SeedDefaults`); later boots leave what you set |
| Standard paths (`Home`, `Documents`) | `fs.paths` | `fs_paths` | `settings.PathsConfig`, `DefaultPaths` | `settings sql 'SELECT * FROM fs_paths'`. `Documents:` is `GODEEPDATA:/Documents`, mounted by `logd` |
| Wall-clock display | `clock.config` | `clock_config` | key `date_format` (for example `yyyy-MM-dd hh:mm`) | `settings sql 'SELECT * FROM clock_config'` |
| Tailscale node | `tailscale.config` | `tailscale_config` (the view omits `auth_key`) | `settings.TailscaleConfig` | `tailscale save`, `tailscale up` |
| GoShare | `goshare.config`, `goshare.trusted` | `goshare_config`, `goshare_trusted` | `pkg/gooutside` | `goshare` |
| Config files (`godeep.conf`, `rc`, …) and another program's toml, yaml, json, xml, or ini | `config.files` (the original text) plus that document's `doc_` tables | `config_files`, `document_tables` | `st.ReadConfig`, `st.WriteConfig`, `st.ImportDocument` | `settings cat NAME`, `settings put NAME VOLUME:PATH`, `settings import VOLUME:PATH`, `source settings:rc` |
| Any package's own data | `pkg.<import path>` | `packages` | `settings.ForPackage[T](st, "godeep/apps/foo")` | `settings ls pkg.godeep/apps/foo` |
| Dev build variables (`BOARD`, `PD_CPUS`, …) | `dev.build` | `dev_build` | `cmd/godev` | `godev config set NAME VALUE`, `godev vars` (on the host) |
| Dev SSH keys and `known_hosts` | `dev.ssh` | `dev_ssh` (names only) | `cmd/godev` keys.go | `godev keys`, `godev ssh` (on the host) |
| Claude CLI OAuth | `claude` | `claude_auth` (subscription, tier, expiry; the tokens stay in the table) | key `oauth` | `claude`, `claude auth`, `claude auth import` |
| Grok / Antigravity / AI | `grok`, `antigravity`, `ai.sessions`, `ai.config` | `grok_auth`, `antigravity_auth`, `ai_auth`, `ai_sessions` (keys and tokens redacted) | `pkg/ai` (HTTP client), `apps/sh/ai_*.go` (credentials and tool handlers) | `claude` is the shell command that calls an API today. Grok and Antigravity credentials can be stored in these namespaces; `grok` / `antigravity` / `ai` are not registered as builtins yet |
| Site blocker block list | `focus.block` | `focus_block` | `apps/focus` | `focus block HOST` |
| Site blocker allow list | `focus.allow` | `focus_allow` | `apps/focus` | `focus allow HOST` |
| Site blocker timer | `focus.session` | `focus_session` (start, end) | key `current` | `focus start 45m`, `focus stop` |
| Site blocker platform config | `focus.config` | `focus_config` (per OS/arch: `hosts_file`, `enforcement`, `firewall`, `elevation`, `dns_flush`, `firewall_exempt`) | `apps/focus` (`SeedConfig`, `ConfiguredHostsPath`) | `settings sql 'SELECT * FROM focus_config'` |
| Target-organized views | – | `settings_by_target` (every row with `os`, `arch`, `scope`), `target_settings` (side-by-side matrix by OS/arch) | `pkg/settings` (migration 9) | `settings sql 'SELECT * FROM target_settings'` |
| Cached files: blobs an app can fetch or make again | `cache` **table** | `cache_usage` | `st.Cache(ns).Get/Put/Delete/Clear/Prune`, `st.CacheUsage` | `settings cache`, `settings cache prune NS 50M`, `settings cache clear NS` |
| The Mac's Wi-Fi and Bluetooth firmware (Apple's, never in git) | `cache` namespace `firmware`, key = path in the repo (`drivers/broadcom/btbcm/fw/…`) | `cache_usage` | `make firmware` (godev: restores missing files into the checkout, saves the checkout's; `make kernel` runs it) | `settings cache` |
| gomium's HTTP cache (pages, images, scripts), after Chromium's disk cache | `hash` **table** (+ `hash_total`) | `hash_usage` | `st.Hash().Get/Put/SetMeta/Delete/Clear/Evict/Total` (`hash.go`) | `settings cache`, `settings cache clear hash` |
| Gomium shows pages without motion (prefers-reduced-motion) | `pkg.godeep/apps/gomium/gomiumgio`, key `pages` | – | `pagePrefs` (`apps/gomium/gomiumgio/startpage.go`), read when a window opens | `settings set pkg.godeep/apps/gomium/gomiumgio pages '{"reduceMotion":true}'` |
| Whether sites hear that Gomium can stream VP9 | `pkg.godeep/apps/gomium`, key `vp9` | – | `gomium.VP9` (`apps/gomium/vp9.go`), read when a window opens. Not set: on where software decodes video (Windows, Linux), off on the Mac | `settings set pkg.godeep/apps/gomium vp9 true` |
| Desktop style sheets (captured from Omarchy) | `desktop.styles`, `desktop.style` (key `current`) | `desktop_styles` | `settings.StyleSheet`; `apps/sh/deskstyle.go` | `omarchystyle` (host), `desktop -s NAME` |
| Pictures kept with the settings (a style's wallpapers): WebP, PNG or JPEG (`PictureMIME`); converted to lossless WebP only when that is smaller | `images` **table** (schema 12) | `images_usage` | `st.Images(style).Get/Put/List` | `settings sql 'SELECT * FROM images_usage'` |
| Font files kept with the settings (a style's terminal font) | `fonts` **table** (schema 13) | `fonts_usage` | `st.Fonts(style).Get/Put/List` | `settings sql 'SELECT * FROM fonts_usage'` |
| Each network's address and DNS servers | `net.setup` (key: the Wi-Fi network's name, or `wired`) | `net_setup` | `apps/sh/radios.go`; `net/netstack/setup.go` | `netset`, Settings |
| Desktop choices: appearance, night color, zoom, narrator, sound, second monitor | `desktop.prefs` (keys `appearance`, `night`, `zoom`, `narrator`, `sound`, `displays`, `radios`, `keyboard`, `pointer`, `energy`, `mic`, `mode`) | `desktop_prefs` | `apps/sh/appearance.go`, `apps/sh/deskprefs.go`; applied by `apps/sh/deskmodes.go` and `apps/sh/deskhouse.go` within a second of any change | `appearance`, `night`, `zoom`, `narrator`, `displays`, `battery`, `mic`, `kbd`, `mouse`, Settings window |
| Desktop modes: bar, menus, keys, windows | `desktop.modes` (key: mode name) | `desktop_modes` | `apps/deskmode` ([Modes.md](Modes.md)) | `mode`, Settings ▸ Desktop |
| Notifications (the newest 200) | `notifications` **table** | the table | `st.AddNotification`, `st.Notifications`; `apps/sh/notify.go` | `notify TITLE [BODY]`, the clock's menu |
| Where trashed files came from (the files stay on their volume, in `.Trash`) | `trash` **table** | the table | `st.AddTrash`, `st.Trash`; `apps/sh/trash.go` | `trash`, the Files window |
| Screenshots (PNG) | `screenshots` **table** | `screenshot_list` (without the pictures) | `st.AddScreenshot`, `st.Screenshots`; `apps/sh/shot.go` | `screenshot ls`, `screenshot save ID PATH` |
| Audio shots: what the microphone heard, as WAV (a self-test keeps one of what it plays) | `audio_shots` **table** | `audio_shot_list` (without the sound) | `st.AddAudioShot`, `st.AudioShots`; `apps/sh/audioshot.go` | `audioshot [SECONDS]`, `audioshot ls`, `audioshot play ID`, `audioshot save ID PATH` |
| File names, for the search | `file_index` **table** | `file_index_usage` | `st.IndexFiles`, `st.SearchFiles`; `apps/sh/search.go` | `search TEXT`, `search -index` |
| WASI programs run by wazero | `wasm_app` **table** | `wasm_apps` (name, usage, size, updated; the module stays in the table) | `st.WasmApp`, `st.PutWasmApp`, `st.DeleteWasmApp`; `apps/wasm.Seed` inserts `hello` when that row is missing | `wasm`, `hello [TEXT...]`, `settings sql 'SELECT name, size FROM wasm_apps'` |
| Everything, summarised | – | `namespaces` | `st.Namespaces` | `settings` |

## Where it is

| From | Path |
|---|---|
| godeep | `GODEEPDATA:godeep/godeep.db` |
| Omarchy (Linux on this Mac) | `/mnt/godeepdata/godeep/godeep.db` |
| macOS | `/Volumes/GODEEPDATA/godeep/godeep.db` |
| godeep-hosted, gomium and `godev` on a host | `fs/hostdir.UserData()` + `godeep/godeep.db`: `~/.config/GoDeep/User Data` (Linux), `~/Library/Application Support/GoDeep/User Data` (macOS), `%LOCALAPPDATA%\GoDeep\User Data` (Windows) |

It is an ordinary SQLite 3 file, so any `sqlite3` can open it:

```
sqlite3 /mnt/godeepdata/godeep/godeep.db '.tables'
sqlite3 /mnt/godeepdata/godeep/godeep.db 'SELECT addr, name, source FROM bluetooth_bonds'
sqlite3 /mnt/godeepdata/godeep/godeep.db 'SELECT ssid FROM wifi_networks'
```

And from godeep's shell:

```
settings                                  # namespaces, item counts, last change
settings sql 'SELECT * FROM env'          # read-only
settings sql -w "DELETE FROM settings WHERE ns = 'pkg.godeep/apps/foo'"   # one transaction
setenv EDITOR edit                        # every new shell has $EDITOR
settings put godeep.conf GODEEPDATA:new.conf
```

## Schema

```sql
CREATE TABLE settings (
  ns      TEXT NOT NULL,                              -- namespace
  key     TEXT NOT NULL,
  value   TEXT NOT NULL CHECK (json_valid(value)),    -- JSON
  updated TEXT NOT NULL,                              -- RFC 3339, UTC
  PRIMARY KEY (ns, key)
) WITHOUT ROWID;
-- + one view per kind of data (the table above)

CREATE TABLE cache (                                  -- schema 3
  ns      TEXT NOT NULL,                              -- whose cache: http, …
  key     TEXT NOT NULL,                              -- e.g. the URL
  value   BLOB NOT NULL,                              -- the bytes
  meta    TEXT NOT NULL DEFAULT '{}' CHECK (json_valid(meta)),  -- the app's own (validators, freshness)
  size    INTEGER NOT NULL,
  used    INTEGER NOT NULL,                           -- LRU clock (unix ns); Get updates it
  updated TEXT NOT NULL,
  PRIMARY KEY (ns, key)
) WITHOUT ROWID;
```

`startup_services` (a table of its own, not a namespace: rows people edit with SQL) is what godeep starts once the boot is done, like login items: `name`, `run` (a shell line), `after` (the service that must finish first), `delay_ms`, `enabled`, `note`. New databases get `wifi` (`wifi auto`) and `tailscale` (`tailscale auto`, after `wifi`). init's startd runs it when the boot's autorun chains have finished; shell `startup` shows the order, and `settings sql -w "UPDATE startup_services SET enabled = 0 WHERE name = 'tailscale'"` turns one off.

`documents` lists the doc app's documents (`apps/doc`, shell `doc`): `id`, `title`, `lines_table`, `created`, `updated`. Each document is tables of its own, all named `content_…`, made at run time rather than by a migration:
- `content_doc<id>` has one row per line: `pos`, `text`, `style` (hidden in the editor: `h1`…`h3`, `bullet`, `todo`, `done`, `quote`, `code`, plus `bold` and `italic`) and `content_table`.
- A line that is a table of two or more columns names `content_doc<id>_table<n>`: `pos`, `style`, then `c1`…`cN`.

`browser_settings` holds every setting of the browser in each of its modes, and Gomium runs from it; `browser_settings_compared` puts the modes side by side: [BrowserModes.md](BrowserModes.md).

Tables don't nest, and a table cut down to one column becomes lines again. `settings sql 'SELECT * FROM content_doc1'` reads a document as rows.

Settings are kept; the caches are what may be thrown away. `Prune(maxBytes)` evicts a `cache` namespace's least recently used entries in one transaction.

gomium (`apps/gomium/httpcache.go`, `pkg/web/fetch/kept.go`) keeps the scripts, styles, pictures, fonts and other files of pages in the `hash` table (schema 23), with Chromium's HTTP and disk cache logic written again, not its code. Rows are keyed by a 64-bit FNV-1a hash of `http `, the site of the page in the address bar and the URL; the key is kept too, so a collision reads as a miss. The value is the row's last column, so LRU and size queries never read a body. The use time is a millisecond clock that every write moves past the newest entry's, so entries written in the same moment are evicted in the order they came, never by hash; a hit rewrites it at most once a minute. Past `max_bytes` (`settings.ForPackage[gomium.CacheConfig](st, "godeep/apps/gomium")` key `cache`; default **1 GiB**; `Store.MaxCacheFile` lowers a larger one on a FAT volume, whose files end at 4 GiB) it evicts least recently used down to 95%, and an entry over an eighth of `max_bytes` isn't kept. `hash_total` holds the count and bytes, updated in the writing transaction (O(1) to check; migrations make no triggers); `Evict` sums the table again first. The index `hash_lru (used)` is there because it pays: finding 256 LRU entries among 50,000 of 6 KB took 0.17 ms with it and 39 ms without, for 2.5 µs more per Put. HTTP: `max-age`, `Expires`, 10% of the time since `Last-Modified` with no cap (Chromium's heuristic), `no-store`, `no-cache`, `Pragma: no-cache`, `Vary` (a request of another shape is a miss; `Vary: *` and `Cookie` aren't stored), `ETag`/`Last-Modified` revalidation where a 304 rewrites only the meta. Not kept, unlike in Chromium: pages themselves, answers that set cookies, and addresses with a password in them. The window and `webterm` go through `HashCache.File` (`pkg/settings/hashfile.go`): it holds its connection for a few seconds, knows which keys there are, and writes many entries in one transaction on a goroutine of its own, so no load waits for a write.

`PRAGMA user_version` is the schema version (`len(migrations)`). Images, fonts, Tailscale, the clock, `fs.paths`, and the AI views are 12 through 17; later migrations add dev.git, startup services, documents, secrets, and `document_tables`. `pkg/settings` `migrations` is append-only. Each migration can be run again safely, and runs inside the first write transaction. A newer file never locks out an older build.

## How it is used

- **One transaction per call.** Each `Store` call opens the database, runs one transaction and closes it. A `Store` holds no connection and can be shared. Writes are `BEGIN IMMEDIATE`. Two writers on one volume (the Bluetooth host and a shell, say) exclude each other through `pkg/sqlvfs`'s per-volume lock table, and readers never see half a write. `Replace` swaps a whole namespace atomically.
- **Kill works.** Every call takes a `context.Context`. `SetInterrupt(ctx)` stops a query when the Proc is killed.
- **Files go in once.** `Store.ImportFile` moves a file into the database and renames it `.imported`. The database copy is then the only one used. This covers JSON files from before the database (`bonds.json`, `networks.json`, where database keys win) and config files dropped on GODEEPDATA from macOS or Linux (`godeep/godeep.conf`, `godeep/rc`, where the file wins). confd imports them at boot. On a read-only volume the files are used as they are.
- **Another program's config.** `Store.ImportDocument` keeps the original text in `config.files` and projects it into tables with `pkg/settings/doctree` (yaml, toml, json, xml, ini, csv, txt). The text is what that program unmarshals. The tables are what `settings sql` reads. `document_tables` records which tables belong to the path, and a later put replaces only those. `settings put` does this when the name's extension is one of those formats; `settings import VOLUME:PATH` reads a file once and stores it under that path. The file is left where it was. A name that would shadow `settings`, `cache`, `images`, `fonts`, or `document_tables` is refused.
- **Writing from Linux.** `tools/btbond` and `tools/wifinet` write the same file from Omarchy through `fs/hostdir` and the same `pkg/settings` code.
- **The dev tool.** `cmd/godev` (what the Makefile runs) reads its variables from `dev.build` after its arguments and the environment, and keeps the dev SSH keys in `dev.ssh`, writing them out to `apps/sshd/keys/` and `bin/ssh/` only because `go:embed`, `ssh -i` and the Parallels tests need files (docs/tooling/BuildTool.md).
- **Wi-Fi from godeep-hosted.** On Linux, godeep-hosted gets the host's saved networks as a capability (`Board.HostWiFi` → `sh.Env.HostWiFi`; `board/hosted/nmwifi_linux.go` reads every NetworkManager Wi-Fi connection with `nmcli`, no sudo). `wifi export` writes all of them (open, WPA2-PSK, and WPA3-SAE passphrases; 802.1X and the like are listed as skipped) into hosted's `GODEEPDATA:godeep/godeep.db` and, when the Mac's partition is mounted (`/mnt/godeepdata`, `/Volumes/GODEEPDATA`, or `GODEEP_MACDATA=DIR`; `off`: none), into `MACDATA:godeep/godeep.db`, which godeep native reads at boot (`wifi auto`). `wifi export VOLUME:PATH.db` writes a database file of its own to carry elsewhere; `wifi import VOLUME` or `wifi import VOLUME:PATH.db` merges one into GODEEPDATA (same SSID: the imported passphrase wins). Each target gets one transaction (`Store.PutAll`; `settings.OpenFile` for a database at another path).
- **Bluetooth from godeep-hosted.** `bt export` (or `bluetooth export`) does the same for BlueZ's bonds (`Board.HostBluetooth`, `board/hosted/bluez_linux.go`: every device under `/var/lib/bluetooth/ADAPTER/`, LE and classic; devices without keys are listed as skipped), into the same targets. BlueZ keeps that directory root's only, so this one needs `sudo bin/linux-arm64/godeep-hosted`; it needs no Bluetooth controller (no `GODEEP_HCI`).
- **Site blocker.** `focus` keeps its block list, allow list, and the end time of the current block in this file (`apps/focus`). While the end time is in the future the shell refuses to stop the block, shrink the block list, or grow the allow list. godeep's own network checks the lists on every dial and lookup. On a hosted build, `focusd` also writes the block into the operating system's hosts file (`/etc/hosts` on Linux and macOS, the Windows hosts file) and flushes the DNS cache, and it puts the section back if it is edited out before the time is up. Starting or changing a block also installs firewall rules that refuse the sites' addresses (nftables on Linux, pf on macOS, Windows Firewall), so a browser using its own DNS still cannot open them. That is part of the block, not a second step. Google-hosted sites stay in the hosts file only.
- **Privacy.** Nothing is encrypted. Wi-Fi passphrases and Bluetooth keys are readable by anything that mounts GODEEPDATA.

## Adding a new kind of data

1. Use `settings.ForPackage[T](st, "<your import path>")`. For data shared across packages, add a namespace constant in `pkg/settings`.
2. If people will look at it, append a migration that adds a view named for it.
3. Don't write a file of your own to keep state. If an older file exists, import it with `ImportFile`.

## Compatibility: as cross-platform as the Go toolchain

Holding data for another platform, or from a newer godeep, must never break this one, just as compiling Go for another platform doesn't break the native build. Three rules (`pkg/settings` package doc), each enforced by a test in `pkg/settings/compat_test.go`:

1. **A newer schema never locks out an older godeep.** `user_version` records which migrations have run; it doesn't gate access. A build opening a database past its own migrations uses it as it is: it reads and writes the tables it knows, leaves the others alone, and never lowers the version. Until 2026-12-07 a newer file made older builds read-only (`ErrNewer`); that is gone. Test: `TestNewerDatabaseWorks` runs every read and write path against a database five versions ahead, with unknown tables, views, namespaces, targets and JSON fields, and checks all of it survives. `TestEveryOlderSchema` upgrades a file from every older schema and has a build of each older schema keep working on the upgraded file. This emulates older builds (this code, migrating only that far); their own code isn't run, and what they depend on is rule 2.
2. **The core is frozen.** The columns and keys of `settings`, `settings_for` and `cache` never change (`TestCoreIsFrozen` compares them with a fixed list). A migration may only `CREATE TABLE IF NOT EXISTS`, `CREATE INDEX IF NOT EXISTS`, `DROP VIEW IF EXISTS` + `CREATE VIEW`, or `INSERT OR IGNORE` copies; never `DROP TABLE`, `ALTER`, `UPDATE` or `DELETE` (`TestMigrationsOnlyAdd`). New data gets a new namespace or a new table.
3. **Values for one platform are tagged with it.** `settings` holds values for every platform; `settings_for` (migration 7) holds a value for one **target**: a GOOS (`darwin`, `godeep`) or a GOOS/GOARCH pair (`darwin/arm64`, `godeep/arm64`). A read picks the most specific row for the store's target: GOOS/GOARCH, then GOOS, then the shared row. That is how a Go build picks `foo_darwin_arm64.go` over `foo_darwin.go` over `foo.go`. Rows for every other target are kept and ignored, including targets that don't exist yet (`TestEveryTarget`).

| | API | shell |
|---|---|---|
| this platform's view | `settings.Open(vol)` (target `settings.Here()`: `godeep/arm64` on bare metal, `darwin/arm64` on this Mac) | `settings ls/get` |
| another platform's view | `st.As(settings.Target{"godeep", "arm64"})`: reads resolve for it, and writes in scoped namespaces go to it | `settings -for godeep/arm64 ls/get/set/rm …` |
| a value for one platform only | `st.PutFor(t, ns, key, v)`, `st.DeleteFor(t, ns, key)` | `setenv -for darwin PATH …`, `settings -for darwin set NS KEY V` |
| every target's rows | `st.ListTargets(ns)`, view `settings_all` (`target` '' = every platform) | `settings targets NS` |

Namespaces are **scoped** when their values only mean something on one platform (`settings.ScopeOf`, `target.go`): a plain `Put`, `Delete` or `Replace` there goes to the store's own target.

| scope | namespaces |
|---|---|
| `ForAll` (default) | `wifi.networks`, `bluetooth.bonds`, `env`, `fs.paths`, `clock.config`, `config.files`, `dev.ssh`, `claude`, `grok`, `antigravity`, `ai.sessions`, `ai.config`, `focus.block`, `focus.allow`, `pkg.*` |
| `ForOS` | `dev.build` (Parallels sizes mean something on macOS only) |
| `ForTarget` | `focus.session`, `focus.config` (per-target hosts file, enforcement, firewall, elevation, DNS flush), `ui.target`, `goshare.config`, `goshare.trusted`, `tailscale.config` (migration 7 moved per-target JSON into `settings_for`; `ui_targets`, `target_settings`, and `focus_config` pivot them by target; `settings_by_target` adds explicit `os`, `arch`, and `scope` columns) |

Shared rows written before a namespace was scoped stay readable as the fallback, and a `Delete` from any target removes them. Every view gained a `target` column in migration 7.

Builds from before this change still have the lock. A native kernel built before 2026-12-07 opens a migration-7 file read-only. Before a host build writes native's database on GODEEPDATA (`wifi export`, `bt export`, `claude`), install a kernel built from this tree with `make native`.

## Tests

`pkg/settings` (views, typed tables, the cache table's put/get, LRU prune and concurrent writers, the dev views, env, config files, `Query` read-only vs `-w` atomicity, migration from v1, `ErrNewer`, `ImportFile`, two stores writing at once), `apps/sh` `TestSettingsCmd` (the `settings`, `setenv` and `source settings:` commands, and saved env reaching new shells in both runners) and `kernel` `TestConfigFilesInDB` are host tests, run with `-race -count=50`. They use `fs/memfs` volumes through the real `pkg/sqlvfs` and the real SQLite. `pkg/settings` `TestHash*` cover the hash table (totals, collisions, LRU eviction to the low watermark, mending a drifted total, a file from before it); `pkg/web/fetch` `TestFreshUntil` checks the freshness rules on plain headers and `TestOldAnswersAreAskedFor` the 304s; `apps/gomium` `TestKeepOnDisk` runs one browser after another on the same godeep.db against a real loopback HTTP server. confd's boot path, and `browse` through the cache in godeep, have not been run on the Mac or Parallels yet.
