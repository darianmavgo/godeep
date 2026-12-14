package sh

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/ncruces/go-sqlite3"

	macdocs "godeep/docs/mac"
	"godeep/kernel/proc"
	"godeep/kernel/vfs"
	"godeep/pkg/machw"
	"godeep/pkg/settings"
	"godeep/pkg/sqlvfs"
)

func init() {
	builtins["hw"] = builtin{
		usage: "hw [summary | -all | -security | -cat CAT | -status STATUS | -q TEXT | trace [DEVICE] | demo [TARGET|list|all] | test [TARGET] | sync]: review, test, and demo the 1-to-1 MacBook Pro M1 Pro hardware SQLite table (/Volumes/GODEEPDATA/godeep/godeep.db)",
		run:   hwCmd,
	}
}

// hwTrace prints driver log lines stored on the last flush (hw_trace).
// With no device, it prints the newest boot. The last line is the step
// a driver reached, including one that is still starting.
func hwTrace(ctx context.Context, env Env, db *sqlite3.Conn, args []string) error {
	device := ""
	if len(args) > 0 {
		device = args[0]
	}
	if len(args) > 1 {
		return errors.New("usage: hw trace [device]")
	}
	rows, err := machw.QueryTraces(ctx, db, "", device, 400)
	if err != nil {
		return err
	}
	out := env.out()
	if len(rows) == 0 {
		fmt.Fprintln(out, "hw trace: no driver lines for this boot")
		return nil
	}
	tw := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "MS\tDEVICE\tLINE")
	for _, r := range rows {
		fmt.Fprintf(tw, "%d\t%s\t%s\n", r.TMS, r.Device, r.Line)
	}
	_ = tw.Flush()
	fmt.Fprintf(out, "\nboot %s, %d line(s) (hw_trace in /Volumes/GODEEPDATA/godeep/godeep.db)\n", rows[0].BootID, len(rows))
	return nil
}

