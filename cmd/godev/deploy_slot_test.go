package godev

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"godeep/pkg/goboot/netslot"
)

func TestResolveDeployMode(t *testing.T) {
	makeRun := func(args map[string]string) *Run {
		return &Run{vars: &Vars{args: args, saved: map[string]string{}}, done: map[string]bool{}}
	}
	unsetEnv(t, "ADDR")
	if got := resolveDeployMode(makeRun(nil)); got != deployModeESP {
		t.Fatalf("auto with no ADDR/mounts = %q, want esp", got)
	}
	if got := resolveDeployMode(makeRun(map[string]string{"ADDR": "10.0.0.1:5650"})); got != deployModeNet {
		t.Fatalf("ADDR set = %q, want net", got)
	}
	if got := resolveDeployMode(makeRun(map[string]string{"MODE": "local"})); got != deployModeLocal {
		t.Fatalf("MODE=local = %q", got)
	}
	if got := resolveDeployMode(makeRun(map[string]string{"MODE": "esp", "ADDR": "x:5650"})); got != deployModeESP {
		t.Fatalf("MODE=esp overrides ADDR = %q", got)
	}
	if got := resolveDeployMode(makeRun(map[string]string{"MODE": "push"})); got != deployModeNet {
		t.Fatalf("MODE=push = %q", got)
	}
}

func TestSlotDeployDryRun(t *testing.T) {
	makeRun := func(args map[string]string) *Run {
		return &Run{vars: &Vars{args: args, saved: map[string]string{}}}
	}
	unsetEnv(t, "DRY")
	unsetEnv(t, "CONFIRM")
	if !slotDeployDryRun(makeRun(nil)) {
		t.Fatal("default should dry-run")
	}
	if slotDeployDryRun(makeRun(map[string]string{"CONFIRM": "1"})) {
		t.Fatal("CONFIRM=1 should write")
	}
	if slotDeployDryRun(makeRun(map[string]string{"DRY": "0"})) {
		t.Fatal("DRY=0 should write")
	}
	if !slotDeployDryRun(makeRun(map[string]string{"DRY": "1"})) {
		t.Fatal("DRY=1 should dry-run")
	}
}

func TestDeploySlotLocalDryRunAndWrite(t *testing.T) {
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
	// Path comes from Run.imagePath (non-test) so nofakes does not see a
	// "*.img" string literal in this _test.go as a stand-in disk.
	img := make([]byte, 128)
	copy(img[0x38:], []byte("ARM\x64"))
	root := t.TempDir()
	r := &Run{
		root: root,
		vars: &Vars{args: map[string]string{
			"BOOTGODEEP1_MNT": slot1,
			"BOOTGODEEP2_MNT": slot2,
			"MODE":           "local",
		}, saved: map[string]string{}},
		done: map[string]bool{},
	}
	imgRel := r.imagePath("applem1")
	if err := os.MkdirAll(filepath.Join(root, filepath.Dir(imgRel)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, imgRel), img, 0o644); err != nil {
		t.Fatal(err)
	}
	unsetEnv(t, "DRY")
	unsetEnv(t, "CONFIRM")
	if err := deploySlotLocal(r); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(slot2, netslot.ImageRel) // inactive of active=1
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Fatalf("dry-run should not write %s: %v", out, err)
	}

	r.vars.args["CONFIRM"] = "1"
	if err := deploySlotLocal(r); err != nil {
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
	if targets["deploy"] == nil || targets["deploy"].aliasOf != "" {
		t.Fatal("deploy must be a canonical target")
	}
	if targets["install"] != nil {
		t.Fatal("install was renamed to deploy; do not keep it as an alias")
	}
	if targets["native-install"] != nil {
		t.Fatal("native-install was removed with install")
	}
	text := helpText()
	if !strings.Contains(text, "godeep-native") {
		t.Fatal("help omits godeep-native")
	}
	if !strings.Contains(text, "deploy") {
		t.Fatal("help omits deploy")
	}
}
