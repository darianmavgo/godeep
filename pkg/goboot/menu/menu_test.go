package menu

import "testing"

func TestParseAndFormatRoundTrip(t *testing.T) {
	raw := `
# GoBoot config
timeout=5
default=omarchy

[entry]
id=godeep
title=GoDeep OS (latest)
part=dbd76c1b-2935-4bfa-8368-5ae92759252d
kernel=godeep/latest/Image.gz
dtb=-

[entry]
id=omarchy
title=Omarchy Linux (direct)
part=4fdedca9-5181-4009-ac1d-bc38f0d258bf
kernel=/vmlinuz-linux-aurora
initrd=/initramfs-linux-aurora.cpio
dtb=-
args=root=UUID=4f4d5801-524f-4f54-8000-000000000001 rw quiet
`
	cfg, err := Parse([]byte(raw))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if cfg.Timeout != 5 || cfg.Default != "omarchy" || len(cfg.Entries) != 2 {
		t.Fatalf("unexpected cfg: %+v", cfg)
	}
	if cfg.DefaultIndex() != 1 {
		t.Fatalf("DefaultIndex = %d, want 1", cfg.DefaultIndex())
	}
	om := cfg.Entries[1]
	if om.Kernel != "vmlinuz-linux-aurora" || om.Initrd != "initramfs-linux-aurora.cpio" || om.DTB != "" {
		t.Fatalf("omarchy entry = %+v", om)
	}
	// Format -> Parse round-trip
	cfg2, err := Parse([]byte(cfg.Format()))
	if err != nil {
		t.Fatalf("round-trip Parse: %v", err)
	}
	if len(cfg2.Entries) != 2 || cfg2.Entries[1].Args != om.Args || cfg2.Default != "omarchy" {
		t.Fatalf("round-trip mismatch: %+v", cfg2)
	}
}

func TestParseBLS(t *testing.T) {
	bls := `
title Omarchy Linux
version 6.18.0-aurora
linux /vmlinuz-linux-aurora
initrd /initramfs-linux-aurora.cpio
options root=UUID=1234 rw
options quiet splash
`
	e, err := ParseBLS("4fdedca9-5181-4009-ac1d-bc38f0d258bf", "omarchy", []byte(bls))
	if err != nil {
		t.Fatalf("ParseBLS: %v", err)
	}
	if e.Title != "Omarchy Linux (6.18.0-aurora)" || e.Kernel != "vmlinuz-linux-aurora" ||
		e.Initrd != "initramfs-linux-aurora.cpio" || e.Args != "root=UUID=1234 rw quiet splash" {
		t.Fatalf("BLS entry = %+v", e)
	}
}

func TestMenuStateMachine(t *testing.T) {
	cfg := &Config{
		Timeout: 3,
		Default: "godeep",
		Entries: []Entry{
			{ID: "godeep", Title: "GoDeep", Part: "u1", Kernel: "k1"},
			{ID: "omarchy", Title: "Omarchy", Part: "u2", Kernel: "k2"},
		},
	}
	st := NewState(cfg)
	if st.Selected != 0 || st.RemainingSec != 3 {
		t.Fatalf("initial state: %+v", st)
	}
	st.Tick()
	if st.RemainingSec != 2 || st.Confirmed {
		t.Fatalf("after 1 tick: %+v", st)
	}
	st.HandleKey(KeyDown)
	if st.Selected != 1 || !st.TimerStopped || st.Confirmed {
		t.Fatalf("after KeyDown: %+v", st)
	}
	// Ticks do nothing once user interacted.
	st.Tick()
	st.Tick()
	if st.Confirmed {
		t.Fatal("timer fired after TimerStopped")
	}
	st.HandleKey(KeyEnter)
	if !st.Confirmed || st.Selected != 1 {
		t.Fatalf("after KeyEnter: %+v", st)
	}

	// Digit hotkeys jump and confirm immediately.
	st2 := NewState(cfg)
	st2.HandleKey(KeyDigit2)
	if !st2.Confirmed || st2.Selected != 1 {
		t.Fatalf("after KeyDigit2: %+v", st2)
	}
}
