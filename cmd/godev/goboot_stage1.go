package godev

import (
	_ "embed"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"

	"godeep/pkg/goboot/image"
	"godeep/pkg/goboot/payload"
)

// GoBoot as stage 1 (cmd/goboot/README.md, step B): the godeep stub's
// custom boot object, which only its recoveryOS (1TR) can register. This
// target prepares everything for that step and writes nothing but files
// on GODEEPDATA; the user runs GODEEPDATA:goboot/stage1.sh in 1TR.

//go:embed goboot-stage1.sh
var gobootStage1Script []byte

// asahiStage1 is Asahi's m1n1 stage 1 on the godeep stub (what step2.sh
// registers): the way back, and the source of the config lines.
const asahiStage1 = "/Volumes/godeep/Finish Installation.app/Contents/Resources/boot.bin"

var uuidLine = regexp.MustCompile(`chosen\.asahi,efi-system-partition=([0-9a-f-]{36})\nchainload=([0-9a-f-]{36});m1n1/boot\.bin\n`)

func init() {
	add("goboot-stage1", "GoBoot as stage 1: bin/goboot/goboot-stage1.bin (GoBoot + Asahi's two config lines), copied with Asahi's stage 1 and stage1.sh to GODEEPDATA:goboot/; then, in the godeep stub's 1TR: sh /Volumes/GODEEPDATA/goboot/stage1.sh (undo: stage1.sh undo)", gobootStage1)
}

