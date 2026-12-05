package brcmfmac

import "testing"

func TestSnapshotCopiesLink(t *testing.T) {
	w := &Device{booted: true, linkUp: true, associated: true, ssid: "home", state: "connected"}
	s := w.Snapshot()
	w.ssid = "other"
	w.associated = false
	if s.SSID != "home" || !s.Associated || !s.Booted || !s.LinkUp || s.State != "connected" {
		t.Fatalf("%+v", s)
	}
	if got := (unbooted{w}).Snapshot(); got.SSID != "other" || got.Associated {
		t.Fatalf("unbooted saw a stale copy: %+v", got)
	}
}
