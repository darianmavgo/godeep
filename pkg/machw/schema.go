// Package machw maintains the 1-to-1 built-in hardware inventory for the Apple
// MacBook Pro M1 Pro (MacBookPro18,1 / J316sAP / t6000) in SQLite.
//
// The baseline list maps 1-to-1 with the Mac's device tree before any
// Bluetooth, USB, or SD card peripherals are plugged in, and explicitly
// includes built-in security hardware (SecureROM, iBoot/1TR policy, SEP, Touch
// ID / Mesa, hardware AES, SPI NOR/NVRAM, SART Coastguard, MCC TZ carveouts,
// and DART IOMMUs) even where GoDeep cannot or will not write drivers.
//
// Source of truth:
//   - In git: docs/mac/hardware.db (renders docs/mac/Hardware.md via godev).
//   - In GoDeep OS & GoDeep App: the mac_hardware table (and mac_hardware_summary
//     / mac_hardware_security views) inside GODEEPDATA:godeep/godeep.db, seeded
//     from the embedded baseline and updated automatically on every native boot.
package machw

import (
	"context"
	"fmt"
	"strings"

	"github.com/ncruces/go-sqlite3"

	"godeep/fs/memfs"
	"godeep/pkg/sqlvfs"
)

// BootStatus describes a hardware block's confirmation state in GoDeep OS.
const (
	StatusConfirmed = "confirmed"  // confirmed working/ready in a real native GoDeep boot
	StatusFailed    = "failed"     // driver ran in a native GoDeep boot and failed
	StatusNoDriver  = "no_driver"  // enabled in DT, no GoDeep driver yet
	StatusWontBuild = "wont_build" // closed security/boot hardware (no driver possible/planned)
	StatusDisabled  = "disabled"   // disabled in J316sAP DT (unused silicon block on this board)
	StatusUntested  = "untested"   // driver built, not yet confirmed in a native Mac boot
	StatusStarting  = "starting"   // driver is in Run and has not called Ready
)

// DriverPolicy describes how GoDeep intends to handle a hardware block.
const (
	PolicyKernelDriver  = "kernel_driver"
	PolicyBoardInit     = "board_init"
	PolicyBootloader    = "bootloader"
	PolicyCoprocSubdev  = "coproc_subdev"
	PolicyWontBuildSec  = "wont_build_security"
	PolicyDisabledBoard = "disabled_on_board"
	PolicyPlanned       = "planned"
)

// Row is one built-in hardware entry in mac_hardware.
type Row struct {
	ID             string // canonical FDT path or /adt/... for ADT/silicon-only blocks
	ADTPath        string // 1-to-1 Apple Device Tree path
	FDTPath        string // Linux/GoBoot FDT path (empty for ADT/silicon-only)
	Name           string // human-readable hardware name
	Category       string // cpu, security, memory, platform, storage, display, gpu, media, wireless, usb_tb, input, audio, camera, power_sensors
	Compatible     string // primary compatible string
	AllCompatibles string // comma-separated compatible strings
	RegBase        string // primary MMIO/bus address (e.g. 0x396400000)
	DTStatus       string // okay | disabled | silicon
	IsSecurity     bool   // true for security/crypto/isolation hardware
	DriverPolicy   string
	GoDeepDriver   string // package path or explanation
	BootStatus     string
	ConfirmedAt    string // YYYY-MM-DD[ HH:MM] when confirmed on real Mac
	LastBootAt     string // timestamp of most recent GoDeep boot that inspected it
	LastBootState  string // exact devmgr/board state observed
	LastBootRev    string // kernel/loader rev observed
	BootCount      int    // number of native boots that confirmed this hardware
	Notes          string
	GoTest         string // Go test name covering this item (e.g. TestNativeHardware/<cat>/<slug>)
	TestStatus     string // pass | fail | skip | untested | not_applicable
	DemoCmd        string // shell command that makes it obvious to a human this hardware works
	DemoDesc       string // what the human visibly/physically observes in the demo
	DemoStatus     string // verified | ready | planned | not_applicable
}

// TestStatus values for mac_hardware.test_status.
const (
	TestPass          = "pass"
	TestFail          = "fail"
	TestSkip          = "skip"
	TestUntested      = "untested"
	TestNotApplicable = "not_applicable"
)

