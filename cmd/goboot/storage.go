//go:build godeep

package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"sort"
	"strings"
	"time"

	"godeep/board/goboot"
	"godeep/drivers/apple/ans"
	"godeep/fs/ext4"
	"godeep/fs/fat"
	"godeep/kernel/block"
	"godeep/kernel/dev"
	"godeep/kernel/mmio"
	"godeep/kernel/proc"
	"godeep/pkg/goboot/menu"
	"godeep/pkg/goboot/storage"
)

func init() {
	dev.Register(ans.Driver(func(base uint64) mmio.Regs64 { return mmio.Window{Base: base} }))
}

// disk is the internal SSD, through godeep's own ANS driver, started from
// the ADT (m1n1 nvme_init). Close shuts the firmware down (nvme_shutdown),
// which must happen before the next stage starts it again.
type disk struct {
	dev      block.Device
	parts    []*block.Partition
	devmgr   *proc.Proc
	cancel   context.CancelFunc
	writable bool
}

func openDisk(pl *platform) (*disk, error) {
	return openDiskOpt(pl, false)
}

// openDiskWritable opens the SSD with ANS writes enabled (fenced to
// GODEEPDATA, BOOTGODEEP1 and BOOTGODEEP2) for netload slot stores.
func openDiskWritable(pl *platform) (*disk, error) {
	return openDiskOpt(pl, true)
}

func openDiskOpt(pl *platform, writes bool) (*disk, error) {
	cfg, err := storage.ANSConfig(pl.tree, pl.pmgr)
	if err != nil {
		return nil, err
	}
	cfg.Writes = writes
	ctx, cancel := context.WithCancel(context.Background())
	mgr := dev.NewManager(proc.NewTable(), nil, goboot.DMA())
	d := &disk{cancel: cancel, writable: writes}
	d.devmgr = mgr.Start(ctx, []dev.Node{{Name: "ans", Compatible: ans.Compatible, Config: cfg}})
	gctx, gcancel := context.WithTimeout(ctx, 15*time.Second)
	svc, err := mgr.Get(gctx, "ans")
	gcancel()
	if err != nil {
		d.Close()
		return nil, err
	}
	var ok bool
	if d.dev, ok = svc.(block.Device); !ok {
		d.Close()
		return nil, errors.New("storage: ans is not a block device")
	}
	if d.parts, _, err = block.Partitions(ctx, d.dev); err != nil {
		d.Close()
		return nil, err
	}
	return d, nil
}

// openPartFS probes and mounts a FAT12/16/32 or ext2/3/4 partition read-only.
func openPartFS(p *block.Partition) (fsys fs.FS, kind, label string, err error) {
	r := block.NewReader(context.Background(), p)
	if fat.Probe(r) {
		f, ferr := fat.New(r)
		if ferr != nil {
			return nil, "", "", ferr
		}
		return f, f.Type(), f.Label(), nil
	}
	if ext4.Probe(r) {
		f, eerr := ext4.New(r)
		if eerr != nil {
			return nil, "", "", eerr
		}
		return f, f.Type(), f.Label(), nil
	}
	return nil, "", "", fmt.Errorf("partition %s (%s): neither FAT nor ext2/3/4", p.UUID, p.Name)
}

// OpenFS opens a FAT or ext2/3/4 partition by GPT PARTUUID, GPT partition
// name, or filesystem volume label (e.g. "GODEEPDATA", "OMARCHY_BOOT").
func (d *disk) OpenFS(partID string) (fs.FS, *block.Partition, error) {
	// Fast path: match GPT PARTUUID or GPT partition name directly.
	for _, p := range d.parts {
		if strings.EqualFold(p.UUID, partID) || (p.Name != "" && strings.EqualFold(p.Name, partID)) {
			f, _, _, err := openPartFS(p)
			return f, p, err
		}
	}
	// Fallback: match filesystem volume label across FAT/ext4 partitions.
	for _, p := range d.parts {
		f, _, label, err := openPartFS(p)
		if err == nil && label != "" && strings.EqualFold(label, partID) {
			return f, p, nil
		}
	}
	return nil, nil, fmt.Errorf("no partition %q on the SSD", partID)
}

// PartLabel resolves a partition identifier (PARTUUID, GPT name, or FAT label)
// to its filesystem volume label if available, otherwise its GPT name or partID.
func (d *disk) PartLabel(partID string) string {
	for _, p := range d.parts {
		if strings.EqualFold(p.UUID, partID) || (p.Name != "" && strings.EqualFold(p.Name, partID)) {
			if _, _, label, err := openPartFS(p); err == nil && label != "" {
				return label
			}
			if p.Name != "" {
				return p.Name
			}
			return p.UUID
		}
	}
	return partID
}

