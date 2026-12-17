package settings

import (
	"context"
	"io/fs"
	"strconv"
	"strings"
	"sync"
	"testing"

	"godeep/fs/memfs"
)

type net struct {
	SSID string `json:"ssid"`
	Pass string `json:"pass"`
}

func TestPutListReplace(t *testing.T) {
	ctx := context.Background()
	s := Open(memfs.New("GODEEPDATA"))
	if items, err := s.List(ctx, WiFiNetworks); err != nil || len(items) != 0 {
		t.Fatalf("empty store: %v, %v", items, err)
	}
	if err := s.Put(ctx, WiFiNetworks, "home", net{"home", "pw1"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Put(ctx, WiFiNetworks, "cafe", net{"cafe", ""}); err != nil {
		t.Fatal(err)
	}
	if err := s.Put(ctx, WiFiNetworks, "home", net{"home", "pw2"}); err != nil { // replaces
		t.Fatal(err)
	}
	if err := s.Put(ctx, BluetoothBonds, "AA", map[string]string{"x": "y"}); err != nil {
		t.Fatal(err)
	}
	items, err := s.List(ctx, WiFiNetworks)
	if err != nil {
		t.Fatal(err)
	}
	ns, err := Decode[net](items)
	if err != nil || len(ns) != 2 || ns[0].SSID != "cafe" || ns[1].Pass != "pw2" || items[1].Updated.IsZero() {
		t.Fatalf("list: %+v %+v %v", items, ns, err)
	}
	var one net
	if ok, err := s.Get(ctx, WiFiNetworks, "home", &one); !ok || err != nil || one.Pass != "pw2" {
		t.Fatalf("get: %v %v %+v", ok, err, one)
	}
	if err := s.Replace(ctx, WiFiNetworks, map[string]any{"work": net{"work", "pw3"}}); err != nil {
		t.Fatal(err)
	}
	items, _ = s.List(ctx, WiFiNetworks)
	if len(items) != 1 || items[0].Key != "work" {
		t.Fatalf("after replace: %+v", items)
	}
	if b, _ := s.List(ctx, BluetoothBonds); len(b) != 1 {
		t.Fatalf("replace touched another namespace: %+v", b)
	}
	if err := s.Delete(ctx, WiFiNetworks, "work"); err != nil {
		t.Fatal(err)
	}
	if items, _ := s.List(ctx, WiFiNetworks); len(items) != 0 {
		t.Fatalf("after delete: %+v", items)
	}
}

// Two stores on one volume (the Bluetooth host and a shell) writing at
// once: every write lands.
func TestConcurrentStores(t *testing.T) {
	ctx := context.Background()
	vol := memfs.New("GODEEPDATA")
	var wg sync.WaitGroup
	errs := make(chan error, 40)
	for i := 0; i < 2; i++ {
		s := Open(vol)
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				errs <- s.Put(ctx, "test", string(rune('a'+i))+string(rune('a'+j)), j)
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	items, err := Open(vol).List(ctx, "test")
	if err != nil || len(items) != 40 {
		t.Fatalf("%d items, %v; want 40", len(items), err)
	}
}

func TestCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := Open(memfs.New("X")).Put(ctx, "a", "b", 1); err == nil {
		t.Fatal("a cancelled Put ran")
	}
}

// Every kind of data has a view named for it, readable with plain SQL.
func TestViews(t *testing.T) {
	ctx := context.Background()
	s := Open(memfs.New("GODEEPDATA"))
	if err := s.Put(ctx, WiFiNetworks, "home", map[string]string{"ssid": "home", "passphrase": "correct horse"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Put(ctx, BluetoothBonds, "D9:DB:FC:07:93:16", map[string]string{"addr": "D9:DB:FC:07:93:16", "addr_type": "random", "name": "MX Master 3S", "from": "pairing"}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetEnv(ctx, "EDITOR", "micro"); err != nil {
		t.Fatal(err)
	}
	if err := s.WriteConfig(ctx, "godeep.conf", []byte("ntp = time.apple.com\n")); err != nil {
		t.Fatal(err)
	}
	if err := ForPackage[int](s, "godeep/apps/foo").Put(ctx, "count", 7); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ sql, want string }{
		{"SELECT ssid, passphrase FROM wifi_networks", "home correct horse"},
		{"SELECT addr, addr_type, name, source FROM bluetooth_bonds", "D9:DB:FC:07:93:16 random MX Master 3S pairing"},
		{"SELECT name, value FROM env", "EDITOR micro"},
		{"SELECT name, size, text FROM config_files", "godeep.conf 21 ntp = time.apple.com\n"},
		{"SELECT package, key, value FROM packages", "godeep/apps/foo count 7"},
		{"SELECT ns, items FROM namespaces WHERE ns = 'env'", "env 1"},
		{"PRAGMA user_version", strconv.Itoa(SchemaVersion)},
	} {
		res, err := s.Query(ctx, c.sql, false)
		if err != nil {
			t.Fatalf("%s: %v", c.sql, err)
		}
		if len(res.Rows) != 1 || strings.Join(res.Rows[0], " ") != c.want {
			t.Fatalf("%s: %v %q, want %q", c.sql, res.Columns, res.Rows, c.want)
		}
	}
}

func TestTypedTables(t *testing.T) {
	ctx := context.Background()
	s := Open(memfs.New("GODEEPDATA"))
	nets := Of[net](s, WiFiNetworks)
	if _, ok, err := nets.Get(ctx, "home"); ok || err != nil {
		t.Fatalf("empty: %v %v", ok, err)
	}
	if err := nets.Replace(ctx, map[string]net{"home": {"home", "a"}, "cafe": {"cafe", "b"}}); err != nil {
		t.Fatal(err)
	}
	n, ok, err := nets.Get(ctx, "cafe")
	if !ok || err != nil || n.Pass != "b" {
		t.Fatalf("get: %+v %v %v", n, ok, err)
	}
	all, err := nets.All(ctx)
	if err != nil || len(all) != 2 || all[0].SSID != "cafe" {
		t.Fatalf("all: %+v %v", all, err)
	}
	if err := nets.Delete(ctx, "cafe"); err != nil {
		t.Fatal(err)
	}
	m, err := nets.Map(ctx)
	if err != nil || len(m) != 1 || m["home"].Pass != "a" {
		t.Fatalf("map: %+v %v", m, err)
	}
	if ForPackage[int](s, "godeep/x").Namespace() != "pkg.godeep/x" {
		t.Fatal("package namespace")
	}
}

func TestEnvAndConfig(t *testing.T) {
	ctx := context.Background()
	s := Open(memfs.New("GODEEPDATA"))
	if err := s.SetEnv(ctx, "1BAD", "x"); err == nil {
		t.Fatal("a variable name starting with a digit was saved")
	}
	s.SetEnv(ctx, "PATH_X", "a b")
	s.SetEnv(ctx, "LANG", "en_US.UTF-8")
	s.UnsetEnv(ctx, "LANG")
	if m, err := s.Env(ctx); err != nil || len(m) != 1 || m["PATH_X"] != "a b" {
		t.Fatalf("env: %v %v", m, err)
	}
	if err := s.WriteConfig(ctx, "bin", []byte{0xff, 0xfe}); err == nil {
		t.Fatal("non-UTF-8 config file stored")
	}
	rc := []byte("echo hi\nwifi auto\n")
	if err := s.WriteConfig(ctx, "rc", rc); err != nil {
		t.Fatal(err)
	}
	if b, ok, err := s.ReadConfig(ctx, "rc"); !ok || err != nil || string(b) != string(rc) {
		t.Fatalf("rc: %q %v %v", b, ok, err)
	}
	s.RemoveConfig(ctx, "rc")
	if _, ok, _ := s.ReadConfig(ctx, "rc"); ok {
		t.Fatal("removed config file still there")
	}
}

// Query without -w can't change the database; with it, all statements
// commit or none do.
func TestQuery(t *testing.T) {
	ctx := context.Background()
	s := Open(memfs.New("GODEEPDATA"))
	if _, err := s.Query(ctx, "SELECT 1", false); err == nil {
		t.Fatal("read of a database that doesn't exist yet")
	}
	s.SetEnv(ctx, "A", "1")
	if _, err := s.Query(ctx, "DELETE FROM settings", false); err == nil {
		t.Fatal("a read-only query deleted")
	}
	if _, err := s.Query(ctx, "INSERT INTO settings VALUES ('env','B','\"2\"','x'); INSERT INTO settings VALUES ('env','C','not json','x')", true); err == nil {
		t.Fatal("invalid JSON accepted")
	}
	if m, _ := s.Env(ctx); len(m) != 1 {
		t.Fatalf("half a failed write committed: %v", m)
	}
	res, err := s.Query(ctx, "-- comment\nUPDATE settings SET value = '\"9\"' WHERE ns = 'env'; SELECT value FROM env;", true)
	if err != nil || len(res.Rows) != 1 || res.Rows[0][0] != "9" {
		t.Fatalf("write: %+v %v", res, err)
	}
	res, err = s.Query(ctx, "SELECT NULL AS n", false)
	if err != nil || res.Columns[0] != "n" || res.Rows[0][0] != "NULL" {
		t.Fatalf("null: %+v %v", res, err)
	}
}

// A version 1 database (2026-12-04, before the views) is migrated on the
// next write; one from a newer godeep is used as it is.
func TestMigrate(t *testing.T) {
	ctx := context.Background()
	s := Open(memfs.New("GODEEPDATA"))
	if _, err := s.Query(ctx, migrations[0]+`
		INSERT INTO settings VALUES ('env', 'OLD', '"yes"', '2026-12-04T00:00:00Z');
		PRAGMA user_version = 1;`, true); err != nil {
		t.Fatal(err)
	}
	// that write migrated to 1 then put user_version back: the next write
	// migrates again; the row survives and the views exist
	if err := s.SetEnv(ctx, "NEW", "x"); err != nil {
		t.Fatal(err)
	}
	if res, _ := s.Query(ctx, "PRAGMA user_version", false); res.Rows[0][0] != strconv.Itoa(SchemaVersion) {
		t.Fatalf("user_version %v", res.Rows)
	}
	res, err := s.Query(ctx, "SELECT name, value FROM env WHERE name = 'OLD'", false)
	if err != nil || len(res.Rows) != 1 || res.Rows[0][1] != "yes" {
		t.Fatalf("after migration: %+v %v", res, err)
	}
	if _, err := s.Query(ctx, "PRAGMA user_version = 99", true); err != nil {
		t.Fatal(err)
	}
	// A newer godeep's database is still written (compat_test.go has the
	// rest), and its version is kept.
	if err := s.SetEnv(ctx, "NEWER", "x"); err != nil {
		t.Fatalf("couldn't write a newer database: %v", err)
	}
	if m, err := s.Env(ctx); err != nil || m["OLD"] != "yes" || m["NEWER"] != "x" {
		t.Fatalf("newer database: %v %v", m, err)
	}
	if res, _ := s.Query(ctx, "PRAGMA user_version", false); res.Rows[0][0] != "99" {
		t.Fatalf("user_version lowered: %v", res.Rows)
	}
}

// ImportFile: overwrite replaces the same keys (a new godeep.conf), fill
// keeps what the database has (an old bonds.json); the file is renamed
// either way, once.
func TestImportFile(t *testing.T) {
	ctx := context.Background()
	vol := memfs.New("GODEEPDATA")
	s := Open(vol)
	s.Put(ctx, "k", "a", "db")
	vol.WriteFile("f", []byte("x"))
	dec := func(b []byte) (map[string]any, error) { return map[string]any{"a": "file", "b": "file"}, nil }
	if ok, err := s.ImportFile(ctx, "f", "k", false, dec); !ok || err != nil {
		t.Fatal(ok, err)
	}
	m, _ := Of[string](s, "k").Map(ctx)
	if m["a"] != "db" || m["b"] != "file" {
		t.Fatalf("fill: %v", m)
	}
	if _, err := fs.Stat(vol, "f.imported"); err != nil {
		t.Fatal("not renamed")
	}
	if ok, _ := s.ImportFile(ctx, "f", "k", true, dec); ok {
		t.Fatal("imported twice")
	}
	vol.WriteFile("f", []byte("y"))
	if ok, err := s.ImportFile(ctx, "f", "k", true, dec); !ok || err != nil {
		t.Fatal(ok, err)
	}
	if m, _ := Of[string](s, "k").Map(ctx); m["a"] != "file" {
		t.Fatalf("overwrite: %v", m)
	}
}

// PutAll adds and replaces keys in one transaction and keeps the
// namespace's others; OpenFile is a database at a path of its own.
func TestPutAllOpenFile(t *testing.T) {
	ctx := context.Background()
	vol := memfs.New("USB")
	s := OpenFile(vol, "carry/wifi.db")
	if s.Path() != "USB:carry/wifi.db" {
		t.Fatalf("Path = %s", s.Path())
	}
	if err := s.Put(ctx, WiFiNetworks, "old", map[string]string{"ssid": "old"}); err != nil {
		t.Fatal(err)
	}
	if err := s.PutAll(ctx, WiFiNetworks, map[string]any{
		"old": map[string]string{"ssid": "old", "passphrase": "new pass"},
		"b":   map[string]string{"ssid": "b"},
	}); err != nil {
		t.Fatal(err)
	}
	items, err := s.List(ctx, WiFiNetworks)
	if err != nil || len(items) != 2 || items[1].Key != "old" || !strings.Contains(string(items[1].Value), "new pass") {
		t.Fatalf("after PutAll: %+v, %v", items, err)
	}
	if _, err := fs.Stat(vol, File); err == nil {
		t.Fatal("OpenFile wrote godeep/godeep.db too")
	}
	if items, err := Open(vol).List(ctx, WiFiNetworks); err != nil || len(items) != 0 {
		t.Fatalf("godeep.db: %+v, %v", items, err)
	}
	res, err := s.Query(ctx, "SELECT ssid FROM wifi_networks ORDER BY ssid", false)
	if err != nil || len(res.Rows) != 2 {
		t.Fatalf("view in the carried file: %+v, %v", res, err)
	}
}

func TestAIViewsRedactSecrets(t *testing.T) {
	ctx := context.Background()
	s := Open(memfs.New("GODEEPDATA"))
	if err := s.Put(ctx, Claude, "oauth", map[string]any{
		"accessToken":      "sk-ant-oat-secret-1",
		"refreshToken":     "sk-ant-ort-secret-2",
		"expiresAt":        int64(1_800_000_000_000),
		"subscriptionType": "max",
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.Put(ctx, Grok, "api_key", "xai-secret-key-999"); err != nil {
		t.Fatal(err)
	}
	if err := s.Put(ctx, Grok, "model", "grok-4"); err != nil {
		t.Fatal(err)
	}
	if err := s.Put(ctx, Grok, "oauth", map[string]any{
		"key":           "xai-oidc-secret-token",
		"refresh_token": "xai-oidc-refresh-token",
		"expiresAt":     int64(1_800_000_234_000),
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.Put(ctx, Antigravity, "oauth", map[string]any{
		"access_token":  "ya29.secret-google-token",
		"refresh_token": "1//secret-google-refresh",
		"expiry_date":   int64(1_800_000_123_000),
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.Put(ctx, Antigravity, "api_key", "AIzaSecretKey12345"); err != nil {
		t.Fatal(err)
	}
	if err := s.Put(ctx, AISessions, "s1", map[string]any{
		"provider": "grok",
		"model":    "grok-4",
		"title":    "check kernel",
		"cwd":      "/GODEEPDATA",
		"messages": []map[string]string{{"role": "user", "text": "hello"}, {"role": "assistant", "text": "hi"}},
	}); err != nil {
		t.Fatal(err)
	}

	for _, q := range []string{
		"SELECT key, value FROM grok_auth ORDER BY key",
		"SELECT key, expires_at, value FROM antigravity_auth ORDER BY key",
		"SELECT provider, key, summary, expires_at FROM ai_auth ORDER BY provider, key",
	} {
		res, err := s.Query(ctx, q, false)
		if err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		if len(res.Rows) == 0 {
			t.Fatalf("%s: empty", q)
		}
		for _, row := range res.Rows {
			joined := strings.Join(row, " ")
			for _, secret := range []string{
				"sk-ant-oat-secret-1", "sk-ant-ort-secret-2",
				"xai-secret-key-999", "xai-oidc-secret-token", "xai-oidc-refresh-token",
				"ya29.secret-google-token", "1//secret-google-refresh", "AIzaSecretKey12345",
			} {
				if strings.Contains(joined, secret) {
					t.Fatalf("%s leaked secret %q in %q", q, secret, joined)
				}
			}
		}
	}

	res, err := s.Query(ctx, "SELECT id, provider, model, title, messages, cwd FROM ai_sessions", false)
	if err != nil || len(res.Rows) != 1 {
		t.Fatalf("ai_sessions: %+v %v", res, err)
	}
	if got := strings.Join(res.Rows[0], "|"); got != "s1|grok|grok-4|check kernel|2|/GODEEPDATA" {
		t.Fatalf("ai_sessions row = %q", got)
	}
}

// A store after Read answers what the database did, and nothing newer.
func TestRead(t *testing.T) {
	ctx := context.Background()
	s := Open(memfs.New("GODEEPDATA"))
	if r, err := s.Read(ctx, "a"); err != nil {
		t.Fatal(err)
	} else if ok, err := r.Get(ctx, "a", "x", new(int)); ok || err != nil {
		t.Fatalf("without a database: %v %v", ok, err)
	}
	for _, ns := range []string{"a", "b", "c"} {
		if err := s.PutAll(ctx, ns, map[string]any{"x": 1, "y": 2}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.PutFor(ctx, s.target, "a", "y", 3); err != nil { // the value for here wins
		t.Fatal(err)
	}
	r, err := s.Read(ctx, "a", "b", "none")
	if err != nil {
		t.Fatal(err)
	}
	for _, ns := range []string{"a", "b", "none"} {
		want, err1 := s.List(ctx, ns)
		got, err2 := r.List(ctx, ns)
		if err1 != nil || err2 != nil || len(got) != len(want) {
			t.Fatalf("%s: %v, want %v (%v, %v)", ns, got, want, err1, err2)
		}
		for i := range got {
			if got[i].Key != want[i].Key || string(got[i].Value) != string(want[i].Value) {
				t.Errorf("%s: %v, want %v", ns, got[i], want[i])
			}
		}
	}
	var v int
	if ok, err := r.Get(ctx, "a", "y", &v); !ok || err != nil || v != 3 {
		t.Errorf("a/y = %d %v %v", v, ok, err)
	}
	if err := s.PutAll(ctx, "a", map[string]any{"z": 9}); err != nil {
		t.Fatal(err)
	}
	if ok, _ := r.Get(ctx, "a", "z", &v); ok {
		t.Error("it sees a later write")
	}
	if ok, err := r.Get(ctx, "c", "x", &v); !ok || err != nil || v != 1 { // not read before: from the database
		t.Errorf("c/x = %d %v %v", v, ok, err)
	}
	dead, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := r.List(dead, "a"); err == nil {
		t.Error("no error after cancel")
	}
}