// DemoStatus values for mac_hardware.demo_status.
const (
	DemoVerified      = "verified"
	DemoReady         = "ready"
	DemoPlanned       = "planned"
	DemoNotApplicable = "not_applicable"
)

// CategorySummary aggregates counts for one hardware category.
type CategorySummary struct {
	Category    string
	Total       int
	Confirmed   int
	Failed      int
	NoDriver    int
	WontBuild   int
	Disabled    int
	Untested    int
	TestsPassed int
	DemosReady  int
}

// Schema creates the mac_hardware table and its summary/security views.
const Schema = `
CREATE TABLE IF NOT EXISTS mac_hardware (
	id              TEXT PRIMARY KEY,
	adt_path        TEXT NOT NULL,
	fdt_path        TEXT NOT NULL DEFAULT '',
	name            TEXT NOT NULL,
	category        TEXT NOT NULL,
	compatible      TEXT NOT NULL,
	all_compatibles TEXT NOT NULL DEFAULT '',
	reg_base        TEXT NOT NULL DEFAULT '',
	dt_status       TEXT NOT NULL DEFAULT 'okay',
	is_security     INTEGER NOT NULL DEFAULT 0,
	driver_policy   TEXT NOT NULL DEFAULT 'planned',
	godeep_driver   TEXT NOT NULL DEFAULT '',
	boot_status     TEXT NOT NULL DEFAULT 'untested',
	confirmed_at    TEXT NOT NULL DEFAULT '',
	last_boot_at    TEXT NOT NULL DEFAULT '',
	last_boot_state TEXT NOT NULL DEFAULT '',
	last_boot_rev   TEXT NOT NULL DEFAULT '',
	boot_count      INTEGER NOT NULL DEFAULT 0,
	notes           TEXT NOT NULL DEFAULT '',
	go_test         TEXT NOT NULL DEFAULT '',
	test_status     TEXT NOT NULL DEFAULT 'untested',
	demo_cmd        TEXT NOT NULL DEFAULT '',
	demo_desc       TEXT NOT NULL DEFAULT '',
	demo_status     TEXT NOT NULL DEFAULT 'planned'
) WITHOUT ROWID;

CREATE TABLE IF NOT EXISTS mac_hardware_meta (
	key   TEXT PRIMARY KEY,
	value TEXT NOT NULL
) WITHOUT ROWID;

-- hw_trace is one driver log line from a native boot. logd appends it on
-- the same flush as godeep/log.txt. boot_id matches mac_hardware's boot.
CREATE TABLE IF NOT EXISTS hw_trace (
	boot_id TEXT NOT NULL,
	t_ms    INTEGER NOT NULL,
	device  TEXT NOT NULL,
	line    TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS hw_trace_boot ON hw_trace(boot_id, t_ms);
`

const viewsSQL = `
DROP VIEW IF EXISTS mac_hardware_summary;
CREATE VIEW mac_hardware_summary AS
SELECT
	category,
	COUNT(*) AS total,
	SUM(CASE WHEN boot_status = 'confirmed' THEN 1 ELSE 0 END) AS confirmed,
	SUM(CASE WHEN boot_status = 'failed' THEN 1 ELSE 0 END) AS failed,
	SUM(CASE WHEN boot_status = 'no_driver' THEN 1 ELSE 0 END) AS no_driver,
	SUM(CASE WHEN boot_status = 'wont_build' THEN 1 ELSE 0 END) AS wont_build,
	SUM(CASE WHEN boot_status = 'disabled' THEN 1 ELSE 0 END) AS disabled,
	SUM(CASE WHEN boot_status = 'untested' THEN 1 ELSE 0 END) AS untested,
	SUM(CASE WHEN test_status = 'pass' THEN 1 ELSE 0 END) AS tests_passed,
	SUM(CASE WHEN demo_status IN ('ready', 'verified') THEN 1 ELSE 0 END) AS demos_ready
FROM mac_hardware
GROUP BY category
ORDER BY category;

DROP VIEW IF EXISTS mac_hardware_security;
CREATE VIEW mac_hardware_security AS
SELECT
	name,
	adt_path,
	fdt_path,
	compatible,
	reg_base,
	driver_policy,
	godeep_driver,
	boot_status,
	confirmed_at,
	last_boot_state,
	go_test,
	test_status,
	demo_cmd,
	demo_status,
	notes
FROM mac_hardware
WHERE is_security = 1
ORDER BY
	CASE driver_policy
		WHEN 'wont_build_security' THEN 0
		WHEN 'bootloader' THEN 1
		ELSE 2
	END,
	id;
`

