// Package settings is godeep's database: everything godeep keeps between
// boots lives in ONE SQLite file, GODEEPDATA:godeep/godeep.db
// (/mnt/godeepdata/godeep/godeep.db under Omarchy, /Volumes/GODEEPDATA/…
// on macOS). There are no other config files, JSON files or dotfiles:
//
//	what                     namespace           SQL view          Go
//	Wi-Fi networks           wifi.networks       wifi_networks     settings.Of[brcmfmac.Network](s, settings.WiFiNetworks)
//	Bluetooth bonds          bluetooth.bonds     bluetooth_bonds   settings.Of[bluetooth.Bond](s, settings.BluetoothBonds)
//	environment variables    env                 env               s.Env, s.SetEnv, s.UnsetEnv
//	config files             config.files        config_files      s.ReadConfig, s.WriteConfig (godeep.conf, rc)
//	any package's own data   pkg.<import path>   packages          settings.ForPackage[T](s, "godeep/apps/foo")
//	dev build variables      dev.build           dev_build         cmd/godev (godev config, godev vars)
//	dev SSH keys, known_hosts dev.ssh            dev_ssh           cmd/godev (godev keys, godev ssh)
//	Claude CLI OAuth         claude              claude_auth       key oauth (the view has no tokens)
//	Grok / Antigravity / AI  grok, antigravity,  grok_auth,        API keys / OAuth / models / sessions
//	                         ai.sessions,        antigravity_auth, (views redact all tokens and keys)
//	                         ai.config           ai_auth, ai_sessions
//	site blocker lists       focus.block         focus_block       apps/focus (shell: focus)
//	                         focus.allow         focus_allow
//	                         focus.session       focus_session     key current: start and end
//	                         focus.config        focus_config      per-target enforcement (hosts_file, firewall, ...)
//	cached files (blobs)     cache table         cache_usage       s.Cache(ns).Get/Put/Prune
//	gomium's HTTP cache       hash table          hash_usage        s.Hash().Get/Put/Evict (hash.go)
//	desktop style sheets     desktop.styles      desktop_styles    key: style name; value: StyleSheet (.gss text)
//	the desktop's style      desktop.style       desktop_styles    key current: the style name `desktop` uses
//	keybinding profiles      keybind.profiles    keybind_profiles  key: profile name (macos, omarchy, …); apps/keybind
//	active keybind profile   keybind.active      keybind_active    key current: active profile and target scope
//	images (wallpapers, …)   images table        images_usage      s.Images("omarchy-tokyo-night").Get/Put/List
//	fonts (terminal fonts)   fonts table         fonts_usage       s.Fonts("omarchy-tokyo-night").Get/Put/List
//	WASI programs (wazero)   wasm_app table      wasm_apps         s.WasmApp, s.PutWasmApp, s.DeleteWasmApp (apps/wasm runs them)
//	UI documents (pkg/gdl)   ui_* tables         ui_tree           s.UIDoc, s.SaveUIDoc, s.SeedUIDoc (ui.go)
//	target-organized views   -                   settings_by_target, target_settings
//	(all of the above)       -                   namespaces        s.Namespaces
//
// Underneath it is one table of JSON values by namespace and key:
//
//	CREATE TABLE settings (ns TEXT, key TEXT, value TEXT CHECK (json_valid(value)), updated TEXT, PRIMARY KEY (ns, key))
//
// and the views above make each kind readable by name, from godeep's
// shell (`settings sql 'SELECT * FROM wifi_networks'`) or any sqlite3:
//
//	sqlite3 /mnt/godeepdata/godeep/godeep.db 'SELECT addr, name FROM bluetooth_bonds'
//
// A new kind of data gets a namespace (a constant here, or ForPackage)
// and, if people will look at it, a view in a new migration. New code
// never writes its own file to keep state.
//
// Each call opens the database, runs one transaction and closes it, so a
// Store holds no connection between calls and is safe to share. Writers
// take an IMMEDIATE transaction; two Stores on one volume (the Bluetooth
// host and a shell) exclude each other through the volume's SQLite locks
// (pkg/sqlvfs), and a reader never sees half of a write. The schema is
// versioned with PRAGMA user_version and migrated inside the first write
// transaction.
//
// The database is as cross-platform as the Go toolchain, under three rules
// (docs/os/Settings.md "Compatibility"; enforced by compat_test.go):
//
//  1. A newer schema never locks out an older godeep. The schema only
//     grows, so an older build reads and writes the tables it knows and
//     leaves the newer ones alone; user_version is never lowered.
//  2. The core is frozen: the columns and keys of settings, settings_for
//     and cache never change, and a migration only adds (tables, indexes,
//     views, copied rows). It never drops, alters, updates or deletes.
//  3. Values for one platform are tagged with it (settings_for, target.go)
//     and every other platform ignores them, as Go ignores _windows.go on
//     a Mac.
//
// The values are as private as the volume: Wi-Fi passphrases and
// Bluetooth keys are readable by anything that mounts GODEEPDATA.
package settings

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/ncruces/go-sqlite3"

	"godeep/kernel/vfs"
	"godeep/pkg/sqlvfs"
)

// File is the database's path on the volume.
const File = "godeep/godeep.db"

// Namespaces in use. Every one has a view of its own (see migrations).
const (
	WiFiNetworks    = "wifi.networks"    // key: SSID; value: brcmfmac.Network
	BluetoothBonds  = "bluetooth.bonds"  // key: address; value: bluetooth.Bond
	Env             = "env"              // key: variable name; value: a JSON string
	ConfigFiles     = "config.files"     // key: file name (godeep.conf, rc); value: its text as a JSON string
	DevBuild        = "dev.build"        // key: a cmd/godev variable (BOARD, PD_CPUS, …); value: a JSON string
	DevSSH          = "dev.ssh"          // key: host_ed25519, id_ed25519, …, known_hosts; value: the file's text as a JSON string
	DevGit          = "dev.git"          // keys user.name, user.email, token: the shell git's global config and HTTPS token (view omits the token)
	Claude          = "claude"           // key oauth: Claude CLI OAuth (access and refresh tokens). The view omits the tokens.
	Grok            = "grok"             // keys api_key, model, base_url: xAI Grok credentials & config (view omits api_key).
	Antigravity     = "antigravity"      // keys oauth, api_key, model, base_url: Google Antigravity/Gemini auth & config (view omits secrets).
	AISessions      = "ai.sessions"      // key: session ID; value: JSON ai.Session (messages, provider, model, cwd).
	AIConfig        = "ai.config"        // keys default_provider, auto_approve, max_turns.
	FocusBlock      = "focus.block"      // key: host name; value: the same name. Shell: focus block
	FocusAllow      = "focus.allow"      // key: host name that stays reachable while a block is on
	FocusSession    = "focus.session"    // key current: when the block started and when it ends
	FocusConfig     = "focus.config"     // per-target Focus configuration (hosts_file, enforcement, firewall, elevation, dns_flush, firewall_exempt)
	UITarget        = "ui.target"        // key: a field the native UI app reads; value: {"<goos>_<goarch>": "…"} (pkg/uitarget)
	GoShareConfig   = "goshare.config"   // per-target GoShare config (device_name, inbox, auto_trust_tailscale, identity)
	GoShareTrusted  = "goshare.trusted"  // per-target trusted GoShare peers (key: peer ID; value: JSON TrustedPeer)
	TailscaleConfig = "tailscale.config" // per-target Tailscale configuration (hostname, auth_key, control_url, auto)
	ClockConfig     = "clock.config"     // wall-clock display preferences (key: date_format, e.g. "yyyy-MM-dd hh:mm")
	PathsConfig     = "fs.paths"         // standard virtual root paths (Home -> /, Documents -> GODEEPDATA:/Documents)
	DesktopStyles   = "desktop.styles"   // key: style name; value: StyleSheet (a .gss and where it came from)
	DesktopStyle    = "desktop.style"    // key current: the style name the desktop uses when not given -s
	DesktopModes    = "desktop.modes"    // key: mode name (macos, omarchy); value: deskmode.Mode (bar, menus, keys, windows)
	KeybindProfiles = "keybind.profiles" // key: profile name (macos, omarchy, …); value: JSON keybind.Profile
	KeybindActive   = "keybind.active"   // key current: active keybinding profile & scope (apps/keybind)
	pkgPrefix       = "pkg."             // pkg.<import path>: a package's own data (ForPackage)
)

// Package is the namespace of a package's own data: "pkg." + its import
// path, so `SELECT * FROM packages WHERE package = 'godeep/apps/foo'`
// finds it.
func Package(importPath string) string { return pkgPrefix + importPath }

