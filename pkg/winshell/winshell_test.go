package winshell

import (
	"context"
	"encoding/binary"
	"strings"
	"testing"
	"time"
	"unicode/utf16"
)

func TestPlanTileAndDWMInvisibleBorder(t *testing.T) {
	work := Rect{Left: 0, Top: 38, Right: 1920, Bottom: 1080}
	wins := []WindowInfo{
		{
			HWND: 1, PID: 100, Title: "Editor", ClassName: "Chrome_WidgetWin_1", ProcessName: "code.exe",
			Bounds:        Rect{Left: 93, Top: 100, Right: 907, Bottom: 707},
			ExtendedFrame: Rect{Left: 100, Top: 100, Right: 900, Bottom: 700}, // 7px Win11 border L/R/B
		},
		{
			HWND: 2, PID: 200, Title: "Terminal", ClassName: "CASCADIA_HOSTING_WINDOW_CLASS", ProcessName: "WindowsTerminal.exe",
			Bounds:        Rect{Left: 100, Top: 100, Right: 900, Bottom: 700},
			ExtendedFrame: Rect{Left: 100, Top: 100, Right: 900, Bottom: 700},
		},
		// Must be filtered out:
		{HWND: 3, PID: 300, Title: "Ghost", ClassName: "ForegroundStaging", ProcessName: "explorer.exe", Bounds: Rect{0, 0, 800, 600}},
		{HWND: 4, PID: 400, Title: "WSLg", ClassName: "RAIL_WINDOW", ProcessName: "msrdc.exe", Bounds: Rect{0, 0, 800, 600}},
		{HWND: 5, PID: 500, Title: "Cloaked", ClassName: "App", ProcessName: "foo.exe", Cloaked: true, Bounds: Rect{0, 0, 800, 600}},
		{HWND: 6, PID: 600, Title: "GoDeepOverlay:bar", ClassName: "HwndWrapper", ProcessName: "GoDeepUI.exe", Bounds: Rect{0, 0, 1920, 38}},
	}

	for _, mode := range []TileMode{TileDwindle, TileMaster, TileGrid} {
		plan := PlanTile(work, wins, mode, 8)
		if len(plan) != 2 {
			t.Fatalf("mode %s: got %d targets, want 2", mode, len(plan))
		}
		// Editor has 7px invisible left border, so its rect.Left should be work.Left+gap-7 = 1.
		if plan[0].Rect.Left != 1 {
			t.Fatalf("mode %s: expected DWM border compensation Left=1, got %d", mode, plan[0].Rect.Left)
		}
		if plan[1].Rect.Right != 1920-8 {
			t.Fatalf("mode %s: expected Right=%d, got %d", mode, 1920-8, plan[1].Rect.Right)
		}
	}
}

func TestPlanSnapAndBarWorkArea(t *testing.T) {
	mon := Rect{Left: 0, Top: 0, Right: 1920, Bottom: 1080}
	topArea := ReserveBarWorkArea(mon, BarTop, 38)
	if topArea.Top != 38 || topArea.Bottom != 1080 {
		t.Fatalf("BarTop work area wrong: %+v", topArea)
	}
	botArea := ReserveBarWorkArea(mon, BarBottom, 44)
	if botArea.Top != 0 || botArea.Bottom != 1036 {
		t.Fatalf("BarBottom work area wrong: %+v", botArea)
	}
	dockArea := ReserveBarWorkArea(mon, BarDock, 44)
	if dockArea != mon {
		t.Fatalf("BarDock should not reserve permanent strip: %+v", dockArea)
	}

	w := WindowInfo{HWND: 10, Bounds: Rect{0, 0, 500, 500}, ExtendedFrame: Rect{0, 0, 500, 500}}
	tl := PlanSnap(topArea, w, SnapTopLeft, 8)
	br := PlanSnap(topArea, w, SnapBottomRight, 8)
	if tl.Right >= br.Left || tl.Bottom >= br.Top {
		t.Fatalf("quarter snaps overlap: tl=%+v br=%+v", tl, br)
	}
}

