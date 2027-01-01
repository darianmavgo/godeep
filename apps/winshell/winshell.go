// Package winshell registers GoDeep's unified `winshell` program across every
// target (bare metal, Parallels, hosted macOS/Linux/Windows; skill: one-app).
//
// All logic and persistent state live in pkg/winshell and godeep.db. On Windows
// hosts it drives real Win32/NT/DWM/Core Audio/NTFS $MFT APIs; on non-Windows
// targets the command remains available for inspection, journal queries, and
// pure-Go launcher/calc/layout planning while explaining which host operations
// require Windows.
package winshell

import (
	"context"
	"fmt"
	"io"
	"strconv"
	"strings"
	"text/tabwriter"

	"godeep/apps/cliphist"
	"godeep/kernel/proc"
	"godeep/kernel/prog"
	"godeep/pkg/settings"
	ws "godeep/pkg/winshell"
)

const Usage = "winshell [status | search QUERY | index [PATH] | du [PATH] | ps [--eco] | eco on|off|apply|restore | kill PID | tile [dwindle|master|grid|restore] | snap ZONE | windows | startup | boot | recycle | quick [vol N|mute|nightlight on|off] | bar [top|bottom|dock|restore] | try [MIN|stop] | ifeo EXE on|off | clip [list|sync] | journal [list|rollback]]: Windows 11 shell upgrades driven by GoDeep"

func init() {
	prog.Register(prog.Program{
		Name:  "winshell",
		Usage: Usage,
		Main:  Run,
	})
}

// Run is the built-in GoDeep program entry point for `winshell`.
func Run(ctx context.Context, p *proc.Proc) error {
	return RunWith(ctx, ws.Default(), nil, p.Args, p.Stdout)
}

// RunWith executes a winshell subcommand against mgr and st, writing output to w.
func RunWith(ctx context.Context, mgr *ws.Manager, st *settings.Store, args []string, w io.Writer) error {
	if ctx != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	if mgr == nil {
		mgr = ws.Default()
	}
	if st != nil {
		mgr.AttachStore(ctx, st)
	}
	if len(args) == 0 {
		args = []string{"status"}
	}

	sub := strings.ToLower(strings.TrimSpace(args[0]))
	rest := args[1:]

	switch sub {
	case "-h", "--help", "help":
		fmt.Fprintln(w, Usage)
		return nil

	case "status":
		return cmdStatus(ctx, mgr, w)

	case "search", "find":
		q := strings.Join(rest, " ")
		return cmdSearch(mgr, q, w)

	case "index":
		root := ""
		if len(rest) > 0 {
			root = rest[0]
		}
		n, method, err := mgr.RefreshIndex(ctx, root, 150000)
		if err != nil {
			return err
		}
		fmt.Fprintf(w, "indexed %d entries via %s\n", n, method)
		return nil

	case "du", "disk":
		root := ""
		if len(rest) > 0 {
			root = rest[0]
		}
		rep, err := ws.ScanDiskUsage(ctx, root, 20)
		if err != nil {
			return err
		}
		return formatDiskReport(w, rep)

	case "ps", "procs":
		ecoOnly := len(rest) > 0 && (rest[0] == "--eco" || rest[0] == "eco")
		return cmdProcs(ecoOnly, w)

	case "eco", "speed":
		return cmdEco(ctx, mgr, rest, w)

	case "kill":
		if len(rest) == 0 {
			return fmt.Errorf("usage: winshell kill PID")
		}
		pid, err := strconv.ParseUint(rest[0], 10, 32)
		if err != nil {
			return fmt.Errorf("winshell kill: bad pid %q", rest[0])
		}
		if err := ws.KillProcess(uint32(pid)); err != nil {
			return err
		}
		fmt.Fprintf(w, "terminated pid %d\n", pid)
		return nil

	case "windows", "wins":
		return cmdWindows(w)

	case "tile":
		return cmdTile(mgr, rest, w)

	case "snap":
		if len(rest) == 0 {
			return fmt.Errorf("usage: winshell snap left|right|top|bottom|tl|tr|bl|br|max")
		}
		zone := ws.SnapZone(strings.ToLower(rest[0]))
		if err := ws.SnapForegroundWindow(zone, mgr.Config().TileGapPx); err != nil {
			return err
		}
		fmt.Fprintf(w, "snapped active window -> %s\n", zone)
		return nil

	case "startup":
		return cmdStartup(w)

	case "boot":
		return cmdBoot(w)

	case "recycle", "trash":
		return cmdRecycle(w)

	case "quick":
		return cmdQuick(ctx, mgr, rest, w)

	case "bar":
		return cmdBar(ctx, mgr, rest, w)

	case "try":
		return cmdTry(ctx, mgr, rest, w)

	case "ifeo":
		return cmdIFEO(ctx, mgr, rest, w)

	case "clip":
		return cmdClip(ctx, st, rest, w)

	case "journal":
		return cmdJournal(ctx, mgr, rest, w)

	default:
		return fmt.Errorf("winshell: unknown subcommand %q\n%s", sub, Usage)
	}
}