// migrations[i] takes the schema from user_version i to i+1. Append only:
// a shipped migration is never changed (databases on GODEEPDATA already
// ran it). Each can run again safely (IF NOT EXISTS, DROP VIEW first).
var migrations = []string{
	// 1: the table
	`CREATE TABLE IF NOT EXISTS settings (
		ns      TEXT NOT NULL,
		key     TEXT NOT NULL,
		value   TEXT NOT NULL CHECK (json_valid(value)),
		updated TEXT NOT NULL,
		PRIMARY KEY (ns, key)
	) WITHOUT ROWID;`,
	// 2: a view per kind of data, so the file explains itself
	`DROP VIEW IF EXISTS namespaces;
	CREATE VIEW namespaces AS
		SELECT ns, count(*) AS items, max(updated) AS updated FROM settings GROUP BY ns;
	DROP VIEW IF EXISTS wifi_networks;
	CREATE VIEW wifi_networks AS
		SELECT key AS ssid, json_extract(value, '$.passphrase') AS passphrase, updated
		FROM settings WHERE ns = 'wifi.networks';
	DROP VIEW IF EXISTS bluetooth_bonds;
	CREATE VIEW bluetooth_bonds AS
		SELECT key AS addr, json_extract(value, '$.addr_type') AS addr_type,
			json_extract(value, '$.name') AS name, json_extract(value, '$.from') AS source,
			updated, value AS bond
		FROM settings WHERE ns = 'bluetooth.bonds';
	DROP VIEW IF EXISTS env;
	CREATE VIEW env AS
		SELECT key AS name, json_extract(value, '$') AS value, updated
		FROM settings WHERE ns = 'env';
	DROP VIEW IF EXISTS config_files;
	CREATE VIEW config_files AS
		SELECT key AS name, length(json_extract(value, '$')) AS size, updated,
			json_extract(value, '$') AS text
		FROM settings WHERE ns = 'config.files';
	DROP VIEW IF EXISTS packages;
	CREATE VIEW packages AS
		SELECT substr(ns, 5) AS package, key, value, updated
		FROM settings WHERE ns GLOB 'pkg.*';`,
	// 3: the dev tool's variables and keys (cmd/godev), and a cache of blobs:
	// files an app fetched or made and can make again (gomium's HTTP
	// cache), by namespace and key, evicted least recently used first.
	`DROP VIEW IF EXISTS dev_build;
	CREATE VIEW dev_build AS
		SELECT key AS name, json_extract(value, '$') AS value, updated
		FROM settings WHERE ns = 'dev.build';
	DROP VIEW IF EXISTS dev_ssh;
	CREATE VIEW dev_ssh AS
		SELECT key AS name, updated FROM settings WHERE ns = 'dev.ssh';
	CREATE TABLE IF NOT EXISTS cache (
		ns      TEXT NOT NULL,
		key     TEXT NOT NULL,
		value   BLOB NOT NULL,
		meta    TEXT NOT NULL DEFAULT '{}' CHECK (json_valid(meta)),
		size    INTEGER NOT NULL,
		used    INTEGER NOT NULL,
		updated TEXT NOT NULL,
		PRIMARY KEY (ns, key)
	) WITHOUT ROWID;
	CREATE INDEX IF NOT EXISTS cache_lru ON cache (ns, used);
	DROP VIEW IF EXISTS cache_usage;
	CREATE VIEW cache_usage AS
		SELECT ns, count(*) AS entries, sum(size) AS bytes, max(updated) AS updated
		FROM cache GROUP BY ns;`,
	// 4: the Claude CLI's OAuth credential. Tokens stay in the table.
	// claude_auth is safe to select: subscription, tier, and expiry only.
	`DROP VIEW IF EXISTS claude_auth;
	CREATE VIEW claude_auth AS
		SELECT json_extract(value, '$.subscriptionType') AS subscription,
			json_extract(value, '$.rateLimitTier') AS tier,
			json_extract(value, '$.expiresAt') AS expires_at,
			updated
		FROM settings WHERE ns = 'claude' AND key = 'oauth';`,
	// 5: the site blocker's lists and the timer (apps/focus, shell `focus`).
	`DROP VIEW IF EXISTS focus_block;
	CREATE VIEW focus_block AS
		SELECT key AS host, updated FROM settings WHERE ns = 'focus.block';
	DROP VIEW IF EXISTS focus_allow;
	CREATE VIEW focus_allow AS
		SELECT key AS host, updated FROM settings WHERE ns = 'focus.allow';
	DROP VIEW IF EXISTS focus_session;
	CREATE VIEW focus_session AS
		SELECT json_extract(value, '$.start') AS start,
			json_extract(value, '$.end') AS end,
			updated
		FROM settings WHERE ns = 'focus.session' AND key = 'current';`,
	// 6: what each native UI app (windows-app, linux-app, mac-app) is
	// handed: one row per field, one column per target it runs on
	// (pkg/uitarget, docs/os/NativeUIDuplication.md).
	`DROP VIEW IF EXISTS ui_targets;
	CREATE VIEW ui_targets AS
		SELECT key AS field,
			json_extract(value, '$.windows_amd64') AS windows_amd64,
			json_extract(value, '$.windows_arm64') AS windows_arm64,
			json_extract(value, '$.linux_amd64') AS linux_amd64,
			json_extract(value, '$.linux_arm64') AS linux_arm64,
			json_extract(value, '$.darwin_amd64') AS darwin_amd64,
			json_extract(value, '$.darwin_arm64') AS darwin_arm64,
			updated
		FROM settings WHERE ns = 'ui.target';`,
	// 7: values for one platform (target.go): a row per target, GOOS or
	// GOOS/GOARCH, beside the shared settings table; settings_all shows
	// both ('' is every platform). ui.target's rows move here, one per
	// target (the shared rows stay for the build that wrote them). Every
	// view gains a target column.
	`CREATE TABLE IF NOT EXISTS settings_for (
		target  TEXT NOT NULL CHECK (target <> ''),
		ns      TEXT NOT NULL,
		key     TEXT NOT NULL,
		value   TEXT NOT NULL CHECK (json_valid(value)),
		updated TEXT NOT NULL,
		PRIMARY KEY (ns, key, target)
	) WITHOUT ROWID;
	INSERT OR IGNORE INTO settings_for (target, ns, key, value, updated)
		SELECT replace(j.key, '_', '/'), s.ns, s.key, json_quote(j.value), s.updated
		FROM settings s, json_each(s.value) j
		WHERE s.ns = 'ui.target' AND json_type(s.value) = 'object' AND j.type = 'text';
	DROP VIEW IF EXISTS settings_all;
	CREATE VIEW settings_all AS
		SELECT '' AS target, ns, key, value, updated FROM settings
		UNION ALL
		SELECT target, ns, key, value, updated FROM settings_for;
	DROP VIEW IF EXISTS namespaces;
	CREATE VIEW namespaces AS
		SELECT ns, count(*) AS items, max(updated) AS updated,
			group_concat(DISTINCT nullif(target, '')) AS targets
		FROM settings_all GROUP BY ns;
	DROP VIEW IF EXISTS wifi_networks;
	CREATE VIEW wifi_networks AS
		SELECT key AS ssid, json_extract(value, '$.passphrase') AS passphrase, updated, target
		FROM settings_all WHERE ns = 'wifi.networks';
	DROP VIEW IF EXISTS bluetooth_bonds;
	CREATE VIEW bluetooth_bonds AS
		SELECT key AS addr, json_extract(value, '$.addr_type') AS addr_type,
			json_extract(value, '$.name') AS name, json_extract(value, '$.from') AS source,
			updated, value AS bond, target
		FROM settings_all WHERE ns = 'bluetooth.bonds';
	DROP VIEW IF EXISTS env;
	CREATE VIEW env AS
		SELECT key AS name, json_extract(value, '$') AS value, updated, target
		FROM settings_all WHERE ns = 'env';
	DROP VIEW IF EXISTS config_files;
	CREATE VIEW config_files AS
		SELECT key AS name, length(json_extract(value, '$')) AS size, updated,
			json_extract(value, '$') AS text, target
		FROM settings_all WHERE ns = 'config.files';
	DROP VIEW IF EXISTS packages;
	CREATE VIEW packages AS
		SELECT substr(ns, 5) AS package, key, value, updated, target
		FROM settings_all WHERE ns GLOB 'pkg.*';
	DROP VIEW IF EXISTS dev_build;
	CREATE VIEW dev_build AS
		SELECT key AS name, json_extract(value, '$') AS value, updated, target
		FROM settings_all WHERE ns = 'dev.build';
	DROP VIEW IF EXISTS dev_ssh;
	CREATE VIEW dev_ssh AS
		SELECT key AS name, updated, target FROM settings_all WHERE ns = 'dev.ssh';
	DROP VIEW IF EXISTS claude_auth;
	CREATE VIEW claude_auth AS
		SELECT json_extract(value, '$.subscriptionType') AS subscription,
			json_extract(value, '$.rateLimitTier') AS tier,
			json_extract(value, '$.expiresAt') AS expires_at,
			updated, target
		FROM settings_all WHERE ns = 'claude' AND key = 'oauth';
	DROP VIEW IF EXISTS focus_block;
	CREATE VIEW focus_block AS
		SELECT key AS host, updated, target FROM settings_all WHERE ns = 'focus.block';
	DROP VIEW IF EXISTS focus_allow;
	CREATE VIEW focus_allow AS
		SELECT key AS host, updated, target FROM settings_all WHERE ns = 'focus.allow';
	DROP VIEW IF EXISTS focus_session;
	CREATE VIEW focus_session AS
		SELECT json_extract(value, '$.start') AS start,
			json_extract(value, '$.end') AS end,
			updated, target
		FROM settings_all WHERE ns = 'focus.session' AND key = 'current';
	DROP VIEW IF EXISTS ui_targets;
	CREATE VIEW ui_targets AS
		SELECT key AS field,
			max(CASE target WHEN 'windows/amd64' THEN json_extract(value, '$') END) AS windows_amd64,
			max(CASE target WHEN 'windows/arm64' THEN json_extract(value, '$') END) AS windows_arm64,
			max(CASE target WHEN 'linux/amd64' THEN json_extract(value, '$') END) AS linux_amd64,
			max(CASE target WHEN 'linux/arm64' THEN json_extract(value, '$') END) AS linux_arm64,
			max(CASE target WHEN 'darwin/amd64' THEN json_extract(value, '$') END) AS darwin_amd64,
			max(CASE target WHEN 'darwin/arm64' THEN json_extract(value, '$') END) AS darwin_arm64,
			max(updated) AS updated
		FROM settings_for WHERE ns = 'ui.target' GROUP BY key;`,
	// 8: declarative UI documents (pkg/gdl, ui.go): a tree of nodes per
	// document, each node's data source and its event commands; ui_doc
	// says where a document came from (builtin: seeded from the image,
	// user: written by someone) and when. ui_tree is the one to read.
	`CREATE TABLE IF NOT EXISTS ui_doc (
		name    TEXT PRIMARY KEY,
		source  TEXT NOT NULL,
		updated TEXT NOT NULL
	) WITHOUT ROWID;
	CREATE TABLE IF NOT EXISTS ui_node (
		doc    TEXT NOT NULL,
		id     TEXT NOT NULL,
		parent TEXT NOT NULL DEFAULT '',
		ord    INTEGER NOT NULL DEFAULT 0,
		kind   TEXT NOT NULL,
		props  TEXT NOT NULL DEFAULT '{}' CHECK (json_valid(props)),
		PRIMARY KEY (doc, id)
	) WITHOUT ROWID;
	CREATE TABLE IF NOT EXISTS ui_bind (
		doc    TEXT NOT NULL,
		node   TEXT NOT NULL,
		source TEXT NOT NULL,
		PRIMARY KEY (doc, node)
	) WITHOUT ROWID;
	CREATE TABLE IF NOT EXISTS ui_action (
		doc   TEXT NOT NULL,
		node  TEXT NOT NULL,
		event TEXT NOT NULL,
		run   TEXT NOT NULL,
		PRIMARY KEY (doc, node, event)
	) WITHOUT ROWID;
	DROP VIEW IF EXISTS ui_tree;
	CREATE VIEW ui_tree AS
		SELECT n.doc, n.id, n.parent, n.ord, n.kind, n.props, b.source AS bind,
			(SELECT group_concat(a.event || ': ' || a.run, ', ') FROM ui_action a
				WHERE a.doc = n.doc AND a.node = n.id) AS actions
		FROM ui_node n LEFT JOIN ui_bind b ON b.doc = n.doc AND b.node = n.id
		ORDER BY n.doc, n.parent, n.ord;`,
	// 9: make per-OS/arch settings obvious when browsing godeep.db, plus
	// per-target Focus configuration (hosts_file, firewall, elevation, …).
	`DROP VIEW IF EXISTS settings_by_target;
	CREATE VIEW settings_by_target AS
		SELECT CASE
				WHEN target = '' THEN 'all'
				WHEN instr(target, '/') > 0 THEN substr(target, 1, instr(target, '/') - 1)
				ELSE target
			END AS os,
			CASE
				WHEN target = '' OR instr(target, '/') = 0 THEN 'all'
				ELSE substr(target, instr(target, '/') + 1)
			END AS arch,
			CASE
				WHEN target = '' THEN 'shared'
				WHEN instr(target, '/') > 0 THEN 'os/arch'
				ELSE 'os'
			END AS scope,
			target, ns, key, value, updated
		FROM settings_all
		ORDER BY os, arch, ns, key;
	DROP VIEW IF EXISTS target_settings;
	CREATE VIEW target_settings AS
		SELECT ns, key,
			max(CASE target WHEN '' THEN json_extract(value, '$') END) AS shared,
			coalesce(max(CASE target WHEN 'windows/amd64' THEN json_extract(value, '$') END),
				max(CASE target WHEN 'windows' THEN json_extract(value, '$') END)) AS windows_amd64,
			coalesce(max(CASE target WHEN 'windows/arm64' THEN json_extract(value, '$') END),
				max(CASE target WHEN 'windows' THEN json_extract(value, '$') END)) AS windows_arm64,
			coalesce(max(CASE target WHEN 'linux/amd64' THEN json_extract(value, '$') END),
				max(CASE target WHEN 'linux' THEN json_extract(value, '$') END)) AS linux_amd64,
			coalesce(max(CASE target WHEN 'linux/arm64' THEN json_extract(value, '$') END),
				max(CASE target WHEN 'linux' THEN json_extract(value, '$') END)) AS linux_arm64,
			coalesce(max(CASE target WHEN 'darwin/amd64' THEN json_extract(value, '$') END),
				max(CASE target WHEN 'darwin' THEN json_extract(value, '$') END)) AS darwin_amd64,
			coalesce(max(CASE target WHEN 'darwin/arm64' THEN json_extract(value, '$') END),
				max(CASE target WHEN 'darwin' THEN json_extract(value, '$') END)) AS darwin_arm64,
			coalesce(max(CASE target WHEN 'godeep/arm64' THEN json_extract(value, '$') END),
				max(CASE target WHEN 'godeep' THEN json_extract(value, '$') END)) AS godeep_arm64,
			max(updated) AS updated
		FROM settings_all
		WHERE (ns, key) IN (SELECT DISTINCT ns, key FROM settings_for)
		GROUP BY ns, key
		ORDER BY ns, key;
	DROP VIEW IF EXISTS focus_config;
	CREATE VIEW focus_config AS
		SELECT key AS setting,
			coalesce(max(CASE target WHEN 'windows/amd64' THEN json_extract(value, '$') END),
				max(CASE target WHEN 'windows' THEN json_extract(value, '$') END)) AS windows_amd64,
			coalesce(max(CASE target WHEN 'windows/arm64' THEN json_extract(value, '$') END),
				max(CASE target WHEN 'windows' THEN json_extract(value, '$') END)) AS windows_arm64,
			coalesce(max(CASE target WHEN 'linux/amd64' THEN json_extract(value, '$') END),
				max(CASE target WHEN 'linux' THEN json_extract(value, '$') END)) AS linux_amd64,
			coalesce(max(CASE target WHEN 'linux/arm64' THEN json_extract(value, '$') END),
				max(CASE target WHEN 'linux' THEN json_extract(value, '$') END)) AS linux_arm64,
			coalesce(max(CASE target WHEN 'darwin/amd64' THEN json_extract(value, '$') END),
				max(CASE target WHEN 'darwin' THEN json_extract(value, '$') END)) AS darwin_amd64,
			coalesce(max(CASE target WHEN 'darwin/arm64' THEN json_extract(value, '$') END),
				max(CASE target WHEN 'darwin' THEN json_extract(value, '$') END)) AS darwin_arm64,
			coalesce(max(CASE target WHEN 'godeep/arm64' THEN json_extract(value, '$') END),
				max(CASE target WHEN 'godeep' THEN json_extract(value, '$') END)) AS godeep_arm64,
			max(updated) AS updated
		FROM settings_for
		WHERE ns = 'focus.config'
		GROUP BY key
		ORDER BY key;`,
	// 10: add ios/arm64 column to ui_targets, target_settings, and focus_config.
	`DROP VIEW IF EXISTS ui_targets;
	CREATE VIEW ui_targets AS
		SELECT key AS field,
			max(CASE target WHEN 'windows/amd64' THEN json_extract(value, '$') END) AS windows_amd64,
			max(CASE target WHEN 'windows/arm64' THEN json_extract(value, '$') END) AS windows_arm64,
			max(CASE target WHEN 'linux/amd64' THEN json_extract(value, '$') END) AS linux_amd64,
			max(CASE target WHEN 'linux/arm64' THEN json_extract(value, '$') END) AS linux_arm64,
			max(CASE target WHEN 'darwin/amd64' THEN json_extract(value, '$') END) AS darwin_amd64,
			max(CASE target WHEN 'darwin/arm64' THEN json_extract(value, '$') END) AS darwin_arm64,
			max(CASE target WHEN 'ios/arm64' THEN json_extract(value, '$') END) AS ios_arm64,
			max(updated) AS updated
		FROM settings_for WHERE ns = 'ui.target' GROUP BY key;
	DROP VIEW IF EXISTS target_settings;
	CREATE VIEW target_settings AS
		SELECT ns, key,
			max(CASE target WHEN '' THEN json_extract(value, '$') END) AS shared,
			coalesce(max(CASE target WHEN 'windows/amd64' THEN json_extract(value, '$') END),
				max(CASE target WHEN 'windows' THEN json_extract(value, '$') END)) AS windows_amd64,
			coalesce(max(CASE target WHEN 'windows/arm64' THEN json_extract(value, '$') END),
				max(CASE target WHEN 'windows' THEN json_extract(value, '$') END)) AS windows_arm64,
			coalesce(max(CASE target WHEN 'linux/amd64' THEN json_extract(value, '$') END),
				max(CASE target WHEN 'linux' THEN json_extract(value, '$') END)) AS linux_amd64,
			coalesce(max(CASE target WHEN 'linux/arm64' THEN json_extract(value, '$') END),
				max(CASE target WHEN 'linux' THEN json_extract(value, '$') END)) AS linux_arm64,
			coalesce(max(CASE target WHEN 'darwin/amd64' THEN json_extract(value, '$') END),
				max(CASE target WHEN 'darwin' THEN json_extract(value, '$') END)) AS darwin_amd64,
			coalesce(max(CASE target WHEN 'darwin/arm64' THEN json_extract(value, '$') END),
				max(CASE target WHEN 'darwin' THEN json_extract(value, '$') END)) AS darwin_arm64,
			coalesce(max(CASE target WHEN 'ios/arm64' THEN json_extract(value, '$') END),
				max(CASE target WHEN 'ios' THEN json_extract(value, '$') END)) AS ios_arm64,
			coalesce(max(CASE target WHEN 'godeep/arm64' THEN json_extract(value, '$') END),
				max(CASE target WHEN 'godeep' THEN json_extract(value, '$') END)) AS godeep_arm64,
			max(updated) AS updated
		FROM settings_all
		WHERE (ns, key) IN (SELECT DISTINCT ns, key FROM settings_for)
		GROUP BY ns, key
		ORDER BY ns, key;
	DROP VIEW IF EXISTS focus_config;
	CREATE VIEW focus_config AS
		SELECT key AS setting,
			coalesce(max(CASE target WHEN 'windows/amd64' THEN json_extract(value, '$') END),
				max(CASE target WHEN 'windows' THEN json_extract(value, '$') END)) AS windows_amd64,
			coalesce(max(CASE target WHEN 'windows/arm64' THEN json_extract(value, '$') END),
				max(CASE target WHEN 'windows' THEN json_extract(value, '$') END)) AS windows_arm64,
			coalesce(max(CASE target WHEN 'linux/amd64' THEN json_extract(value, '$') END),
				max(CASE target WHEN 'linux' THEN json_extract(value, '$') END)) AS linux_amd64,
			coalesce(max(CASE target WHEN 'linux/arm64' THEN json_extract(value, '$') END),
				max(CASE target WHEN 'linux' THEN json_extract(value, '$') END)) AS linux_arm64,
			coalesce(max(CASE target WHEN 'darwin/amd64' THEN json_extract(value, '$') END),
				max(CASE target WHEN 'darwin' THEN json_extract(value, '$') END)) AS darwin_amd64,
			coalesce(max(CASE target WHEN 'darwin/arm64' THEN json_extract(value, '$') END),
				max(CASE target WHEN 'darwin' THEN json_extract(value, '$') END)) AS darwin_arm64,
			coalesce(max(CASE target WHEN 'ios/arm64' THEN json_extract(value, '$') END),
				max(CASE target WHEN 'ios' THEN json_extract(value, '$') END)) AS ios_arm64,
			coalesce(max(CASE target WHEN 'godeep/arm64' THEN json_extract(value, '$') END),
				max(CASE target WHEN 'godeep' THEN json_extract(value, '$') END)) AS godeep_arm64,
			max(updated) AS updated
		FROM settings_for
		WHERE ns = 'focus.config'
		GROUP BY key
		ORDER BY key;`,
	// 11: GoShare per-target configuration (excluding identity private key)
	// and trusted peer views.
	`DROP VIEW IF EXISTS goshare_config;
	CREATE VIEW goshare_config AS
		SELECT key, json_extract(value, '$') AS value, updated, target
		FROM settings_all
		WHERE ns = 'goshare.config' AND key <> 'identity';
	DROP VIEW IF EXISTS goshare_trusted;
	CREATE VIEW goshare_trusted AS
		SELECT key AS id,
			json_extract(value, '$.name') AS name,
			json_extract(value, '$.pub_key') AS pub_key,
			json_extract(value, '$.tailscale_node') AS tailscale_node,
			json_extract(value, '$.added_at') AS added_at,
			updated, target
		FROM settings_all
		WHERE ns = 'goshare.trusted';`,
	// 12: images kept with the settings (a style's wallpapers, captured
	// from Omarchy by tools/omarchystyle), and a view of the style sheets.
	// Unlike cache, nothing evicts them.
	`CREATE TABLE IF NOT EXISTS images (
		ns      TEXT NOT NULL,
		name    TEXT NOT NULL,
		mime    TEXT NOT NULL,
		width   INTEGER NOT NULL,
		height  INTEGER NOT NULL,
		data    BLOB NOT NULL,
		size    INTEGER NOT NULL,
		meta    TEXT NOT NULL DEFAULT '{}' CHECK (json_valid(meta)),
		updated TEXT NOT NULL,
		PRIMARY KEY (ns, name)
	) WITHOUT ROWID;
	DROP VIEW IF EXISTS images_usage;
	CREATE VIEW images_usage AS
		SELECT ns, count(*) AS images, sum(size) AS bytes, max(updated) AS updated
		FROM images GROUP BY ns;
	DROP VIEW IF EXISTS desktop_styles;
	CREATE VIEW desktop_styles AS
		SELECT key AS name,
			json_extract(value, '$.source') AS source,
			json_extract(value, '$.theme') AS theme,
			json_extract(value, '$.captured') AS captured,
			key = (SELECT json_extract(value, '$') FROM settings WHERE ns = 'desktop.style' AND key = 'current') AS current,
			(SELECT count(*) FROM images WHERE images.ns = settings.key) AS images,
			updated
		FROM settings
		WHERE ns = 'desktop.styles';`,
	// 13: font files kept with the settings (a style's terminal font,
	// captured from Omarchy by tools/omarchystyle).
	`CREATE TABLE IF NOT EXISTS fonts (
		ns      TEXT NOT NULL,
		style   TEXT NOT NULL,
		family  TEXT NOT NULL,
		data    BLOB NOT NULL,
		size    INTEGER NOT NULL,
		meta    TEXT NOT NULL DEFAULT '{}' CHECK (json_valid(meta)),
		updated TEXT NOT NULL,
		PRIMARY KEY (ns, style)
	) WITHOUT ROWID;
	DROP VIEW IF EXISTS fonts_usage;
	CREATE VIEW fonts_usage AS
		SELECT ns, family, group_concat(style, ', ') AS styles, sum(size) AS bytes, max(updated) AS updated
		FROM fonts GROUP BY ns, family;`,
	// 14: Tailscale per-target configuration view (omits auth_key).
	`DROP VIEW IF EXISTS tailscale_config;
	CREATE VIEW tailscale_config AS
		SELECT key, json_extract(value, '$') AS value, updated, target
		FROM settings_all
		WHERE ns = 'tailscale.config' AND key <> 'auth_key';`,
	// 15: Clock configuration view (e.g. date_format).
	`DROP VIEW IF EXISTS clock_config;
	CREATE VIEW clock_config AS
		SELECT key, json_extract(value, '$') AS value, updated, target
		FROM settings_all
		WHERE ns = 'clock.config';`,
	// 16: Standard filesystem paths view (Home, Documents).
	`DROP VIEW IF EXISTS fs_paths;
	CREATE VIEW fs_paths AS
		SELECT key AS name, json_extract(value, '$') AS path, updated, target
		FROM settings_all
		WHERE ns = 'fs.paths' AND key <> 'env_initialized';`,
	// 17: Grok, Antigravity, unified AI auth, and AI session views (all tokens and API keys redacted).
	`DROP VIEW IF EXISTS grok_auth;
	CREATE VIEW grok_auth AS
		SELECT key,
			CASE WHEN key = 'api_key' THEN '[configured]' ELSE json_extract(value, '$') END AS value,
			updated, target
		FROM settings_all
		WHERE ns = 'grok';
	DROP VIEW IF EXISTS antigravity_auth;
	CREATE VIEW antigravity_auth AS
		SELECT key,
			coalesce(json_extract(value, '$.expiresAt'), json_extract(value, '$.expiry_date')) AS expires_at,
			CASE WHEN key IN ('oauth', 'api_key') THEN '[configured]' ELSE json_extract(value, '$') END AS value,
			updated, target
		FROM settings_all
		WHERE ns = 'antigravity';
	DROP VIEW IF EXISTS ai_auth;
	CREATE VIEW ai_auth AS
		SELECT ns AS provider, key,
			CASE
				WHEN key = 'oauth' THEN coalesce(json_extract(value, '$.subscriptionType'), 'oauth')
				WHEN key = 'api_key' THEN '[configured]'
				ELSE json_extract(value, '$')
			END AS summary,
			coalesce(json_extract(value, '$.expiresAt'), json_extract(value, '$.expiry_date')) AS expires_at,
			updated, target
		FROM settings_all
		WHERE ns IN ('claude', 'grok', 'antigravity');
	DROP VIEW IF EXISTS ai_sessions;
	CREATE VIEW ai_sessions AS
		SELECT key AS id,
			json_extract(value, '$.provider') AS provider,
			json_extract(value, '$.model') AS model,
			json_extract(value, '$.title') AS title,
			json_array_length(value, '$.messages') AS messages,
			json_extract(value, '$.cwd') AS cwd,
			updated, target
		FROM settings_all
		WHERE ns = 'ai.sessions';`,
	// dev.git: the shell git's global user.name/user.email and its HTTPS
	// token. The view never shows the token.
	`DROP VIEW IF EXISTS dev_git;
	CREATE VIEW dev_git AS
		SELECT key AS name,
			CASE WHEN key = 'token' THEN '[configured]' ELSE json_extract(value, '$') END AS value,
			updated, target
		FROM settings_all WHERE ns = 'dev.git';`,
	// startup_services: what godeep starts once the boot is done, like a
	// login item (startup.go). after names the service that must finish
	// first; delay_ms waits that long more. Seeded with Wi-Fi, then
	// Tailscale after it: neither is part of the boot.
	`CREATE TABLE IF NOT EXISTS startup_services (
		name     TEXT PRIMARY KEY,
		run      TEXT NOT NULL,
		after    TEXT NOT NULL DEFAULT '',
		delay_ms INTEGER NOT NULL DEFAULT 0 CHECK (delay_ms >= 0),
		enabled  INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
		note     TEXT NOT NULL DEFAULT '',
		updated  TEXT NOT NULL
	) WITHOUT ROWID;
	INSERT OR IGNORE INTO startup_services (name, run, after, delay_ms, enabled, note, updated) VALUES
		('wifi', 'wifi auto', '', 0, 1, 'joins a saved network (wifi_networks)', strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
		('tailscale', 'tailscale auto', 'wifi', 0, 1, 'joins the tailnet with tailscale_config, once Wi-Fi is done', strftime('%Y-%m-%dT%H:%M:%SZ', 'now'));`,
	// documents: the doc app's documents (docs.go). Each one's lines are
	// rows of its own table, named in lines_table (content_doc<id>: pos,
	// text, style, content_table); a line that is a table of two or more
	// columns names a table of its own (content_doc<id>_table<n>: pos,
	// style, c1..cN). Those content tables are made at run time, not here.
	`CREATE TABLE IF NOT EXISTS documents (
		id          INTEGER PRIMARY KEY,
		title       TEXT NOT NULL,
		lines_table TEXT NOT NULL UNIQUE,
		created     TEXT NOT NULL,
		updated     TEXT NOT NULL
	)`,
	// secrets (secrets.go): API keys and tokens by environment variable
	// name; the view never shows a value.
	`CREATE VIEW IF NOT EXISTS secrets AS
		SELECT key AS name,
			json_extract(value, '$.source') AS source,
			updated, target
		FROM settings_all
		WHERE ns = 'secrets'`,
	// document_tables: projection tables for one imported document.
	// config.files keeps the original text. A re-import drops only the
	// tables recorded here for that path.
	`CREATE TABLE IF NOT EXISTS document_tables (
		path       TEXT NOT NULL,
		table_name TEXT NOT NULL,
		PRIMARY KEY (path, table_name)
	) WITHOUT ROWID`,
	// hash (hash.go): a blob cache after Chromium's disk cache, gomium's
	// HTTP cache: rows by a 64-bit hash of the key, the value last so the
	// LRU never reads it. hash_lru makes finding the least recently used
	// entries an index walk (0.17 ms for 256 of 50k entries, 39 ms
	// scanning; Puts 2.5 µs slower). hash_total: the count and bytes,
	// kept by the code that writes rows (migrations make no triggers).
	`CREATE TABLE IF NOT EXISTS hash (
		hash    INTEGER PRIMARY KEY,
		key     TEXT NOT NULL,
		meta    TEXT NOT NULL DEFAULT '{}' CHECK (json_valid(meta)),
		size    INTEGER NOT NULL,
		used    INTEGER NOT NULL,
		updated TEXT NOT NULL,
		value   BLOB NOT NULL
	);
	CREATE INDEX IF NOT EXISTS hash_lru ON hash (used);
	CREATE TABLE IF NOT EXISTS hash_total (
		id      INTEGER PRIMARY KEY CHECK (id = 0),
		entries INTEGER NOT NULL,
		bytes   INTEGER NOT NULL
	);
	INSERT OR IGNORE INTO hash_total (id, entries, bytes) VALUES (0, 0, 0);
	DROP VIEW IF EXISTS hash_usage;
	CREATE VIEW hash_usage AS
		SELECT entries, bytes, (SELECT max(updated) FROM hash) AS updated FROM hash_total;`,
	// grok_auth: redact oauth alongside api_key (matching antigravity_auth).
	`DROP VIEW IF EXISTS grok_auth;
	CREATE VIEW grok_auth AS
		SELECT key,
			CASE WHEN key IN ('oauth', 'api_key') THEN '[configured]' ELSE json_extract(value, '$') END AS value,
			updated, target
		FROM settings_all
		WHERE ns = 'grok';`,
	// keybind_profiles & keybind_active: keybinding profiles and active choice (apps/keybind).
	`DROP VIEW IF EXISTS keybind_profiles;
	CREATE VIEW keybind_profiles AS
		SELECT key AS name,
			json_extract(value, '$.description') AS description,
			coalesce(json_array_length(value, '$.bindings'), 0) AS bindings,
			coalesce(json_array_length(value, '$.unbinds'), 0) AS unbinds,
			updated, target
		FROM settings_all
		WHERE ns = 'keybind.profiles';
	DROP VIEW IF EXISTS keybind_active;
	CREATE VIEW keybind_active AS
		SELECT key,
			json_extract(value, '$.profile') AS profile,
			json_extract(value, '$.target') AS apply_target,
			updated, target
		FROM settings_all
		WHERE ns = 'keybind.active';`,
	// wasm_app: a WASI program wazero runs (apps/wasm). The bytes stay in
	// the table; wasm_apps is the view to read. The example hello is
	// inserted by apps/wasm.Seed, not here, so a migration stays small.
	`CREATE TABLE IF NOT EXISTS wasm_app (
		name    TEXT PRIMARY KEY,
		usage   TEXT NOT NULL DEFAULT '',
		wasm    BLOB NOT NULL,
		updated TEXT NOT NULL
	) WITHOUT ROWID;
	DROP VIEW IF EXISTS wasm_apps;
	CREATE VIEW wasm_apps AS
		SELECT name, usage, length(wasm) AS size, updated FROM wasm_app;`,
	// notifications, trash, screenshots, file_index and desktop_prefs:
	// the desktop's own rows (desktop.go).
	desktopSchema,
	// net_setup: each network's address and name servers (netsetup.go).
	netSetupSchema,
	// desktop_modes: the desktop's modes (apps/deskmode).
	desktopModesSchema,
	// audio_shots: what the microphone heard, as WAV (desktop.go).
	audioShotSchema,
	// web_*: browser state (cookies, localStorage, IDB, bookmarks, downloads, autofill, encrypted web_secrets).
	webSchema,
	// web_history: browser visited URLs and titles (web.go).
	webHistorySchema,
	// web_cookies_partitioned: cookies kept per top-level site (web.go).
	webPartitionedSchema,
	// web_indexeddb, web_indexeddb_records: what pages keep with indexedDB (idb.go).
	webIDBSchema,
	// The browser was GoFar until 2026-12-24: its choices, under its new name
	// too. The old rows stay for the builds before that.
	gomiumSchema,
	// web_files: the private files of sites (webfiles.go).
	webFilesSchema,
	// The browser's modes and their default values (modes.go).
	modesSchema,
	// web_service_workers, web_caches: what sites install and cache (webworkers.go).
	webWorkersSchema,
	// web_cookie_jar: cookies with their priority, last use and source (webcookies.go).
	webJarSchema,
	// browser_settings: the browser's settings in each of its modes (modes.go).
	browserSettingsSchema,
	compareSchema,
	// chromium162_vs_gomium162: one mode beside the other (modes.go).
	besideSchema,
	// browser_areas: what each area of those settings is about (modes.go).
	areasSchema,
	// web_site_settings: what sites were allowed and refused (websites.go).
	webSitesSchema,
	// web_icon_pages: which pages have which icon (web.go).
	iconPagesSchema,
	// web_download_sites: which site led to a download (webdownloads.go).
	webDownloadsSchema,
	// web_site_changed: when sites last changed what they keep (webclear.go).
	webChangedSchema,
	// web_logins, web_logins_never, web_vault_keys: passwords of sites (weblogins.go).
	webLoginsSchema,
	// web_bookmark_nodes: folders and order of bookmarks (webmarks.go).
	webMarksSchema,
	// web_login_notes, web_login_asks: notes to passwords, and which want a click (weblogins.go).
	webLoginNotesSchema,
	// web_passkeys: WebAuthn passkeys encrypted with the OS-protected vault key (webpasskeys.go).
	webPasskeysSchema,
}

