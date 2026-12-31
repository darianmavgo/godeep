package kernel

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"godeep/kernel/proc"
	"github.com/darianmavgo/hostui/hostipc"
	"github.com/darianmavgo/hostui/uitree"
)

func TestAppViewTemplates(t *testing.T) {
	svc := &hostIPCService{}
	v := svc.appView()

	pages := []string{"overview", "focus", "devices", "events", "help"}
	formats := []string{"xaml", "swiftui", "qml"}

	for _, page := range pages {
		sharedAppState.mu.Lock()
		sharedAppState.page = page
		sharedAppState.windowSize = "1120x740"
		sharedAppState.theme = "dark"
		sharedAppState.active = true
		sharedAppState.mu.Unlock()

		data, err := v.Data(context.Background())
		if err != nil {
			t.Fatalf("page %s Data: %v", page, err)
		}
		for _, format := range formats {
			src, tree, err := v.Render(format, data)
			if err != nil {
				t.Fatalf("page %s format %s Render: %v", page, format, err)
			}
			if src == "" || tree == nil {
				t.Fatalf("page %s format %s: empty output", page, format)
			}
			if format == "xaml" && !strings.Contains(src, "sys:resize,activate,deactivate,theme,closing") {
				t.Fatalf("page %s xaml missing sys event subscription", page)
			}
		}
	}

	// Verify system event handling.
	if _, err := v.Input(context.Background(), "$sys", "sys.resize", `{"width":1440,"height":900}`); err != nil {
		t.Fatalf("sys.resize: %v", err)
	}
	sharedAppState.mu.Lock()
	gotSize := sharedAppState.windowSize
	sharedAppState.mu.Unlock()
	if gotSize != "1440x900" {
		t.Fatalf("windowSize = %q, want 1440x900", gotSize)
	}

	// Verify navigation input.
	if _, err := v.Input(context.Background(), "nav_events", "click", "{}"); err != nil {
		t.Fatalf("nav_events: %v", err)
	}
	sharedAppState.mu.Lock()
	gotPage := sharedAppState.page
	sharedAppState.mu.Unlock()
	if gotPage != "events" {
		t.Fatalf("page = %q, want events", gotPage)
	}
}