func hwCmd(ctx context.Context, env Env, p *proc.Proc, args []string) error {
	if env.FS == nil {
		return fmt.Errorf("hw: no filesystem")
	}
	vol, err := env.FS.Open(ctx, "GODEEPDATA")
	if err != nil {
		return fmt.Errorf("hw: open GODEEPDATA: %w", err)
	}
	if w, ok := vol.(vfs.Writable); ok && vfs.IsWritable(vol) {
		_ = w.Mkdir("godeep")
	}
	sv, err := sqlvfs.Register(vol)
	if err != nil {
		return err
	}
	defer sv.Close()
	db, err := sqlite3.Open(sv.URI(settings.File))
	if err != nil {
		return fmt.Errorf("hw: open godeep.db: %w", err)
	}
	defer db.Close()
	db.SetInterrupt(ctx)

	// Ensure mac_hardware + summary/security views exist and are seeded.
	seedRows, err := machw.LoadRowsFromBytes(ctx, macdocs.HardwareDB)
	if err != nil {
		return fmt.Errorf("hw: load embedded baseline: %w", err)
	}
	if vfs.IsWritable(vol) {
		if err := db.Exec("BEGIN IMMEDIATE"); err == nil {
			if serr := machw.SeedFromRows(ctx, db, seedRows); serr != nil {
				_ = db.Exec("ROLLBACK")
				return serr
			}
			if cerr := db.Exec("COMMIT"); cerr != nil {
				return cerr
			}
		}
	}

	if len(args) > 0 {
		switch args[0] {
		case "demo":
			return hwDemo(ctx, env, p, db, args[1:])
		case "test":
			return hwTest(ctx, env, db, vfs.IsWritable(vol), args[1:])
		case "trace":
			return hwTrace(ctx, env, db, args[1:])
		}
	}

	var showAll, showSummary bool
	var f machw.Filter
	doSync := false
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "summary":
			showSummary = true
		case "sync":
			doSync = true
		case "-all", "--all", "-a":
			showAll = true
		case "-security", "--security", "-sec":
			f.SecurityOnly = true
		case "-cat", "--cat":
			if i+1 >= len(args) {
				return fmt.Errorf("hw: -cat requires a category name")
			}
			i++
			f.Category = args[i]
		case "-status", "--status":
			if i+1 >= len(args) {
				return fmt.Errorf("hw: -status requires a status (confirmed|failed|starting|no_driver|wont_build|disabled|untested)")
			}
			i++
			f.Status = args[i]
		case "-q", "--q":
			if i+1 >= len(args) {
				return fmt.Errorf("hw: -q requires a search term")
			}
			i++
			f.Search = args[i]
		default:
			if strings.HasPrefix(args[i], "-") {
				return fmt.Errorf("hw: unknown flag %q (usage: %s)", args[i], builtins["hw"].usage)
			}
			f.Search = args[i]
		}
	}

	out := env.out()
	if doSync {
		isM1 := runtime.GOOS == "godeep" && env.DeviceTree != nil &&
			(env.DeviceTree.Compatible("apple,j316s") || env.DeviceTree.Compatible("apple,t6000"))
		if !isM1 {
			fmt.Fprintln(out, "hw sync: live hardware confirmation only runs on a native Apple M1 Pro boot (godeep.db baseline is up to date)")
			return nil
		}
		if !vfs.IsWritable(vol) {
			return fmt.Errorf("hw sync: GODEEPDATA is read-only")
		}
		now := time.Now().UTC()
		if env.Clock != nil {
			now = env.Clock.Now().UTC()
		}
		if err := db.Exec("BEGIN IMMEDIATE"); err != nil {
			return err
		}
		n, err := machw.SyncLive(ctx, db, machw.BootInfo{
			BootID:     fmt.Sprintf("manual-%d", now.UnixNano()),
			Timestamp:  now.Format("2006-01-02 15:04"),
			NumCores:   runtime.GOMAXPROCS(0),
			AppleM1:    true,
			DeviceTree: env.DeviceTree,
			Statuses:   env.Dev.List(),
		})
		if err != nil {
			_ = db.Exec("ROLLBACK")
			return err
		}
		if err := db.Exec("COMMIT"); err != nil {
			return err
		}
		fmt.Fprintf(out, "hw sync: updated %d built-in hardware row(s) in GODEEPDATA:godeep/godeep.db\n", n)
		return nil
	}

	hasFilter := showAll || f.SecurityOnly || f.Category != "" || f.Status != "" || f.Search != ""
	if showSummary || !hasFilter {
		sum, err := machw.QuerySummary(ctx, db)
		if err != nil {
			return err
		}
		tw := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
		fmt.Fprintln(tw, "CATEGORY\tTOTAL\tCONFIRMED\tFAILED\tNO_DRIVER\tWONT_BUILD\tDISABLED\tUNTESTED\tTESTS_PASS\tDEMOS_READY")
		var tot, conf, fail, nd, wb, dis, un, tp, dr int
		for _, s := range sum {
			fmt.Fprintf(tw, "%s\t%d\t%d\t%d\t%d\t%d\t%d\t%d\t%d\t%d\n",
				s.Category, s.Total, s.Confirmed, s.Failed, s.NoDriver, s.WontBuild, s.Disabled, s.Untested, s.TestsPassed, s.DemosReady)
			tot += s.Total
			conf += s.Confirmed
			fail += s.Failed
			nd += s.NoDriver
			wb += s.WontBuild
			dis += s.Disabled
			un += s.Untested
			tp += s.TestsPassed
			dr += s.DemosReady
		}
		fmt.Fprintf(tw, "TOTAL\t%d\t%d\t%d\t%d\t%d\t%d\t%d\t%d\t%d\n", tot, conf, fail, nd, wb, dis, un, tp, dr)
		_ = tw.Flush()
		fmt.Fprintln(out, "\nUse: hw -all | hw -security | hw -cat <cat> | hw -status <status> | hw -q <text> | hw trace [device] | hw demo [list|all|<name>] | hw test [<cat>] | hw sync")
		return nil
	}

	rows, err := machw.QueryRows(ctx, db, f)
	if err != nil {
		return err
	}
	tw := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "STATUS\tCAT\tNAME\tTEST\tDEMO\tDRIVER\tCONFIRMED")
	for _, r := range rows {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
			r.BootStatus, r.Category, r.Name, r.TestStatus, r.DemoCmd, r.GoDeepDriver, r.ConfirmedAt)
	}
	_ = tw.Flush()
	fmt.Fprintf(out, "\n%d hardware node(s) shown (SQLite table: mac_hardware in /Volumes/GODEEPDATA/godeep/godeep.db)\n", len(rows))
	return nil
}