// SchemaVersion is the user_version this godeep brings a database up to.
var SchemaVersion = len(migrations)

// Store is the settings database on one volume, as seen from one target.
type Store struct {
	vol    vfs.Volume
	file   string
	target Target
	schema int // the migrations this build knows; 0: all of them

	held  map[string][]Item // namespaces read already (Read)
	areas *webAreas         // nil: each is read anew
}

var writeGen atomic.Uint64

// ChangeToken is a lightweight snapshot of database file metadata and the
// in-process write generation so periodic pollers skip reopening SQLite when
// nothing has changed.
type ChangeToken struct {
	Gen     uint64
	Size    int64
	ModUnix int64
	Exists  bool
}

// ChangeToken returns the current ChangeToken for s without opening SQLite.
func (s *Store) ChangeToken() ChangeToken {
	tok := ChangeToken{Gen: writeGen.Load()}
	if s == nil || s.vol == nil {
		return tok
	}
	if fi, err := fs.Stat(s.vol, s.file); err == nil {
		tok.Exists = true
		tok.Size = fi.Size()
		tok.ModUnix = fi.ModTime().UnixNano()
	}
	return tok
}

// Open is the store on vol (GODEEPDATA), for the platform this program
// runs on. The database is made on the first write.
func Open(vol vfs.Volume) *Store { return &Store{vol: vol, file: File, target: Here(), areas: &webAreas{}} }

