package kernel

import (
	"context"
	"strings"
	"testing"

	"godeep/pkg/uitree"
)

func TestAppViewTemplates(t *testing.T) {
	svc := &hostIPCService{}
	v := svc.appView()

	pages := []string{"overview", "focus", "devices", "events"}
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
	ctx := context.Background()
	svc := &hostIPCService{}
	v := svc.appView()

	// Start on overview and render initial document.
	if _, err := v.Input(ctx, "nav_overview", "click", "{}"); err != nil {
		t.Fatalf("nav_overview: %v", err)
	}
	ovData, err := v.Data(ctx)
	if err != nil {
		t.Fatalf("overview Data: %v", err)
	}
	_, ovTree, err := v.Render("xaml", ovData)
	if err != nil {
		t.Fatalf("overview Render xaml: %v", err)
	}

	// Click the Help menu button to load godeep's help content.
	note, err := v.Input(ctx, "nav_help", "click", "{}")
	if err != nil {
		t.Fatalf("nav_help: %v", err)
	}
	if !strings.Contains(note, "help") {
		t.Fatalf("nav_help note = %q, want mention of help", note)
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

	// Verify both XAML (Windows) and SwiftUI (macOS) render the Help menu with real godeep help content.
	for _, format := range []string{"xaml", "swiftui"} {
		src, tree, err := v.Render(format, helpData)
		if err != nil {
			t.Fatalf("help Render %s: %v", format, err)
		}
		if !strings.Contains(src, "help_menu") {
			t.Fatalf("%s missing help_menu container", format)
		}
		// Spot-check that real godeep help entries from the catalog appear in the rendered menu.
		first := avd.HelpItems[0]
		if !strings.Contains(src, first.Name) {
			t.Fatalf("%s Help menu missing command/feature %q", format, first.Name)
		}
		if format == "xaml" {
			patches, full := uitree.Diff(ovTree, tree, src)
			if !full && len(patches) == 0 {
				t.Fatalf("expected diff patches or full frame when switching from overview to help")
			}
		}
	}
}
