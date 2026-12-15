package godev

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"text/tabwriter"

	"github.com/ncruces/go-sqlite3"

	"godeep/fs/hostdir"
	"godeep/pkg/machw"
	"godeep/pkg/settings"
	"godeep/pkg/sqlvfs"
)

const (
	hardwareDB = "docs/mac/hardware.db"
	hardwareMD = "docs/mac/Hardware.md"
)

func init() {
	addArgs("hardware", "hardware [gen | md | ls [CAT|security] | sync-db [PATH] | pull [PATH] | adt]: M1 Pro 1-to-1 built-in hardware SQLite inventory (docs/mac/hardware.db -> docs/mac/Hardware.md). adt dumps the Apple Device Tree", hardwareCmd)
}

func hardwareCmd(r *Run, args []string) error {
	if len(args) == 0 {
		return hardwareList(r, nil)
	}
	switch args[0] {
	case "gen":
		return hardwareGen(r, args[1:])
	case "md":
		return hardwareRenderMD(r)
	case "ls":
		return hardwareList(r, args[1:])
	case "sync-db":
		return hardwareSyncDB(r, args[1:])
	case "pull":
		return hardwarePull(r, args[1:])
	case "adt", "devicetree":
		return r.Do("devicetree")
	default:
		return fmt.Errorf("hardware: unknown subcommand %q (want gen, md, ls, sync-db, pull, or adt)", args[0])
	}
}

func openSQLiteFile(path string, write bool, fn func(*sqlite3.Conn) error) error {
	if write {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
	} else if _, err := os.Stat(path); err != nil {
		return err
	}
	vol, err := hostdir.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer vol.Close()
	sv, err := sqlvfs.Register(vol)
	if err != nil {
		return err
	}
	defer sv.Close()
	uri := sv.URI(filepath.Base(path))
	if !write {
		uri += "&mode=ro"
	}
	db, err := sqlite3.Open(uri)
	if err != nil {
		return err
	}
	defer db.Close()
	if write {
		if err := db.Exec("BEGIN IMMEDIATE"); err != nil {
			return err
		}
	} else {
		if err := db.Exec("BEGIN"); err != nil {
			return err
		}
	}
	if err := fn(db); err != nil {
		_ = db.Exec("ROLLBACK")
		return err
	}
	return db.Exec("COMMIT")
}

func findBoardDTB(r *Run, args []string) (string, error) {
	if len(args) > 0 && args[0] != "" {
		return args[0], nil
	}
	candidates := []string{
		r.Path("bin/omarchy/native/board.dtb"),
		"/mnt/godeepdata/godeep/latest/board.dtb",
		"/Volumes/GODEEPDATA/godeep/latest/board.dtb",
	}
	for _, c := range candidates {
		if fi, err := os.Stat(c); err == nil && !fi.IsDir() {
			return c, nil
		}
	}
	return "", errors.New("hardware gen: board.dtb not found (pass path as argument or run make install first)")
}