func TestJournalOrderAndUCPD(t *testing.T) {
	ctx := context.Background()
	j := OpenJournal(nil)
	e1, err := j.Record(ctx, JournalEntry{Component: "bar", Kind: JournalTaskbar, Target: "Shell_TrayWnd"})
	if err != nil {
		t.Fatal(err)
	}
	e2, err := j.Record(ctx, JournalEntry{Component: "ifeo:taskmgr.exe", Kind: JournalIFEO, Target: `HKLM\...\taskmgr.exe`, Name: "Debugger"})
	if err != nil {
		t.Fatal(err)
	}
	e3, err := j.Record(ctx, JournalEntry{Component: "bar", Kind: JournalWorkArea, Target: `\\.\DISPLAY1`})
	if err != nil {
		t.Fatal(err)
	}
	if !(e1.Seq < e2.Seq && e2.Seq < e3.Seq) {
		t.Fatalf("expected strictly increasing seq: %d, %d, %d", e1.Seq, e2.Seq, e3.Seq)
	}
	all, _ := j.List(ctx)
	rev := RollbackOrder(all, "")
	if len(rev) != 3 || rev[0].Seq != e3.Seq || rev[2].Seq != e1.Seq {
		t.Fatalf("rollback order not LIFO: %+v", rev)
	}
	barOnly := RollbackOrder(all, "bar")
	if len(barOnly) != 2 || barOnly[0].Seq != e3.Seq || barOnly[1].Seq != e1.Seq {
		t.Fatalf("component rollback mismatch: %+v", barOnly)
	}

	if !IsUCPDProtected(`HKCU\Software\Microsoft\Windows\CurrentVersion\Search`, "SearchboxTaskbarMode") {
		t.Fatal("expected SearchboxTaskbarMode to be UCPD-protected")
	}
	if !IsUCPDProtected(`HKCU\Software\Microsoft\Windows\CurrentVersion\Explorer\FileExts\.pdf\UserChoiceLatest\ProgId`, "ProgId") {
		t.Fatal("expected UserChoiceLatest to be UCPD-protected")
	}
	if IsUCPDProtected(`HKLM\SOFTWARE\Microsoft\Windows NT\CurrentVersion\Image File Execution Options\taskmgr.exe`, "Debugger") {
		t.Fatal("IFEO Debugger should not be flagged as UCPD-protected")
	}
}

