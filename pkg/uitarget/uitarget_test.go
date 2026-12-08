package uitarget

import (
	"context"
	"strconv"
	"strings"
	"testing"

	"godeep/fs/memfs"
	"godeep/pkg/settings"
)

func TestDefaultsFillEveryTarget(t *testing.T) {
	for name, f := range Defaults() {
		for _, tg := range Targets {
			if f[tg] == "" {
				t.Errorf("%s has no %s value", name, tg)
			}
		}
		if len(f) != len(Targets) {
			t.Errorf("%s has %d columns, want %d", name, len(f), len(Targets))
		}
	}
}

func TestSeedColumnAndView(t *testing.T) {
	ctx := context.Background()
	st := settings.Open(memfs.New("GODEEPDATA"))
	if err := Seed(ctx, st); err != nil {
		t.Fatal(err)
	}
	col, err := Column(ctx, st, "darwin_arm64")
	if err != nil {
		t.Fatal(err)
	}
	if col["ui_app"] != "GoDeep.app" || col["daemon_dev_path"] != "bin/darwin-arm64/godeep" {
		t.Fatalf("darwin_arm64 column: %v", col)
	}
	win, _ := Column(ctx, st, "windows_amd64")
	if win["daemon_dev_path"] != `bin/windows-amd64/godeep.exe` {
		t.Fatalf("windows_amd64 daemon_dev_path = %q", win["daemon_dev_path"])
	}
	iosCol, err := Column(ctx, st, "ios_arm64")
	if err != nil {
		t.Fatalf("ios_arm64 column: %v", err)
	}
	if iosCol["ui_app"] != "GoDeep.app" || iosCol["daemon_binary"] != "GoDeepCore.xcframework" {
		t.Fatalf("ios_arm64 column: %v", iosCol)
	}

	// An edited field survives a later Seed. An edit is one target's own.
	linux := st.As(settings.Target{GOOS: "linux", GOARCH: "arm64"})
	mac := st.As(settings.Target{GOOS: "darwin", GOARCH: "arm64"})
	if err := linux.Put(ctx, settings.UITarget, "start_timeout_ms", "30000"); err != nil {
		t.Fatal(err)
	}
	if err := Seed(ctx, st); err != nil {
		t.Fatal(err)
	}
	lin, _ := Column(ctx, st, "linux_arm64")
	if lin["start_timeout_ms"] != "30000" {
		t.Fatalf("edit lost: %q", lin["start_timeout_ms"])
	}
	if c, _ := Column(ctx, st, "darwin_arm64"); c["start_timeout_ms"] != Defaults()["start_timeout_ms"]["darwin_arm64"] {
		t.Fatalf("linux's edit reached darwin: %q", c["start_timeout_ms"])
	}

	// The view: one column per target, one row per field.
	res, err := st.Query(ctx, `SELECT * FROM ui_targets WHERE field = 'ui_app'`, false)
	if err != nil {
		t.Fatal(err)
	}
	want := append(append([]string{"field"}, Targets...), "updated")
	if strings.Join(res.Columns, ",") != strings.Join(want, ",") {
		t.Fatalf("view columns %v, want %v", res.Columns, want)
	}
	if len(res.Rows) != 1 || res.Rows[0][1] != "GoDeepUI.exe" || res.Rows[0][5] != "GoDeep.app" {
		t.Fatalf("view row %v", res.Rows)
	}
	n, _ := st.Query(ctx, `SELECT count(*) FROM ui_targets`, false)
	if n.Rows[0][0] != strconv.Itoa(len(Defaults())) {
		t.Fatalf("view has %s rows, want %d", n.Rows[0][0], len(Defaults()))
	}

	// A row still holding a superseded default moves to today's; an
	// edited one doesn't.
	if err := mac.Put(ctx, settings.UITarget, "tray_menu", superseded["tray_menu"][0]["darwin_arm64"]); err != nil {
		t.Fatal(err)
	}
	if err := mac.Put(ctx, settings.UITarget, "focus_presets", "cnn.com"); err != nil {
		t.Fatal(err)
	}
	if err := Seed(ctx, st); err != nil {
		t.Fatal(err)
	}
	col, _ = Column(ctx, st, "darwin_arm64")
	if !strings.Contains(col["tray_menu"], "=focus") {
		t.Fatalf("tray_menu not upgraded: %q", col["tray_menu"])
	}
	if col["focus_presets"] != "cnn.com" {
		t.Fatalf("edited focus_presets overwritten: %q", col["focus_presets"])
	}

	if _, err := Column(ctx, st, "plan9_386"); err == nil {
		t.Fatal("unknown target accepted")
	}
}
