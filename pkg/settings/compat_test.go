package settings

// The compatibility rules (settings.go package doc, docs/os/Settings.md):
// godeep.db is as cross-platform as the Go toolchain. These are host
// tests on the real SQLite through pkg/sqlvfs, run -race -count=50 like
// the rest of the package.

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"godeep/fs/memfs"
)

// Rule 2: a migration only adds. Every statement of every migration is
// one of these; nothing drops a table, alters one, or changes a row.
func TestMigrationsOnlyAdd(t *testing.T) {
	allowed := regexp.MustCompile(`^(CREATE TABLE IF NOT EXISTS|CREATE INDEX IF NOT EXISTS|DROP VIEW IF EXISTS|CREATE VIEW|INSERT OR IGNORE INTO)\s`)
	comment := regexp.MustCompile(`(?m)--.*$`)
	for i, m := range migrations {
		for _, stmt := range strings.Split(comment.ReplaceAllString(m, ""), ";") {
			stmt = strings.Join(strings.Fields(stmt), " ")
			if stmt == "" {
				continue
			}
			if !allowed.MatchString(stmt) {
				t.Errorf("migration %d: %q isn't additive (rule 2: add tables, indexes, views or copied rows only)", i+1, firstWords(stmt))
			}
		}
	}
}

func firstWords(s string) string {
	if len(s) > 60 {
		return s[:60] + "…"
	}
	return s
}

// Rule 2: the core tables' columns and keys, frozen. Older godeeps read
// and write these by name; a change here would break them. A new column
// or table is a new table, in a new migration.
var frozen = map[string]string{
	"settings":     "ns TEXT notnull pk1|key TEXT notnull pk2|value TEXT notnull|updated TEXT notnull",
	"settings_for": "target TEXT notnull pk3|ns TEXT notnull pk1|key TEXT notnull pk2|value TEXT notnull|updated TEXT notnull",
	"cache":        "ns TEXT notnull pk1|key TEXT notnull pk2|value BLOB notnull|meta TEXT notnull|size INTEGER notnull|used INTEGER notnull|updated TEXT notnull",
}

func TestCoreIsFrozen(t *testing.T) {
	ctx := context.Background()
	s := Open(memfs.New("GODEEPDATA"))
	if err := s.Put(ctx, "x", "y", 1); err != nil {
		t.Fatal(err)
	}
	for table, want := range frozen {
		res, err := s.Query(ctx, "SELECT name, type, \"notnull\", pk FROM pragma_table_info('"+table+"') ORDER BY cid", false)
		if err != nil {
			t.Fatal(err)
		}
		var cols []string
		for _, r := range res.Rows {
			c := r[0] + " " + r[1]
			if r[2] == "1" {
				c += " notnull"
			}
			if r[3] != "0" {
				c += " pk" + r[3]
			}
			cols = append(cols, c)
		}
		if got := strings.Join(cols, "|"); got != want {
			t.Errorf("%s changed (rule 2: the core is frozen):\n got %s\nwant %s", table, got, want)
		}
	}
}

