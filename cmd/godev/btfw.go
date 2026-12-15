package godev

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
)

// make firmware-bt: this Mac's Bluetooth firmware (BCM4387) from macOS's
// /usr/share/firmware/bluetooth into drivers/broadcom/btbcm/fw/
// (gitignored: Apple's firmware is never committed), under the names btbcm
// looks for: brcmbt4387<stepping>-apple,<island>-<vendor>.{bin,ptb}. This
// is what Asahi's installer does (asahi_firmware/bluetooth.py): the files
// are copied unchanged, only renamed. The island, stepping and vendor come
// from the Wi-Fi firmware's variant.txt (make firmware-wifi), the same module.
// On Omarchy, tools/omarchy/btfw.sh copies Asahi's own copies instead.

const macBTFirmware = "/usr/share/firmware/bluetooth"

// btVendors maps variant.txt's vendor letter to Apple's file-name tag.
var btVendors = map[string]string{"u": "USI", "m": "MUR", "t": "TDK"}

func init() {
	add("firmware-bt", "copy this Mac's Bluetooth firmware from macOS into drivers/broadcom/btbcm/fw/", func(r *Run, _ []string) error {
		return copyMacBTFirmware(r.root)
	})
	alias("btfw", "firmware-bt")
}

func copyMacBTFirmware(root string) error {
	if runtime.GOOS != "darwin" {
		return errors.New("firmware-bt: macOS only (on Omarchy: sh tools/omarchy/btfw.sh)")
	}
	v, err := os.ReadFile(filepath.Join(root, "drivers/broadcom/brcmfmac/fw/variant.txt"))
	if err != nil {
		return fmt.Errorf("firmware-bt: no Wi-Fi variant.txt to say which module this is (make firmware-wifi first): %w", err)
	}
	kv := map[string]string{}
	for _, f := range strings.Fields(string(v)) {
		if k, val, ok := strings.Cut(f, "="); ok {
			kv[k] = val
		}
	}
	island, rev, vendor := kv["island"], kv["rev"], kv["vendor"]
	tag := btVendors[vendor]
	if kv["chip"] != "4387" || island == "" || rev == "" || tag == "" {
		return fmt.Errorf("btfw: variant.txt says chip=%s rev=%s island=%s vendor=%s; need a BCM4387 with a known vendor", kv["chip"], rev, island, vendor)
	}
	ents, err := os.ReadDir(macBTFirmware)
	if err != nil {
		return fmt.Errorf("btfw: %w", err)
	}
	// BCM4387C2_<version>_PCIE_macOS_MadagascarES2_..._USI_<date>.bin and
	// BCM4387C2_<build>_PCIE_macOS_MadagascarES2_..._USI_K_R_<date>.ptb.
	prefix := "BCM4387" + strings.ToUpper(rev) + "_"
	isl := "_" + strings.ToUpper(island[:1]) + island[1:]
	pick := map[string]string{}
	for _, suffix := range []string{"bin", "ptb"} {
		var cands []string
		for _, e := range ents {
			n := e.Name()
			if strings.HasPrefix(n, prefix) && strings.HasSuffix(n, "."+suffix) && strings.Contains(n, isl) && strings.Contains(n, "_"+tag+"_") {
				cands = append(cands, n)
			}
		}
		if len(cands) == 0 {
			return fmt.Errorf("btfw: no %s%s*%s*_%s_*.%s in %s", prefix, isl, "", tag, suffix, macBTFirmware)
		}
		sort.Strings(cands) // newest last when there are several builds
		pick[suffix] = cands[len(cands)-1]
	}
	out := filepath.Join(root, "drivers/broadcom/btbcm/fw")
	if err := os.MkdirAll(out, 0o755); err != nil {
		return err
	}
	for suffix, src := range pick {
		b, err := os.ReadFile(filepath.Join(macBTFirmware, src))
		if err != nil {
			return fmt.Errorf("btfw: %w", err)
		}
		dst := fmt.Sprintf("brcmbt4387%s-apple,%s-%s.%s", strings.ToLower(rev), island, vendor, suffix)
		if err := os.WriteFile(filepath.Join(out, dst), b, 0o644); err != nil {
			return err
		}
		fmt.Printf("btfw: %s <- %s (%d bytes)\n", dst, src, len(b))
	}
	return nil
}