func TestAppViewHelpMenu(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	svc := &hostIPCService{tab: proc.NewTable(), hub: hostipc.NewUIHub()}
	v := svc.appView()

	// Start on overview.
	sharedAppState.mu.Lock()
	sharedAppState.page = "overview"
	sharedAppState.mu.Unlock()

	ovData, err := v.Data(ctx)
	if err != nil {
		t.Fatalf("overview Data: %v", err)
	}
	_, ovTree, err := v.Render("xaml", ovData)
	if err != nil {
		t.Fatalf("overview Render xaml: %v", err)
	}

	// Start a real hostipc TCP server so the real native GoDeepUI.exe connects to it.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()

	viewOpened := make(chan struct{}, 4)
	spawn := func(fn func(context.Context)) bool {
		go fn(ctx)
		return true
	}
	go func() {
		_ = hostipc.Serve(ctx, ln, spawn, func(c context.Context, method string, params []byte, st *hostipc.Stream) (any, error) {
			t.Logf("hostipc <- %s", method)
			if method == "ui.view" {
				select {
				case viewOpened <- struct{}{}:
				default:
				}
			}
			res, err := svc.handle(c, method, params, st)
			if err != nil && err != hostipc.ErrAlreadyResponded {
				t.Logf("hostipc %s error: %v", method, err)
			}
			return res, err
		})
	}()

	// On Windows, launch the real native GoDeepUI.exe window connected to this server
	// and leave it open after the test so the user can review the live Help menu.
	var launchedUI bool
	if runtime.GOOS == "windows" {
		t.Run("GoDeepUI window", func(t *testing.T) {
			built := filepath.Join("..", "bin", runtime.GOOS+"-"+runtime.GOARCH, "GoDeepUI.exe") // godev win11
			uiExe := built
			if _, err := os.Stat(uiExe); err != nil {
				uiExe = filepath.Join("..", "windows-app", "src", "GoDeep.UI", "bin", "Debug", "net9.0-windows", "GoDeepUI.exe")
			}
			if _, err := os.Stat(uiExe); err != nil {
				t.Skipf("no GoDeepUI.exe at %s: build the Windows app with \"godev win11\" to test its window", built)
			}
			cmd := exec.Command(uiExe)
			cmd.Env = append(os.Environ(), "GODEEP_CONTROL=tcp://"+ln.Addr().String())
			if err := cmd.Start(); err != nil {
				t.Fatalf("start GoDeepUI.exe: %v", err)
			}
			launchedUI = true
			t.Logf("launched real GoDeepUI.exe (pid %d) connected to tcp://%s", cmd.Process.Pid, ln.Addr().String())
			select {
			case <-viewOpened:
				t.Log("GoDeepUI.exe opened ui.view(app)")
			case <-time.After(40 * time.Second): // the first start unpacks the app: 9 s on an idle PC
				t.Fatalf("timed out waiting for GoDeepUI.exe to open ui.view(app)")
			}
		})
	}

	// Click the Help menu button to load godeep's help content into the live UI.
	note, err := v.Input(ctx, "nav_help", "click", "{}")
	if err != nil {
		t.Fatalf("nav_help: %v", err)
	}
	if !strings.Contains(note, "help") {
		t.Fatalf("nav_help note = %q, want mention of help", note)
	}

	if launchedUI {
		// Give the live GoDeepUI.exe window time to receive and render the Help menu frame.
		time.Sleep(1500 * time.Millisecond)
	}

	helpData, err := v.Data(ctx)
	if err != nil {
		t.Fatalf("help Data: %v", err)
	}
	avd, ok := helpData.(appViewData)
	if !ok || !avd.IsHelp {
		t.Fatalf("expected IsHelp=true in appViewData")
	}
	if len(avd.HelpItems) == 0 {
		t.Fatalf("expected Help menu to be filled with godeep help items, got 0")
	}

	// Preserve rendered UI snapshots, diff patches, and event log for review.
	outDir := filepath.Join("..", "bin", "appview-help-review")
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", outDir, err)
	}

	for _, format := range []string{"xaml", "swiftui"} {
		src, tree, err := v.Render(format, helpData)
		if err != nil {
			t.Fatalf("help Render %s: %v", format, err)
		}
		if !strings.Contains(src, "help_menu") {
			t.Fatalf("%s missing help_menu container", format)
		}
		first := avd.HelpItems[0]
		if !strings.Contains(src, first.Name) {
			t.Fatalf("%s Help menu missing command/feature %q", format, first.Name)
		}
		if err := os.WriteFile(filepath.Join(outDir, "help."+format), []byte(src), 0o644); err != nil {
			t.Fatalf("write help.%s: %v", format, err)
		}
		if format == "xaml" {
			patches, full := uitree.Diff(ovTree, tree, src)
			if !full && len(patches) == 0 {
				t.Fatalf("expected diff patches or full frame when switching from overview to help")
			}
			patchRec := struct {
				Full    bool           `json:"full"`
				Patches []uitree.Patch `json:"patches"`
			}{Full: full, Patches: patches}
			if b, err := json.MarshalIndent(patchRec, "", "  "); err == nil {
				_ = os.WriteFile(filepath.Join(outDir, "patches.json"), b, 0o644)
			}
		}
	}

	var logBuf strings.Builder
	fmt.Fprintf(&logBuf, "Help menu items loaded: %d\n", len(avd.HelpItems))
	fmt.Fprintf(&logBuf, "Active page: %s\n", avd.Page)
	fmt.Fprintf(&logBuf, "Last note: %s\n\nEvents:\n", avd.Note)
	for _, ev := range avd.Events {
		logBuf.WriteString("  " + ev + "\n")
	}
	if err := os.WriteFile(filepath.Join(outDir, "events.log"), []byte(logBuf.String()), 0o644); err != nil {
		t.Fatalf("write events.log: %v", err)
	}
}