// Rule 1: a database a newer godeep wrote, with tables, views, namespaces,
// targets and fields this build has never heard of, works fully here, and
// keeps everything this build doesn't understand.
func TestNewerDatabaseWorks(t *testing.T) {
	ctx := context.Background()
	vol := memfs.New("GODEEPDATA")
	s := Open(vol)
	if err := s.Put(ctx, WiFiNetworks, "home", net{SSID: "home", Pass: "old"}); err != nil {
		t.Fatal(err)
	}
	future := SchemaVersion + 5
	if _, err := s.Query(ctx, fmt.Sprintf(`
		CREATE TABLE future_things (id INTEGER PRIMARY KEY, blob BLOB);
		INSERT INTO future_things VALUES (1, x'00ff');
		CREATE VIEW future_view AS SELECT id FROM future_things;
		INSERT INTO settings VALUES ('future.ns', 'k', '{"anything": [1, 2]}', '2031-01-01T00:00:00Z');
		INSERT INTO settings VALUES ('wifi.networks', 'cafe', '{"ssid": "cafe", "pass": "p", "band": "6GHz", "wpa4": {"x": 1}}', '2031-01-01T00:00:00Z');
		INSERT INTO settings_for VALUES ('plan9/amd64', 'env', 'PATH', '"/bin"', '2031-01-01T00:00:00Z');
		INSERT INTO settings_for VALUES ('godeep/riscv64', 'env', 'PATH', '"/rv"', '2031-01-01T00:00:00Z');
		INSERT INTO settings_for VALUES ('futureos', 'focus.session', 'current', '{"start": "x", "end": "y", "v": 9}', '2031-01-01T00:00:00Z');
		PRAGMA user_version = %d;`, future), true); err != nil {
		t.Fatal(err)
	}

	here := Target{"darwin", "arm64"}
	for _, st := range []*Store{s, s.As(here), s.As(Target{"godeep", "arm64"})} {
		// every write path
		if err := st.SetEnv(ctx, "EDITOR", "vi"); err != nil {
			t.Fatalf("%s: SetEnv on a newer database: %v", st.Target(), err)
		}
		if err := st.WriteConfig(ctx, "rc", []byte("echo hi\n")); err != nil {
			t.Fatal(err)
		}
		if err := Of[net](st, WiFiNetworks).Put(ctx, "home", net{SSID: "home", Pass: "new"}); err != nil {
			t.Fatal(err)
		}
		if err := st.Put(ctx, FocusSession, "current", map[string]string{"end": st.Target().String()}); err != nil {
			t.Fatal(err)
		}
		if err := st.PutDefaults(ctx, UITarget, map[string]any{"pages": "hub"}); err != nil {
			t.Fatal(err)
		}
		if err := st.Cache("http").Put(ctx, "u", []byte("body"), nil); err != nil {
			t.Fatal(err)
		}
		if _, err := st.Cache("http").Prune(ctx, 1<<20); err != nil {
			t.Fatal(err)
		}
		// every read path, unknown fields and targets ignored
		nets, err := Of[net](st, WiFiNetworks).Map(ctx)
		if err != nil || nets["cafe"].Pass != "p" || nets["home"].Pass != "new" {
			t.Fatalf("%s: wifi with unknown fields: %v %v", st.Target(), nets, err)
		}
		env, err := st.Env(ctx)
		if err != nil || env["PATH"] != "" || env["EDITOR"] != "vi" {
			t.Fatalf("%s: env picked another platform's PATH: %v %v", st.Target(), env, err)
		}
		var sess map[string]string
		if ok, err := st.Get(ctx, FocusSession, "current", &sess); !ok || err != nil || sess["end"] != st.Target().String() {
			t.Fatalf("%s: session %v %v %v", st.Target(), sess, ok, err)
		}
		if ns, err := st.Namespaces(ctx); err != nil || len(ns) == 0 {
			t.Fatalf("namespaces: %v %v", ns, err)
		}
		if _, err := st.Query(ctx, "SELECT * FROM namespaces; SELECT * FROM future_view", false); err != nil {
			t.Fatal(err)
		}
	}
	// nothing of the newer godeep's was lost or downgraded
	res, err := s.Query(ctx, `SELECT (SELECT count(*) FROM future_things), (SELECT value FROM settings WHERE ns = 'future.ns'),
		(SELECT count(*) FROM settings_for WHERE target IN ('plan9/amd64', 'godeep/riscv64', 'futureos')),
		(SELECT json_extract(value, '$.band') FROM settings WHERE key = 'cafe')`, false)
	if err != nil || len(res.Rows) != 1 || strings.Join(res.Rows[0], "|") != `1|{"anything": [1, 2]}|3|6GHz` {
		t.Fatalf("the newer godeep's data changed: %v %v", res.Rows, err)
	}
	if v, _ := s.Query(ctx, "PRAGMA user_version", false); v.Rows[0][0] != strconv.Itoa(future) {
		t.Fatalf("user_version lowered to %v (rule 1)", v.Rows)
	}
}