func gobootStage1(r *Run, _ []string) error {
	if runtime.GOOS == "godeep" {
		return errors.New("goboot-stage1: run it on macOS or Omarchy")
	}
	if err := r.Do("goboot"); err != nil {
		return err
	}
	base, err := os.ReadFile(r.Path("bin/goboot/goboot.bin"))
	if err != nil {
		return err
	}
	hdr, err := image.Parse(base)
	if err != nil {
		return err
	}
	if uint64(len(base)) != hdr.Footprint {
		return fmt.Errorf("goboot.bin: %d bytes, footprint %#x: it already carries payloads", len(base), hdr.Footprint)
	}

	// The config lines: Asahi's own when its stage 1 is readable here (the
	// lines that boot today), else from the backed-up asahi-stage1.bin on
	// GODEEPDATA, else built from BOOTGODEEP1's PARTUUID.
	dir := gobootStage1Dir(r)
	asahi, _ := os.ReadFile(asahiStage1)
	asahiSrc := asahiStage1
	if len(asahi) == 0 && dir != "" {
		if b, err := os.ReadFile(filepath.Join(dir, "asahi-stage1.bin")); err == nil {
			asahi, asahiSrc = b, filepath.Join(dir, "asahi-stage1.bin")
		}
	}
	var lines string
	if m := uuidLine.FindSubmatch(asahi); m != nil && string(m[1]) == string(m[2]) {
		lines = string(m[0])
		fmt.Fprintf(os.Stderr, "goboot-stage1: config lines from Asahi's stage 1 (%s)\n", asahiSrc)
	} else {
		u, err := bootgodeep1UUID(r)
		if err != nil {
			return err
		}
		lines = fmt.Sprintf("chosen.asahi,efi-system-partition=%s\nchainload=%s;m1n1/boot.bin\n", u, u)
	}

	out := append(append(append([]byte{}, base...), lines...), 0, 0, 0, 0)
	set, err := payload.Walk(out[hdr.Footprint:])
	if err != nil {
		return fmt.Errorf("goboot-stage1: payloads don't walk: %w", err)
	}
	if set.Chainload == "" || len(set.Chosen) != 1 || set.ConfigLost {
		return fmt.Errorf("goboot-stage1: config walked as chainload=%q chosen=%v lost=%v", set.Chainload, set.Chosen, set.ConfigLost)
	}
	file := r.Path("bin/goboot/goboot-stage1.bin")
	if err := os.WriteFile(file, out, 0o644); err != nil {
		return err
	}
	fmt.Printf("%s: %d bytes, chainload=%s, %s\n", file, len(out), set.Chainload, set.Chosen[0].Key+"="+set.Chosen[0].Value)

	if dir == "" {
		fmt.Println("goboot-stage1: GODEEPDATA isn't mounted here; copy bin/goboot/goboot-stage1.bin and cmd/godev/goboot-stage1.sh (as stage1.sh) somewhere 1TR can read")
		return nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	files := map[string][]byte{"goboot-stage1.bin": out, "stage1.sh": gobootStage1Script}
	if len(asahi) > 0 && asahiSrc == asahiStage1 {
		files["asahi-stage1.bin"] = asahi
	} else if _, err := os.Stat(filepath.Join(dir, "asahi-stage1.bin")); err != nil {
		fmt.Println("goboot-stage1: Asahi's stage 1 isn't readable here and no copy is on GODEEPDATA; stage1.sh undo will use the stub's own boot.bin")
	}
	for name, b := range files {
		if err := os.WriteFile(filepath.Join(dir, name), b, 0o644); err != nil {
			return err
		}
	}
	shown := strings.TrimPrefix(dir, gobootStage1Mount(r))
	fmt.Printf(`goboot-stage1: written to %s (stage1.sh, goboot-stage1.bin, asahi-stage1.bin)
Next, in the godeep stub's recoveryOS (hold power from off until "Loading startup options", pick godeep, Options, Utilities > Terminal):
  sh /Volumes/GODEEPDATA%s/stage1.sh          (if GODEEPDATA isn't there: diskutil mount GODEEPDATA)
Undo, same place: sh /Volumes/GODEEPDATA%s/stage1.sh undo
`, dir, shown, shown)
	return nil
}

// gobootStage1Mount is where GODEEPDATA is mounted here, or "".
func gobootStage1Mount(r *Run) string {
	mnt, from := r.vars.lookup(r, "GODEEPDATA_MNT")
	places := []string{mnt}
	if from == "default" {
		places = append(places, "/mnt/godeepdata")
	}
	for _, m := range places {
		if fi, err := os.Stat(filepath.Join(m, "godeep")); m != "" && err == nil && fi.IsDir() {
			return m
		}
	}
	return ""
}

func gobootStage1Dir(r *Run) string {
	if m := gobootStage1Mount(r); m != "" {
		return filepath.Join(m, "goboot")
	}
	return ""
}

// bootgodeep1UUID is BOOTGODEEP1's partition UUID, lowercase.
func bootgodeep1UUID(r *Run) (string, error) {
	var s string
	var err error
	if runtime.GOOS == "darwin" {
		s, err = r.Output("diskutil", "info", "BOOTGODEEP1")
		if err == nil {
			for _, l := range strings.Split(s, "\n") {
				if k, v, ok := strings.Cut(l, ":"); ok && strings.TrimSpace(k) == "Disk / Partition UUID" {
					s = strings.TrimSpace(v)
				}
			}
		}
	} else {
		s, err = r.Output("lsblk", "-no", "PARTUUID", "/dev/disk/by-partlabel/bootgodeep1")
		if err != nil || !payload.IsUUID(strings.TrimSpace(s)) {
			if u, uerr := linuxPartUUID("/dev/disk/by-partlabel/bootgodeep1", "/dev/disk/by-label/BOOTGODEEP1"); uerr == nil {
				s, err = u, nil
			}
		}
	}
	if err != nil {
		return "", fmt.Errorf("BOOTGODEEP1's PARTUUID: %w", err)
	}
	s = strings.ToLower(strings.TrimSpace(s))
	if !payload.IsUUID(s) {
		return "", fmt.Errorf("BOOTGODEEP1's PARTUUID: %q isn't a UUID", s)
	}
	return s, nil
}

// linuxPartUUID resolves any of links to its block device and matches it
// against /dev/disk/by-partuuid/*, without needing udev's database via lsblk.
func linuxPartUUID(links ...string) (string, error) {
	var target string
	for _, p := range links {
		if t, err := filepath.EvalSymlinks(p); err == nil {
			target = t
			break
		}
	}
	if target == "" {
		return "", errors.New("no BOOTGODEEP1 device link in /dev/disk")
	}
	entries, err := os.ReadDir("/dev/disk/by-partuuid")
	if err != nil {
		return "", err
	}
	for _, e := range entries {
		if t, err := filepath.EvalSymlinks(filepath.Join("/dev/disk/by-partuuid", e.Name())); err == nil && t == target {
			return strings.ToLower(e.Name()), nil
		}
	}
	return "", fmt.Errorf("no /dev/disk/by-partuuid entry for %s", target)
}
