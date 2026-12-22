package godev

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"godeep/fs/fat"
)

// Parallels Desktop (docs/parallels/Parallels.md): the arm64 Image, loaded
// by tools/efiboot (a UEFI app: clang --target=aarch64-windows + lld-link)
// with a device tree from tools/efiboot/mkdtb. PD_VM is an arm64 VM
// ("Other" OS); parallels-setup gives it bin/parallels/boot.hdd (a plain
// FAT disk) first in the boot order and its first serial port on
// bin/parallels/serial.sock. The boot disk is formatted and written by
// godeep's own FAT code (fs/fat), not mtools.

const (
	pdDir  = "bin/parallels"
	pdDisk = pdDir + "/boot.hdd"
	pdEFI  = pdDir + "/BOOTAA64.EFI"
)

func init() {
	add("efiboot", "bin/parallels/BOOTAA64.EFI, the UEFI loader (clang + lld-link)", efiboot)
	add("parallels-setup", "attach the boot disk and serial socket to the GoDeep VM, boot disk first", parallelsSetup)
	add("parallels-data", "attach a 128 MiB Mac-layout NVMe disk (GODEEPDATA) to the VM", parallelsData)
	add("parallels", "build, boot the GoDeep VM at its max, then a visual check (LOOK=0 skips it)", parallels)
	add("parallels-open", "parallels, then open the Parallels window (no visual check)", func(r *Run, _ []string) error {
		return r.With("PD_SHOW", "1", "LOOK", "0").Do("parallels")
	})
	alias("parallelsmax", "parallels-open")
}

func efiboot(r *Run, _ []string) error {
	out := r.Path(pdEFI)
	if newer(out, r.Path("tools/efiboot/efiboot.c"), r.Path("tools/efiboot/efi.h")) {
		return nil
	}
	if err := os.MkdirAll(r.Path(pdDir), 0o755); err != nil {
		return err
	}
	obj := pdDir + "/efiboot.obj"
	err := r.Cmd(nil, "clang", "--target=aarch64-windows", "-ffreestanding", "-fno-stack-protector", "-fno-builtin",
		"-mgeneral-regs-only", "-O2", "-Wall", "-c", "tools/efiboot/efiboot.c", "-o", obj)
	if err != nil {
		return err
	}
	return r.Cmd(nil, "lld-link", "/subsystem:efi_application", "/entry:efi_main", "/nodefaultlib", "/machine:arm64", "/out:"+pdEFI, obj)
}

// newer: target exists and is newer than every source.
func newer(target string, sources ...string) bool {
	t, err := os.Stat(target)
	if err != nil {
		return false
	}
	for _, s := range sources {
		if si, err := os.Stat(s); err != nil || si.ModTime().After(t.ModTime()) {
			return false
		}
	}
	return true
}

// pdDiskMB is the boot disk's size: room for the kernel image (89 MB on
// 2026-12-11, past the old 64 MB disk) to grow.
const pdDiskMB = 256

// bootDisk makes the boot disk if it's missing (after godev clean: the VM
// keeps pointing at this path) or smaller than pdDiskMB (it only holds
// files godev writes on every boot): a plain Parallels disk, FAT32 on the
// whole of it, with EFI/BOOT.
func bootDisk(r *Run) error {
	if _, err := os.Stat(r.Path(pdDisk)); err == nil {
		f, err := openHDS(r.Path(pdDisk))
		if err != nil {
			return err
		}
		fi, err := f.Stat()
		f.Close()
		if err != nil {
			return err
		}
		if fi.Size() >= pdDiskMB<<20 {
			return nil
		}
		fmt.Fprintf(os.Stderr, "%s: %s, smaller than %d MB: making it again\n", pdDisk, humanSize(int(fi.Size())), pdDiskMB)
		if err := os.RemoveAll(r.Path(pdDisk)); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(r.Path(pdDir), 0o755); err != nil {
		return err
	}
	if err := r.Cmd(nil, "prl_disk_tool", "create", "--hdd", pdDisk, "--size", fmt.Sprintf("%dM", pdDiskMB)); err != nil {
		return err
	}
	f, err := openHDS(r.Path(pdDisk))
	if err != nil {
		return err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return err
	}
	if err := fat.Format(f, fi.Size(), "GODEEPBOOT"); err != nil {
		return err
	}
	v, err := fat.NewWritable(f, f)
	if err != nil {
		return err
	}
	if err := v.Mkdir("EFI"); err != nil {
		return err
	}
	return v.Mkdir("EFI/BOOT")
}

// openHDS opens the disk image inside a Parallels .hdd bundle.
func openHDS(hdd string) (*os.File, error) {
	m, _ := filepath.Glob(filepath.Join(hdd, "*.hds"))
	if len(m) != 1 {
		return nil, fmt.Errorf("%s: want one .hds image in it, found %d", hdd, len(m))
	}
	return os.OpenFile(m[0], os.O_RDWR, 0)
}

// putBoot writes files onto the boot disk (path on the disk -> contents;
// nil: remove it).
func putBoot(r *Run, files map[string][]byte) error {
	f, err := openHDS(r.Path(pdDisk))
	if err != nil {
		return err
	}
	defer f.Close()
	v, err := fat.NewWritable(f, f)
	if err != nil {
		return fmt.Errorf("%s: %w", pdDisk, err)
	}
	for name, b := range files {
		if b == nil {
			if err := v.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
			continue
		}
		fmt.Fprintf(os.Stderr, "%s -> %s:/%s\n", humanSize(len(b)), pdDisk, name)
		if err := v.WriteFile(name, b); err != nil {
			return fmt.Errorf("%s:/%s: %w", pdDisk, name, err)
		}
	}
	return f.Sync()
}

func humanSize(n int) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d B", n)
}