// EnsureSchema creates the mac_hardware table, migrates any older schema in
// place by adding new columns, and refreshes its summary/security views.
func EnsureSchema(db *sqlite3.Conn) error {
	if err := db.Exec(Schema); err != nil {
		return err
	}
	// Migrate existing godeep.db tables that predate test/demo tracking columns.
	migrations := []struct {
		col string
		ddl string
	}{
		{"go_test", "ALTER TABLE mac_hardware ADD COLUMN go_test TEXT NOT NULL DEFAULT ''"},
		{"test_status", "ALTER TABLE mac_hardware ADD COLUMN test_status TEXT NOT NULL DEFAULT 'untested'"},
		{"demo_cmd", "ALTER TABLE mac_hardware ADD COLUMN demo_cmd TEXT NOT NULL DEFAULT ''"},
		{"demo_desc", "ALTER TABLE mac_hardware ADD COLUMN demo_desc TEXT NOT NULL DEFAULT ''"},
		{"demo_status", "ALTER TABLE mac_hardware ADD COLUMN demo_status TEXT NOT NULL DEFAULT 'planned'"},
	}
	existing := map[string]bool{}
	if st, _, err := db.Prepare("PRAGMA table_info(mac_hardware)"); err == nil {
		for st.Step() {
			existing[st.ColumnText(1)] = true
		}
		_ = st.Close()
	}
	for _, m := range migrations {
		if !existing[m.col] {
			if err := db.Exec(m.ddl); err != nil {
				return fmt.Errorf("machw migrate %s: %w", m.col, err)
			}
		}
	}
	return db.Exec(viewsSQL)
}

// UpsertRow inserts or replaces a full hardware row (used when generating
// docs/mac/hardware.db).
func UpsertRow(db *sqlite3.Conn, r Row) error {
	st, _, err := db.Prepare(`
INSERT INTO mac_hardware (
	id, adt_path, fdt_path, name, category, compatible, all_compatibles,
	reg_base, dt_status, is_security, driver_policy, godeep_driver,
	boot_status, confirmed_at, last_boot_at, last_boot_state, last_boot_rev,
	boot_count, notes, go_test, test_status, demo_cmd, demo_desc, demo_status
) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
ON CONFLICT(id) DO UPDATE SET
	adt_path=excluded.adt_path,
	fdt_path=excluded.fdt_path,
	name=excluded.name,
	category=excluded.category,
	compatible=excluded.compatible,
	all_compatibles=excluded.all_compatibles,
	reg_base=excluded.reg_base,
	dt_status=excluded.dt_status,
	is_security=excluded.is_security,
	driver_policy=excluded.driver_policy,
	godeep_driver=excluded.godeep_driver,
	boot_status=excluded.boot_status,
	confirmed_at=excluded.confirmed_at,
	last_boot_at=excluded.last_boot_at,
	last_boot_state=excluded.last_boot_state,
	last_boot_rev=excluded.last_boot_rev,
	boot_count=excluded.boot_count,
	notes=excluded.notes,
	go_test=excluded.go_test,
	test_status=excluded.test_status,
	demo_cmd=excluded.demo_cmd,
	demo_desc=excluded.demo_desc,
	demo_status=excluded.demo_status`)
	if err != nil {
		return err
	}
	defer st.Close()
	sec := 0
	if r.IsSecurity {
		sec = 1
	}
	st.BindText(1, r.ID)
	st.BindText(2, r.ADTPath)
	st.BindText(3, r.FDTPath)
	st.BindText(4, r.Name)
	st.BindText(5, r.Category)
	st.BindText(6, r.Compatible)
	st.BindText(7, r.AllCompatibles)
	st.BindText(8, r.RegBase)
	st.BindText(9, r.DTStatus)
	st.BindInt(10, sec)
	st.BindText(11, r.DriverPolicy)
	st.BindText(12, r.GoDeepDriver)
	st.BindText(13, r.BootStatus)
	st.BindText(14, r.ConfirmedAt)
	st.BindText(15, r.LastBootAt)
	st.BindText(16, r.LastBootState)
	st.BindText(17, r.LastBootRev)
	st.BindInt(18, r.BootCount)
	st.BindText(19, r.Notes)
	st.BindText(20, r.GoTest)
	st.BindText(21, r.TestStatus)
	st.BindText(22, r.DemoCmd)
	st.BindText(23, r.DemoDesc)
	st.BindText(24, r.DemoStatus)
	return st.Exec()
}

