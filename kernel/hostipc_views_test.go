package kernel

import (
	"strings"
	"testing"

	"github.com/darianmavgo/hostui/uitree"
	"github.com/darianmavgo/hostui/uiview"
)

// Each markup of the Focus view renders, reads back, keeps the same ids,
// and a change of data is patches, not a new document.
func TestFocusViewTemplates(t *testing.T) {
	v := &uiview.View{Name: "focus", Templates: focusTemplates()}
	off := focusViewData{Title: "Focus: off", Remaining: `x"<&>'{`,
		Blocked: []focusSite{{Name: "x.com", ID: "782e636f6d"}}}
	on := off
	on.Title, on.Active = "Focus: blocking", true
	on.Blocked = append(on.Blocked, focusSite{Name: "cnn.com", ID: "636e6e2e636f6d"})
	for _, f := range []string{"xaml", "qml", "swiftui"} {
		a, ta, err := v.Render(f, off)
		if err != nil {
			t.Fatalf("%s: %v\n%s", f, err, a)
		}
		ids := strings.Join(ta.IDs(), ",")
		for _, id := range []string{"root", "title", "remaining", "site", "block", "start_25m", "start_1h", "start_2h", "stop", "note", "blocked", "unblock_782e636f6d"} {
			if !strings.Contains(","+ids+",", ","+id+",") {
				t.Errorf("%s: no id %s in %s", f, id, ids)
			}
		}
		b, tb, err := v.Render(f, on)
		if err != nil {
			t.Fatal(err)
		}
		ps, full := uitree.Diff(ta, tb, b)
		if full {
			t.Fatalf("%s: full redraw", f)
		}
		got := map[string]bool{}
		for _, p := range ps {
			got[p.Op+" "+p.ID] = true
		}
		if !got["set title"] || !got["replace blocked"] || !got["set start_25m"] {
			t.Errorf("%s: patches %+v", f, ps)
		}
		if strings.Contains(a, "whole computer") || strings.Contains(b, "Apply to the whole") {
			t.Errorf("%s: the page still has a separate whole-computer step", f)
		}
	}
}

func TestParentVFS(t *testing.T) {
	cases := map[string]string{
		"":            "",
		"host:":       "",
		"host:/":      "",
		"host:a":      "host:",
		"host:a/b":    "host:a",
		"host:a/b/c":  "host:a/b",
		"  ram:n/x  ": "ram:n",
	}
	for in, want := range cases {
		if got := parentVFS(in); got != want {
			t.Errorf("parentVFS(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestFilesAndDevicesTemplates(t *testing.T) {
	files := &uiview.View{Name: "files", Templates: filesTemplates()}
	shown := filesViewData{
		Path: "host:src", CanUp: true, Note: `say "hi" <there>`,
		Entries: []browseRow{{Name: "main.go", Meta: "1.2 KiB", ID: "aa"}},
	}
	open := shown
	open.Entries = nil
	open.ShowBody = true
	open.Body = "package main\n"
	for _, f := range []string{"xaml", "qml", "swiftui"} {
		a, ta, err := files.Render(f, shown)
		if err != nil {
			t.Fatalf("files %s: %v\n%s", f, err, a)
		}
		ids := "," + strings.Join(ta.IDs(), ",") + ","
		for _, id := range []string{"root", "where", "volumes", "up", "path", "note", "entries", "e_aa"} {
			if !strings.Contains(ids, ","+id+",") {
				t.Errorf("files %s: no id %s in %s", f, id, ids)
			}
		}
		if _, _, err := files.Render(f, open); err != nil {
			t.Fatalf("files %s open file: %v", f, err)
		}
	}
	devs := &uiview.View{Name: "devices", Templates: devicesTemplates()}
	data := devicesViewData{
		Devices:  []browseRow{{Name: "tty", Meta: "ready", ID: "01"}},
		Ports:    []browseRow{{Name: "hostipc", Meta: "service · 1 calls · 1 servers", ID: "02"}},
		Features: []browseRow{{Name: "wifi", Meta: "up", ID: "03"}},
	}
	for _, f := range []string{"xaml", "qml", "swiftui"} {
		a, tree, err := devs.Render(f, data)
		if err != nil {
			t.Fatalf("devices %s: %v\n%s", f, err, a)
		}
		ids := "," + strings.Join(tree.IDs(), ",") + ","
		for _, id := range []string{"root", "note", "devices", "ports", "features", "d_01", "p_02", "f_03"} {
			if !strings.Contains(ids, ","+id+",") {
				t.Errorf("devices %s: no id %s in %s", f, id, ids)
			}
		}
	}
}

func TestFormField(t *testing.T) {
	if formField(`{"site":"x.com"}`, "site") != "x.com" || formField("junk", "site") != "" {
		t.Fatal("formField")
	}
}

func TestShowcaseViewTemplate(t *testing.T) {
	v := &uiview.View{Name: "showcase", Templates: showcaseTemplates()}
	data := showcaseViewData{
		ActiveTab:       "app",
		EventCountLabel: "3 IPC events",
		LastEvent:       "Dynamic Window → true",
		ShowWindow:      true,
		ShowPanel:       true,
		ShowMenuBar:     true,
		ShowCommands:    true,
		DockBadge:       "42",
		AlertID:         "alert_1",
		OpenPanelID:     "open_1",
		PickedFile:      "/tmp/demo.txt",
		TextInput:       "hello",
		ToggleOn:        true,
		SliderValue:     75,
		SliderLabel:     "75%",
		StepperValue:    5,
		StepperLabel:    "Count: 5",
		PickerValue:     "purple",
		PickedColor:     "#3B82F6",
	}
	markup, tree, err := v.Render("swiftui", data)
	if err != nil {
		t.Fatalf("showcase swiftui: %v\n%s", err, markup)
	}
	ids := "," + strings.Join(tree.IDs(), ",") + ","
	for _, id := range []string{"main_tabs", "dyn_window", "dyn_panel", "dyn_menubar", "dyn_commands", "alert_1", "open_1", "dyn_badge", "slider_val", "picker_accent"} {
		if !strings.Contains(ids, ","+id+",") {
			t.Errorf("showcase swiftui: missing id %s in %s", id, ids)
		}
	}
}

func TestStagePageTemplates(t *testing.T) {
	v := &uiview.View{Name: "app", Templates: appTemplates()}
	waiting := appViewData{IsStage: true, Board: "windows/amd64", Note: "orbit · wazero", StageCaption: "wazero is compiling orbit from godeep.db…"}
	shown := waiting
	shown.StageImage = "file:///C:/Temp/godeep-orbit/f-3.png"
	shown.StageCaption = "frame 3 · 320x180 · wazero · wasm_app/orbit"
	for _, f := range []string{"xaml", "qml", "swiftui"} {
		a, ta, err := v.Render(f, waiting)
		if err != nil {
			t.Fatalf("%s waiting: %v\n%s", f, err, a)
		}
		ids := "," + strings.Join(ta.IDs(), ",") + ","
		if !strings.Contains(ids, ",nav_stage,") || !strings.Contains(ids, ",stage_caption,") {
			t.Errorf("%s waiting ids: %s", f, ids)
		}
		b, tb, err := v.Render(f, shown)
		if err != nil {
			t.Fatalf("%s shown: %v\n%s", f, err, b)
		}
		if f == "xaml" && !strings.Contains(b, "f-3.png") {
			t.Errorf("xaml did not carry the frame path")
		}
		ps, full := uitree.Diff(ta, tb, b)
		if full && f == "xaml" {
			t.Fatalf("xaml: full redraw for a new frame: %s", b)
		}
		_ = ps
		_ = tb
	}
}
