package godev

import (
	"fmt"
	"os"
	"path/filepath"
)

// Omarchy capture and the Apple Device Tree dump. linuxref is the directory
// the capture lands in; the target is omarchy-ref, next to omarchy-kit.

func init() {
	add("omarchy-ref", "import an Omarchy capture into testdata/linuxref and regenerate docs/mac/LinuxCoverage.md", func(r *Run, _ []string) error {
		return r.Go(nil, "run", "./cmd/godeep", "linuxref", "all", "-from", filepath.Join(r.V("GODEEPDATA_MNT"), "omarchy"))
	})
	alias("linuxref", "omarchy-ref")
	add("omarchy-kit", "copy tools/omarchy/*.sh onto GODEEPDATA, to run from Omarchy", func(r *Run, _ []string) error {
		mnt := r.V("GODEEPDATA_MNT")
		if fi, err := os.Stat(mnt); err != nil || !fi.IsDir() {
			return fmt.Errorf("%s isn't mounted", mnt)
		}
		dst := filepath.Join(mnt, "godeep-omarchy")
		if err := os.MkdirAll(dst, 0o755); err != nil {
			return err
		}
		files, _ := filepath.Glob(r.Path("tools/omarchy/*.sh"))
		for _, f := range files {
			if err := copyFile(f, filepath.Join(dst, filepath.Base(f)), 0o755); err != nil {
				return err
			}
		}
		fmt.Println("omarchy-kit: in Omarchy: sudo sh /mnt/godeepdata/godeep-omarchy/setup.sh --boot-trace (docs/mac/UseOmarchy.md)")
		return nil
	})
	add("devicetree", "this Mac's Apple Device Tree from macOS (ADT_DEPTH, ADT_NAME, ADT_VERBOSE)", func(r *Run, _ []string) error {
		args := []string{"-p", "IODeviceTree"}
		if d := r.V("ADT_DEPTH"); d != "" {
			args = append(args, "-d", d)
		}
		if n := r.V("ADT_NAME"); n != "" {
			args = append(args, "-n", n)
		}
		if r.On("ADT_VERBOSE") {
			args = append(args, "-l")
		}
		return r.Quiet(nil, "ioreg", args...)
	})
	alias("adt", "devicetree")
}
