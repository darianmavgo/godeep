package linuxref

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// Only these files are imported (text, small, useful as reference); the
// binary device tree and anything else a capture holds stay on GODEEPDATA.
var importable = map[string]bool{
	"MANIFEST": true, "dmesg.txt": true, "journal-kernel.txt": true,
	"rtkit-boot.trace": true, "rtkit.trace": true, "rtkit-dmesg.txt": true, "kprobe_events.txt": true,
	"devicetree.dts": true, "bindings.tsv": true, "mailboxes.tsv": true, "lsmod.txt": true,
	"interrupts-0.txt": true, "interrupts-1.txt": true, "iomem.txt": true,
	"pm_genpd_summary.txt": true, "clk_summary.txt": true, "regulator_summary.txt": true, "dyndbg-sites.txt": true,
	"lspci.txt": true, "lsusb.txt": true, "typec.txt": true, "i2c.txt": true, "sensors.txt": true,
	"alsa-cards.txt": true, "alsa-controls.txt": true, "drm-modes.txt": true, "drm.txt": true, "backlight.txt": true,
	"input-devices.txt": true, "wifi-dmesg.txt": true, "iw.txt": true, "bluetooth.txt": true,
	"nvme-id-ctrl.txt": true, "nvme-smart.txt": true, "command.out": true,
	"tbt-plugged.txt": true, "tbt-unplugged.txt": true, // scenarios.sh thunderbolt (tbt.sh)
}

// importAll copies every capture in from that isn't in to yet, sanitized,
// and returns the new directories.
func importAll(from, to string) ([]string, error) {
	ents, err := os.ReadDir(from)
	if err != nil {
		return nil, fmt.Errorf("%w (is GODEEPDATA mounted? did capture.sh run on Omarchy?)", err)
	}
	var out []string
	for _, e := range ents {
		if !e.IsDir() {
			continue
		}
		dst := filepath.Join(to, e.Name())
		if _, err := os.Stat(dst); err == nil {
			continue // already imported
		}
		if err := importOne(filepath.Join(from, e.Name()), dst); err != nil {
			return out, fmt.Errorf("%s: %w", e.Name(), err)
		}
		out = append(out, dst)
	}
	sort.Strings(out)
	return out, nil
}

func importOne(src, dst string) error {
	ents, err := os.ReadDir(src)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return err
	}
	for _, e := range ents {
		if e.IsDir() || !importable[e.Name()] {
			continue
		}
		b, err := os.ReadFile(filepath.Join(src, e.Name()))
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(dst, e.Name()), []byte(sanitize(e.Name(), string(b))), 0o644); err != nil {
			return err
		}
	}
	return nil
}

var (
	reMAC = regexp.MustCompile(`(?i)\b(?:[0-9a-f]{2}[:-]){5}[0-9a-f]{2}\b`)
	// device tree properties that identify this particular Mac or radio
	reDTSecret = regexp.MustCompile(`(?m)^(\s*(?:serial-number|local-mac-address|mac-address|local-bd-address|bd-address|wifi-calibration[\w-]*|apple,serial[\w-]*|board-id-unique|mlb-serial-number|chip-unique-id|ecid)\s*=\s*)[^;]*;`)
	reSerialKV = regexp.MustCompile(`(?im)^(\s*(?:serial|serial number|sn|ecid|mlb)\s*[:=]\s*)\S.*$`)
	reUUID     = regexp.MustCompile(`(?i)\b[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\b`)
)

// sanitize removes what identifies this Mac and its radios before a
// capture goes into the repository: MAC and Bluetooth addresses, serial
// numbers, chip IDs, partition UUIDs.
func sanitize(name, s string) string {
	s = reMAC.ReplaceAllString(s, "xx:xx:xx:xx:xx:xx")
	s = reUUID.ReplaceAllString(s, "00000000-0000-0000-0000-000000000000")
	s = reDTSecret.ReplaceAllString(s, `${1}"(removed)";`)
	if name == "nvme-id-ctrl.txt" || name == "lsusb.txt" || name == "sensors.txt" {
		s = reSerialKV.ReplaceAllString(s, `${1}(removed)`)
	}
	return s
}

// newestCapture is the newest imported directory with bindings.tsv.
func newestCapture(dir string) string {
	var best string
	filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && d.Name() == "bindings.tsv" && filepath.Dir(p) > best {
			best = filepath.Dir(p)
		}
		return nil
	})
	return best
}

func readLines(path string) []string {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	return strings.Split(strings.TrimRight(string(b), "\n"), "\n")
}