// Rule 1, from the other side: a database at every older schema is
// upgraded by this build, and a build of every older schema (emulated:
// this code, migrating only that far) keeps working on the upgraded file.
// Older builds' own code isn't run here; what they rely on, the frozen
// core, is TestCoreIsFrozen.
func TestEveryOlderSchema(t *testing.T) {
	ctx := context.Background()
	for k := 1; k <= SchemaVersion; k++ {
		vol := memfs.New("GODEEPDATA")
		older := Open(vol)
		older.schema = k
		if err := older.SetEnv(ctx, "FROM", strconv.Itoa(k)); err != nil {
			t.Fatalf("schema %d: %v", k, err)
		}
		if err := Of[net](older, WiFiNetworks).Put(ctx, "n", net{SSID: "n", Pass: strconv.Itoa(k)}); err != nil {
			t.Fatal(err)
		}
		// this build upgrades it and sees the older data
		now := Open(vol)
		if err := now.SetEnv(ctx, "NOW", "1"); err != nil {
			t.Fatalf("upgrading schema %d: %v", k, err)
		}
		env, err := now.Env(ctx)
		if err != nil || env["FROM"] != strconv.Itoa(k) {
			t.Fatalf("schema %d data after upgrade: %v %v", k, env, err)
		}
		if err := now.Put(ctx, FocusSession, "current", map[string]string{"end": "x"}); err != nil {
			t.Fatal(err)
		}
		// and the older build still reads and writes the upgraded file
		if err := older.SetEnv(ctx, "AGAIN", "2"); err != nil {
			t.Fatalf("schema %d build on a schema %d file: %v", k, SchemaVersion, err)
		}
		if m, err := Of[net](older, WiFiNetworks).Map(ctx); err != nil || m["n"].Pass != strconv.Itoa(k) {
			t.Fatalf("schema %d build reading back: %v %v", k, m, err)
		}
		if env, _ := now.Env(ctx); env["AGAIN"] != "2" {
			t.Fatalf("this build didn't see the older build's write: %v", env)
		}
	}
}