func TestAppViewBanquetBarNavigation(t *testing.T) {
	svc := &hostIPCService{tab: proc.NewTable(), hub: hostipc.NewUIHub()}
	v := svc.appView()
	ctx := context.Background()

	// Start at overview.
	if _, err := v.Input(ctx, "nav_overview", "click", "{}"); err != nil {
		t.Fatalf("nav_overview: %v", err)
	}

	// Navigate via Banquet bar shorthand ("focus") and scheme ("godeep://devices").
	if _, err := v.Input(ctx, "banquet_bar", "submit", "focus"); err != nil {
		t.Fatalf("banquet_bar focus: %v", err)
	}
	sharedAppState.mu.Lock()
	gotPage := sharedAppState.page
	sharedAppState.mu.Unlock()
	if gotPage != "focus" {
		t.Fatalf("after banquet_bar=focus: page = %q, want focus", gotPage)
	}

	if _, err := v.Input(ctx, "banquet_go", "click", `{"banquet_bar":"godeep://devices"}`); err != nil {
		t.Fatalf("banquet_go devices: %v", err)
	}
	sharedAppState.mu.Lock()
	gotPage = sharedAppState.page
	sharedAppState.mu.Unlock()
	if gotPage != "devices" {
		t.Fatalf("after banquet_go=godeep://devices: page = %q, want devices", gotPage)
	}

	// Back should return to focus, Forward to devices.
	if _, err := v.Input(ctx, "banquet_back", "click", "{}"); err != nil {
		t.Fatalf("banquet_back: %v", err)
	}
	sharedAppState.mu.Lock()
	gotPage = sharedAppState.page
	sharedAppState.mu.Unlock()
	if gotPage != "focus" {
		t.Fatalf("after banquet_back: page = %q, want focus", gotPage)
	}
	if _, err := v.Input(ctx, "banquet_fwd", "click", "{}"); err != nil {
		t.Fatalf("banquet_fwd: %v", err)
	}
	sharedAppState.mu.Lock()
	gotPage = sharedAppState.page
	sharedAppState.mu.Unlock()
	if gotPage != "devices" {
		t.Fatalf("after banquet_fwd: page = %q, want devices", gotPage)
	}

	// Verify BarURL is rendered in Overview/Focus/Devices XAML too.
	d, err := v.Data(ctx)
	if err != nil {
		t.Fatalf("Data: %v", err)
	}
	src, _, err := v.Render("xaml", d)
	if err != nil {
		t.Fatalf("Render xaml: %v", err)
	}
	if !strings.Contains(src, `x:Name="banquet_bar"`) || !strings.Contains(src, `apps.db;devices`) {
		t.Fatalf("expected persistent banquet_bar with apps.db;devices in XAML")
	}

	// Verify nav panel is populated from apps.db with icons and Gomium icon, and FTS5 search works.
	avd, ok := d.(appViewData)
	if !ok || len(avd.NavItems) < 8 {
		t.Fatalf("expected NavItems from apps.db, got %d", len(avd.NavItems))
	}
	var sawGomium bool
	for _, n := range avd.NavItems {
		if n.IconGlyph == "" {
			t.Fatalf("nav item %s missing IconGlyph", n.ID)
		}
		if n.ID == "gomium" {
			sawGomium = true
			if !n.HasIconURI || n.IconURI == "" {
				t.Fatalf("expected Gomium nav item to have IconURI")
			}
		}
	}
	if !sawGomium {
		t.Fatalf("expected gomium in NavItems")
	}

	if _, err := v.Input(ctx, "search_input", "submit", "gomium"); err != nil {
		t.Fatalf("search_input: %v", err)
	}
	sd, err := v.Data(ctx)
	if err != nil {
		t.Fatalf("search Data: %v", err)
	}
	sView, ok := sd.(appViewData)
	if !ok || !sView.IsSearch || len(sView.SearchHits) == 0 {
		t.Fatalf("expected FTS5 search results for 'gomium', got %d hits", len(sView.SearchHits))
	}
}