// prlStop kills the VM, which may not be running.
func prlStop(r *Run) {
	r.cmdIn(r.root, "prlctl", "stop", r.V("PD_VM"), "--kill").Run()
}

func acquireParallelsLease(r *Run, task string) (*LeaseHandle, error) {
	if r.On("NO_LEASE") {
		return nil, nil
	}
	vm := strings.TrimSpace(r.V("PD_VM"))
	if vm == "" {
		vm = "GoDeep"
	}
	opts := LeaseOptions{
		Resource: "parallels-" + vm,
		Task:     task,
		TTL:      DefaultLeaseTTL,
	}
	h, err := AcquireLease(r.ctx, "", opts)
	if err == nil {
		return h, nil
	}
	if !errors.Is(err, ErrLeaseHeld) || r.V("LEASE_WAIT") == "0" {
		return nil, err
	}
	fmt.Fprintf(os.Stderr, "godev: waiting for %s (%v)\n", opts.Resource, err)
	return WaitLease(r.ctx, "", opts)
}

func parallelsSetup(r *Run, _ []string) error {
	lease, err := acquireParallelsLease(r, "parallels-setup")
	if err != nil {
		return err
	}
	defer lease.Release()
	if err := bootDisk(r); err != nil {
		return err
	}
	vm := r.V("PD_VM")
	prlStop(r)
	if err := r.Cmd(nil, "prlctl", "set", vm, "--cpus", r.V("PD_CPUS"), "--memsize", "4096", "--on-window-close", "keep-running"); err != nil {
		return err
	}
	disk, sock := r.Path(pdDisk), r.Path(pdDir+"/serial.sock")
	info, err := r.Output("prlctl", "list", "-i", vm)
	if err != nil {
		return err
	}
	if !strings.Contains(info, disk) {
		if err := r.Cmd(nil, "prlctl", "set", vm, "--device-add", "hdd", "--image", disk); err != nil {
			return err
		}
	}
	if !strings.Contains(info, "serial0 ") {
		if err := r.Cmd(nil, "prlctl", "set", vm, "--device-add", "serial", "--socket", sock, "--socket-mode", "server"); err != nil {
			return err
		}
	}
	if err := r.Cmd(nil, "prlctl", "set", vm, "--device-set", "serial0", "--socket", sock, "--socket-mode", "server"); err != nil {
		return err
	}
	if info, err = r.Output("prlctl", "list", "-i", vm); err != nil {
		return err
	}
	dev := ""
	for _, l := range strings.Split(info, "\n") {
		if strings.Contains(l, disk) {
			if f := strings.Fields(l); len(f) > 0 {
				dev = f[0]
			}
		}
	}
	if dev == "" {
		return fmt.Errorf("%s doesn't list %s", vm, disk)
	}
	return r.Cmd(nil, "prlctl", "set", vm, "--device-bootorder", dev)
}

