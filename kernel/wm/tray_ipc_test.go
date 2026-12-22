package wm

import (
	"context"
	"image"
	"testing"

	"godeep/kernel/ipc"
)

func TestTrayIconIPC(t *testing.T) {
	ns := ipc.NewNamespace()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Without a published port, calls fail cleanly.
	if err := SetTrayIcon(ctx, ns, TrayIcon{Name: "vpn", Label: "VPN"}); err == nil {
		t.Fatal("expected error when tray.icon is not published")
	}

	reg := NewTrayRegistry()
	port := ipc.NewPort[TrayIconRequest, TrayIconResponse](TrayIconPort)
	unpub, err := ns.Publish(port)
	if err != nil {
		t.Fatalf("Publish: %v", err)
	}
	defer unpub()

	go func() {
		_ = port.Serve(ctx, func(_ context.Context, req TrayIconRequest) (TrayIconResponse, error) {
			resp, _ := reg.Handle(req)
			return resp, nil
		})
	}()

	// Register two custom pills.
	if err := SetTrayIcon(ctx, ns, TrayIcon{Name: "vpn", Label: "VPN ON", Tooltip: "US-East\n10.0.0.2"}); err != nil {
		t.Fatalf("SetTrayIcon vpn: %v", err)
	}
	if err := SetTrayIcon(ctx, ns, TrayIcon{Name: "sync", Label: "Sync 2", Alert: true}); err != nil {
		t.Fatalf("SetTrayIcon sync: %v", err)
	}

	icons, err := ListTrayIcons(ctx, ns)
	if err != nil {
		t.Fatalf("ListTrayIcons: %v", err)
	}
	if len(icons) != 2 || icons[0].Name != "vpn" || icons[0].Label != "VPN ON" || icons[1].Name != "sync" || !icons[1].Alert {
		t.Fatalf("ListTrayIcons = %+v", icons)
	}

	// Update existing pill in place without changing order.
	if err := SetTrayIcon(ctx, ns, TrayIcon{Name: "vpn", Label: "VPN OFF", Tooltip: "Disconnected"}); err != nil {
		t.Fatalf("update vpn: %v", err)
	}
	icons, err = ListTrayIcons(ctx, ns)
	if err != nil || len(icons) != 2 || icons[0].Label != "VPN OFF" || icons[0].Tooltip != "Disconnected" {
		t.Fatalf("after update: %+v, err=%v", icons, err)
	}

	// Apply into BarStatus and verify idempotency and bar rendering.
	st := BarStatus{Pills: []Pill{{ID: PillCPU, Label: "CPU 5%"}}}
	reg.Apply(&st)
	reg.Apply(&st) // idempotent
	if len(st.Pills) != 3 {
		t.Fatalf("BarStatus pills = %+v, want 3", st.Pills)
	}
	if st.Pills[1].ID != CustomPillID("vpn") || st.Pills[1].Label != "VPN OFF" {
		t.Fatalf("pill 1 = %+v", st.Pills[1])
	}
	if got := st.Detail[CustomPillID("vpn")]; len(got) != 1 || got[0] != "Disconnected" {
		t.Fatalf("vpn detail = %v", got)
	}

	// Verify gdlbar picks up custom pills via barSample / barRows.
	m := deskScene(t, image.Pt(1280, 800), 1)
	m.opt.Status = func() BarStatus { return st }
	d := m.barSample()
	if d.pill[CustomPillID("vpn")] != "VPN OFF" {
		t.Fatalf("barSample missing custom vpn pill: %+v", d.pill)
	}

	// Remove vpn pill.
	if err := DelTrayIcon(ctx, ns, "vpn"); err != nil {
		t.Fatalf("DelTrayIcon: %v", err)
	}
	icons, err = ListTrayIcons(ctx, ns)
	if err != nil || len(icons) != 1 || icons[0].Name != "sync" {
		t.Fatalf("after del: %+v, err=%v", icons, err)
	}
	reg.Apply(&st)
	if len(st.Pills) != 2 {
		t.Fatalf("BarStatus pills after del = %+v, want 2", st.Pills)
	}
}