func hardwareGen(r *Run, args []string) error {
	dtbPath, err := findBoardDTB(r, args)
	if err != nil {
		return err
	}
	dtb, err := os.ReadFile(dtbPath)
	if err != nil {
		return err
	}
	rows, err := machw.BuildFromFDT(dtb)
	if err != nil {
		return err
	}
	machw.ApplyEvidence(rows, machw.KnownNativeEvidence())

	dbPath := r.Path(hardwareDB)
	// Preserve any newer live boot confirmations already in docs/mac/hardware.db.
	var existing []machw.Row
	if _, err := os.Stat(dbPath); err == nil {
		_ = openSQLiteFile(dbPath, false, func(db *sqlite3.Conn) error {
			existing, err = machw.QueryRows(r.ctx, db, machw.Filter{})
			return err
		})
	}
	if len(existing) > 0 {
		byID := make(map[string]machw.Row, len(existing))
		for _, e := range existing {
			byID[e.ID] = e
		}
		for i := range rows {
			if e, ok := byID[rows[i].ID]; ok && e.LastBootAt > rows[i].LastBootAt {
				rows[i].BootStatus = e.BootStatus
				if e.ConfirmedAt != "" && rows[i].ConfirmedAt == "" {
					rows[i].ConfirmedAt = e.ConfirmedAt
				}
				rows[i].LastBootAt = e.LastBootAt
				rows[i].LastBootState = e.LastBootState
				rows[i].LastBootRev = e.LastBootRev
				if e.BootCount > rows[i].BootCount {
					rows[i].BootCount = e.BootCount
				}
			}
		}
	}

	if err := openSQLiteFile(dbPath, true, func(db *sqlite3.Conn) error {
		if err := machw.EnsureSchema(db); err != nil {
			return err
		}
		if err := db.Exec("DELETE FROM mac_hardware"); err != nil {
			return err
		}
		for _, row := range rows {
			if err := machw.UpsertRow(db, row); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return err
	}
	fmt.Printf("hardware: wrote %d built-in M1 Pro nodes to %s (from %s)\n", len(rows), hardwareDB, dtbPath)
	return hardwareRenderMD(r)
}

func hardwareRenderMD(r *Run) error {
	var rows []machw.Row
	var summary []machw.CategorySummary
	if err := openSQLiteFile(r.Path(hardwareDB), false, func(db *sqlite3.Conn) error {
		var err error
		if rows, err = machw.QueryRows(r.ctx, db, machw.Filter{}); err != nil {
			return err
		}
		summary, err = machw.QuerySummary(r.ctx, db)
		return err
	}); err != nil {
		return err
	}
	md := machw.RenderMarkdown(rows, summary)
	if err := os.WriteFile(r.Path(hardwareMD), []byte(md), 0o644); err != nil {
		return err
	}
	fmt.Printf("hardware: rendered %s (%d rows)\n", hardwareMD, len(rows))
	return nil
}

func hardwareList(r *Run, args []string) error {
	f := machw.Filter{}
	if len(args) > 0 {
		if args[0] == "security" {
			f.SecurityOnly = true
		} else {
			f.Category = args[0]
		}
	}
	var rows []machw.Row
	if err := openSQLiteFile(r.Path(hardwareDB), false, func(db *sqlite3.Conn) error {
		var err error
		rows, err = machw.QueryRows(r.ctx, db, f)
		return err
	}); err != nil {
		return err
	}
	tw := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "STATUS\tCAT\tNAME\tADT_PATH\tCOMPATIBLE\tDRIVER\tCONFIRMED")
	for _, row := range rows {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
			row.BootStatus, row.Category, row.Name, row.ADTPath, row.Compatible, row.GoDeepDriver, row.ConfirmedAt)
	}
	return tw.Flush()
}

// hardwareSyncDB seeds mac_hardware + summary/security views into a target
// godeep.db (default: host user data godeep.db, plus mounted GODEEPDATA if present).
func hardwareSyncDB(r *Run, args []string) error {
	var rows []machw.Row
	if err := openSQLiteFile(r.Path(hardwareDB), false, func(db *sqlite3.Conn) error {
		var err error
		rows, err = machw.QueryRows(r.ctx, db, machw.Filter{})
		return err
	}); err != nil {
		return err
	}
	var targets []string
	if len(args) > 0 {
		targets = append(targets, args...)
	} else {
		if ud := hostdir.UserData(); ud != "" {
			targets = append(targets, filepath.Join(ud, settings.File))
		}
		for _, m := range []string{"/mnt/godeepdata", "/Volumes/GODEEPDATA"} {
			p := filepath.Join(m, settings.File)
			if _, err := os.Stat(p); err == nil {
				targets = append(targets, p)
			}
		}
	}
	if len(targets) == 0 {
		return errors.New("hardware sync-db: no godeep.db found (pass path as argument)")
	}
	for _, tp := range targets {
		if err := openSQLiteFile(tp, true, func(db *sqlite3.Conn) error {
			return machw.SeedFromRows(r.ctx, db, rows)
		}); err != nil {
			return fmt.Errorf("sync %s: %w", tp, err)
		}
		fmt.Printf("hardware: synced %d rows into %s\n", len(rows), tp)
	}
	return nil
}

// hardwarePull imports newer native boot confirmations from GODEEPDATA's
// godeep.db back into docs/mac/hardware.db and regenerates docs/mac/Hardware.md.
func hardwarePull(r *Run, args []string) error {
	srcPath := ""
	if len(args) > 0 {
		srcPath = args[0]
	} else {
		for _, m := range []string{"/mnt/godeepdata", "/Volumes/GODEEPDATA"} {
			p := filepath.Join(m, settings.File)
			if _, err := os.Stat(p); err == nil {
				srcPath = p
				break
			}
		}
	}
	if srcPath == "" {
		return errors.New("hardware pull: GODEEPDATA godeep.db not found (pass path as argument)")
	}
	var merged int
	if err := openSQLiteFile(srcPath, false, func(srcDB *sqlite3.Conn) error {
		return openSQLiteFile(r.Path(hardwareDB), true, func(dstDB *sqlite3.Conn) error {
			var err error
			merged, err = machw.MergeFromLiveDB(r.ctx, dstDB, srcDB)
			return err
		})
	}); err != nil {
		return err
	}
	fmt.Printf("hardware: pulled %d updated row(s) from %s into %s\n", merged, strings.TrimSpace(srcPath), hardwareDB)
	return hardwareRenderMD(r)
}
