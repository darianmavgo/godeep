package sh

import (
	"bytes"
	"context"
	"slices"
	"strings"
	"testing"

	"godeep/kernel/input"
	"godeep/kernel/ipc"
	"godeep/kernel/wm"
)

func TestTapToClick(t *testing.T) {
	if !defPointer.Tap {
		t.Fatal("defPointer.Tap should be enabled by default")
	}
	if defPointer.tuning().NoTapToClick {
		t.Fatal("default pointer tuning should have tap-to-click enabled")
	}
	off := defPointer
	off.Tap = false
	if !off.tuning().NoTapToClick {
		t.Fatal("Tap=false should set NoTapToClick=true")
	}
	if !tuning(defKeyboard, defPointer).TapToClick {
		t.Fatal("driver input.Tuning should have TapToClick enabled by default")
	}
}

func TestContextMenu(t *testing.T) {
	deskLabels := labels(desktopMenu)
	for _, want := range []string{"New Terminal", "Open Gomium", "Open Files", "Open Editor", "Settings…"} {
		if !slices.Contains(deskLabels, want) {
			t.Errorf("desktopMenu missing %q (have %v)", want, deskLabels)
		}
	}
	winLabels := labels(windowMenu)
	for _, want := range []string{"Copy", "Paste", "Toggle Fullscreen", "Close Window"} {
		if !slices.Contains(winLabels, want) {
			t.Errorf("windowMenu missing %q (have %v)", want, winLabels)
		}
	}

	// Verify openMenu selection & Escape dismissal for context menus.
	m := &openMenu{
		id:     "popup",
		here:   true,
		levels: []menuLevel{{title: "Desktop", items: desktopMenu, sel: -1}},
	}
	m.point(1) // "Open Gomium"
	if got := m.choose(); got != "app:Gomium" {
		t.Fatalf("choose(1) = %q, want app:Gomium", got)
	}
	if _, err := parseAction("app:Gomium"); err != nil {
		t.Fatalf("parseAction(app:Gomium): %v", err)
	}
	if _, err := parseAction("app:Edit"); err != nil {
		t.Fatalf("parseAction(app:Edit): %v", err)
	}
	// Escape key produces menuEsc.
	if do, _ := m.key(input.Event{Kind: input.KeyDown, Code: 0x29}); do != menuEsc {
		t.Fatalf("Escape on context menu returned %q, want %q", do, menuEsc)
	}
}

func TestTrayIcon(t *testing.T) {
	ns := ipc.NewNamespace()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	tray := &trayState{}
	reg := tray.registry()

	port := ipc.NewPort[wm.TrayIconRequest, wm.TrayIconResponse](wm.TrayIconPort)
	unpub, err := ns.Publish(port)
	if err != nil {
		t.Fatalf("Publish: %v", err)
	}
	defer unpub()

	go func() {
		_ = port.Serve(ctx, func(_ context.Context, req wm.TrayIconRequest) (wm.TrayIconResponse, error) {
			resp, changed := reg.Handle(req)
			if changed {
				tray.applyCustom()
			}
			return resp, nil
		})
	}()

	var out bytes.Buffer
	env := Env{Ports: ns, Out: &out}

	// tray set NAME LABEL TOOLTIP
	if err := trayCmd(ctx, env, nil, []string{"set", "vpn", "VPN ON", "Connected", "US-East"}); err != nil {
		t.Fatalf("tray set: %v", err)
	}
	// tray sample preserves custom pills.
	tray.sample(env)
	st := tray.get()
	found := false
	for _, p := range st.Pills {
		if p.ID == wm.CustomPillID("vpn") && p.Label == "VPN ON" {
			found = true
		}
	}
	if !found {
		t.Fatalf("custom pill missing after tray.sample: %+v", st.Pills)
	}
	if got := pillTitle(wm.CustomPillID("vpn")); got != "vpn" {
		t.Fatalf("pillTitle = %q, want vpn", got)
	}

	// tray list outputs the custom pill.
	out.Reset()
	if err := trayCmd(ctx, env, nil, []string{"list"}); err != nil {
		t.Fatalf("tray list: %v", err)
	}
	if !strings.Contains(out.String(), "vpn") || !strings.Contains(out.String(), "VPN ON") || !strings.Contains(out.String(), "Connected US-East") {
		t.Fatalf("tray list output = %q", out.String())
	}

	// tray set updates existing pill.
	if err := trayCmd(ctx, env, nil, []string{"set", "vpn", "VPN OFF"}); err != nil {
		t.Fatalf("tray set update: %v", err)
	}
	st = tray.get()
	updated := false
	for _, p := range st.Pills {
		if p.ID == wm.CustomPillID("vpn") && p.Label == "VPN OFF" {
			updated = true
		}
	}
	if !updated {
		t.Fatalf("custom pill not updated in trayState: %+v", st.Pills)
	}

	// tray del removes the pill.
	if err := trayCmd(ctx, env, nil, []string{"del", "vpn"}); err != nil {
		t.Fatalf("tray del: %v", err)
	}
	st = tray.get()
	for _, p := range st.Pills {
		if p.ID == wm.CustomPillID("vpn") {
			t.Fatalf("custom pill still present after del: %+v", st.Pills)
		}
	}
	out.Reset()
	if err := trayCmd(ctx, env, nil, []string{"list"}); err != nil {
		t.Fatalf("tray list empty: %v", err)
	}
	if !strings.Contains(out.String(), "no custom tray pills") {
		t.Fatalf("empty tray list = %q", out.String())
	}
}
