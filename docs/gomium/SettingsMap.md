# Gomium's settings beside Chromium 162's

Every setting, default and fixed value of Gomium is to be set deliberately to
what Chromium 162.0.8227.0 has (Darian, 2026-12-24). This is the map: what is
difficult to map one to one, what maps, and what Gomium lacks. Paths are of
Chromium's source or of this repository. It names keys and columns, never what is
in them.

First version, from reading both sources; the values follow one by one: a row that is
done says so. Decided by Darian on 2026-12-24: the search engines (rows 12 to 15) and the
cookies (3) as suggested, asking the machine on GoDeep, Windows and macOS (34 to
36), and that a measured value wins over the source's (17). The other rows are
suggestions.

## Know this first: Google and the CAPTCHA

Gomium searched with DuckDuckGo until 2026-12-24 because Google answered its searches with a
CAPTCHA (429, `/sorry`) on 2026-12-22. Chromium 162's default in the US is Google. With that default the CAPTCHA may
come back. Then the person sees it and answers it, as in Chromium; Gomium must not
answer or get around it. DuckDuckGo is on Chromium's own list for the US and stays
a choice.

## Difficult to map one to one

### Kept elsewhere, or in another shape

| # | Setting | Chromium 162 | Gomium | Why it's difficult | Suggested |
|---|---|---|---|---|---|
| 1 | All preferences | one JSON file `Preferences` per profile and `Local State` for the browser; some are signed (`Secure Preferences`) | `browser_settings` (mode, setting, value), and JSON under `pkg.<import path>` | Chromium keeps the person's value apart from the default and layers policy, extension and command line over them; ours are two layers, mode and own rows | a table `browser_prefs` by Chromium's own preference names, only with what the person changed; defaults in the mode table |
| 2 | Profiles and incognito | a folder for each profile; incognito keeps nothing | one set of `web_*` tables, no profile column; incognito windows have a store in memory | other profiles would need the column in every table | one profile and incognito |
| 3 | Cookies | `Cookies`, `net/extras/sqlite/sqlite_persistent_cookie_store.cc` | `web_cookie_jar`, with Chromium's priority, last use, last update, source scheme, port and type, beside the older `web_cookies` for older builds | `has_expires` and `is_persistent` are folded into `expires_ms`; `has_cross_site_ancestor` against `partition_key` is unchecked | done |
| 4 | History | `History`: `urls`, `visits`, `visit_source`, `segments`, `keyword_search_terms`, clusters | `web_history`: one row for an address with a count and the last time | single visits, how one came there and typed counts aren't kept, so ranking and the history page can't be the same; old visits can't be recovered | add `web_visits` and `typed_count`; begin with the visits from then on |
| 5 | How long history is kept | 90 days, `kExpireDaysThreshold`, `components/history/core/browser/history_backend.h:211` | `history.days`: 90 in chromium162, gomium162, googlechrome159 and dev, `forever` in native | a value that is not a whole number above 0, or a row that can not be read, deletes nothing; expiry goes by the last visit of an address, since single visits are not kept | done, with the icons (`web_icon_pages`); a bookmark keeps both. Visited links come with `:visited` |
| 6 | Bookmarks | JSON file `Bookmarks` (`components/bookmarks/browser/bookmark_codec.cc`): a tree with bar, other and mobile folders, order, ids | `web_bookmark_nodes`: a tree with parent, position, title and address; `web_bookmarks` keeps saying which addresses have a bookmark, for older builds | in use since 2026-12-24; no account and mobile folders, no guid | nothing |
| 7 | Passwords | `Login Data`, encrypted with a key that the system guards (OSCrypt) | `web_secrets`, AES-GCM; its key is in godeep.db too (`webMasterKey`, `pkg/settings/web.go`), and no page uses the table yet | GoDeep has no system key store; on Windows and macOS the hosts have one | a key kept by the host where there is one; on bare metal a decision by Darian |
| 8 | Addresses, cards, form entries | `Web Data`, `components/autofill` | `web_autofill` (name, value, count) exists, no page uses it | Chromium has profiles, cards, types recognised by a server | form entries first (`autofill.profile_enabled` and the rest need a design of their own) |
| 9 | Downloads | tables `downloads`, `downloads_url_chains`, `downloads_slices` in `History` | `web_downloads` | in use since 2026-12-24 (chrome://downloads); no chain of addresses, no parts to resume, no danger reason; files on their way are in memory only, and end with the last window | add the columns when resuming is built |
| 10 | Zoom of each site | `partition.per_host_zoom_levels` as levels (powers of 1.2) | the levels by host, in godeep.db (`godeep/apps/gomium/gomiumgio`, key `zoom`) | another unit, and it follows the site in Chromium | done |
| 11 | Top sites and shortcuts | `Top Sites`, and the person's own links in the preferences | `startPrefs` (JSON) and `web_history` | Chromium ranks by its own segments; ours counts visits by site | after row 4 |

### Decided by country, field trial, server or sign-in

| # | Setting | Chromium 162 | Gomium | Why it's difficult | Suggested |
|---|---|---|---|---|---|
| 12 | Default search engine | lists by country in `third_party/search_engines_data/resources/definitions/regional_settings.json` (US: Google, DuckDuckGo, Brave, Bing, Ecosia); Google if it is on the list, else the first (`GetPrepopulatedFallbackSearch`, `components/search_engines/template_url_prepopulate_data.cc:290`); the person's choice in `default_search_provider_data.template_url_data` | `pkg/web/search` (`engines.txt`, `countries.txt`), row `search.engine` of the mode table, the person's choice in godeep.db (`godeep/apps/gomium/gomiumgio`, key `search`) | a mechanism, not a value | done: chosen at chrome://settings/search |
| 13 | The country | `countryid`, `countryid_at_install` (`components/regional_capabilities`) | `country` beside the choice of the engine, from `LANG` in godeep.db the first time | `LANG` is en_US unless somebody changes it | done; a way to change it comes with the settings page |
| 14 | Search engine choice screen | shown in some regions, not in the US | none | rules differ by region | leave out until the country can be one of those |
| 15 | Search address | a template with parts filled in at the time (`components/search_engines/template_url.cc`) | `Engine.URL` in `pkg/web/search/search.go` | `gs_lcrp` tells of the suggestions shown | done: Chromium's template, filled in as a Chromium without Google's own parts does |
| 16 | Search suggestions | on, `search.suggest_enabled` (`chrome/browser/profiles/profile.cc:359`); what is typed goes to the engine | built (`apps/gomium/gomiumgio/suggest.go`), but off in gomium162; the switch is "Improve search suggestions" in Privacy and security, in Chromium under "Sync and Google services" | the default sends every key typed to Google, and Chromium's own key for it isn't ours to use | on as in Chromium once Darian has said so |
| 17 | Field trials | plain builds take `testing/variations/fieldtrial_testing_config.json`, so the source's default isn't always what runs | none | accelerometer, gyroscope, magnetometer, `window.chrome.runtime` and one image priority were measured to differ | the measured value wins, with a note |
| 18 | Safe Browsing | on, `safebrowsing.enabled`; lists from Google | none | needs Google's service and a key; a plain Chromium has none either | leave out, and say so in the settings page |
| 19 | Sign-in and sync | `signin.allowed_on_next_startup` and the settings of sync | none | Google's services, for its own builds | leave out; a plain Chromium has no keys for it |
| 20 | Translation, spelling service, Lens, Gemini, writing help | on or by account; Google's servers | none; the Lens button is a link | as row 19 | show nothing that can't work |
| 21 | Third-party cookies | `profile.cookie_controls_mode` = 2, blocked in incognito only | the same, at chrome://settings/cookies | no exceptions for single sites yet | done, but for the exceptions |
| 22 | Secure DNS | `dns_over_https.mode`, empty until decided from the system's DNS server | the system's DNS; `dns.cache_seconds` | automatic mode compares with a list of providers | later; "off" is what happens today |

### Decided by GoDeep's desktop or by the machine

| # | Setting | Chromium 162 | Gomium | Why it's difficult | Suggested |
|---|---|---|---|---|---|
| 23 | Light or dark | `extensions.theme.system_theme`, `browser.theme.color_scheme2`: by default the system's | the desktop's theme (`pick`, `chrome.go`) | the same as long as nobody chooses; a choice in Gomium alone has no place | the setting with "Device" as its default |
| 24 | Colours and themes | `extensions.theme.id`, colours made from one | fixed palettes in `chrome.go` and `startColors` | made by a colour algorithm | port the algorithm, or only the default look |
| 25 | "Customize" on the new tab page | a side panel for theme, shortcuts, cards | opens the desktop's appearance settings (`OnCustomize`) | it changes the desktop, not the browser | build the panel |
| 26 | Less motion | the system's setting | `pagePrefs.reduceMotion`, Gomium's own | a second place for a system setting | move it to the desktop's settings; Darian's value goes along |
| 27 | Fonts | `webkit.webprefs.fonts.*`; Windows: Times New Roman, Arial, Consolas; other names on macOS and Linux | families by platform in `pkg/web/raster/families.go`, `sysfont_*.go`; on bare metal Go or Liberation | the fonts of Windows and macOS can't be shipped | keep the substitutes with the same widths; make the choice a setting |
| 28 | Font of the window | the system's (Segoe UI on Windows) | Roboto, everywhere | bare metal has no system font | the host's font where there is one |
| 29 | Download folder | `download.default_directory`: the system's Downloads | `/Volumes/GODEEPDATA/Downloads`, else `ram:/Downloads` (`apps/sh/browse.go`) | on bare metal no such folder of a user; as a hosted app it isn't where people look | the host's folder when hosted; the setting to change it |
| 30 | Caret | blinks as Windows says (`GetCaretBlinkTime`), else 500 ms | `caretBlink` 530 ms | the system decides | ask the host, else 500 ms |
| 31 | Proxy, certificates | the system's | none of either | bare metal has no such settings | the host's when hosted, else a setting |
| 32 | Start with the computer, run in the background | `launch_on_login.*`, `background_mode.enabled` | none | the desktop starts programs, not the browser | leave to the desktop |
| 33 | Default browser | asked of the system | the desktop always opens Gomium | nothing to choose from | leave out |
| 34 | Graphics | the real driver's names and limits, `hardware_acceleration_mode.enabled` | rows `graphics.*`, fixed | asked of the machine in Chromium; Gomium draws by CPU | the machine's where they are true for Gomium |
| 35 | Memory, system version | `navigator.device_memory`, `client_hints.platform_version`: asked | asked on Windows, macOS and Linux (`board/computer`); on bare metal the memory, and the version is fixed | Gomium says macOS there, and there is none to ask | done |
| 36 | Network quality | measured | `network_quality.effective_type`, `.downlink`, `.rtt`, fixed | needs the estimator (`net/nqe`) | port the simple part |
| 37 | Size of the cache | by free disk, `net/disk_cache/cache_util.cc` | `cache.megabytes`, 1024 in godeep.db | it is in the same file as everything else, and FAT limits a file to 4 GiB | stays as decided: 1 GiB in godeep.db |
| 38 | Storage of a site | a share of the disk, `storage/browser/quota/quota_settings.cc` | `storage.quota_bytes`, from the size of the disk; what a site uses is not counted yet | as row 37 | a share of what is free on the volume |

### One setting there, several here, or none there

| # | Setting | Chromium 162 | Gomium | Why it's difficult | Suggested |
|---|---|---|---|---|---|
| 39 | Permissions of sites | about 80 content settings, each with a default and exceptions by site (`components/content_settings/core/browser/content_settings_registry.cc`) | camera, microphone, automatic downloads, clipboard, local network, apps on device, JavaScript, pop-ups and sound: rows `site_permission.*` with the defaults, table `web_site_settings` with the answers of sites, `chrome://settings/content` with a page for each kind and site | the other kinds (pictures, location and more), rules for patterns such as `[*.]example.com`, how much a site keeps | each kind with what it stops |
| 40 | Codecs | `proprietary_codecs`, one build option | `media.h264`, `media.aac`, `NoVP9`, `vp9` in godeep.db | a setting there is a build, here a mode | keep the two rows; drop `vp9` when its decoder is good enough |
| 41 | Priorities of requests | from page state (`net/spdy/spdy_http_utils.cc`) | rows `request.priority.*` | not a value but a rule | the rule in code, the rows only for modes |
| 42 | Kept about servers | files of the profile: Alt-Svc, HSTS, Accept-CH | in memory only | they are state, not settings | keep them in godeep.db |
| 43 | Limits only Gomium has | none | `limits.*` (frames, answers and socket messages: a part of the memory), `maxWorkers` 64, `maxTabs` 64, `maxWebFonts`, `maxInflated` | one address space: a page could take all of the memory | raise them step by step with a budget for a whole tab; frames, answers and buffers are done |
| 44 | Who sends requests | Chromium's own network code | `connection.sender`, `tls.hello` | chromium since 2026-12-24; go is the way back | the row goes with the old way |
| 45 | JIT | `JAVASCRIPT_JIT`, `JAVASCRIPT_OPTIMIZER`, by site | `native_loops` in godeep.db, for all | another meaning | map to the optimizer setting once the engine has more than loops |
| 46 | On purpose | | `navigator.webdriver` | says truly when a program drives it | stays |

## Maps one to one

Rows of the settings table (`pkg/web/mode/modes.txt`, `browser_settings` in godeep.db) that say
`used` are done and not repeated. These are fixed values in the code; the ones
that differ are to be set to Chromium's.

| Value | Chromium 162 | Gomium | |
|---|---|---|---|
| Steps of zoom | 25, 33, 50, 67, 75, 80, 90, 100, 110, 125, 150, 175, 200, 250, 300, 400, 500 % (`third_party/blink/common/page/page_zoom.cc:13`) | the same (row `zoom.steps`) | same |
| Suggestions under the address | 8 (`components/omnibox/browser/autocomplete_result.cc:227`) | 8 (row `suggestions.most`) | same |
| Frames of a page | 1000 (`third_party/blink/renderer/core/page/page.cc:132`) | 1000 (row `limits.frames`), but no more than fit in a quarter of the memory | same where the memory allows |
| What the scripts of a page hold | half of the memory, at most 4 GB (`v8/src/heap/heap.h:324`) | the same (row `limits.script_memory_megabytes`), and less when all pages together have three quarters of the memory | same |
| Coded video kept for a player | 150 MB (`media/base/demuxer_memory_limit.h:48`) | the same (row `limits.video_buffer_megabytes`) | same |
| Coded sound kept for a player | 12 MB (`media/base/demuxer_memory_limit.h:38`) | the same (row `limits.audio_buffer_megabytes`) | same |
| Shortcuts on the new tab page | 10 (`components/ntp_tiles/constants.cc:14`) | 10 (row `newtab.shortcuts`) | same |
| Most visited pages there | 8 (`components/ntp_tiles/constants.cc:19`) | 8 (row `newtab.most_visited`) | same |
| Media engagement | 20 visits, 0.2 and 0.3, 90 days (`chrome/browser/media/media_engagement_score.cc:31`) | the same | same |
| Text, fixed text | 16 and 13 px (`chrome/browser/ui/prefs/prefs_tab_helper.cc:548`) | the same (rows `preference.webkit.webprefs.default_font_size` and `default_fixed_font_size`) | same |
| On startup | a new tab (`chrome/browser/prefs/session_startup_pref.cc:67`) | the same (row `preference.session.restore_on_startup`) | same |
| Ask where to save | no (`chrome/browser/download/download_prefs.cc:377`) | the same | same |
| Do Not Track | off (`chrome/browser/ui/browser_ui_prefs.cc:151`) | never sent | same, no switch |

## Right-click menus

A right click on a page opens the menu that Chromium 162 builds for it
(`chrome/browser/renderer_context_menu/render_view_context_menu.cc`; its
`kMenuSimplification` and `kDesktopGlowUp` are off by default): for the page, a link, a
picture, a canvas, a video, a sound, selected text, a text field and an iframe, with
Chromium's words, order, lines, shortcuts, letters and greyed-out rules
(`apps/gomium/gomiumgio/contextmenu.go`). What is missing or not the same:

| Entry | In the menu of | Why |
|---|---|---|
| Open link in split view, as another profile | link | Gomium has no split view or profiles |
| Print..., Cast... | page, selected text, video, sound | no printing, no casting |
| Create QR code, Send to your devices | page, link, picture | not built; the second needs a Google account |
| Open in reading mode, Translate to ... | page, selected text, text field | not built |
| Search with Google Lens, Search web for image, Search for video frame | page, picture, video | not built |
| Copy image, Copy video frame | picture, canvas, video | there on Windows. On GoDeep the clipboard of the desktop takes text only, and so does that of the window on macOS and Linux. Chromium also gives the address of the picture as HTML |
| Copy link to highlight | selected text | not built |
| Load image | picture that isn't there | not built |
| Picture in picture | video | not built |
| Emoji | text field | not built |
| Spell check, Language settings, Writing direction, words to correct | text field | no spell checker |
| Extensions, passwords, addresses and cards to fill in | all, text field | not built |
| Save as... | all | Chromium asks where; Gomium saves to the folder for downloads. A page is saved as its HTML file, without its pictures, and a page of the browser itself can't be saved |
| Paste | text field | Chromium greys it out when the clipboard is empty; here it is always on |
| Inspect | all | opens the console: there is no tree of elements to show the one that was clicked in |
| A picture under something transparent | picture | Chromium looks through; Gomium shows the menu for what is on top |
| The menu key and Shift+F10 | all | the window isn't told of the first; no script hears `contextmenu` from keys yet |

## chrome://settings

`chrome://settings` has Appearance, Search engine and On startup, drawn as Chromium 162 draws
them, with the controls that do something in Gomium and no others
(`apps/gomium/gomiumgio/settings.go`). A control changes `value` in the row of
`browser_settings` of the mode that runs; `default_value` stays Chromium's. Not the same:

- An engine is chosen on the page itself, in Chromium in a dialog.
- `preference.browser.show_forward_button` works, but there is no control for it: Chromium has it in
  the button's own menu and in the panel for the toolbar.
- Continue where you left off keeps the addresses of the tabs of one window, not their history,
  scroll places or forms, and only from when it is chosen.

## Bookmarks bar

Under the toolbar, as Chromium 162 shows it (`chrome/browser/ui/views/bookmarks/bookmark_bar_view.cc`,
here `apps/gomium/gomiumgio/bookmarkbar.go`). The row `preference.bookmark_bar.visibility_state`
says when: always, only on the new tab page and if there are bookmarks (Chromium's default), or
never; Appearance has the control, Ctrl+Shift+B switches between always and never. The page of
all bookmarks has Chromium's Ctrl+Shift+O, the history Ctrl+H (Cmd+Y on a Mac). Not the same:

- No "All Bookmarks" button.
- Nothing can be dragged in the bar (chrome://bookmarks can). The menu of a bookmark has no Edit, Cut and Paste;
  the bar itself has no menu.
- No tab groups and no Apps button, which Chromium hides by default as well.
- Chromium hides the bar for good after it was there on 15 days without a click
  (`BookmarkBarController::MaybeUpdateAutoRemovalPrefs`); Gomium never does.
- An icon is there once the site has been visited in Gomium; before, it is the globe.

## Delete browsing data

Ctrl+Shift+Del (Cmd+Shift+Backspace on a Mac), the app menu or Privacy and security open
Chromium's dialog (`chrome://settings/clearBrowserData`, here `apps/gomium/gomiumgio/cleardata.go`).
The kinds and the time chosen last are rows of the settings table
(`preference.browser.clear_data.*`), saved when Delete is pressed. Not the same:

- Passwords, form entries and data of hosted apps aren't offered: Gomium keeps none.
- Of a page's visits only the last is kept, so that a page visited in the time chosen goes
  from the history also with its visits before.
- What a site keeps (localStorage, indexedDB, files, caches, service workers) goes by when
  the site last changed any of it, to about half a minute, noted since 2026-12-24
  (`web_site_changed`). Data older than that note goes only with All time.
- Zoom levels have no time and go only with All time.
- Of the cache in memory all goes whatever the time; the one on disk goes by its last use.

## Missing in Gomium

What `chrome://settings` may change in Chromium 162 on Windows
(`chrome/browser/extensions/api/settings_private/prefs_util.cc`) and Gomium has no
switch for: 190 settings of 206. All are rows of the settings table, named `preference.` and the
path of Chromium's preference, each with its default, the file that registers it and
why Gomium doesn't use it yet:

- in godeep.db: `SELECT setting, value, note FROM browser_settings WHERE mode = 'chromium162' AND setting LIKE 'preference.%'`
- in the source: `pkg/web/mode/modes.txt`

`computed` is a value that Chromium works out at its start or from other settings.