func cmdStatus(ctx context.Context, mgr *ws.Manager, w io.Writer) error {
	st := mgr.Status(ctx)
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	fmt.Fprintf(tw, "Platform\t%s (Windows host: %v)\n", st.Platform, st.Supported)
	fmt.Fprintf(tw, "RAM\t%d%% used (%d MB free / %d MB total)\n", st.Perf.RAMUsedPct, st.Perf.AvailRAMMB, st.Perf.TotalRAMMB)
	if st.Perf.BatteryPct >= 0 {
		power := "Battery"
		if st.Perf.OnACPower {
			power = "AC"
		}
		fmt.Fprintf(tw, "Battery\t%d%% (%s)\n", st.Perf.BatteryPct, power)
	} else {
		fmt.Fprintf(tw, "Power\tAC / Desktop\n")
	}
	if st.Audio.Available {
		muted := ""
		if st.Audio.Muted {
			muted = " [MUTED]"
		}
		fmt.Fprintf(tw, "Audio\t%d%%%s (%s)\n", st.Audio.VolumePct, muted, st.Audio.DeviceName)
	}
	fmt.Fprintf(tw, "Monitors\t%d\n", len(st.Monitors))
	fmt.Fprintf(tw, "Tileable Windows\t%d (mode=%s, gap=%dpx)\n", st.WindowCount, st.Config.TileMode, st.Config.TileGapPx)
	fmt.Fprintf(tw, "Fullscreen Brake\t%s (suppress=%v)\n", st.Fullscreen.Kind, st.Fullscreen.Suppress)
	fmt.Fprintf(tw, "EcoQoS Quiet\t%v (%d throttled)\n", st.Config.QuietMinimized, st.EcoActiveCount)
	fmt.Fprintf(tw, "Bar Overlay\tenabled=%v edge=%s native_desktop=%v\n", st.Config.BarEnabled, st.Config.BarEdge, st.Config.NativeDesktop)
	fmt.Fprintf(tw, "Try Mode\tactive=%v (%s)\n", st.TryMode.Active, st.TryMode.RestoreNote)
	fmt.Fprintf(tw, "File Index\t%d entries (%s)\n", st.IndexedFiles, st.IndexMethod)
	fmt.Fprintf(tw, "Journal Entries\t%d reversible changes recorded\n", st.JournalCount)
	fmt.Fprintf(tw, "Host Hooks\trunning=%v\n", st.HooksRunning)
	return tw.Flush()
}

func cmdSearch(mgr *ws.Manager, q string, w io.Writer) error {
	hits := mgr.Search(q, 25)
	if len(hits) == 0 {
		fmt.Fprintln(w, "(no matches)")
		return nil
	}
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "KIND\tTITLE\tSUBTITLE\tACTION")
	for _, h := range hits {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", h.Kind, h.Title, h.Subtitle, h.Action)
	}
	return tw.Flush()
}

