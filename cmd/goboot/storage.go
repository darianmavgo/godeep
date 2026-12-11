//go:build godeep

package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"time"

	"godeep/board/goboot"
	"godeep/drivers/apple/ans"
	"godeep/fs/fat"
	"godeep/kernel/block"
	"godeep/kernel/dev"
	"godeep/kernel/mmio"
	"godeep/kernel/proc"
	"godeep/pkg/goboot/storage"
)

func init() {
	dev.Register(ans.Driver(func(base uint64) mmio.Regs64 { return mmio.Window{Base: base} }))
}

// disk is the internal SSD, through godeep's own ANS driver, started from
// the ADT (m1n1 nvme_init). Close shuts the firmware down (nvme_shutdown),
// which must happen before the next stage starts it again.
type disk struct {
	dev    block.Device
	parts  []*block.Partition
	devmgr *proc.Proc
	cancel context.CancelFunc
}

func openDisk(pl *platform) (*disk, error) {
	cfg, err := storage.ANSConfig(pl.tree, pl.pmgr)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	mgr := dev.NewManager(proc.NewTable(), nil, goboot.DMA())
	d := &disk{cancel: cancel}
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

// ReadFile reads path from the FAT partition with GPT unique GUID uuid
// (m1n1's rust load_image).
func (d *disk) ReadFile(uuid, path string) ([]byte, error) {
	for _, p := range d.parts {
		if !strings.EqualFold(p.UUID, uuid) {
			continue
		}
		f, err := fat.New(block.NewReader(context.Background(), p))
		if err != nil {
			return nil, fmt.Errorf("partition %s: %v", uuid, err)
		}
		return fs.ReadFile(f, path)
	}
	return nil, fmt.Errorf("no partition %s on the SSD", uuid)
}

// Close stops the driver and waits for the firmware to be shut down.
func (d *disk) Close() {
	d.cancel()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	d.devmgr.Wait(ctx)
}
