package kernel

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/ncruces/go-sqlite3"

	"godeep/apps/sh"
	"godeep/apps/wasm"
	macdocs "godeep/docs/mac"
	"godeep/fs/memfs"
	"godeep/kernel/block"
	"godeep/kernel/dev"
	"godeep/kernel/fdt"
	"godeep/kernel/klog"
	"godeep/kernel/proc"
	"godeep/kernel/vfs"
	"godeep/pkg/machw"
	"godeep/pkg/settings"
	"godeep/pkg/sqlvfs"
)

// logd saves the kernel log to a FAT32 partition with a given label (the
// Mac's GODEEPDATA), so a boot can be read afterwards from macOS instead of
// photographed: godeep/log.txt is this boot (rewritten every LogEvery while
// it grows, and on halt), godeep/log.prev.txt the one before.
const (
	LogEvery = 5 * time.Second
	logDir   = "godeep"
	logFile  = "godeep/log.txt"
	logPrev  = "godeep/log.prev.txt"
	logCrash = "godeep/crash.txt" // the last output of a boot that didn't halt cleanly
	// consoleFile is everything the console printed this boot, as plain
	// UTF-8 (klog.Tape, up to klog.TapeSize): the boot screen hides it
	// from the screen, so this is where it is read. consolePrev: the boot before.
	consoleFile = "godeep/console.txt"
	consolePrev = "godeep/console.prev.txt"
	// logFind is how often logd looks for the disk until it has found it,
	// so the boot's log and godeep.db reach it as soon as the disk is ready.
	logFind    = 100 * time.Millisecond
	logTimeout = 3 * time.Second
)

type logSaver struct {
	label      string
	mgr        *dev.Manager
	fs         *vfs.NS
	log        *klog.Log
	tape       *klog.Tape // the console's text, saved as consoleFile (nil: none)
	crash      []byte     // written once as logCrash (nil: none)
	deviceTree *fdt.Node  // parsed boot FDT (nil on hosted)
	clock      func() time.Time
	bootID     string // unique per boot session for mac_hardware boot_count

	mu        sync.Mutex
	vol       string // the partition found ("nvme0p2")
	rotated   bool
	saved     int   // log bytes (ever) at the last write
	taped     int64 // tape bytes (ever) at the last write
	hwSig     string
	traced    int               // absolute klog offset already copied into hw_trace
	lastTrace map[string]string // device → latest d.Logf line this boot
}

func startLogd(ctx context.Context, tab *proc.Table, s *logSaver) {
	tab.Spawn(ctx, 0, proc.Spec{Name: "logd", Main: func(ctx context.Context, p *proc.Proc) error {
		// Every logFind until the disk is there and the first save made
		// it (the boot's log so far, at once), then every LogEvery.
		every := logFind
		t := time.NewTicker(every)
		defer t.Stop()
		discovered := map[string]bool{}
		for {
			hadData := false
			if v, err := s.fs.Open(ctx, s.label); err == nil && v.Type() != "memfs" {
				hadData = true
			}
			if mountLabeled(ctx, s.mgr, s.fs, s.label, s.log) && !hadData {
				mountDocumentsAndSeed(ctx, s.fs, s.label, s.log)
			}
			mountLabeled(ctx, s.mgr, s.fs, "BOOTGODEEP1", s.log)
			discoverFriendlyVolumes(ctx, s.mgr, s.fs, s.log, discovered)
			if s.save(ctx) == nil && every != LogEvery {
				every = LogEvery
				t.Reset(every)
			}
			select {
			case <-ctx.Done():
				return nil
			case <-t.C:
			}
		}
	}})
}

// dataWait is how long the boot waits for the disk with GODEEPDATA (the Mac's is
// there 0.1 s after the start). What starts later reads its settings from it.
const dataWait = 500 * time.Millisecond

// standIn is the volume in memory that has GODEEPDATA's name until the disk is up.
type standIn struct{ *memfs.FS }

func isStandIn(v vfs.Volume) bool { _, ok := v.(standIn); return ok }