func formatDiskReport(w io.Writer, rep ws.DiskReport) error {
	fmt.Fprintf(w, "Disk Usage: %s  (%s · %d files · %s · %d ms)\n\n",
		rep.Root, rep.Method, rep.TotalFiles, ws.FormatBytes(rep.TotalBytes), rep.ElapsedMs)
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "TOP DIRECTORIES\tSIZE\tSHARE\tFILES")
	for _, d := range rep.TopDirs {
		fmt.Fprintf(tw, "%s\t%s\t%.1f%%\t%d\n", d.Path, ws.FormatBytes(d.Bytes), d.Percent, d.Files)
	}
	fmt.Fprintln(tw, "\nTOP FILES\tSIZE\tSHARE\t")
	for _, f := range rep.TopFiles {
		fmt.Fprintf(tw, "%s\t%s\t%.1f%%\t\n", f.Path, ws.FormatBytes(f.Bytes), f.Percent)
	}
	return tw.Flush()
}

func cmdProcs(ecoOnly bool, w io.Writer) error {
	procs := ws.ListProcesses()
	if len(procs) == 0 {
		fmt.Fprintln(w, "(no host processes available on this target)")
		return nil
	}
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "PID\tNAME\tRAM_MB\tTHREADS\tCPU_S\tPROTECTED")
	shown := 0
	for _, p := range procs {
		if ecoOnly && !p.EcoQoS {
			continue
		}
		fmt.Fprintf(tw, "%d\t%s\t%.1f\t%d\t%.1f\t%v\n", p.PID, p.Name, p.WorkingSetMB, p.Threads, p.CPUTimeSec, p.Protected)
		shown++
		if shown >= 40 {
			break
		}
	}
	return tw.Flush()
}

func cmdEco(ctx context.Context, mgr *ws.Manager, rest []string, w io.Writer) error {
	act := "apply"
	if len(rest) > 0 {
		act = strings.ToLower(rest[0])
	}
	switch act {
	case "on":
		_, _ = mgr.UpdateConfig(ctx, func(c *ws.ShellConfig) { c.QuietMinimized = true })
		th, re := mgr.ApplyEcoPass()
		fmt.Fprintf(w, "EcoQoS quiet-minimized enabled (throttled=%d restored=%d)\n", th, re)
	case "off", "restore":
		_, _ = mgr.UpdateConfig(ctx, func(c *ws.ShellConfig) { c.QuietMinimized = false })
		n := mgr.RestoreAllEco()
		fmt.Fprintf(w, "EcoQoS quiet-minimized disabled (restored %d processes)\n", n)
	case "apply":
		th, re := mgr.ApplyEcoPass()
		fmt.Fprintf(w, "EcoQoS pass complete (throttled=%d restored=%d)\n", th, re)
	default:
		return fmt.Errorf("usage: winshell eco on|off|apply|restore")
	}
	return nil
}

func cmdWindows(w io.Writer) error {
	wins := ws.EnumWindows()
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "HWND\tPID\tPROCESS\tMONITOR\tRECT\tTITLE")
	for _, win := range wins {
		if !ws.IsTileable(win) {
			continue
		}
		fmt.Fprintf(tw, "0x%x\t%d\t%s\t%s\t%dx%d\t%s\n",
			win.HWND, win.PID, win.ProcessName, win.MonitorID, win.Bounds.Width(), win.Bounds.Height(), win.Title)
	}
	return tw.Flush()
}

func cmdTile(mgr *ws.Manager, rest []string, w io.Writer) error {
	arg := ""
	if len(rest) > 0 {
		arg = strings.ToLower(rest[0])
	}
	if arg == "restore" || arg == "undo" {
		if err := ws.RestoreTilePlacements(); err != nil {
			return err
		}
		fmt.Fprintln(w, "restored previous window placements")
		return nil
	}
	mode := ws.TileMode(arg)
	n, err := mgr.TileCurrentMonitor(mode)
	if err != nil {
		return err
	}
	fmt.Fprintf(w, "tiled %d windows (%s)\n", n, mode)
	return nil
}