// SeedFromRows inserts any missing hardware rows into db and updates static
// catalog metadata (ADT/FDT paths, names, driver policies, notes) while
// preserving live boot confirmation columns already recorded in db.
func SeedFromRows(ctx context.Context, db *sqlite3.Conn, rows []Row) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := EnsureSchema(db); err != nil {
		return err
	}
	st, _, err := db.Prepare(`
INSERT INTO mac_hardware (
	id, adt_path, fdt_path, name, category, compatible, all_compatibles,
	reg_base, dt_status, is_security, driver_policy, godeep_driver,
	boot_status, confirmed_at, last_boot_at, last_boot_state, last_boot_rev,
	boot_count, notes, go_test, test_status, demo_cmd, demo_desc, demo_status
) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
ON CONFLICT(id) DO UPDATE SET
	adt_path=excluded.adt_path,
	fdt_path=excluded.fdt_path,
	name=excluded.name,
	category=excluded.category,
	compatible=excluded.compatible,
	all_compatibles=excluded.all_compatibles,
	reg_base=excluded.reg_base,
	dt_status=excluded.dt_status,
	is_security=excluded.is_security,
	driver_policy=excluded.driver_policy,
	godeep_driver=excluded.godeep_driver,
	boot_status=CASE WHEN mac_hardware.last_boot_at != '' THEN mac_hardware.boot_status ELSE excluded.boot_status END,
	confirmed_at=CASE WHEN mac_hardware.confirmed_at != '' THEN mac_hardware.confirmed_at ELSE excluded.confirmed_at END,
	boot_count=CASE WHEN mac_hardware.boot_count > excluded.boot_count THEN mac_hardware.boot_count ELSE excluded.boot_count END,
	notes=CASE WHEN mac_hardware.notes != '' THEN mac_hardware.notes ELSE excluded.notes END,
	go_test=excluded.go_test,
	test_status=CASE WHEN mac_hardware.test_status = 'pass' THEN mac_hardware.test_status ELSE excluded.test_status END,
	demo_cmd=excluded.demo_cmd,
	demo_desc=excluded.demo_desc,
	demo_status=CASE WHEN mac_hardware.demo_status = 'verified' THEN mac_hardware.demo_status ELSE excluded.demo_status END`)
	if err != nil {
		return err
	}
	defer st.Close()
	for _, r := range rows {
		if err := ctx.Err(); err != nil {
			return err
		}
		sec := 0
		if r.IsSecurity {
			sec = 1
		}
		st.Reset()
		st.BindText(1, r.ID)
		st.BindText(2, r.ADTPath)
		st.BindText(3, r.FDTPath)
		st.BindText(4, r.Name)
		st.BindText(5, r.Category)
		st.BindText(6, r.Compatible)
		st.BindText(7, r.AllCompatibles)
		st.BindText(8, r.RegBase)
		st.BindText(9, r.DTStatus)
		st.BindInt(10, sec)
		st.BindText(11, r.DriverPolicy)
		st.BindText(12, r.GoDeepDriver)
		st.BindText(13, r.BootStatus)
		st.BindText(14, r.ConfirmedAt)
		st.BindText(15, r.LastBootAt)
		st.BindText(16, r.LastBootState)
		st.BindText(17, r.LastBootRev)
		st.BindInt(18, r.BootCount)
		st.BindText(19, r.Notes)
		st.BindText(20, r.GoTest)
		st.BindText(21, r.TestStatus)
		st.BindText(22, r.DemoCmd)
		st.BindText(23, r.DemoDesc)
		st.BindText(24, r.DemoStatus)
		if err := st.Exec(); err != nil {
			return fmt.Errorf("machw seed %s: %w", r.ID, err)
		}
	}
	return nil
}

// Filter restricts QueryRows results.
type Filter struct {
	Category     string
	Status       string
	SecurityOnly bool
	Search       string
}