// OpenFile is a settings database at another path on vol: a copy carried
// between machines (`wifi export host:wifi.db`, `wifi import USB:wifi.db`).
// It has the same schema and views as godeep.db.
func OpenFile(vol vfs.Volume, file string) *Store {
	return &Store{vol: vol, file: file, target: Here(), areas: &webAreas{}}
}

// As is the same database seen from target t: reads pick t's values, and
// writes in a scoped namespace go to t. A host writing native godeep's
// database uses s.As(Target{"godeep", "arm64"}).
func (s *Store) As(t Target) *Store {
	c := *s
	c.target = t
	return &c
}

// Target is the platform s reads and writes for.
func (s *Store) Target() Target { return s.target }

func (s *Store) known() int {
	if s.schema > 0 {
		return s.schema
	}
	return SchemaVersion
}

// Path is where the database is, for messages: "GODEEPDATA:godeep/godeep.db".
func (s *Store) Path() string { return s.vol.Label() + ":" + s.file }

// Item is one stored value.
type Item struct {
	Key     string
	Value   json.RawMessage
	Updated time.Time
}

var errNoDB = errors.New("settings: no database yet")

// tx runs fn in one transaction on a fresh connection. write: an
// IMMEDIATE transaction, after making the file and migrating its schema.
func (s *Store) tx(ctx context.Context, write bool, fn func(*sqlite3.Conn) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !write {
		if _, err := fs.Stat(s.vol, s.file); err != nil {
			return errNoDB // nothing stored yet
		}
	} else if w, ok := s.vol.(vfs.Writable); ok {
		if d := path.Dir(s.file); d != "." {
			w.Mkdir(d) // exists already: fine
		}
	}
	v, err := sqlvfs.Register(s.vol)
	if err != nil {
		return fmt.Errorf("settings: %w", err)
	}
	defer v.Close()
	uri := v.URI(s.file)
	if !write {
		uri += "&mode=ro"
	}
	db, err := sqlite3.Open(uri)
	if err != nil {
		return fmt.Errorf("settings: %s: %w", s.Path(), err)
	}
	defer db.Close()
	if err := db.BusyTimeout(10 * time.Second); err != nil {
		return err
	}
	db.SetInterrupt(ctx) // kill works mid-query
	begin := "BEGIN"
	if write {
		begin = "BEGIN IMMEDIATE" // the write lock now: no upgrade deadlock
	}
	if err := db.Exec(begin); err != nil {
		return fmt.Errorf("settings: %w", err)
	}
	if write {
		err = migrate(db, s.known())
	}
	if err == nil {
		err = fn(db)
	}
	if err != nil {
		db.Exec("ROLLBACK")
		return err
	}
	if err := db.Exec("COMMIT"); err != nil {
		db.Exec("ROLLBACK")
		return fmt.Errorf("settings: commit: %w", err)
	}
	if write {
		writeGen.Add(1)
	}
	return nil
}