func cmdStartup(w io.Writer) error {
	entries := ws.ReadStartupEntries()
	if len(entries) == 0 {
		fmt.Fprintln(w, "(no startup entries)")
		return nil
	}
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "SCOPE\tNAME\tCOMMAND")
	for _, e := range entries {
		fmt.Fprintf(tw, "%s\t%s\t%s\n", e.Scope, e.Name, e.Command)
	}
	return tw.Flush()
}

func cmdBoot(w io.Writer) error {
	diags := ws.ReadBootDiagnostics(10)
	if len(diags) == 0 {
		fmt.Fprintln(w, "(no Diagnostics-Performance boot events found)")
		return nil
	}
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "TIME\tTOTAL_MS\tMAIN_MS\tPOST_MS\tSUMMARY")
	for _, d := range diags {
		fmt.Fprintf(tw, "%s\t%d\t%d\t%d\t%s\n", d.Time, d.BootTimeMs, d.MainPathMs, d.PostBootMs, d.Summary)
	}
	return tw.Flush()
}

func cmdRecycle(w io.Writer) error {
	items := ws.ReadRecycleBin()
	if len(items) == 0 {
		fmt.Fprintln(w, "Recycle Bin is empty (or unavailable on this target)")
		return nil
	}
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "DELETED\tSIZE\tORIGINAL_PATH")
	for _, it := range items {
		fmt.Fprintf(tw, "%s\t%s\t%s\n", it.DeletedAt, ws.FormatBytes(it.SizeBytes), it.OriginalPath)
	}
	return tw.Flush()
}

func cmdQuick(ctx context.Context, mgr *ws.Manager, rest []string, w io.Writer) error {
	if len(rest) == 0 {
		a := ws.GetAudioState()
		p := ws.QuerySystemPerf()
		fmt.Fprintf(w, "Volume: %d%% (muted=%v, available=%v)\n", a.VolumePct, a.Muted, a.Available)
		fmt.Fprintf(w, "RAM: %d%% used (%d MB free) · Battery: %d%% (AC=%v)\n", p.RAMUsedPct, p.AvailRAMMB, p.BatteryPct, p.OnACPower)
		fmt.Fprintf(w, "Night Light: %v (warmth=%d%%)\n", mgr.Config().NightLightOn, mgr.Config().NightLightWarm)
		return nil
	}
	switch strings.ToLower(rest[0]) {
	case "vol", "volume":
		if len(rest) < 2 {
			return fmt.Errorf("usage: winshell quick vol 0..100")
		}
		v, err := strconv.Atoi(rest[1])
		if err != nil {
			return err
		}
		if err := ws.SetMasterVolume(v); err != nil {
			return err
		}
		fmt.Fprintf(w, "master volume set to %d%%\n", v)
	case "mute":
		muted, err := ws.ToggleMute()
		if err != nil {
			return err
		}
		fmt.Fprintf(w, "master mute=%v\n", muted)
	case "nightlight", "night":
		on := len(rest) < 2 || strings.ToLower(rest[1]) == "on"
		warm := mgr.Config().NightLightWarm
		if len(rest) >= 3 {
			if v, err := strconv.Atoi(rest[2]); err == nil {
				warm = v
			}
		}
		if err := ws.SetNightLight(on, warm); err != nil {
			return err
		}
		_, _ = mgr.UpdateConfig(ctx, func(c *ws.ShellConfig) {
			c.NightLightOn = on
			c.NightLightWarm = warm
		})
		fmt.Fprintf(w, "night light=%v (warmth=%d%%)\n", on, warm)
	default:
		return fmt.Errorf("usage: winshell quick [vol N|mute|nightlight on|off [WARMTH]]")
	}
	return nil
}