// Rule 3: each platform reads its own value, most specific first, and
// never another platform's; scoped namespaces keep a value per target.
func TestEveryTarget(t *testing.T) {
	ctx := context.Background()
	s := Open(memfs.New("GODEEPDATA"))
	if err := s.SetEnv(ctx, "PATH", "/usr/bin"); err != nil {
		t.Fatal(err)
	}
	if err := s.PutFor(ctx, Target{GOOS: "darwin"}, Env, "PATH", "/opt/homebrew/bin"); err != nil {
		t.Fatal(err)
	}
	if err := s.PutFor(ctx, Target{"darwin", "amd64"}, Env, "PATH", "/usr/local/bin"); err != nil {
		t.Fatal(err)
	}
	if err := s.PutFor(ctx, Target{"godeep", "arm64"}, Env, "PATH", "/bin"); err != nil {
		t.Fatal(err)
	}
	if err := s.PutFor(ctx, Target{"bad target", ""}, Env, "PATH", "x"); err == nil {
		t.Fatal("stored a bad target")
	}
	want := map[string]string{
		"darwin/arm64": "/opt/homebrew/bin", "darwin/amd64": "/usr/local/bin", "godeep/arm64": "/bin",
		"linux/arm64": "/usr/bin", "windows/amd64": "/usr/bin", "plan9/386": "/usr/bin", "godeep/riscv64": "/usr/bin",
	}
	for tgt, w := range want {
		tt, err := ParseTarget(tgt)
		if err != nil {
			t.Fatal(err)
		}
		env, err := s.As(tt).Env(ctx)
		if err != nil || env["PATH"] != w {
			t.Errorf("%s reads PATH %q, want %q (%v)", tgt, env["PATH"], w, err)
		}
	}
	// a scoped namespace: one timer per target, removing one leaves the rest
	targets := []Target{{"darwin", "arm64"}, {"linux", "arm64"}, {"godeep", "arm64"}, {"windows", "amd64"}}
	for _, tt := range targets {
		if err := s.As(tt).Put(ctx, FocusSession, "current", tt.String()); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.As(targets[0]).Delete(ctx, FocusSession, "current"); err != nil {
		t.Fatal(err)
	}
	for i, tt := range targets {
		var v string
		ok, _ := s.As(tt).Get(ctx, FocusSession, "current", &v)
		if i == 0 && ok || i > 0 && v != tt.String() {
			t.Errorf("%s: session %q %v after darwin/arm64 deleted its own", tt, v, ok)
		}
	}
	// dev.build is per GOOS: both Mac architectures share it
	if err := s.As(Target{"darwin", "arm64"}).Put(ctx, DevBuild, "PD_CPUS", "8"); err != nil {
		t.Fatal(err)
	}
	var cpus string
	if ok, _ := s.As(Target{"darwin", "amd64"}).Get(ctx, DevBuild, "PD_CPUS", &cpus); !ok || cpus != "8" {
		t.Errorf("dev.build per GOOS: %q %v", cpus, ok)
	}
	if ok, _ := s.As(Target{"linux", "arm64"}).Get(ctx, DevBuild, "PD_CPUS", &cpus); ok {
		t.Error("linux sees the Mac's PD_CPUS")
	}
	// ListTargets shows every target's row
	all, err := s.ListTargets(ctx, Env)
	if err != nil || len(all) != 4 {
		t.Fatalf("list targets: %v %v", all, err)
	}
	// DeleteFor brings back the shared value
	if err := s.DeleteFor(ctx, Target{GOOS: "darwin"}, Env, "PATH"); err != nil {
		t.Fatal(err)
	}
	if env, _ := s.As(Target{"darwin", "arm64"}).Env(ctx); env["PATH"] != "/usr/bin" {
		t.Errorf("after DeleteFor: %q", env["PATH"])
	}
}

// A namespace that becomes scoped keeps its shared rows from before as
// the fallback, and a Delete from any target removes them (else a stopped
// focus timer would show through again).
func TestScopedLegacyRows(t *testing.T) {
	ctx := context.Background()
	s := Open(memfs.New("GODEEPDATA"))
	if _, err := s.Query(ctx, `INSERT INTO settings VALUES ('focus.session', 'current', '{"end":"legacy"}', '2026-12-07T00:00:00Z')`, true); err != nil {
		t.Fatal(err)
	}
	var v map[string]string
	if ok, _ := s.Get(ctx, FocusSession, "current", &v); !ok || v["end"] != "legacy" {
		t.Fatalf("legacy shared row not read: %v", v)
	}
	it, _, _ := s.Lookup(ctx, FocusSession, "current")
	if err := s.DeleteIf(ctx, FocusSession, "current", json.RawMessage(`{"end":"other"}`)); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := s.Lookup(ctx, FocusSession, "current"); !ok {
		t.Fatal("DeleteIf removed a different value")
	}
	if err := s.DeleteIf(ctx, FocusSession, "current", it.Value); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := s.Lookup(ctx, FocusSession, "current"); ok {
		t.Fatal("legacy row shows through after delete")
	}
}

// Migration 7 moves ui.target's per-target JSON into settings_for, and
// the ui_targets view reads it there.
func TestUITargetMoves(t *testing.T) {
	ctx := context.Background()
	vol := memfs.New("GODEEPDATA")
	six := Open(vol)
	six.schema = 6
	// as the schema 6 build stored it: one shared row of per-target JSON
	if _, err := six.Query(ctx, `INSERT INTO settings VALUES ('ui.target', 'pages', '{"darwin_arm64": "hub,sql", "linux_arm64": "hub"}', '2026-12-07T00:00:00Z')`, true); err != nil {
		t.Fatal(err)
	}
	now := Open(vol)
	if err := now.SetEnv(ctx, "X", "1"); err != nil { // the write that migrates
		t.Fatal(err)
	}
	var v string
	if ok, err := now.As(Target{"darwin", "arm64"}).Get(ctx, UITarget, "pages", &v); !ok || err != nil || v != "hub,sql" {
		t.Fatalf("darwin/arm64 pages: %q %v %v", v, ok, err)
	}
	res, err := now.Query(ctx, "SELECT field, darwin_arm64, linux_arm64, windows_amd64 FROM ui_targets", false)
	if err != nil || len(res.Rows) != 1 || strings.Join(res.Rows[0], "|") != "pages|hub,sql|hub|NULL" {
		t.Fatalf("ui_targets: %v %v", res.Rows, err)
	}
}

func TestParseTarget(t *testing.T) {
	for in, want := range map[string]string{"darwin/arm64": "darwin/arm64", "darwin_arm64": "darwin/arm64", "Darwin": "darwin", "godeep/arm64": "godeep/arm64"} {
		if got, err := ParseTarget(in); err != nil || got.String() != want {
			t.Errorf("ParseTarget(%q) = %v %v", in, got, err)
		}
	}
	for _, bad := range []string{"", "/arm64", "darwin/", "dar win", "a/b/c", "darwin/arm64'--"} {
		if _, err := ParseTarget(bad); err == nil {
			t.Errorf("ParseTarget(%q) accepted", bad)
		}
	}
}

func TestTargetViews(t *testing.T) {
	ctx := context.Background()
	s := Open(memfs.New("GODEEPDATA"))
	if err := s.SetEnv(ctx, "LANG", "C.UTF-8"); err != nil {
		t.Fatal(err)
	}
	if err := s.As(Target{"darwin", "arm64"}).Put(ctx, DevBuild, "PD_CPUS", "8"); err != nil {
		t.Fatal(err)
	}
	if err := s.As(Target{"windows", "amd64"}).Put(ctx, FocusConfig, "hosts_file", `C:\Windows\System32\drivers\etc\hosts`); err != nil {
		t.Fatal(err)
	}
	if err := s.As(Target{"godeep", "arm64"}).Put(ctx, FocusConfig, "hosts_file", ""); err != nil {
		t.Fatal(err)
	}
	if err := s.As(Target{"godeep", "arm64"}).Put(ctx, FocusConfig, "enforcement", "netstack"); err != nil {
		t.Fatal(err)
	}

	// settings_by_target splits shared, OS-level, and OS/arch rows clearly.
	res, err := s.Query(ctx, `SELECT os, arch, scope, ns, key FROM settings_by_target ORDER BY scope, os, arch, ns, key`, false)
	if err != nil {
		t.Fatal(err)
	}
	var gotByTarget []string
	for _, r := range res.Rows {
		gotByTarget = append(gotByTarget, strings.Join(r, "|"))
	}
	wantByTarget := []string{
		"darwin|all|os|dev.build|PD_CPUS",
		"godeep|arm64|os/arch|focus.config|enforcement",
		"godeep|arm64|os/arch|focus.config|hosts_file",
		"windows|amd64|os/arch|focus.config|hosts_file",
		"all|all|shared|env|LANG",
	}
	if strings.Join(gotByTarget, "\n") != strings.Join(wantByTarget, "\n") {
		t.Fatalf("settings_by_target mismatch:\ngot:\n%s\nwant:\n%s", strings.Join(gotByTarget, "\n"), strings.Join(wantByTarget, "\n"))
	}

	// target_settings pivots per-OS and per-OS/arch settings into columns.
	res, err = s.Query(ctx, `SELECT ns, key, darwin_amd64, darwin_arm64, windows_amd64, godeep_arm64 FROM target_settings ORDER BY ns, key`, false)
	if err != nil {
		t.Fatal(err)
	}
	var gotMatrix []string
	for _, r := range res.Rows {
		gotMatrix = append(gotMatrix, strings.Join(r, "|"))
	}
	wantMatrix := []string{
		"dev.build|PD_CPUS|8|8|NULL|NULL",
		"focus.config|enforcement|NULL|NULL|NULL|netstack",
		`focus.config|hosts_file|NULL|NULL|C:\Windows\System32\drivers\etc\hosts|`,
	}
	if strings.Join(gotMatrix, "\n") != strings.Join(wantMatrix, "\n") {
		t.Fatalf("target_settings mismatch:\ngot:\n%s\nwant:\n%s", strings.Join(gotMatrix, "\n"), strings.Join(wantMatrix, "\n"))
	}

	// focus_config pivots focus.config keys side-by-side by target.
	res, err = s.Query(ctx, `SELECT setting, windows_amd64, godeep_arm64 FROM focus_config ORDER BY setting`, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Rows) != 2 || strings.Join(res.Rows[0], "|") != "enforcement|NULL|netstack" || strings.Join(res.Rows[1], "|") != `hosts_file|C:\Windows\System32\drivers\etc\hosts|` {
		t.Fatalf("focus_config mismatch: %v", res.Rows)
	}
}