// migrate brings the schema up to known (the migrations this build has),
// inside the caller's write transaction (two godeeps migrating at once:
// the second sees it done). A database already past known came from a
// newer godeep: it holds every table this build knows, because the schema
// only grows (rule 1), so it is used as it is and its version is kept.
func migrate(db *sqlite3.Conn, known int) error {
	v, err := userVersion(db)
	if err != nil {
		return err
	}
	if v >= known {
		return nil
	}
	fill := false
	for ; v < known; v++ {
		if err := db.Exec(migrations[v]); err != nil {
			return fmt.Errorf("settings: schema %d: %w", v+1, err)
		}
		fill = fill || migrations[v] == areasSchema
	}
	if fill { // the settings are there to read before the browser has run
		if err := writeBrowserSettings(db); err != nil {
			return fmt.Errorf("settings: schema %d: %w", v, err)
		}
	}
	return db.Exec(fmt.Sprintf("PRAGMA user_version = %d", known))
}

func userVersion(db *sqlite3.Conn) (int, error) {
	st, _, err := db.Prepare("PRAGMA user_version")
	if err != nil {
		return 0, err
	}
	defer st.Close()
	v := 0
	if st.Step() {
		v = st.ColumnInt(0)
	}
	return v, st.Err()
}

// noTable: a database file without the settings table yet reads as empty.
func noTable(err error) bool { return err != nil && strings.Contains(err.Error(), "no such table") }