func cmdBar(ctx context.Context, mgr *ws.Manager, rest []string, w io.Writer) error {
	if len(rest) == 0 {
		c := mgr.Config()
		fmt.Fprintf(w, "bar enabled=%v edge=%s height=%dpx native_desktop=%v\n", c.BarEnabled, c.BarEdge, c.BarHeightPx, c.NativeDesktop)
		return nil
	}
	switch strings.ToLower(rest[0]) {
	case "top", "bottom", "dock":
		edge := ws.BarEdge(strings.ToLower(rest[0]))
		_, _ = mgr.UpdateConfig(ctx, func(c *ws.ShellConfig) {
			c.BarEnabled = true
			c.BarEdge = edge
		})
		fmt.Fprintf(w, "bar edge set to %s (persisted in godeep.db)\n", edge)
	case "off", "restore":
		_, _ = mgr.UpdateConfig(ctx, func(c *ws.ShellConfig) { c.BarEnabled = false })
		_ = mgr.RestoreDesktopShell(ctx)
		fmt.Fprintln(w, "restored Windows taskbar and work areas")
	default:
		return fmt.Errorf("usage: winshell bar [top|bottom|dock|restore]")
	}
	return nil
}

func cmdTry(ctx context.Context, mgr *ws.Manager, rest []string, w io.Writer) error {
	if len(rest) > 0 && (strings.ToLower(rest[0]) == "stop" || strings.ToLower(rest[0]) == "off") {
		st := mgr.StopTryMode(ctx)
		fmt.Fprintln(w, st.RestoreNote)
		return nil
	}
	mins := 15
	if len(rest) > 0 {
		if n, err := strconv.Atoi(rest[0]); err == nil && n > 0 {
			mins = n
		}
	}
	st, err := mgr.StartTryMode(ctx, mins, mgr.Config().BarEdge, true)
	if err != nil {
		return err
	}
	fmt.Fprintln(w, st.RestoreNote)
	return nil
}

func cmdIFEO(ctx context.Context, mgr *ws.Manager, rest []string, w io.Writer) error {
	if len(rest) < 2 {
		return fmt.Errorf("usage: winshell ifeo <taskmgr.exe|notepad.exe|calc.exe> <on|off>")
	}
	exe := rest[0]
	if !strings.HasSuffix(strings.ToLower(exe), ".exe") {
		exe += ".exe"
	}
	enable := strings.ToLower(rest[1]) == "on"
	cmd := "GoDeepUI.exe --page winshell"
	if err := ws.SetIFEORedirect(ctx, mgr.Journal(), exe, cmd, enable); err != nil {
		return err
	}
	fmt.Fprintf(w, "IFEO redirect for %s set to enabled=%v (journaled in godeep.db)\n", exe, enable)
	return nil
}

func cmdClip(ctx context.Context, st *settings.Store, rest []string, w io.Writer) error {
	store := cliphist.NewStore(st)
	if len(rest) > 0 && strings.ToLower(rest[0]) == "sync" {
		txt, err := ws.ReadClipboardText()
		if err != nil {
			return err
		}
		if strings.TrimSpace(txt) != "" {
			_, _ = store.Add(ctx, txt)
			fmt.Fprintf(w, "captured clipboard text (%d chars) into godeep.db\n", len(txt))
		} else {
			fmt.Fprintln(w, "clipboard is empty")
		}
		return nil
	}
	return cliphist.RunWithStore(ctx, store, rest, w)
}

func cmdJournal(ctx context.Context, mgr *ws.Manager, rest []string, w io.Writer) error {
	if len(rest) > 0 && strings.ToLower(rest[0]) == "rollback" {
		comp := ""
		if len(rest) > 1 {
			comp = rest[1]
		}
		n, warns, err := ws.RollbackJournal(ctx, mgr.Journal(), comp)
		if err != nil {
			return err
		}
		fmt.Fprintf(w, "rolled back %d journal entries\n", n)
		for _, warn := range warns {
			fmt.Fprintf(w, "  warning: %s\n", warn)
		}
		return nil
	}
	entries, err := mgr.Journal().List(ctx)
	if err != nil {
		return err
	}
	if len(entries) == 0 {
		fmt.Fprintln(w, "journal is empty (Windows untouched)")
		return nil
	}
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "SEQ\tCOMPONENT\tKIND\tTARGET\tOLD\tNEW")
	for _, e := range entries {
		fmt.Fprintf(tw, "%d\t%s\t%s\t%s\t%s\t%s\n", e.Seq, e.Component, e.Kind, e.Target, e.OldString, e.NewString)
	}
	return tw.Flush()
}
