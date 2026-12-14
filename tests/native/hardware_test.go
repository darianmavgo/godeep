//go:build native

package native

import (
	"context"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ncruces/go-sqlite3"

	macdocs "godeep/docs/mac"
	"godeep/pkg/machw"
)

var hwDBPath = flag.String("hwdb", "", "optional path to live GODEEPDATA godeep.db (defaults to /Volumes/GODEEPDATA/godeep/godeep.db if present, else docs/mac/hardware.db)")

// TestNativeHardware runs one Go subtest for EVERY single built-in hardware
// item in the 1-to-1 MacBook Pro M1 Pro hardware table (mac_hardware in SQLite,
// 236 nodes). Every subtest is strictly backed by real native boot evidence
// (never fake hardware):
//   - confirmed  -> PASS (logs confirmation date, boot state, and human demo command)
//   - failed     -> FAIL (reports exact driver failure from real Mac boot)
//   - disabled / wont_build -> SKIP (explicitly explains board-disabled or closed Apple security block)
//   - no_driver / untested  -> SKIP (states plainly what native test/driver is needed)
func TestNativeHardware(t *testing.T) {
	ctx := context.Background()
	rows, source, err := loadNativeHardwareRows(ctx)
	if err != nil {
		t.Fatalf("load mac_hardware: %v", err)
	}
	if len(rows) == 0 {
		t.Fatalf("mac_hardware from %s has 0 rows", source)
	}
	t.Logf("checking %d built-in M1 Pro hardware items from %s (boot log: %s)", len(rows), source, *logPath)

	// Index any driver failures observed in the native boot log so a fresh boot
	// failure is caught immediately even before godev hardware pull runs.
	logFailed := map[string]string{}
	for _, m := range reFailed.FindAllStringSubmatch(logText, -1) {
		logFailed[m[1]] = m[2]
	}

	for _, r := range rows {
		r := r
		t.Run(machw.TestSubpath(r), func(t *testing.T) {
			if r.GoTest == "" {
				t.Errorf("%s: missing go_test metadata in mac_hardware", r.ID)
			}
			// Check whether this boot's kernel log recorded an explicit failure for the item's driver.
			for devName, reason := range logFailed {
				if r.GoDeepDriver != "" && strings.Contains(strings.ToLower(r.LastBootState), strings.ToLower(devName)) {
					t.Fatalf("%s (%s): failed in native log: %s (demo: %s)", r.Name, r.ID, reason, r.DemoCmd)
				}
			}
			switch r.BootStatus {
			case machw.StatusConfirmed:
				t.Logf("CONFIRMED %s | %s | driver=%s | state=%s | demo=`%s` (%s)",
					r.ConfirmedAt, r.Name, r.GoDeepDriver, r.LastBootState, r.DemoCmd, r.DemoDesc)
			case machw.StatusFailed:
				t.Fatalf("FAILED %s (%s): %s | demo=`%s`", r.Name, r.ID, r.LastBootState, r.DemoCmd)
			case machw.StatusWontBuild:
				t.Skipf("closed security hardware (%s): %s | demo=`%s`", r.DriverPolicy, r.Notes, r.DemoCmd)
			case machw.StatusDisabled:
				t.Skipf("disabled in J316sAP device tree (%s)", r.ADTPath)
			case machw.StatusNoDriver:
				t.Skipf("no GoDeep driver yet (%s, compat=%s) | planned demo=`%s`", r.Name, r.Compatible, r.DemoCmd)
			default:
				t.Skipf("untested on real Mac (%s, driver=%s): %s | demo=`%s`", r.Name, r.GoDeepDriver, r.Notes, r.DemoCmd)
			}
		})
	}
}

func loadNativeHardwareRows(ctx context.Context) ([]machw.Row, string, error) {
	candidates := []string{}
	if *hwDBPath != "" {
		candidates = append(candidates, *hwDBPath)
	}
	candidates = append(candidates,
		"/Volumes/GODEEPDATA/godeep/godeep.db",
		filepath.Join(root, "docs", "mac", "hardware.db"),
	)
	for _, p := range candidates {
		if _, err := os.Stat(p); err != nil {
			continue
		}
		db, err := sqlite3.Open("file:" + filepath.ToSlash(p) + "?mode=ro")
		if err != nil {
			continue
		}
		rows, qerr := machw.QueryRows(ctx, db, machw.Filter{})
		_ = db.Close()
		if qerr == nil && len(rows) > 0 {
			return rows, p, nil
		}
	}
	rows, err := machw.LoadRowsFromBytes(ctx, macdocs.HardwareDB)
	return rows, "embedded docs/mac/hardware.db", err
}