// read runs a read transaction; no database (or no table) yet is nothing.
func (s *Store) read(ctx context.Context, fn func(*sqlite3.Conn) error) error {
	err := s.tx(ctx, false, fn)
	if errors.Is(err, errNoDB) || noTable(err) {
		return nil
	}
	return err
}

// Read reads whole namespaces in one go and returns the store with them in
// memory: its Get, Lookup and List answer from there, as of now. Every
// other read opens the database again, which is slow when a window wants
// twenty values. Use it for one look at the choices, and don't write
// through it.
func (s *Store) Read(ctx context.Context, namespaces ...string) (*Store, error) {
	c := *s
	c.held = map[string][]Item{}
	for _, ns := range namespaces {
		c.held[ns] = nil // known to have nothing, if so
	}
	err := s.read(ctx, func(db *sqlite3.Conn) error {
		for _, ns := range namespaces {
			items, err := s.resolve(db, ns, nil)
			if err != nil {
				return err
			}
			c.held[ns] = items
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &c, nil
}

// List returns namespace ns's items, by key: for each key the value for
// s's target (GOOS/GOARCH, then GOOS, then every platform).
func (s *Store) List(ctx context.Context, ns string) ([]Item, error) {
	if items, ok := s.held[ns]; ok {
		return slices.Clone(items), ctx.Err()
	}
	var out []Item
	err := s.read(ctx, func(db *sqlite3.Conn) error {
		var err error
		out, err = s.resolve(db, ns, nil)
		return err
	})
	return out, err
}

// The most specific row per key: r is 2 for GOOS/GOARCH, 1 for GOOS, 0
// for the shared row; SQLite takes the bare columns from max(r)'s row.
const resolveSQL = `SELECT key, value, updated, max(r) FROM (
		SELECT key, value, updated, 0 AS r FROM settings WHERE ns = ?1 %[1]s
		UNION ALL
		SELECT key, value, updated, CASE target WHEN ?2 THEN 2 ELSE 1 END AS r
		FROM settings_for WHERE ns = ?1 AND target IN (?2, ?3) %[1]s
	) GROUP BY key ORDER BY key`

// resolve reads ns (one key if key is set) for s's target. A database
// from before settings_for has only shared rows.
func (s *Store) resolve(db *sqlite3.Conn, ns string, key *string) ([]Item, error) {
	cond := ""
	if key != nil {
		cond = "AND key = ?4"
	}
	st, _, err := db.Prepare(fmt.Sprintf(resolveSQL, cond))
	if err != nil && strings.Contains(err.Error(), "no such table: settings_for") {
		st, _, err = db.Prepare(`SELECT key, value, updated FROM settings WHERE ns = ?1 ` +
			strings.ReplaceAll(cond, "?4", "?2") + ` ORDER BY key`)
		if err != nil {
			return nil, err
		}
		defer st.Close()
		st.BindText(1, ns)
		if key != nil {
			st.BindText(2, *key)
		}
		return scanItems(st)
	}
	if err != nil {
		return nil, err
	}
	defer st.Close()
	st.BindText(1, ns)
	st.BindText(2, s.target.String())
	st.BindText(3, s.target.GOOS)
	if key != nil {
		st.BindText(4, *key)
	}
	return scanItems(st)
}

func scanItems(st *sqlite3.Stmt) ([]Item, error) {
	var out []Item
	for st.Step() {
		out = append(out, scanItem(st))
	}
	return out, st.Err()
}

func scanItem(st *sqlite3.Stmt) Item {
	it := Item{Key: st.ColumnText(0), Value: json.RawMessage(st.ColumnText(1))}
	it.Updated, _ = time.Parse(time.RFC3339, st.ColumnText(2))
	return it
}

// Lookup returns ns/key's item for s's target; false if there is none.
func (s *Store) Lookup(ctx context.Context, ns, key string) (Item, bool, error) {
	if items, ok := s.held[ns]; ok {
		i := slices.IndexFunc(items, func(it Item) bool { return it.Key == key })
		if i < 0 {
			return Item{}, false, ctx.Err()
		}
		return items[i], true, ctx.Err()
	}
	var it Item
	found := false
	err := s.read(ctx, func(db *sqlite3.Conn) error {
		items, err := s.resolve(db, ns, &key)
		if len(items) > 0 {
			it, found = items[0], true
		}
		return err
	})
	return it, found, err
}

// TargetItem is a stored value and the target it is for ("" is every
// platform).
type TargetItem struct {
	Target string
	Item
}

// ListTargets returns every row of ns, for every target, by key then
// target: what sync and the ui_targets view see.
func (s *Store) ListTargets(ctx context.Context, ns string) ([]TargetItem, error) {
	var out []TargetItem
	err := s.read(ctx, func(db *sqlite3.Conn) error {
		q := `SELECT key, value, updated, '' FROM settings WHERE ns = ?1
			UNION ALL SELECT key, value, updated, target FROM settings_for WHERE ns = ?1
			ORDER BY 1, 4`
		st, _, err := db.Prepare(q)
		if err != nil && strings.Contains(err.Error(), "no such table: settings_for") {
			st, _, err = db.Prepare(`SELECT key, value, updated, '' FROM settings WHERE ns = ?1 ORDER BY key`)
		}
		if err != nil {
			return err
		}
		defer st.Close()
		st.BindText(1, ns)
		for st.Step() {
			out = append(out, TargetItem{Target: st.ColumnText(3), Item: scanItem(st)})
		}
		return st.Err()
	})
	return out, err
}

// Get decodes ns/key into v; false if there is none.
func (s *Store) Get(ctx context.Context, ns, key string, v any) (bool, error) {
	it, ok, err := s.Lookup(ctx, ns, key)
	if !ok || err != nil {
		return false, err
	}
	if err := json.Unmarshal(it.Value, v); err != nil {
		return true, fmt.Errorf("settings: %s/%s: %w", ns, key, err)
	}
	return true, nil
}

// Put stores v (as JSON) under ns/key, replacing what was there: for
// every platform, or for s's target in a scoped namespace (ScopeOf).
func (s *Store) Put(ctx context.Context, ns, key string, v any) error {
	return s.putEnc(ctx, s.writeTarget(ns), ns, map[string]any{key: v}, true)
}

// PutFor stores v under ns/key for target t only (t.GOARCH "" is every
// architecture of t.GOOS): the value t reads instead of the shared one.
func (s *Store) PutFor(ctx context.Context, t Target, ns, key string, v any) error {
	if _, err := ParseTarget(t.String()); err != nil {
		return err
	}
	return s.putEnc(ctx, t.String(), ns, map[string]any{key: v}, true)
}

// PutAll stores every item in ns in one transaction, replacing those keys
// and keeping the namespace's others (Replace drops them).
func (s *Store) PutAll(ctx context.Context, ns string, items map[string]any) error {
	return s.putEnc(ctx, s.writeTarget(ns), ns, items, true)
}

// PutDefaults stores the items of ns that aren't there yet, in one
// transaction; keys already present (perhaps edited) keep their values.
func (s *Store) PutDefaults(ctx context.Context, ns string, items map[string]any) error {
	return s.putEnc(ctx, s.writeTarget(ns), ns, items, false)
}

func (s *Store) putEnc(ctx context.Context, target, ns string, items map[string]any, overwrite bool) error {
	enc := make(map[string][]byte, len(items))
	for k, v := range items {
		b, err := json.Marshal(v)
		if err != nil {
			return err
		}
		enc[k] = b
	}
	return s.tx(ctx, true, func(db *sqlite3.Conn) error {
		return put(db, target, ns, enc, overwrite)
	})
}

// Delete removes ns/key (nothing there is not an error): the shared row,
// or in a scoped namespace s's target's row and any shared row left from
// before the namespace was scoped (else it would show through again).
func (s *Store) Delete(ctx context.Context, ns, key string) error {
	t := s.writeTarget(ns)
	return s.tx(ctx, true, func(db *sqlite3.Conn) error {
		if t != "" {
			if err := exec(db, `DELETE FROM settings_for WHERE ns = ? AND key = ? AND target = ?`, ns, key, t); err != nil {
				return err
			}
		}
		return exec(db, `DELETE FROM settings WHERE ns = ? AND key = ?`, ns, key)
	})
}

// DeleteFor removes target t's own value of ns/key; t reads the shared
// value again.
func (s *Store) DeleteFor(ctx context.Context, t Target, ns, key string) error {
	return s.tx(ctx, true, func(db *sqlite3.Conn) error {
		return exec(db, `DELETE FROM settings_for WHERE ns = ? AND key = ? AND target = ?`, ns, key, t.String())
	})
}

// DeleteIf removes ns/key, as Delete does, only while its value for s's
// target is still value (the JSON as Lookup returned it): a compare and
// delete in one transaction.
func (s *Store) DeleteIf(ctx context.Context, ns, key string, value json.RawMessage) error {
	t := s.writeTarget(ns)
	return s.tx(ctx, true, func(db *sqlite3.Conn) error {
		cur, err := s.resolve(db, ns, &key)
		if err != nil || len(cur) == 0 || string(cur[0].Value) != string(value) {
			return err
		}
		if t != "" {
			if err := exec(db, `DELETE FROM settings_for WHERE ns = ? AND key = ? AND target = ?`, ns, key, t); err != nil {
				return err
			}
		}
		return exec(db, `DELETE FROM settings WHERE ns = ? AND key = ?`, ns, key)
	})
}

// Replace makes namespace ns hold exactly items (key -> value) for s's
// target, in one transaction: a reader never sees half of it. Other
// targets' own values are theirs and stay.
func (s *Store) Replace(ctx context.Context, ns string, items map[string]any) error {
	enc := map[string][]byte{}
	for k, v := range items {
		b, err := json.Marshal(v)
		if err != nil {
			return err
		}
		enc[k] = b
	}
	t := s.writeTarget(ns)
	return s.tx(ctx, true, func(db *sqlite3.Conn) error {
		if t != "" {
			if err := exec(db, `DELETE FROM settings_for WHERE ns = ? AND target = ?`, ns, t); err != nil {
				return err
			}
		}
		if err := exec(db, `DELETE FROM settings WHERE ns = ?`, ns); err != nil {
			return err
		}
		return put(db, t, ns, enc, true)
	})
}

func exec(db *sqlite3.Conn, sql string, args ...string) error {
	st, _, err := db.Prepare(sql)
	if err != nil {
		return err
	}
	defer st.Close()
	for i, a := range args {
		st.BindText(i+1, a)
	}
	return st.Exec()
}

// put writes items into ns with one prepared statement; without
// overwrite, keys already there keep their values.
// target "" is the shared settings table, else settings_for.
func put(db *sqlite3.Conn, target, ns string, items map[string][]byte, overwrite bool) error {
	if ns == "" {
		return errors.New("settings: empty namespace")
	}
	verb := "INSERT OR IGNORE"
	if overwrite {
		verb = "INSERT OR REPLACE"
	}
	q := verb + ` INTO settings (ns, key, value, updated) VALUES (?1, ?2, ?3, ?4)`
	if target != "" {
		q = verb + ` INTO settings_for (ns, key, value, updated, target) VALUES (?1, ?2, ?3, ?4, ?5)`
	}
	st, _, err := db.Prepare(q)
	if err != nil {
		return err
	}
	defer st.Close()
	now := time.Now().UTC().Format(time.RFC3339)
	for key, value := range items {
		if key == "" {
			return errors.New("settings: " + ns + ": empty key")
		}
		st.BindText(1, ns)
		st.BindText(2, key)
		st.BindText(3, string(value))
		st.BindText(4, now)
		if target != "" {
			st.BindText(5, target)
		}
		if err := st.Exec(); err != nil {
			return fmt.Errorf("settings: %s/%s: %w", ns, key, err)
		}
		st.Reset()
	}
	return nil
}

// Decode turns a namespace's items into values of type T, in key order.
func Decode[T any](items []Item) ([]T, error) {
	out := make([]T, 0, len(items))
	for _, it := range items {
		var v T
		if err := json.Unmarshal(it.Value, &v); err != nil {
			return nil, fmt.Errorf("settings: %s: %w", it.Key, err)
		}
		out = append(out, v)
	}
	return out, nil
}

// Namespace is one namespace's summary (the namespaces view).
type Namespace struct {
	Name    string
	Items   int
	Updated time.Time
}

// Namespaces lists what the database holds, by namespace.
func (s *Store) Namespaces(ctx context.Context) ([]Namespace, error) {
	var out []Namespace
	err := s.read(ctx, func(db *sqlite3.Conn) error {
		st, _, err := db.Prepare(`SELECT ns, count(*), max(updated) FROM (
			SELECT ns, updated FROM settings UNION ALL SELECT ns, updated FROM settings_for
		) GROUP BY ns ORDER BY ns`)
		if err != nil && strings.Contains(err.Error(), "no such table: settings_for") {
			st, _, err = db.Prepare(`SELECT ns, count(*), max(updated) FROM settings GROUP BY ns ORDER BY ns`)
		}
		if err != nil {
			return err
		}
		defer st.Close()
		for st.Step() {
			n := Namespace{Name: st.ColumnText(0), Items: st.ColumnInt(1)}
			n.Updated, _ = time.Parse(time.RFC3339, st.ColumnText(2))
			out = append(out, n)
		}
		return st.Err()
	})
	return out, err
}

// Result is what Query returns: column names and rows as text (NULL is
// "NULL").
type Result struct {
	Columns []string
	Rows    [][]string
}

// Query runs SQL (one or more statements) against the database: the
// shell's `settings sql`. Without write it is a read-only transaction, so
// a SELECT can't change anything; with write it is an IMMEDIATE one, on
// the migrated schema, all or nothing. The last statement that returns
// columns is the result.
func (s *Store) Query(ctx context.Context, sql string, write bool) (Result, error) {
	var res Result
	run := func(db *sqlite3.Conn) error {
		for rest := strings.TrimSpace(sql); rest != ""; rest = strings.TrimSpace(rest) {
			st, tail, err := db.Prepare(rest)
			if err != nil {
				return fmt.Errorf("settings: %w", err)
			}
			if st == nil { // a comment or a lone ;
				rest = tail
				continue
			}
			var r Result
			for i := range st.ColumnCount() {
				r.Columns = append(r.Columns, st.ColumnName(i))
			}
			for st.Step() {
				row := make([]string, len(r.Columns))
				for i := range row {
					if st.ColumnType(i) == sqlite3.NULL {
						row[i] = "NULL"
					} else {
						row[i] = st.ColumnText(i)
					}
				}
				r.Rows = append(r.Rows, row)
			}
			err = st.Err()
			st.Close()
			if err != nil {
				return fmt.Errorf("settings: %w", err)
			}
			if len(r.Columns) > 0 {
				res = r
			}
			rest = tail
		}
		return nil
	}
	if write {
		return res, s.tx(ctx, true, run)
	}
	err := s.tx(ctx, false, run)
	if errors.Is(err, errNoDB) {
		return res, fmt.Errorf("settings: %s doesn't exist yet (the first write makes it)", s.Path())
	}
	return res, err
}

// Table is one namespace holding values of type T, keyed by string: the
// typed way to keep anything in the database.
//
//	nets := settings.Of[brcmfmac.Network](st, settings.WiFiNetworks)
//	nets.Put(ctx, n.SSID, n)
type Table[T any] struct {
	s  *Store
	ns string
}

// Of is namespace ns of s as values of type T.
func Of[T any](s *Store, ns string) Table[T] { return Table[T]{s, ns} }

// ForPackage is a package's own namespace (Package(importPath)): how any
// package keeps its state, instead of a file of its own.
//
//	prefs := settings.ForPackage[Prefs](st, "godeep/apps/foo")
func ForPackage[T any](s *Store, importPath string) Table[T] {
	return Of[T](s, Package(importPath))
}

// Namespace is the table's namespace.
func (t Table[T]) Namespace() string { return t.ns }

// Get returns key's value; false if there is none.
func (t Table[T]) Get(ctx context.Context, key string) (T, bool, error) {
	var v T
	ok, err := t.s.Get(ctx, t.ns, key, &v)
	return v, ok, err
}

// Put stores v under key.
func (t Table[T]) Put(ctx context.Context, key string, v T) error {
	return t.s.Put(ctx, t.ns, key, v)
}

// Delete removes key.
func (t Table[T]) Delete(ctx context.Context, key string) error {
	return t.s.Delete(ctx, t.ns, key)
}

// All returns every value, in key order.
func (t Table[T]) All(ctx context.Context) ([]T, error) {
	items, err := t.s.List(ctx, t.ns)
	if err != nil {
		return nil, err
	}
	return Decode[T](items)
}

// Map returns every value by key.
func (t Table[T]) Map(ctx context.Context) (map[string]T, error) {
	items, err := t.s.List(ctx, t.ns)
	if err != nil {
		return nil, err
	}
	out := make(map[string]T, len(items))
	for _, it := range items {
		var v T
		if err := json.Unmarshal(it.Value, &v); err != nil {
			return nil, fmt.Errorf("settings: %s/%s: %w", t.ns, it.Key, err)
		}
		out[it.Key] = v
	}
	return out, nil
}

// Replace makes the table hold exactly m, in one transaction.
func (t Table[T]) Replace(ctx context.Context, m map[string]T) error {
	a := make(map[string]any, len(m))
	for k, v := range m {
		a[k] = v
	}
	return t.s.Replace(ctx, t.ns, a)
}

// Env returns the saved environment variables: every shell starts with
// them.
func (s *Store) Env(ctx context.Context) (map[string]string, error) {
	return Of[string](s, Env).Map(ctx)
}

// SetEnv saves an environment variable.
func (s *Store) SetEnv(ctx context.Context, name, value string) error {
	if !ValidEnvName(name) {
		return fmt.Errorf("settings: bad variable name %q", name)
	}
	return s.Put(ctx, Env, name, value)
}

// UnsetEnv forgets a saved environment variable.
func (s *Store) UnsetEnv(ctx context.Context, name string) error {
	return s.Delete(ctx, Env, name)
}

// ValidEnvName: a shell variable name, [A-Za-z_][A-Za-z0-9_]*.
func ValidEnvName(name string) bool {
	for i, c := range name {
		if !(c == '_' || c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || i > 0 && c >= '0' && c <= '9') {
			return false
		}
	}
	return name != ""
}

// ReadConfig returns config file name's text; false if there is none.
func (s *Store) ReadConfig(ctx context.Context, name string) ([]byte, bool, error) {
	text, ok, err := Of[string](s, ConfigFiles).Get(ctx, name)
	return []byte(text), ok, err
}

// WriteConfig stores config file name. Config files are text (UTF-8):
// they are JSON strings in the database, readable in the config_files
// view.
func (s *Store) WriteConfig(ctx context.Context, name string, data []byte) error {
	if name == "" || strings.ContainsAny(name, ":") {
		return fmt.Errorf("settings: bad config file name %q", name)
	}
	if !utf8.Valid(data) {
		return fmt.Errorf("settings: config file %s isn't UTF-8 text", name)
	}
	return s.Put(ctx, ConfigFiles, name, string(data))
}

// RemoveConfig deletes config file name.
func (s *Store) RemoveConfig(ctx context.Context, name string) error {
	return s.Delete(ctx, ConfigFiles, name)
}

// ImportFile moves a file on the store's volume into the database, once:
// decode turns its bytes into namespace ns's items, which are added (with
// overwrite, replacing the same keys; without, only keys the database
// doesn't have yet), then the file is renamed FILE.imported, so the
// database is the only copy that is used. This is how files from before
// the database (bonds.json, networks.json), and files dropped onto
// GODEEPDATA from macOS or Linux (godeep.conf), get in. A missing file is
// nothing to do; on a read-only volume it does nothing and returns false.
func (s *Store) ImportFile(ctx context.Context, file, ns string, overwrite bool, decode func([]byte) (map[string]any, error)) (bool, error) {
	data, err := fs.ReadFile(s.vol, file)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	w, ok := s.vol.(vfs.Writable)
	if !ok || !vfs.IsWritable(s.vol) {
		return false, nil
	}
	m, err := decode(data)
	if err != nil {
		return false, fmt.Errorf("%s: %w", file, err)
	}
	enc := map[string][]byte{}
	for k, v := range m {
		b, err := json.Marshal(v)
		if err != nil {
			return false, err
		}
		enc[k] = b
	}
	if err := s.tx(ctx, true, func(db *sqlite3.Conn) error { return put(db, s.writeTarget(ns), ns, enc, overwrite) }); err != nil {
		return false, err
	}
	w.Remove(file + ".imported") // an older import: the new file wins
	return true, w.Rename(file, file+".imported")
}

// Space is the bytes of the volume that godeep.db is on, and how many of them
// are free.
func (s *Store) Space() (total, free int64, err error) {
	if s != nil {
		if v, ok := s.vol.(interface {
			Space() (total, free int64, err error)
		}); ok {
			return v.Space()
		}
	}
	return 0, 0, errors.ErrUnsupported
}