func parallelsData(r *Run, _ []string) error {
	lease, err := acquireParallelsLease(r, "parallels-data")
	if err != nil {
		return err
	}
	defer lease.Release()
	vm := r.V("PD_VM")
	img := pdDir + "/data.img"
	if err := os.MkdirAll(r.Path(pdDir), 0o755); err != nil {
		return err
	}
	if err := r.Go(nil, "run", "./cmd/godeep", "mkdisk", "-mac", "-size", "134217728", "-o", img); err != nil {
		return err
	}
	prlStop(r)
	info, err := r.Output("prlctl", "list", "-i", vm)
	if err != nil {
		return err
	}
	if !strings.Contains(info, "nvme:") {
		r.cmdIn(r.root, "prlctl", "set", vm, "--distribution", "linux").Run()
		if err := r.Cmd(nil, "prlctl", "set", vm, "--device-add", "hdd", "--iface", "nvme", "--type", "plain", "--size", "128"); err != nil {
			return err
		}
		if info, err = r.Output("prlctl", "list", "-i", vm); err != nil {
			return err
		}
	}
	hdd := ""
	for _, l := range strings.Split(info, "\n") {
		if !strings.Contains(l, "nvme:") {
			continue
		}
		if _, rest, ok := strings.Cut(l, "image='"); ok {
			hdd, _, _ = strings.Cut(rest, "'")
		}
	}
	if hdd == "" {
		return fmt.Errorf("%s has no NVMe disk image", vm)
	}
	dst, err := openHDS(hdd)
	if err != nil {
		return err
	}
	defer dst.Close()
	src, err := os.Open(r.Path(img))
	if err != nil {
		return err
	}
	defer src.Close()
	fmt.Fprintf(os.Stderr, "%s -> %s\n", img, dst.Name())
	if _, err := io.Copy(io.NewOffsetWriter(dst, 0), src); err != nil { // over the start, like dd conv=notrunc
		return err
	}
	return dst.Sync()
}

func parallels(r *Run, _ []string) error {
	lease, err := acquireParallelsLease(r, "parallels")
	if err != nil {
		return err
	}
	defer lease.Release()
	if err := r.Need("image", "efiboot"); err != nil {
		return err
	}
	vm := r.V("PD_VM")
	dtb := pdDir + "/parallels.dtb"
	if err := r.Go(nil, "run", "./cmd/godeep", "mkdtb", "-cpus", r.V("PD_CPUS"), "-mem", r.V("PD_MEM"),
		"-bootargs", r.V("BOOTARGS"), "-o", dtb); err != nil {
		return err
	}
	// a suspended VM ignores stop, and start would resume the old kernel
	if list, err := r.Output("prlctl", "list", "-a"); err == nil {
		for _, l := range strings.Split(list, "\n") {
			if strings.Contains(l, "suspended") && strings.HasSuffix(strings.TrimSpace(l), " "+vm) {
				r.cmdIn(r.root, "prlctl", "resume", vm).Run()
			}
		}
	}
	prlStop(r)
	if err := bootDisk(r); err != nil { // after the stop: it may make the disk again
		return err
	}
	// the VM's cores and RAM must match the tree's (CPU_ON, /memory)
	set := []string{"set", vm, "--cpus", r.V("PD_CPUS"), "--memsize", r.V("PD_MEM"), "--high-resolution", r.V("PD_HIRES"),
		"--video-adapter-type", r.V("PD_VIDEO"), "--startup-view", r.V("PD_VIEW")}
	set = append(set, strings.Fields(r.V("PD_EXTRA_SET"))...)
	if err := r.Cmd(nil, "prlctl", set...); err != nil {
		return err
	}
	files := map[string][]byte{}
	for disk, local := range map[string]string{
		"EFI/BOOT/BOOTAA64.EFI": pdEFI,
		"godeep.img":            r.imagePath(r.V("BOARD")),
		"parallels.dtb":         dtb,
	} {
		b, err := os.ReadFile(r.Path(local))
		if err != nil {
			return err
		}
		files[disk] = b
	}
	files["godeep.mode"] = nil
	if m := r.V("PD_MODE"); m != "" {
		files["godeep.mode"] = []byte(m)
	}
	if err := putBoot(r, files); err != nil {
		return err
	}
	if err := r.Cmd(nil, "prlctl", "start", vm); err != nil {
		return err
	}
	if r.On("PD_SHOW") {
		r.Cmd(nil, "open", "-a", "Parallels Desktop")
	}
	if r.V("LOOK") != "0" {
		args := []string{"run", "./cmd/godeep", "pdlook", "-vm", vm, "-scenario", "tools/pdlook/scenarios/" + r.V("SCENARIO") + ".look"}
		if r.On("APPROVE") {
			args = append(args, "-approve")
		}
		if err := r.Go(nil, args...); err != nil {
			fmt.Println("parallels: look found problems: bin/parallels/look/latest/report.md")
		}
	}
	return nil
}