func TestNTFSBootSectorMFTAndDiskAggregate(t *testing.T) {
	// Build a valid 512-byte NTFS BPB buffer.
	sec := make([]byte, 512)
	copy(sec[3:11], "NTFS    ")
	binary.LittleEndian.PutUint16(sec[11:13], 512)
	sec[13] = 8 // 4096-byte clusters
	binary.LittleEndian.PutUint64(sec[48:56], 786432)
	sec[64] = byte(0xF6) // -10 => 2^10 = 1024-byte MFT records

	bpb, err := ParseNTFSBootSector(sec)
	if err != nil {
		t.Fatal(err)
	}
	if bpb.ClusterSize != 4096 || bpb.MFTRecordSize != 1024 || bpb.MFTStartOffset != 786432*4096 {
		t.Fatalf("unexpected BPB: %+v", bpb)
	}

	// Build a minimal 1024-byte FILE record for "report.pdf" (parent=20, size=123456).
	rec := make([]byte, 1024)
	copy(rec[0:4], "FILE")
	binary.LittleEndian.PutUint16(rec[4:6], 48)   // USA offset
	binary.LittleEndian.PutUint16(rec[6:8], 3)    // USN + 2 sector entries
	binary.LittleEndian.PutUint16(rec[20:22], 56) // first attr offset
	binary.LittleEndian.PutUint16(rec[22:24], 1)  // in-use file
	// USA fixup sequence number = 0x1234, original tail bytes = 0xAA, 0xBB.
	binary.LittleEndian.PutUint16(rec[48:50], 0x1234)
	rec[50], rec[51] = 0xAA, 0xBB
	binary.LittleEndian.PutUint16(rec[510:512], 0x1234)

	// Attribute 1: $FILE_NAME (0x30), resident, at offset 56.
	name := "report.pdf"
	u16 := utf16.Encode([]rune(name))
	valLen := 66 + len(u16)*2
	attr1Len := (24 + valLen + 7) &^ 7
	off := 56
	binary.LittleEndian.PutUint32(rec[off:off+4], mftAttrFileName)
	binary.LittleEndian.PutUint32(rec[off+4:off+8], uint32(attr1Len))
	rec[off+8] = 0 // resident
	binary.LittleEndian.PutUint32(rec[off+16:off+20], uint32(valLen))
	binary.LittleEndian.PutUint16(rec[off+20:off+22], 24)
	p := off + 24
	binary.LittleEndian.PutUint64(rec[p:p+8], 20) // parent ref 20
	rec[p+64] = byte(len(u16))
	rec[p+65] = 1 // Win32 namespace
	for i, c := range u16 {
		binary.LittleEndian.PutUint16(rec[p+66+i*2:p+66+i*2+2], c)
	}

	// Attribute 2: $DATA (0x80), non-resident, unnamed, size = 123456.
	off += attr1Len
	binary.LittleEndian.PutUint32(rec[off:off+4], mftAttrData)
	binary.LittleEndian.PutUint32(rec[off+4:off+8], 64)
	rec[off+8] = 1 // non-resident
	rec[off+9] = 0 // unnamed
	binary.LittleEndian.PutUint64(rec[off+48:off+56], 123456)
	off += 64
	binary.LittleEndian.PutUint32(rec[off:off+4], mftAttrEnd)

	parsed, ok := ParseMFTRecord(rec, 21)
	if !ok {
		t.Fatal("ParseMFTRecord returned false")
	}
	if parsed.Name != "report.pdf" || parsed.ParentRef != 20 || parsed.Size != 123456 {
		t.Fatalf("unexpected MFT record: %+v", parsed)
	}

	records := map[uint64]MFTRecord{
		20: {RecordNum: 20, ParentRef: 5, Name: "Docs", IsDir: true, InUse: true},
		21: parsed,
		22: {RecordNum: 22, ParentRef: 5, Name: "node_modules", IsDir: true, InUse: true},
		23: {RecordNum: 23, ParentRef: 22, Name: "huge.js", Size: 999999, InUse: true},
	}
	entries := ReconstructMFTPaths(`C:\`, records, []string{"node_modules"})
	if len(entries) != 2 {
		t.Fatalf("expected 2 entries (Docs + report.pdf, excluding node_modules), got %d: %+v", len(entries), entries)
	}

	rep := AggregateDiskUsage(`C:\`, "ntfs-mft", entries, 10)
	if rep.TotalBytes != 123456 || rep.TotalFiles != 1 || len(rep.TopDirs) != 1 || rep.TopDirs[0].Name != "Docs" {
		t.Fatalf("unexpected disk report: %+v", rep)
	}
}

func TestParseRecycleBinMeta(t *testing.T) {
	path := `C:\Users\daria\old.txt`
	u16 := utf16.Encode([]rune(path))
	raw := make([]byte, 28+len(u16)*2+2)
	binary.LittleEndian.PutUint64(raw[0:8], 2)                  // Win10/11 version 2
	binary.LittleEndian.PutUint64(raw[8:16], 4096)              // size
	binary.LittleEndian.PutUint64(raw[16:24], 133500000000000000) // filetime
	binary.LittleEndian.PutUint32(raw[24:28], uint32(len(u16)+1))
	for i, c := range u16 {
		binary.LittleEndian.PutUint16(raw[28+i*2:28+i*2+2], c)
	}
	item, ok := ParseRecycleBinMeta(raw, "$I12345.txt")
	if !ok || item.OriginalPath != path || item.SizeBytes != 4096 || item.DeletedAt == "" {
		t.Fatalf("unexpected recycle item: ok=%v %+v", ok, item)
	}
}

func TestLauncherSearchMathKillAndFiles(t *testing.T) {
	apps := []InstalledApp{
		{Name: "Visual Studio Code", Target: `C:\Apps\Code.exe`, Source: "startmenu"},
	}
	files := []FileEntry{
		{Path: `C:\Work\notes.md`, Name: "notes.md", Dir: `C:\Work`, Size: 1024},
		{Path: `C:\Windows\notes.dll`, Name: "notes.dll", Dir: `C:\Windows`, Size: 2048},
	}
	procs := []ProcessInfo{
		{PID: 4242, Name: "notepad.exe", WorkingSetMB: 18.5, Threads: 4},
		{PID: 4, Name: "System", Protected: true},
	}

	calcHits := SearchLauncher("2+2*10", apps, files, procs, 5)
	if len(calcHits) == 0 || calcHits[0].Kind != "calc" || calcHits[0].Title != "= 22" {
		t.Fatalf("expected inline calc '= 22' first, got %+v", calcHits)
	}

	killHits := SearchLauncher("kill note", apps, files, procs, 5)
	if len(killHits) == 0 || killHits[0].Kind != "kill" || !strings.Contains(killHits[0].Title, "notepad.exe") {
		t.Fatalf("expected kill notepad hit, got %+v", killHits)
	}

	fileHits := SearchLauncher("notes", apps, files, procs, 5)
	if len(fileHits) < 2 || fileHits[0].Title != "notes.md" {
		t.Fatalf("expected .md ranked ahead of .dll, got %+v", fileHits)
	}
}

func TestSelectEcoCandidatesAndTryController(t *testing.T) {
	wins := []WindowInfo{
		{HWND: 1, PID: 100, Title: "Chrome", Minimized: true},
		{HWND: 2, PID: 200, Title: "VS Code", Minimized: false},
		{HWND: 3, PID: 200, Title: "VS Code 2", Minimized: true}, // has visible window -> do not throttle
		{HWND: 4, PID: 300, Title: "GoDeep", Minimized: true},    // protected
	}
	procs := []ProcessInfo{
		{PID: 100, Name: "chrome.exe"},
		{PID: 200, Name: "code.exe"},
		{PID: 300, Name: "GoDeepUI.exe"},
	}
	throttle, restore := SelectEcoCandidates(wins, procs, map[uint32]bool{200: true})
	if len(throttle) != 1 || throttle[0] != 100 {
		t.Fatalf("expected only pid 100 throttled, got %v", throttle)
	}
	if len(restore) != 1 || restore[0] != 200 {
		t.Fatalf("expected pid 200 restored, got %v", restore)
	}

	endedReason := ""
	tc := NewTryController(func(reason string) { endedReason = reason })
	now := time.Now()
	st := tc.Start(now, 15, BarTop, true)
	if !st.Active || st.DurationMin != 15 || st.Remaining(now) <= 14*time.Minute {
		t.Fatalf("unexpected try state: %+v", st)
	}
	st = tc.Expire("user stopped")
	if st.Active || endedReason != "user stopped" {
		t.Fatalf("expected try mode stopped with callback, got %+v reason=%q", st, endedReason)
	}
}
