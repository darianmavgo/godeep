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
| 1 | All preferences | one JSON file `Preferences` per profile and `Local State` for the browser; some are signed (`Secure Preferences`) | `browser_values` (mode, key, value), and JSON under `pkg.<import path>` | Chromium keeps the person's value apart from the default and layers policy, extension and command line over them; ours are two layers, mode and own rows | a table `browser_prefs` by Chromium's own preference names, only with what the person changed; defaults in the mode table |
| 2 | Profiles and incognito | a folder for each profile; incognito keeps nothing | one set of `web_*` tables, no profile column | everything would need the column | stay with one profile; incognito as a store in memory |
| 3 | Cookies | `Cookies`, `net/extras/sqlite/sqlite_persistent_cookie_store.cc` | `web_cookies`, `web_cookies_partitioned` | ours lack `last_access_utc`, `priority`, `source_scheme`, `source_port`, `last_update_utc` and `source_type`; `has_expires` and `is_persistent` are folded into `expires_ms`; `has_cross_site_ancestor` against `partition_key` is unchecked | add the columns (mode thread) |
| 4 | History | `History`: `urls`, `visits`, `visit_source`, `segments`, `keyword_search_terms`, clusters | `web_history`: one row for an address with a count and the last time | single visits, how one came there and typed counts aren't kept, so ranking and the history page can't be the same; old visits can't be recovered | add `web_visits` and `typed_count`; begin with the visits from then on |
| 5 | How long history is kept | 90 days, `kExpireDaysThreshold`, `components/history/core/browser/history_backend.h:211` | `web_history`: forever | the same value would delete what Darian has | ask Darian before anything is deleted |
| 6 | Bookmarks | JSON file `Bookmarks` (`components/bookmarks/browser/bookmark_codec.cc`): a tree with bar, other and mobile folders, order, ids | `web_bookmarks`: a flat list, one row for an address | folders and order don't exist, and an address can be in it only once | new table with parent and position; today's rows go into the bar in their order |
| 7 | Passwords | `Login Data`, encrypted with a key that the system guards (OSCrypt) | `web_secrets`, AES-GCM; its key is in godeep.db too (`webMasterKey`, `pkg/settings/web.go`), and no page uses the table yet | GoDeep has no system key store; on Windows and macOS the hosts have one | a key kept by the host where there is one; on bare metal a decision by Darian |
| 8 | Addresses, cards, form entries | `Web Data`, `components/autofill` | `web_autofill` (name, value, count) exists, no page uses it | Chromium has profiles, cards, types recognised by a server | form entries first (`autofill.profile_enabled` and the rest need a design of their own) |
| 9 | Downloads | tables `downloads`, `downloads_url_chains`, `downloads_slices` in `History` | `web_downloads` | no chain of addresses, no parts to resume, no danger or interrupt reason | add the columns when resuming is built |
| 10 | Zoom of each site | `partition.per_host_zoom_levels` as levels (powers of 1.2) | the levels by host, in godeep.db (`godeep/apps/gomium/gomiumgio`, key `zoom`) | another unit, and it follows the site in Chromium | done |
| 11 | Top sites and shortcuts | `Top Sites`, and the person's own links in the preferences | `startPrefs` (JSON) and `web_history` | Chromium ranks by its own segments; ours counts visits by site | after row 4 |

### Decided by country, field trial, server or sign-in

