package godev

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestMissingMacFirmware(t *testing.T) {
	root := t.TempDir()
	write := func(rel, body string) {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	both := []string{"Wi-Fi (brcmfmac)", "Bluetooth (btbcm)"}
	if got := missingMacFirmware(root); !reflect.DeepEqual(got, both) {
		t.Fatalf("empty checkout: %q", got)
	}
	// only the READMEs, as git has them
	write("drivers/broadcom/brcmfmac/fw/README.md", "x")
	write("drivers/broadcom/btbcm/fw/README.md", "x")
	write("drivers/broadcom/btbcm/fw/brcmbt4387c2-apple,madagascar-u.bin", "") // empty file
	if got := missingMacFirmware(root); !reflect.DeepEqual(got, both) {
		t.Fatalf("READMEs only: %q", got)
	}
	for _, f := range []string{"firmware.bin", "nvram.txt", "clm.blob", "txcap.blob"} {
		write("drivers/broadcom/brcmfmac/fw/"+f, "x")
	}
	if got := missingMacFirmware(root); !reflect.DeepEqual(got, []string{"Bluetooth (btbcm)"}) {
		t.Fatalf("Wi-Fi only: %q", got)
	}
	write("drivers/broadcom/btbcm/fw/brcmbt4387c2-apple,madagascar-u.bin", "x")
	if got := missingMacFirmware(root); got != nil {
		t.Fatalf("all there: %q", got)
	}
}