// QueryRows reads rows from mac_hardware matching f, ordered by category then id.
func QueryRows(ctx context.Context, db *sqlite3.Conn, f Filter) ([]Row, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var where []string
	var args []string
	if f.Category != "" {
		where = append(where, "category = ?")
		args = append(args, f.Category)
	}
	if f.Status != "" {
		where = append(where, "boot_status = ?")
		args = append(args, f.Status)
	}
	if f.SecurityOnly {
		where = append(where, "is_security = 1")
	}
	if f.Search != "" {
		like := "%" + strings.ToLower(f.Search) + "%"
		where = append(where, "(LOWER(id) LIKE ? OR LOWER(adt_path) LIKE ? OR LOWER(fdt_path) LIKE ? OR LOWER(name) LIKE ? OR LOWER(compatible) LIKE ? OR LOWER(godeep_driver) LIKE ? OR LOWER(notes) LIKE ?)")
		for range 7 {
			args = append(args, like)
		}
	}
	q := `SELECT id, adt_path, fdt_path, name, category, compatible, all_compatibles,
		reg_base, dt_status, is_security, driver_policy, godeep_driver,
		boot_status, confirmed_at, last_boot_at, last_boot_state, last_boot_rev,
		boot_count, notes, go_test, test_status, demo_cmd, demo_desc, demo_status
		FROM mac_hardware`
	if len(where) > 0 {
		q += " WHERE " + strings.Join(where, " AND ")
	}
	q += " ORDER BY category, id"

	st, _, err := db.Prepare(q)
	if err != nil {
		return nil, err
	}
	defer st.Close()
	for i, a := range args {
		st.BindText(i+1, a)
	}
	var out []Row
	for st.Step() {
		out = append(out, Row{
			ID:             st.ColumnText(0),
			ADTPath:        st.ColumnText(1),
			FDTPath:        st.ColumnText(2),
			Name:           st.ColumnText(3),
			Category:       st.ColumnText(4),
			Compatible:     st.ColumnText(5),
			AllCompatibles: st.ColumnText(6),
			RegBase:        st.ColumnText(7),
			DTStatus:       st.ColumnText(8),
			IsSecurity:     st.ColumnInt(9) != 0,
			DriverPolicy:   st.ColumnText(10),
			GoDeepDriver:   st.ColumnText(11),
			BootStatus:     st.ColumnText(12),
			ConfirmedAt:    st.ColumnText(13),
			LastBootAt:     st.ColumnText(14),
			LastBootState:  st.ColumnText(15),
			LastBootRev:    st.ColumnText(16),
			BootCount:      st.ColumnInt(17),
			Notes:          st.ColumnText(18),
			GoTest:         st.ColumnText(19),
			TestStatus:     st.ColumnText(20),
			DemoCmd:        st.ColumnText(21),
			DemoDesc:       st.ColumnText(22),
			DemoStatus:     st.ColumnText(23),
		})
	}
	return out, st.Err()
}

// QuerySummary reads the mac_hardware_summary view.
func QuerySummary(ctx context.Context, db *sqlite3.Conn) ([]CategorySummary, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	st, _, err := db.Prepare(`SELECT category, total, confirmed, failed, no_driver, wont_build, disabled, untested, tests_passed, demos_ready FROM mac_hardware_summary`)
	if err != nil {
		return nil, err
	}
	defer st.Close()
	var out []CategorySummary
	for st.Step() {
		out = append(out, CategorySummary{
			Category:    st.ColumnText(0),
			Total:       st.ColumnInt(1),
			Confirmed:   st.ColumnInt(2),
			Failed:      st.ColumnInt(3),
			NoDriver:    st.ColumnInt(4),
			WontBuild:   st.ColumnInt(5),
			Disabled:    st.ColumnInt(6),
			Untested:    st.ColumnInt(7),
			TestsPassed: st.ColumnInt(8),
			DemosReady:  st.ColumnInt(9),
		})
	}
	return out, st.Err()
}

// LoadRowsFromBytes parses all mac_hardware rows out of an embedded SQLite DB byte slice.
func LoadRowsFromBytes(ctx context.Context, raw []byte) ([]Row, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	m := memfs.New("machw")
	if err := m.WriteFile("hardware.db", raw); err != nil {
		return nil, err
	}
	sv, err := sqlvfs.Register(m)
	if err != nil {
		return nil, err
	}
	defer sv.Close()
	db, err := sqlite3.Open(sv.URI("hardware.db") + "&mode=ro")
	if err != nil {
		return nil, fmt.Errorf("machw open embedded db: %w", err)
	}
	defer db.Close()
	return QueryRows(ctx, db, Filter{})
}
