package settings

import (
	"fmt"
	"strings"
	"testing"

	"github.com/ncruces/go-sqlite3"

	"godeep/fs/memfs"
	"godeep/pkg/web/mode"
)

// browser_settings has every setting of every mode once the database is there,
// and what it says is what the browser gets.
func TestBrowserSettings(t *testing.T) {
	ctx := t.Context()
	st := Open(memfs.New("GODEEPDATA"))
	sql := func(q string) {
		t.Helper()
		if err := st.tx(ctx, true, func(db *sqlite3.Conn) error { return db.Exec(q) }); err != nil {
			t.Fatal(err)
		}
	}
	ask := func(q string) (rows [][]string) {
		t.Helper()
		if err := st.read(ctx, func(db *sqlite3.Conn) (err error) {
			rows, err = texts(db, q)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return rows
	}
	if err := ForPackage[string](st, "some/program").Put(ctx, "a", "b"); err != nil {
		t.Fatal(err)
	}
	for _, m := range mode.Builtin().Modes {
		n := ask(`SELECT count(DISTINCT setting), count(DISTINCT setting) - count(DISTINCT CASE WHEN used <> '' AND source <> '' AND area <> '' THEN setting END) FROM browser_settings WHERE mode = '` + m.Name + `'`)[0]
		if n[0] != fmt.Sprint(len(mode.Builtin().Keys)) || n[1] != "0" {
			t.Errorf("before the browser has run, %s has %s settings, %s without what they are", m.Name, n[0], n[1])
		}
	}
	get := func(name, platform, key string) string {
		t.Helper()
		tab, err := st.BrowserModes(ctx)
		if err != nil {
			t.Fatal(err)
		}
		m, err := tab.Mode(name, platform)
		if err != nil {
			t.Fatal(err)
		}
		return m.Get(key)
	}
	same := func(when string) {
		t.Helper()
		for _, p := range []string{"windows", "macos", "linux"} {
			for _, m := range mode.Builtin().Modes {
				want, err := mode.Builtin().Mode(m.Name, p)
				if err != nil {
					t.Fatal(err)
				}
				tab, err := st.BrowserModes(ctx)
				if err != nil {
					t.Fatal(err)
				}
				got, err := tab.Mode(m.Name, p)
				if err != nil {
					t.Fatal(err)
				}
				for _, k := range mode.Builtin().Keys {
					if got.Get(k.Name) != want.Get(k.Name) {
						t.Errorf("%s: %s of %s on %s is %q, want %q", when, k.Name, m.Name, p, got.Get(k.Name), want.Get(k.Name))
					}
				}
			}
		}
	}
	same("unchanged")

	// Every value that is changed is what the browser gets, but what is fixed.
	sql(`UPDATE browser_settings SET value = '7' || setting`)
	for _, k := range mode.Builtin().Keys {
		want := "7" + k.Name
		if k.Fixed() {
			m, _ := mode.Builtin().Mode(mode.Default, "windows")
			want = m.Get(k.Name)
		}
		if got := get(mode.Default, "windows", k.Name); got != want {
			t.Errorf("%s: %q, want %q", k.Name, got, want)
		}
	}
	if n := ask(`SELECT count(*) FROM browser_settings WHERE used = 'fixed' AND value <> default_value`); n[0][0] != "0" {
		t.Errorf("%s fixed rows are still changed", n[0][0])
	}
	sql(`UPDATE browser_settings SET value = default_value`)
	same("changed back")

	// A build with other defaults leaves the user's values.
	sql(`UPDATE browser_settings SET value = '3' WHERE mode = 'native' AND setting = 'connection.per_host'`)
	sql(`UPDATE browser_settings SET value = 'old', default_value = 'old' WHERE setting = 'cookies.total'`)
	sql(`DELETE FROM browser_settings WHERE setting = 'client_hints.arch'`)
	sql(`INSERT INTO browser_settings (mode, setting, value, default_value) VALUES ('native', 'gone.setting', 'x', 'x')`)
	if err := ForPackage[string](st, ModePackage).Put(ctx, "defaults", "another build"); err != nil {
		t.Fatal(err)
	}
	if got := get("native", "linux", "connection.per_host"); got != "3" {
		t.Errorf("the user's value is %q", got)
	}
	sql(`UPDATE browser_settings SET value = default_value`)
	same("after another build")
	if n := ask(`SELECT count(*) FROM browser_settings WHERE setting = 'gone.setting'`); n[0][0] != "0" {
		t.Error("a setting that isn't there any more is left")
	}

	// What the user changed under a setting's name before.
	sql(`DELETE FROM browser_settings WHERE setting = 'client_hints.arch'`)
	sql(`INSERT INTO browser_settings (mode, area, setting, value, default_value) VALUES ('native', 'hints', 'hints.arch', 'mine', 'x86')`)
	if got := get("native", "linux", "client_hints.arch"); got != "mine" {
		t.Errorf("a value under the name before is %q", got)
	}
	sql(`UPDATE browser_settings SET value = default_value`)
	if n := ask(`SELECT count(*) FROM browser_settings s LEFT JOIN browser_areas a USING (area) WHERE a.meaning IS NULL OR a.settings = 0`); n[0][0] != "0" {
		t.Errorf("%s rows are of an area that has no meaning", n[0][0])
	}

	// One's own mode, and a value for one platform.
	sql(`INSERT INTO browser_settings (mode, setting, platform, value) VALUES ('mine', 'connection.per_host', 'any', '3'), ('mine', 'connection.per_host', 'macos', '4')`)
	if a, b, c := get("mine", "linux", "connection.per_host"), get("mine", "macos", "connection.per_host"), get("mine", "macos", "browser_identity.version"); a != "3" || b != "4" || c != "162.0.8227.0" {
		t.Errorf("one's own mode has %q, %q and %q", a, b, c)
	}
	if n := ask(`SELECT count(DISTINCT setting) FROM browser_settings WHERE mode = 'mine'`); n[0][0] != fmt.Sprint(len(mode.Builtin().Keys)) {
		t.Errorf("one's own mode has %s settings", n[0][0])
	}

	// Side by side.
	if r := ask(`SELECT platform, chromium162, native, same FROM browser_settings_compared WHERE setting = 'navigator.platform'`); len(r) != 3 || r[2][0] != "windows" || r[2][1] != "Win32" || r[2][2] != "MacIntel" || r[2][3] != "no" {
		t.Errorf("compared: %q", r)
	}
	if r := ask(`SELECT count(DISTINCT setting), sum(chromium162 IS NULL OR native IS NULL OR dev IS NULL OR googlechrome159 IS NULL) FROM browser_settings_compared`); r[0][0] != fmt.Sprint(len(mode.Builtin().Keys)) || r[0][1] != "0" {
		t.Errorf("compared: %q", r)
	}
}

// TestGomium162View: Chromium 162 beside what Gomium does, what isn't the same
// first, and a changed value shows.
func TestGomium162View(t *testing.T) {
	ctx := t.Context()
	st := Open(memfs.New("GODEEPDATA"))
	if _, err := st.BrowserMode(ctx, ""); err != nil {
		t.Fatal(err)
	}
	ask := func(sql string, write bool) [][]string {
		t.Helper()
		r, err := st.Query(ctx, sql, write)
		if err != nil {
			t.Fatal(err)
		}
		return r.Rows
	}
	one := func(setting string) string {
		r := ask(`SELECT chromium162, gomium162, same FROM chromium162_vs_gomium162 WHERE setting = '`+setting+`'`, false)
		if len(r) != 1 {
			t.Fatalf("%s has %d rows", setting, len(r))
		}
		return strings.Join(r[0], "|")
	}
	for setting, want := range map[string]string{
		"limits.frames":                    "1000|1000|no",
		"browser_identity.brand":           "|Gomium|no",
		"navigator.webdriver":              "the truth|the truth|yes",
		"network_quality.rtt":              "50|50|no",
		"connection.per_host":              "6|6|yes",
		"site_permission.media-stream-mic": "ask|ask|yes",
		"site_permission.usb-guard":        "ask|none|no",
		"preference.enable_do_not_track":   "false|false|yes",
	} {
		if got := one(setting); got != want {
			t.Errorf("%s: %q, want %q", setting, got, want)
		}
	}
	ask(`UPDATE browser_settings SET value = '3' WHERE mode = 'chromium162' AND setting = 'connection.per_host'`, true)
	if got := one("connection.per_host"); got != "3|6|no" {
		t.Errorf("changed: %q", got)
	}
	rows := ask(`SELECT same, note LIKE 'measured: %' FROM chromium162_vs_gomium162`, false)
	measured, sames := 0, false
	for _, r := range rows {
		if r[1] == "1" {
			measured++
		}
		if r[0] == "yes" {
			sames = true
		} else if sames {
			t.Fatal("a difference comes after what is the same")
		}
	}
	if measured == 0 || !sames {
		t.Errorf("%d measured differences, and something is the same: %v", measured, sames)
	}
}

func TestChooseBrowserMode(t *testing.T) {
	ctx := t.Context()
	st := Open(memfs.New("GODEEPDATA"))
	if m, err := st.BrowserMode(ctx, ""); err != nil || m.Name != mode.Today {
		t.Fatalf("%+v, %v", m, err)
	}
	if err := st.ChooseBrowserMode(ctx, "nonsense"); err == nil {
		t.Error("nonsense was chosen")
	}
	if err := st.ChooseBrowserMode(ctx, "native"); err != nil {
		t.Fatal(err)
	}
	if m, err := st.BrowserMode(ctx, ""); err != nil || m.Name != mode.Today || st.ChosenBrowserMode(ctx) != "native" {
		t.Errorf("%+v, %v", m, err)
	}
	if m, err := st.BrowserMode(ctx, "dev"); err != nil || m.Name != "dev" {
		t.Errorf("%+v, %v", m, err)
	}
	// A choice from before modes had versions.
	if err := ForPackage[string](st, ModePackage).Put(ctx, "mode", "chromium"); err != nil {
		t.Fatal(err)
	}
	if m := st.ChosenBrowserMode(ctx); m != "chromium162" {
		t.Errorf("the choice is %q", m)
	}
	// What no mode may change stays, even if a row says otherwise.
	if err := st.tx(ctx, true, func(db *sqlite3.Conn) error {
		return db.Exec(`UPDATE browser_settings SET value = 'false' WHERE setting = 'navigator.webdriver'`)
	}); err != nil {
		t.Fatal(err)
	}
	if m, err := st.BrowserMode(ctx, mode.Default); err != nil || m.Get("navigator.webdriver") != "the truth" {
		t.Errorf("%q, %v", m.Get("navigator.webdriver"), err)
	}
	var none *Store
	if m, err := none.BrowserMode(ctx, ""); err != nil || m.Name != mode.Today {
		t.Errorf("without a database: %+v, %v", m, err)
	}
}