var errNoDisk = errors.New("the disk isn't there yet")

// waitLabeled is mountLabeled, and waits for a disk whose driver is starting.
func waitLabeled(ctx context.Context, mgr *dev.Manager, fs *vfs.NS, label string, most time.Duration) bool {
	for end := time.Now().Add(most); ; {
		pending, _ := sh.StorageBootState(mgr)
		if mountLabeled(ctx, mgr, fs, label, nil) {
			return true
		}
		if !pending || time.Now().After(end) {
			return false
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(5 * time.Millisecond):
		}
	}
}

// mountLabeled finds a partition with the given volume label or friendly name
// (writable or read-only) and mounts it into fs under label if a real disk
// volume isn't already mounted there.
func mountLabeled(ctx context.Context, mgr *dev.Manager, fs *vfs.NS, label string, log *klog.Log) bool {
	if label == "" || mgr == nil || fs == nil {
		return false
	}
	if v, err := fs.Open(ctx, label); err == nil && v.Type() != "memfs" {
		return true
	}
	for name, d := range vfs.Disks(mgr) {
		parts, _, err := block.Partitions(ctx, d)
		if err != nil {
			continue
		}
		for _, p := range parts {
			matched := block.FAT32Label(ctx, p) == label
			if !matched {
				if fsType, fsLabel, err := vfs.Identify(ctx, p); err == nil {
					matched = vfs.FriendlyName(p, fsType, fsLabel) == label
				}
			}
			if matched {
				volName := fmt.Sprintf("%sp%d", name, p.Index)
				v, err := fs.Open(ctx, volName)
				if err != nil {
					continue
				}
				fs.Mount(label, v)
				if log != nil {
					log.Printf("vfs: mounted %s on %s", volName, vfs.MountPoint(label))
				}
				return true
			}
		}
	}
	return false
}

// discoverFriendlyVolumes logs newly discovered readable block partitions using
// their collision-free vfs.FriendlyName and warms fs's friendly-name alias table.
func discoverFriendlyVolumes(ctx context.Context, mgr *dev.Manager, fs *vfs.NS, log *klog.Log, seen map[string]bool) {
	if mgr == nil || fs == nil {
		return
	}
	disks := vfs.Disks(mgr)
	names := make([]string, 0, len(disks))
	for name := range disks {
		names = append(names, name)
	}
	sort.Strings(names)
	added := false
	used := map[string]bool{}
	for _, name := range names {
		d := disks[name]
		parts, _, err := block.Partitions(ctx, d)
		if err != nil {
			continue
		}
		for _, p := range parts {
			raw := fmt.Sprintf("%sp%d", name, p.Index)
			if seen[raw] {
				continue
			}
			seen[raw] = true
			fsType, fsLabel, err := vfs.Identify(ctx, p)
			if err != nil {
				continue
			}
			friendly := vfs.UniqueFriendlyName(vfs.FriendlyName(p, fsType, fsLabel), raw, used)
			used[friendly] = true
			added = true
			if log != nil {
				log.Printf("vfs: discovered %s (%s) as %s", raw, fsType, vfs.MountPoint(friendly))
			}
		}
	}
	if added {
		_ = fs.Names(ctx)
	}
}

// mountDocumentsAndSeed exposes <dataLabel>:/Documents as the top-level
// /Documents volume and seeds default environment variables and standard paths in
// <dataLabel>:godeep/godeep.db once writable storage is present.
func mountDocumentsAndSeed(ctx context.Context, fs *vfs.NS, dataLabel string, log *klog.Log) {
	if fs == nil || dataLabel == "" {
		return
	}
	vol, err := fs.Open(ctx, dataLabel)
	if err != nil {
		return
	}
	if w, ok := vol.(vfs.Writable); ok && vfs.IsWritable(vol) {
		_ = w.Mkdir("Documents")
	}
	fs.Mount("Documents", vfs.SubVolume(vol, "Documents", "Documents"))
	if w, ok := vol.(vfs.Writable); ok && vfs.IsWritable(vol) {
		_ = w
		st := settings.Open(vol)
		if err := st.SeedDefaults(ctx); err != nil {
			if log != nil {
				log.Printf("settings: seed defaults: %v", err)
			}
			return
		}
		if err := wasm.Seed(ctx, st); err != nil && log != nil {
			log.Printf("wasm: seed: %v", err)
		}
		if runtime.GOOS == "godeep" {
			if m, err := st.Env(ctx); err == nil {
				for k, v := range m {
					_ = os.Setenv(k, v)
				}
			}
		}
		if err := seedHardwareTable(ctx, vol); err != nil && log != nil {
			log.Printf("machw: seed: %v", err)
		}
	}
}