| # | Setting | Chromium 162 | Gomium | Why it's difficult | Suggested |
|---|---|---|---|---|---|
| 12 | Default search engine | lists by country in `third_party/search_engines_data/resources/definitions/regional_settings.json` (US: Google, DuckDuckGo, Brave, Bing, Ecosia); Google if it is on the list, else the first (`GetPrepopulatedFallbackSearch`, `components/search_engines/template_url_prepopulate_data.cc:290`); the person's choice in `default_search_provider_data.template_url_data` | `pkg/web/search` (`engines.txt`, `countries.txt`), row `search.engine` of the mode table, the person's choice in godeep.db (`godeep/apps/gomium/gomiumgio`, key `search`) | a mechanism, not a value | done: chosen at chrome://settings/search |
| 13 | The country | `countryid`, `countryid_at_install` (`components/regional_capabilities`) | `country` beside the choice of the engine, from `LANG` in godeep.db the first time | `LANG` is en_US unless somebody changes it | done; a way to change it comes with the settings page |
| 14 | Search engine choice screen | shown in some regions, not in the US | none | rules differ by region | leave out until the country can be one of those |
| 15 | Search address | a template with parts filled in at the time (`components/search_engines/template_url.cc`) | `Engine.URL` in `pkg/web/search/search.go` | `gs_lcrp` tells of the suggestions shown | done: Chromium's template, filled in as a Chromium without Google's own parts does |
| 16 | Search suggestions | on, `search.suggest_enabled` (`chrome/browser/profiles/profile.cc:359`); what is typed goes to the engine | none; the engines' addresses for it are in `engines.txt` | the default sends every key typed to Google, and Chromium's own key for it isn't ours to use | as Chromium, without a key; Darian should know before it is on |
| 17 | Field trials | plain builds take `testing/variations/fieldtrial_testing_config.json`, so the source's default isn't always what runs | none | accelerometer, gyroscope, magnetometer, `window.chrome.runtime` and one image priority were measured to differ | the measured value wins, with a note |
| 18 | Safe Browsing | on, `safebrowsing.enabled`; lists from Google | none | needs Google's service and a key; a plain Chromium has none either | leave out, and say so in the settings page |
| 19 | Sign-in and sync | `signin.allowed_on_next_startup` and the settings of sync | none | Google's services, for its own builds | leave out; a plain Chromium has no keys for it |
| 20 | Translation, spelling service, Lens, Gemini, writing help | on or by account; Google's servers | none; the Lens button is a link | as row 19 | show nothing that can't work |
| 21 | Third-party cookies | `profile.cookie_controls_mode` = 2, blocked in incognito only | allowed, no setting | the value fits, but there is no incognito (row 2) | the setting with the values 1 and 2 |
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
| 35 | Memory, system version | `navigator.device_memory`, `hints.platform_version`: asked | fixed | needs the host or the board | ask it |
| 36 | Network quality | measured | `network.effective_type`, `.downlink`, `.rtt`, fixed | needs the estimator (`net/nqe`) | port the simple part |
| 37 | Size of the cache | by free disk, `net/disk_cache/cache_util.cc` | `cache.megabytes`, 1024 in godeep.db | it is in the same file as everything else, and FAT limits a file to 4 GiB | stays as decided: 1 GiB in godeep.db |
| 38 | Storage of a site | a share of the disk, `storage/browser/quota/quota_settings.cc` | `storage.quota_bytes`, fixed | as row 37 | a share of what is free on the volume |

### One setting there, several here, or none there

| # | Setting | Chromium 162 | Gomium | Why it's difficult | Suggested |
|---|---|---|---|---|---|
| 39 | Permissions of sites | about 80 content settings, each with a default and exceptions by site (`components/content_settings/core/browser/content_settings_registry.cc`) | five rows `permission.*` | a table of rules by site pattern, and the questions themselves | table `web_site_settings` and Chromium's questions |
| 40 | Codecs | `proprietary_codecs`, one build option | `media.h264`, `media.aac`, `NoVP9`, `vp9` in godeep.db | a setting there is a build, here a mode | keep the two rows; drop `vp9` when its decoder is good enough |
| 41 | Priorities of requests | from page state (`net/spdy/spdy_http_utils.cc`) | rows `request.priority.*` | not a value but a rule | the rule in code, the rows only for modes |
| 42 | Kept about servers | files of the profile: Alt-Svc, HSTS, Accept-CH | in memory only | they are state, not settings | keep them in godeep.db |
| 43 | Limits only Gomium has | none | `limits.*`, `MaxBody` 32 MB, `maxFrames` 24, `maxWorkers` 64, `maxTabs` 64, `maxWebFonts`, `maxInflated` | one address space: a page could take all of the memory | raise them step by step with a budget for a whole tab; the frames first |
| 44 | Who sends requests | Chromium's own network code | `connection.sender`, `tls.hello` | exists only while there are two ways | the row goes with the old way |
| 45 | JIT | `JAVASCRIPT_JIT`, `JAVASCRIPT_OPTIMIZER`, by site | `native_loops` in godeep.db, for all | another meaning | map to the optimizer setting once the engine has more than loops |
| 46 | On purpose | | `identity.own_name_hosts`, `navigator.webdriver` | Gomium says its own name where people sign in, and says truly when a program drives it | stays |

## Maps one to one

Rows of the mode table (`pkg/web/mode/modes.txt`, `gomium --modes`) that say
`yes` are done and not repeated. These are fixed values in the code; the ones
that differ are to be set to Chromium's.

