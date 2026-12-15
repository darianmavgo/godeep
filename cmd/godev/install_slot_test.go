package godev

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"godeep/pkg/goboot/netslot"
)

func TestResolveInstallMode(t *testing.T) {
	makeRun := func(args map[string]string) *Run {
		return &Run{vars: &Vars{args: args, saved: map[string]string{}}, done: map[string]bool{}}
	}
	unsetEnv(t, "ADDR")
	if got := resolveInstallMode(makeRun(nil)); got != installModeESP {
		t.Fatalf("auto with no ADDR/mounts = %q, want esp", got)
	}
	if got := resolveInstallMode(makeRun(map[string]string{"ADDR": "10.0.0.1:5650"})); got != installModeNet {
		t.Fatalf("ADDR set = %q, want net", got)
	}
	if got := resolveInstallMode(makeRun(map[string]string{"MODE": "local"})); got != installModeLocal {
		t.Fatalf("MODE=local = %q", got)
	}
	if got := resolveInstallMode(makeRun(map[string]string{"MODE": "esp", "ADDR": "x:5650"})); got != installModeESP {
		t.Fatalf("MODE=esp overrides ADDR = %q", got)
	}
	if got := resolveInstallMode(makeRun(map[string]string{"MODE": "push"})); got != installModeNet {
		t.Fatalf("MODE=push = %q", got)
	}
}

func TestSlotInstallDryRun(t *testing.T) {
	makeRun := func(args map[string]string) *Run {
		return &Run{vars: &Vars{args: args, saved: map[string]string{}}}
	}
	unsetEnv(t, "DRY")
	unsetEnv(t, "CONFIRM")
	if !slotInstallDryRun(makeRun(nil)) {
		t.Fatal("default should dry-run")
	}
	if slotInstallDryRun(makeRun(map[string]string{"CONFIRM": "1"})) {
		t.Fatal("CONFIRM=1 should write")
	}
	if slotInstallDryRun(makeRun(map[string]string{"DRY": "0"})) {
		t.Fatal("DRY=0 should write")
	}
	if !slotInstallDryRun(makeRun(map[string]string{"DRY": "1"})) {
		t.Fatal("DRY=1 should dry-run")
	}
}

func TestInstallSlotLocalDryRunAndWrite(t *testing.T) {
	dir := t.TempDir()
	slot1 := filepath.Join(dir, "BOOTGODEEP1")
	slot2 := filepath.Join(dir, "BOOTGODEEP2")
	for _, p := range []string{slot1, slot2} {
		if err := os.MkdirAll(filepath.Join(p, "godeep"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(slot1, netslot.ActiveRel), []byte("1\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Minimal arm64 Image: 64+ bytes with ARM\x64 magic at 0x38.
	img := make([]byte, 128)
	copy(img[0x38:], []byte("ARM\x64"))
	root := t.TempDir()
	imgRel := "bin/godeep-arm64/godeep-applem1.img"
	if err := os.MkdirAll(filepath.Join(root, "bin/godeep-arm64"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, imgRel), img, 0o644); err != nil {
		t.Fatal(err)
	}

	r := &Run{
		root: root,
		vars: &Vars{args: map[string]string{
			"BOOTGODEEP1_MNT": slot1,
			"BOOTGODEEP2_MNT": slot2,
			"MODE":           "local",
		}, saved: map[string]string{}},
		done: map[string]bool{},
	}
	unsetEnv(t, "DRY")
	unsetEnv(t, "CONFIRM")
	if err := installSlotLocal(r); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(slot2, netslot.ImageRel) // inactive of active=1
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Fatalf("dry-run should not write %s: %v", out, err)
	}

	r.vars.args["CONFIRM"] = "1"
	if err := installSlotLocal(r); err != nil {
		t.Fatal(err)
	}
	if st, err := os.Stat(out); err != nil || st.Size() == 0 {
		t.Fatalf("expected Image.gz at %s: %v", out, err)
	}
	active, err := os.ReadFile(filepath.Join(slot1, netslot.ActiveRel))
	if err != nil {
		t.Fatal(err)
	}
	if string(active) != "2\n" {
		t.Fatalf("active=%q, want 2 after select", active)
	}
}

func TestGodeepNativeTargetRegistered(t *testing.T) {
	t.Setenv("GOBOOT", "")
	if targets["godeep-native"] == nil || targets["godeep-native"].aliasOf != "" {
		t.Fatal("godeep-native must be a canonical target")
	}
	if targetGroup["godeep-native"] != "build" {
		t.Fatalf("godeep-native group = %q", targetGroup["godeep-native"])
	}
	text := helpText()
	if !strings.Contains(text, "godeep-native") {
		t.Fatal("help omits godeep-native")
	}
}