// seedHardwareTable ensures mac_hardware (and its summary/security views) exist
// inside GODEEPDATA:godeep/godeep.db so both GoDeep OS (`hw`) and the native
// GoDeep apps (SQL/Table browser) can review the 1-to-1 M1 Pro hardware table.
func seedHardwareTable(ctx context.Context, vol vfs.Volume) error {
	rows, err := machw.LoadRowsFromBytes(ctx, macdocs.HardwareDB)
	if err != nil {
		return err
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
		return err
	}
	defer db.Close()
	db.SetInterrupt(ctx)
	if err := db.Exec("BEGIN IMMEDIATE"); err != nil {
		return err
	}
	if err := machw.SeedFromRows(ctx, db, rows); err != nil {
		_ = db.Exec("ROLLBACK")
		return err
	}
	return db.Exec("COMMIT")
}

// isAppleM1Tree reports whether root is the native Apple M1 Pro (t6000/j316s)
// bare-metal device tree.
func isAppleM1Tree(root *fdt.Node) bool {
	if runtime.GOOS != "godeep" || root == nil {
		return false
	}
	return root.Compatible("apple,j316s") || root.Compatible("apple,t6000")
}

// syncHardware updates mac_hardware in GODEEPDATA:godeep/godeep.db on real
// native Apple M1 Pro boots whenever devmgr's snapshot changes.
func (s *logSaver) syncHardware(ctx context.Context, vol vfs.Volume) {
	if !isAppleM1Tree(s.deviceTree) || s.mgr == nil || !vfs.IsWritable(vol) {
		return
	}
	statuses := s.mgr.List()
	var sb strings.Builder
	for _, st := range statuses {
		fmt.Fprintf(&sb, "%s=%s;", st.Name, st.State)
	}
	sig := sb.String()
	buf, dropped := s.log.Snapshot()
	devices := map[string]bool{}
	for _, st := range statuses {
		devices[st.Name] = true
	}
	lines, next := machw.DriverLinesSince(buf, dropped, s.traced, devices)
	if len(lines) == 0 && sig == s.hwSig {
		s.traced = next
		return
	}
	now := time.Now()
	if s.clock != nil {
		now = s.clock()
	}
	ts := now.UTC().Format("2006-01-02 15:04")
	if s.bootID == "" {
		s.bootID = fmt.Sprintf("%s-%d", ts, now.UnixNano())
	}
	rev := Commit
	if ch := s.deviceTree.Find("/chosen"); ch != nil {
		s1 := strings.TrimRight(string(ch.Props["asahi,m1n1-stage1-version"]), "\x00")
		s2 := strings.TrimRight(string(ch.Props["asahi,m1n1-stage2-version"]), "\x00")
		if s1 != "" || s2 != "" {
			rev = strings.TrimSpace(rev + " (" + s1 + "/" + s2 + ")")
		}
	}
	sv, err := sqlvfs.Register(vol)
	if err != nil {
		return
	}
	defer sv.Close()
	db, err := sqlite3.Open(sv.URI(settings.File))
	if err != nil {
		return
	}
	defer db.Close()
	db.SetInterrupt(ctx)
	if err := db.Exec("BEGIN IMMEDIATE"); err != nil {
		return
	}
	last, err := machw.AppendTraces(ctx, db, s.bootID, lines)
	if err != nil {
		_ = db.Exec("ROLLBACK")
		if s.log != nil {
			s.log.Printf("machw: trace: %v", err)
		}
		return
	}
	if s.lastTrace == nil {
		s.lastTrace = map[string]string{}
	}
	for dev, line := range last {
		s.lastTrace[dev] = line
	}
	n := 0
	if sig != s.hwSig {
		n, err = machw.SyncLive(ctx, db, machw.BootInfo{
			BootID:     s.bootID,
			Timestamp:  ts,
			Rev:        rev,
			NumCores:   runtime.GOMAXPROCS(0),
			AppleM1:    true,
			DeviceTree: s.deviceTree,
			Statuses:   statuses,
			LastLine:   s.lastTrace,
		})
	} else {
		n, err = machw.ApplyLastLines(db, ts, rev, last, statuses)
	}
	if err != nil {
		_ = db.Exec("ROLLBACK")
		if s.log != nil {
			s.log.Printf("machw: sync: %v", err)
		}
		return
	}
	if err := db.Exec("COMMIT"); err != nil {
		return
	}
	s.traced = next
	s.hwSig = sig
	if n > 0 && s.log != nil {
		s.log.Printf("machw: updated %d built-in hardware status rows in godeep.db", n)
	}
}

