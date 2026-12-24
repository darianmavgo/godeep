package settings

import (
	"testing"

	"github.com/ncruces/go-sqlite3"

	"godeep/fs/memfs"
	"godeep/pkg/web/mode"
)

// The views of godeep.db and the Go code say the same of every mode.
func TestBrowserModeViews(t *testing.T) {
	ctx := t.Context()
	st := Open(memfs.New("GODEEPDATA"))
	if _, err := st.BrowserModes(ctx); err != nil {
		t.Fatal(err)
	}
	sql := func(q string) {
		t.Helper()
		if err := st.tx(ctx, true, func(db *sqlite3.Conn) error { return db.Exec(q) }); err != nil {
			t.Fatal(err)
		}
	}
	// One's own mode is a row, and what it has otherwise another.
	sql(`INSERT INTO browser_modes (name, parent) VALUES ('a-child', 'mine'), ('mine', 'native');
		INSERT INTO browser_values (mode, key, value) VALUES ('mine', 'connection.per_host', '3'), ('mine', 'hints.arch@macos', 'riscv'), ('chromium', 'cookies.total', '99')`)
	tab, err := st.BrowserModes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	seen := 0
	for _, p := range []string{"windows", "macos", "linux"} {
		for _, m := range tab.Modes {
			got, err := tab.Mode(m.Name, p)
			if err != nil {
				t.Fatal(err)
			}
			var rows [][]string
			if err := st.read(ctx, func(db *sqlite3.Conn) (err error) {
				rows, err = texts(db, `SELECT key, value FROM browser_mode_values WHERE mode = '`+m.Name+`' AND platform = '`+p+`'`)
				return err
			}); err != nil {
				t.Fatal(err)
			}
			if len(rows) != len(tab.Keys) {
				t.Errorf("%s on %s: %d rows of %d", m.Name, p, len(rows), len(tab.Keys))
			}
			for _, r := range rows {
				seen++
				if got.Get(r[0]) != r[1] {
					t.Errorf("%s on %s: %s is %q in the view, %q in Go", m.Name, p, r[0], r[1], got.Get(r[0]))
				}
			}
		}
	}
	if seen == 0 {
		t.Fatal("no rows")
	}
	// A row with the first name of chromium162 is its row.
	if m, err := tab.Mode(mode.Default, "macos"); err != nil || m.Int("cookies.total") != 99 {
		t.Errorf("the row of chromium: %v, %v", m, err)
	}
	if m, _ := tab.Mode("a-child", "macos"); m.Int("connection.per_host") != 3 || m.Get("hints.arch") != "riscv" || m.Int("cookies.total") != 0 {
		t.Errorf("a-child: %+v", m)
	}
}

func TestChooseBrowserMode(t *testing.T) {
	ctx := t.Context()
	st := Open(memfs.New("GODEEPDATA"))
	if m, err := st.BrowserMode(ctx, ""); err != nil || m.Name != mode.Default {
		t.Fatalf("%+v, %v", m, err)
	}
	if err := st.ChooseBrowserMode(ctx, "nonsense"); err == nil {
		t.Error("nonsense was chosen")
	}
	if err := st.ChooseBrowserMode(ctx, "native"); err != nil {
		t.Fatal(err)
	}
	if m, err := st.BrowserMode(ctx, ""); err != nil || m.Name != "native" {
		t.Errorf("%+v, %v", m, err)
	}
	if m, err := st.BrowserMode(ctx, "dev"); err != nil || m.Name != "dev" {
		t.Errorf("%+v, %v", m, err)
	}
	// A choice from before modes had versions.
	if err := ForPackage[string](st, ModePackage).Put(ctx, "mode", "chromium"); err != nil {
		t.Fatal(err)
	}
	if m, err := st.BrowserMode(ctx, ""); err != nil || m.Name != "chromium162" {
		t.Errorf("chromium is now %+v, %v", m, err)
	}
	// What no mode may change stays, even if a row says otherwise.
	if err := st.tx(ctx, true, func(db *sqlite3.Conn) error {
		return db.Exec(`INSERT INTO browser_values (mode, key, value) VALUES ('chromium', 'navigator.webdriver', 'false')`)
	}); err != nil {
		t.Fatal(err)
	}
	if m, err := st.BrowserMode(ctx, mode.Default); err == nil || m.Get("navigator.webdriver") != "the truth" {
		t.Errorf("%q, %v", m.Get("navigator.webdriver"), err)
	}
	var none *Store
	if m, err := none.BrowserMode(ctx, ""); err != nil || m.Name != mode.Default {
		t.Errorf("without a database: %+v, %v", m, err)
	}
}