// FileExists reports whether path exists and is non-empty on partID without reading its contents.
func (d *disk) FileExists(partID, path string) bool {
	f, _, err := d.OpenFS(partID)
	if err != nil {
		return false
	}
	info, err := fs.Stat(f, strings.TrimPrefix(path, "/"))
	return err == nil && !info.IsDir() && info.Size() > 0
}

// ReadFile reads path from the FAT or ext2/3/4 partition identified by partID
// (GPT PARTUUID, GPT name, or volume label).
func (d *disk) ReadFile(partID, path string) ([]byte, error) {
	f, _, err := d.OpenFS(partID)
	if err != nil {
		return nil, err
	}
	return fs.ReadFile(f, strings.TrimPrefix(path, "/"))
}

// openWritableFAT opens a FAT partition for writing (GODEEPDATA / BOOTGODEEP1
// via the ANS write fence). ext4 is not written from GoBoot.
func (d *disk) openWritableFAT(partID string) (*fat.FS, *block.Partition, *block.Reader, error) {
	for _, p := range d.parts {
		if !(strings.EqualFold(p.UUID, partID) || (p.Name != "" && strings.EqualFold(p.Name, partID))) {
			continue
		}
		r := block.NewReader(context.Background(), p)
		if !fat.Probe(r) {
			return nil, nil, nil, fmt.Errorf("partition %s is not FAT", partID)
		}
		if !block.Writable(p) {
			return nil, nil, nil, fmt.Errorf("partition %s is not writable from GoBoot", partID)
		}
		f, err := fat.NewWritable(r, r)
		if err != nil {
			return nil, nil, nil, err
		}
		return f, p, r, nil
	}
	// Label fallback.
	for _, p := range d.parts {
		r := block.NewReader(context.Background(), p)
		if !fat.Probe(r) {
			continue
		}
		ro, err := fat.New(r)
		if err != nil || !strings.EqualFold(ro.Label(), partID) {
			continue
		}
		if !block.Writable(p) {
			return nil, nil, nil, fmt.Errorf("partition %s is not writable from GoBoot", partID)
		}
		f, err := fat.NewWritable(r, r)
		if err != nil {
			return nil, nil, nil, err
		}
		return f, p, r, nil
	}
	return nil, nil, nil, fmt.Errorf("no FAT partition %q", partID)
}

// WriteFile creates or replaces path on a writable FAT partition (parents made).
func (d *disk) WriteFile(partID, path string, data []byte) error {
	path = strings.TrimPrefix(path, "/")
	f, _, r, err := d.openWritableFAT(partID)
	if err != nil {
		return err
	}
	parts := strings.Split(path, "/")
	for i := 1; i < len(parts); i++ {
		_ = f.Mkdir(strings.Join(parts[:i], "/")) // may already exist
	}
	if err := f.WriteFile(path, data); err != nil {
		return err
	}
	return r.Sync()
}

// RemoveFile deletes path from a writable FAT partition and syncs to disk.
func (d *disk) RemoveFile(partID, path string) error {
	path = strings.TrimPrefix(path, "/")
	f, _, r, err := d.openWritableFAT(partID)
	if err != nil {
		return err
	}
	if err := f.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return r.Sync()
}

// DiscoverBLS scans FAT and ext2/3/4 partitions on the SSD for freedesktop
// Boot Loader Specification entries under loader/entries/*.conf.
func (d *disk) DiscoverBLS() []menu.Entry {
	var entries []menu.Entry
	for _, p := range d.parts {
		f, _, _, err := openPartFS(p)
		if err != nil {
			continue
		}
		des, err := fs.ReadDir(f, "loader/entries")
		if err != nil {
			continue
		}
		var names []string
		for _, de := range des {
			if !de.IsDir() && strings.HasSuffix(de.Name(), ".conf") {
				names = append(names, de.Name())
			}
		}
		sort.Strings(names)
		for _, name := range names {
			b, err := fs.ReadFile(f, "loader/entries/"+name)
			if err != nil {
				continue
			}
			id := strings.TrimSuffix(name, ".conf")
			if e, err := menu.ParseBLS(p.UUID, id, b); err == nil {
				entries = append(entries, e)
			}
		}
	}
	return entries
}

// Close stops the driver and waits for the firmware to be shut down.
func (d *disk) Close() {
	d.cancel()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	d.devmgr.Wait(ctx)
}