// find returns the volume to write to: a writable FAT32 partition labelled
// s.label ("" if there's none yet).
func (s *logSaver) find(ctx context.Context) string {
	for name, d := range vfs.Disks(s.mgr) {
		parts, _, err := block.Partitions(ctx, d)
		if err != nil {
			continue
		}
		for _, p := range parts {
			if block.Writable(p) && block.FAT32Label(ctx, p) == s.label {
				return fmt.Sprintf("%sp%d", name, p.Index)
			}
		}
	}
	return ""
}

// save writes the log if it changed. Errors are reported once in the log
// itself, which then makes the next save retry.
func (s *logSaver) save(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	b := s.log.Bytes()
	total := len(b) + s.log.Dropped() // grows even once the ring is full
	if total == s.saved && s.vol != "" && (s.tape == nil || s.tape.Total() == s.taped) {
		return nil
	}
	if s.vol == "" {
		if s.vol = s.find(ctx); s.vol == "" {
			return errors.New("no writable partition labelled " + s.label)
		}
		s.log.Printf("logd: saving the kernel log to %s:/%s", s.vol, logFile)
		b = s.log.Bytes()
		total = len(b) + s.log.Dropped()
	}
	v, err := s.fs.Open(ctx, s.vol)
	if err != nil {
		s.vol = ""
		return err
	}
	w, ok := v.(vfs.Writable)
	if !ok || !vfs.IsWritable(v) {
		s.vol = ""
		return fmt.Errorf("%s is not writable", s.vol)
	}
	if !s.rotated {
		w.Mkdir(logDir) // exists after the first boot
		w.Remove(logPrev)
		w.Rename(logFile, logPrev)
		if s.tape != nil {
			w.Remove(consolePrev)
			w.Rename(consoleFile, consolePrev)
		}
		s.rotated = true
	}
	if s.crash != nil {
		if err := w.WriteFile(logCrash, s.crash); err == nil {
			s.log.Printf("logd: the crashed boot's output saved as %s:/%s", s.vol, logCrash)
			s.crash = nil
		}
	}
	if err := w.WriteFile(logFile, b); err != nil {
		s.vol = "" // look again next time (the disk may have gone)
		return err
	}
	s.saved = total
	if s.tape != nil {
		if n := s.tape.Total(); n != s.taped {
			if err := w.WriteFile(consoleFile, s.tape.Bytes()); err != nil {
				s.vol = ""
				return err
			}
			s.taped = n
		}
	}
	s.syncHardware(ctx, v)
	return nil
}

// flush is the last save before a shutdown stops the disk's driver.
func (s *logSaver) flush() {
	ctx, cancel := context.WithTimeout(context.Background(), logTimeout)
	defer cancel()
	if err := s.save(ctx); err != nil && s.vol != "" {
		s.log.Printf("logd: last save failed: %v", err)
	}
}