| Value | Chromium 162 | Gomium | |
|---|---|---|---|
| Steps of zoom | 25, 33, 50, 67, 75, 80, 90, 100, 110, 125, 150, 175, 200, 250, 300, 400, 500 % (`third_party/blink/common/page/page_zoom.cc:13`) | the same (`zoom.go`) | same |
| Suggestions under the address | 8 (`components/omnibox/browser/autocomplete_result.cc:227`) | 8 (`autocomplete.go:19`) | same |
| Frames of a page | 1000 (`third_party/blink/renderer/core/page/page.cc:132`) | 24 (`frames.go:55`) | differs, row 43 |
| Coded video kept for a player | 150 MB (`media/base/demuxer_memory_limit.h:48`) | the same (`media.go:69`) | same |
| Coded sound kept for a player | 12 MB (`media/base/demuxer_memory_limit.h:38`) | the same (`media.go:70`) | same |
| Shortcuts on the new tab page | 10 (`components/ntp_tiles/constants.cc:14`) | 10 | same |
| Most visited pages there | 8 (`components/ntp_tiles/constants.cc:19`) | 8 | same |
| Media engagement | 20 visits, 0.2 and 0.3, 90 days (`chrome/browser/media/media_engagement_score.cc:31`) | the same | same |
| Text, fixed text | 16 and 13 px (`chrome/browser/ui/prefs/prefs_tab_helper.cc:548`) | the same | same |
| On startup | a new tab (`chrome/browser/prefs/session_startup_pref.cc:67`) | the same | same |
| Ask where to save | no (`chrome/browser/download/download_prefs.cc:377`) | the same | same |
| Do Not Track | off (`chrome/browser/ui/browser_ui_prefs.cc:151`) | never sent | same, no switch |

## Missing in Gomium

What `chrome://settings` may change in Chromium 162 on Windows
(`chrome/browser/extensions/api/settings_private/prefs_util.cc`), with the default
and where it is registered. Gomium has a switch for none of these. A dash is a
value that Chromium computes, or whose registration hasn't been found yet.

| Preference | Default | Registered in |
|---|---|---|
| `alternate_error_pages.enabled` | true | `chrome/browser/net/profile_network_context_service.cc:644` |
| `autofill.profile_enabled` | true | `components/autofill/core/common/autofill_prefs.cc:74` |
| `autofill.types_blocked` | empty | `components/autofill/core/common/autofill_prefs.cc:157` |
| `autofill.credit_card_enabled` | true | `components/autofill/core/common/autofill_prefs.cc:105` |
| `autofill.email_verification_enabled` | true | `components/autofill/core/common/autofill_prefs.cc:141` |
| `autofill.email_verification_state` | empty | `components/autofill/core/common/autofill_prefs.cc:142` |
| `autofill.payment_methods_mandatory_reauth` | true | `components/autofill/core/common/autofill_prefs.cc:162` |
| `autofill.autofill_ai.reauth_before_viewing_sensitive_data` | true | `components/autofill/core/common/autofill_prefs.cc:97` |
| `autofill.payment_cvc_storage` | true | `components/autofill/core/common/autofill_prefs.cc:111` |
| `autofill.payment_card_benefits` | true | `components/autofill/core/common/autofill_prefs.cc:114` |
| `autofill.bnpl_enabled` | true | `components/autofill/core/common/autofill_prefs.cc:207` |
| `autofill.autofill_ai.identity_entities_enabled` | true | `components/autofill/core/common/autofill_prefs.cc:80` |
| `autofill.autofill_ai.shopping_entities_enabled` | true | `components/autofill/core/common/autofill_prefs.cc:83` |
| `autofill.autofill_ai.opt_in_status` | empty | `components/autofill/core/common/autofill_prefs.cc:136` |
| `autofill.autofill_ai.travel_entities_enabled` | true | `components/autofill/core/common/autofill_prefs.cc:92` |
| `autofill.personal_context.settings_toggle_status` | true | `components/personal_context/core/personal_context_prefs.cc` |
| `generated.find_and_fill_with_gemini` | — | — |
| `generated.autofill.offers_and_loyalty_cards_enabled` | — | — |
| `payments.can_make_payment_enabled` | true | `components/payments/core/payment_prefs.cc:13` |
| `autofill.gmail_otp_filling.enabled` | false | `components/autofill/core/common/autofill_prefs.cc:118` |
| `bookmark_bar.show_on_all_tabs` | false | `components/bookmarks/browser/bookmark_utils.cc:438` |
| `bookmark_bar.visibility_state` | BookmarkBarVisibilityState::kOnlyShowOnNtp | `components/bookmarks/browser/bookmark_utils.cc:443` |
| `bookmark_bar.show_tab_groups` | true | `components/bookmarks/browser/bookmark_utils.cc:451` |
| `side_panel.is_right_aligned` | !base::i18n::IsRTL() | `chrome/browser/ui/side_panel/side_panel_prefs.cc:54` |
| `side_panel.alignment_overrides` | computed | `chrome/browser/ui/side_panel/side_panel_prefs.cc:69` |
| `vertical_tabs.enabled` | false | `chrome/browser/ui/tabs/tab_strip_prefs.cc:27` |
| `vertical_tabs.expand_on_hover` | true | `chrome/browser/ui/tabs/tab_strip_prefs.cc:28` |
| `tab_search.pinned_to_tabstrip` | true | `chrome/browser/ui/tabs/tab_strip_prefs.cc:24` |
| `tab_scroll_buttons.pinned_to_tabstrip` | true | `chrome/browser/ui/tabs/tab_strip_prefs.cc:26` |
| `everything_menu.pinned_to_tabstrip` | true | `chrome/browser/ui/tabs/tab_strip_prefs.cc:25` |
| `auto_pin_new_tab_groups` | true | `components/saved_tab_groups/public/pref_names.cc:35` |
| `browser.custom_chrome_frame` | GetCustomFramePrefDefault() | `chrome/browser/ui/browser_view_prefs.cc:34` |
| `browser.show_home_button` | false | `chrome/browser/ui/browser_ui_prefs.cc` |
| `contextual_search.drive_consent_state` | DriveConsentState::kRestricted | `components/contextual_search/contextual_search_service.cc:83` |
| `browser.show_forward_button` | true | `chrome/browser/ui/browser_ui_prefs.cc` |
| `browser.pin_contextual_task_button` | true | `chrome/browser/ui/browser_ui_prefs.cc` |
| `browser.pin_split_tab_button` | false | `chrome/browser/ui/browser_ui_prefs.cc` |
| `browser.split_view_drag_and_drop_enabled` | true | `chrome/browser/ui/browser_ui_prefs.cc` |
| `browser.ctrl_tab_mru` | false | `chrome/browser/prefs/browser_prefs.cc:2373` |
| `extensions.theme.id` | ThemeHelper::kDefaultThemeID | `chrome/browser/themes/theme_service.cc:304` |
| `toolbar.pinned_actions` | computed | `chrome/browser/ui/toolbar/toolbar_pref_names.cc:46` |
| `autogenerated.theme.policy.color` | SK_ColorTRANSPARENT | `chrome/browser/themes/theme_service.cc:307` |
| `extensions.theme.system_theme` | ui::GetDefaultSystemTheme() | `chrome/browser/themes/theme_service.cc:299` |
| `homepage` | empty | `chrome/browser/profiles/profile_impl.cc` |
| `homepage_is_newtabpage` | true | `chrome/browser/ui/browser_ui_prefs.cc` |
| `webkit.webprefs.default_fixed_font_size` | 13 | `chrome/browser/ui/prefs/prefs_tab_helper.cc:549` |
| `webkit.webprefs.default_font_size` | 16 | `chrome/browser/ui/prefs/prefs_tab_helper.cc:548` |
| `webkit.webprefs.minimum_font_size` | 0 | `chrome/browser/ui/prefs/prefs_tab_helper.cc:550` |
| `webkit.webprefs.fonts.fixed.Zyyy` | — | — |
| `webkit.webprefs.fonts.sansserif.Zyyy` | — | — |
| `webkit.webprefs.fonts.math.Zyyy` | — | — |
| `webkit.webprefs.fonts.serif.Zyyy` | — | — |
| `webkit.webprefs.fonts.standard.Zyyy` | — | — |
| `intl.charset_default` | l10n_util::GetStringUTF8(IDS_DEFAULT_ENCODING) | `chrome/browser/ui/prefs/prefs_tab_helper.cc:467` |
| `browser.hovercard.image_previews_enabled` | true | `chrome/browser/ui/browser_ui_prefs.cc:75` |
| `browser.hovercard.memory_usage_enabled` | true | `chrome/browser/ui/browser_ui_prefs.cc:77` |
| `session.restore_on_startup` | TypeToPrefValue(GetDefaultStartupType()) | `chrome/browser/prefs/session_startup_pref.cc` |
| `session.startup_urls` | empty | `chrome/browser/prefs/session_startup_pref.cc:63` |
| `download.default_directory` | default_download_path | `chrome/browser/download/download_prefs.cc:398` |
| `download.prompt_for_download` | false | `chrome/browser/download/download_prefs.cc:377` |
| `gdata.disabled` | — | — |
| `download_bubble.partial_view_enabled` | true | `chrome/browser/download/download_prefs.cc:390` |
| `credentials_enable_service` | true | `components/password_manager/core/browser/password_manager.cc:559` |
| `credentials_enable_autosignin` | true | `components/password_manager/core/browser/password_manager.cc:562` |
| `credentials_enable_automatic_passkey_upgrades` | true | `components/password_manager/core/browser/password_manager.cc:650` |
| `automated_password_change_enabled` | true | `components/password_manager/core/browser/password_manager.cc:585` |
| `password_manager.password_sharing_enabled` | true | `components/password_manager/core/browser/password_manager.cc:628` |
| `profile.password_manager_leak_detection` | true | `components/password_manager/core/browser/password_manager.cc:595` |
| `profile.password_dismiss_compromised_alert` | true | `components/password_manager/core/browser/password_manager.cc:598` |
| `password_manager.biometric_authentication_filling` | false | `components/password_manager/core/browser/password_manager.cc:618` |
| `webkit.webprefs.encrypted_media_enabled` | true | `chrome/browser/ui/prefs/prefs_tab_helper.cc:444` |
| `intl.app_locale` | empty | `chrome/browser/browser_process_impl.cc:1417` |
| `net.network_prediction_options` | NetworkPredictionOptions::kDefault | `chrome/browser/preloading/preloading_prefs.cc:17` |
| `signin.allowed_on_next_startup` | true | `chrome/browser/signin/account_consistency_mode_manager.cc:243` |
| `dns_over_https.mode` | empty | `chrome/browser/net/default_dns_over_https_config_source.cc:41` |
| `dns_over_https.templates` | empty | `chrome/browser/net/default_dns_over_https_config_source.cc:42` |
| `privacy_guide.viewed` | false | `chrome/browser/prefs/browser_prefs.cc:2836` |
| `privacy_sandbox.m1.topics_enabled` | false | `components/privacy_sandbox/privacy_sandbox_prefs.cc:15` |
| `privacy_sandbox.m1.fledge_enabled` | false | `components/privacy_sandbox/privacy_sandbox_prefs.cc:16` |
| `privacy_sandbox.m1.ad_measurement_enabled` | false | `components/privacy_sandbox/privacy_sandbox_prefs.cc:17` |
| `generated.password_leak_detection` | — | — |
| `safebrowsing.enabled` | true | `components/safe_browsing/core/common/safe_browsing_prefs.cc:320` |
| `safebrowsing.enhanced` | false | `components/safe_browsing/core/common/safe_browsing_prefs.cc:324` |
| `safebrowsing.scout_reporting_enabled` | false | `components/safe_browsing/core/common/safe_browsing_prefs.cc:310` |
| `safebrowsing.no_protection_disabled_permanently` | false | `components/safe_browsing/core/common/safe_browsing_prefs.cc:339` |
| `generated.safe_browsing` | — | — |
| `https_only_mode_enabled` | false | `chrome/browser/ui/browser_ui_prefs.cc:227` |
| `generated.https_first_mode_enabled` | — | — |
| `https_first_mode_bundle_toast_queued` | false | `chrome/browser/ui/browser_ui_prefs.cc:233` |
| `safebrowsing.bundle` | SecuritySettingsBundleSetting::STANDARD | `components/safe_browsing/core/common/safe_browsing_prefs.cc:302` |
| `generated.security_settings_bundle` | — | — |
| `profile.cookie_controls_mode` | CookieControlsMode::kIncognitoOnly | `components/content_settings/core/browser/cookie_settings.cc:79` |
| `generated.cookie_default_content_setting` | — | — |
| `generated.third_party_cookie_blocking_setting` | — | — |
| `enable_do_not_track` | false | `chrome/browser/ui/browser_ui_prefs.cc:151` |
| `universal_optout.enabled` | false | `components/universal_optout/prefs.cc:15` |
| `search.suggest_enabled` | true | `chrome/browser/profiles/profile.cc:359` |
| `url_keyed_anonymized_data_collection.enabled` | false | `components/unified_consent/unified_consent_service.cc:189` |
| `price_tracking.email_notifications_enabled` | false | `components/commerce/core/prefs.cc:15` |
| `browser.enable_spellchecking` | true | `chrome/browser/spellchecker/spellcheck_factory.cc` |
| `spellcheck.dictionaries` | empty | `chrome/browser/spellchecker/spellcheck_factory.cc:58` |
| `spellcheck.forced_dictionaries` | empty | `chrome/browser/spellchecker/spellcheck_factory.cc:59` |
| `spellcheck.blocked_dictionaries` | empty | `chrome/browser/spellchecker/spellcheck_factory.cc:61` |
| `spellcheck.use_spelling_service` | false | `chrome/browser/spellchecker/spellcheck_factory.cc:68` |
| `translate.enabled` | true | `chrome/browser/ui/browser_ui_prefs.cc:145` |
| `translate_blocked_languages` | TranslatePrefs::GetDefaultBlockedLanguages() | `components/translate/core/browser/translate_prefs.cc:969` |
| `translate_site_blocklist_with_time` | empty | `components/translate/core/browser/translate_prefs.cc:949` |
| `intl.selected_languages` | empty | `components/language/core/browser/language_prefs.cc:63` |
| `intl.forced_languages` | empty | `components/language/core/browser/language_prefs.cc:67` |
| `intl.accept_languages` | l10n_util::GetStringUTF8(IDS_ACCEPT_LANGUAGES) | `components/language/core/browser/language_prefs.cc:59` |
| `translate_recent_target` | empty | `components/translate/core/browser/translate_prefs.cc:962` |
| `translate_allowlists` | empty | `components/translate/core/browser/translate_prefs.cc:952` |
| `default_search_provider_data.template_url_data` | empty | `components/search_engines/default_search_manager.cc:148` |
| `omnibox.keyword_space_triggering_enabled` | true | `components/omnibox/browser/omnibox_prefs.cc:23` |
| `omnibox_everywhere.enabled` | true | `chrome/browser/ui/omnibox/omnibox_everywhere/omnibox_everywhere_prefs.cc:76` |
| `omnibox_everywhere.hotkey` | empty | `chrome/browser/ui/omnibox/omnibox_everywhere/omnibox_everywhere_prefs.cc:75` |
| `omnibox_everywhere.show_shortcuts` | ShowShortcutsPrefValue::kDisabled | `chrome/browser/ui/omnibox/omnibox_everywhere/omnibox_everywhere_prefs.cc:91` |
| `omnibox_everywhere.background_mode` | false | `chrome/browser/ui/omnibox/omnibox_everywhere/omnibox_everywhere_prefs.cc:77` |
| `omnibox_everywhere.launch_on_startup` | false | `chrome/browser/ui/omnibox/omnibox_everywhere/omnibox_everywhere_prefs.cc:78` |
| `ntp.shortcust_visible` | true | `chrome/browser/prefs/browser_prefs.cc:2582` |
| `generated.notification` | — | — |
| `generated.geolocation` | — | — |
| `generated.javascript_optimizer` | — | — |
| `plugins.always_open_pdf_externally` | false | `chrome/browser/plugins/plugin_prefs_factory.cc:64` |
| `profile.default_content_setting_values.protected_media_identifier` | — | — |
| `profile.content_settings.enable_quiet_permission_ui.notifications` | false | `chrome/browser/permissions/quiet_notification_permission_ui_state.cc:17` |
| `safety_hub.unused_site_permissions_revocation.enabled` | true | `chrome/browser/ui/safety_hub/safety_hub_prefs.cc:37` |
| `compose.proactive_nudge_enabled` | true | `chrome/browser/prefs/browser_prefs.cc:2868` |
| `compose.proactive_nudge_disabled_sites_with_time` | empty | `chrome/browser/prefs/browser_prefs.cc:2869` |
| `browser.clear_data.browsing_history` | true | `components/browsing_data/core/pref_names.cc:27` |
| `browser.clear_data.download_history` | true | `components/browsing_data/core/pref_names.cc:36` |
| `browser.clear_data.cache` | true | `components/browsing_data/core/pref_names.cc:28` |
| `browser.clear_data.cookies` | true | `components/browsing_data/core/pref_names.cc:29` |
| `browser.clear_data.passwords` | false | `components/browsing_data/core/pref_names.cc:30` |
| `browser.clear_data.form_data` | false | `components/browsing_data/core/pref_names.cc:31` |
| `browser.clear_data.site_settings` | false | `components/browsing_data/core/pref_names.cc:32` |
| `browser.clear_data.hosted_apps_data` | false | `components/browsing_data/core/pref_names.cc:37` |
| `browser.clear_data.skills` | false | `components/browsing_data/core/pref_names.cc:38` |
| `browser.clear_data.time_period` | browsing_data::TimePeriod::LAST_15_MINUTES | `components/browsing_data/core/pref_names.cc:19` |
| `settings.a11y.enable_accessibility_image_labels` | false | `chrome/browser/accessibility/accessibility_labels_service.cc:174` |
| `accessibility.captions.text_size` | empty | `chrome/browser/profiles/profile.cc` |
| `accessibility.captions.text_font` | empty | `chrome/browser/profiles/profile.cc` |
| `accessibility.captions.text_color` | empty | `chrome/browser/profiles/profile.cc` |
| `accessibility.captions.text_opacity` | 100 | `chrome/browser/profiles/profile.cc` |
| `accessibility.captions.background_color` | empty | `chrome/browser/profiles/profile.cc` |
| `accessibility.captions.text_shadow` | empty | `chrome/browser/profiles/profile.cc` |
| `accessibility.captions.background_opacity` | 100 | `chrome/browser/profiles/profile.cc` |
| `accessibility.captions.live_caption_enabled` | false | `components/live_caption/live_caption_controller.cc:86` |
| `accessibility.captions.live_caption_language` | speech::kUsEnglishLocale | `components/live_caption/live_caption_controller.cc:98` |
| `accessibility.captions.live_caption_mask_offensive_words` | false | `components/live_caption/live_caption_controller.cc:89` |
| `accessibility.captions.live_translate_enabled` | false | `components/live_caption/live_translate_controller.cc:67` |
| `accessibility.captions.live_translate_target_language` | base::i18n::GetKnownLanguageTag("en") | `components/live_caption/live_translate_controller.cc:69` |
| `settings.a11y.overscroll_history_navigation` | true | `chrome/browser/ui/browser_ui_prefs.cc:83` |
| `settings.toast.alert_level` | 0 | `chrome/browser/prefs/browser_prefs.cc:2325` |
| `settings.a11y.requested_page_colors` | PageColors::kNoPreference | `chrome/browser/accessibility/page_colors_controller.cc:42` |
| `settings.a11y.apply_page_colors_only_on_increased_contrast` | false | `chrome/browser/accessibility/page_colors_controller.cc:44` |
| `settings.a11y.caretbrowsing.enabled` | false | `chrome/browser/ui/browser_ui_prefs.cc:215` |
| `background_mode.enabled` | true | `chrome/browser/background/extensions/background_mode_manager.cc:361` |
| `hardware_acceleration_mode.enabled` | true | `chrome/browser/gpu/gpu_mode_manager.cc:37` |
| `launch_on_login.foreground.enabled` | false | `chrome/browser/prefs/browser_prefs.cc:2269` |
| `feature_notifications_enabled` | true | `chrome/browser/prefs/browser_prefs.cc:2106` |
| `isolation_state.enabled` | chrome::IsIsolationEnabled() | `chrome/browser/browser_process_impl.cc:1409` |
| `import_dialog_autofill_form_data` | true | `chrome/browser/ui/webui/settings/settings_ui.cc:205` |
| `import_dialog_bookmarks` | true | `chrome/browser/ui/webui/settings/settings_ui.cc:206` |
| `import_dialog_history` | true | `chrome/browser/ui/webui/settings/settings_ui.cc:207` |
| `import_dialog_saved_passwords` | true | `chrome/browser/ui/webui/settings/settings_ui.cc:208` |
| `import_dialog_search_engine` | true | `chrome/browser/ui/webui/settings/settings_ui.cc:209` |
| `profile.managed.extensions_may_request_permissions` | false | `extensions/browser/extension_prefs.cc:2330` |
| `settings.a11y.focus_highlight` | false | `chrome/browser/ui/browser_ui_prefs.cc:223` |
| `proxy` | ProxyConfigDictionary::CreateSystem() | `components/proxy_config/pref_proxy_config_tracker_impl.cc:303` |
| `proxy_override_rules` | empty | `components/proxy_config/pref_proxy_override_rules_tracker.cc:69` |
| `feedback_allowed` | true | `chrome/browser/ui/browser_ui_prefs.cc:206` |
| `media_router.media_remoting.enabled` | true | `chrome/browser/media/router/media_router_feature.cc:149` |
| `performance_tuning.high_efficiency_mode.state` | MemorySaverModeState::kDisabled | `components/performance_manager/user_tuning/prefs.cc:36` |
| `performance_tuning.high_efficiency_mode.aggressiveness` | MemorySaverModeAggressiveness::kMedium | `components/performance_manager/user_tuning/prefs.cc:38` |
| `performance_tuning.high_efficiency_mode.time_before_discard_in_minutes` | kDefaultMemorySaverModeTimeBeforeDiscardInMinutes | `components/performance_manager/user_tuning/prefs.cc:33` |
| `performance_tuning.battery_saver_mode.state` | BatterySaverModeState::kEnabledBelowThreshold | `components/performance_manager/user_tuning/prefs.cc:42` |
| `performance_tuning.tab_discarding.exceptions_with_time` | empty | `components/performance_manager/user_tuning/prefs.cc:60` |
| `performance_tuning.tab_discarding.exceptions_managed` | empty | `components/performance_manager/user_tuning/prefs.cc:63` |
| `performance_tuning.discard_ring_treatment.enabled` | true | `components/performance_manager/user_tuning/prefs.cc:46` |
| `performance_tuning.intervention_notification.enabled` | true | `components/performance_manager/user_tuning/prefs.cc:48` |
| `cpu_performance_tier_override` | prefs::kCpuPerformanceTierOverrideNone | `chrome/browser/chrome_content_browser_client.cc:1896` |
| `contextual_tasks.share_open_tabs_every_thread` | false | `chrome/browser/contextual_tasks/contextual_tasks_ui_service_factory.cc:103` |
| `contextual_tasks.site_exclusions` | empty | `chrome/browser/contextual_tasks/contextual_tasks_ui_service_factory.cc:105` |
| `agents.auto_approve_permissions` | false | `chrome/browser/agents/agent_prefs.cc:106` |
| `skills.enabled` | true | `components/skills/public/skills_prefs.cc:15` |
| `optimization_guide.model_execution.compose_enterprise_policy_allowed` | — | — |
| `contextual_cueing.chrome_suggestions_settings` | — | — |
| `contextual_tasks.smart_tab_sharing_settings` | SmartTabSharingSettingsValue::kEnabled | `components/contextual_tasks/public/prefs.cc:32` |
| `glic.pinned_to_tabstrip` | true | `chrome/browser/glic/glic_pref_names.cc:72` |
| `glic.launcher_enabled` | false | `chrome/browser/glic/glic_pref_names.cc:186` |
| `glic.closed_captioning_enabled` | false | `chrome/browser/glic/glic_pref_names.cc:103` |
| `glic.media_understanding_enabled` | true | `chrome/browser/glic/glic_pref_names.cc:106` |
| `glic.geolocation_enabled` | false | `chrome/browser/glic/glic_pref_names.cc:75` |
| `glic.microphone_enabled` | false | `chrome/browser/glic/glic_pref_names.cc:73` |
| `glic.tab_context_enabled` | false | `chrome/browser/glic/glic_pref_names.cc:76` |
| `glic.default_tab_context_enabled` | true | `chrome/browser/glic/glic_pref_names.cc:77` |
| `glic.user_status` | empty | `chrome/browser/glic/glic_pref_names.cc:100` |
| `browser.gemini_settings` | 0 | `chrome/browser/prefs/browser_prefs.cc:2923` |
| `glic.keep_sidepanel_open_on_new_tabs_enabled` | true | `chrome/browser/glic/glic_pref_names.cc:117` |
| `glic.shake_trigger_enabled` | false | `chrome/browser/glic/glic_pref_names.cc:121` |
| `glic.hotkey_global_scope_enabled` | false | `chrome/browser/glic/glic_pref_names.cc:203` |
| `glic.quick_answers_fre_accepted` | false | `chrome/browser/glic/glic_pref_names.cc:128` |
| `browser.voice_typing_hotkey` | "Ctrl+Space" | `chrome/browser/prefs/browser_prefs.cc:2448` |
| `browser.voice_typing_press_and_hold_hotkey` | "Ctrl+Shift+Alt+D" | `chrome/browser/prefs/browser_prefs.cc:2454` |
| `browser.voice_typing_on_device_enabled` | false | `chrome/browser/prefs/browser_prefs.cc:2456` |
