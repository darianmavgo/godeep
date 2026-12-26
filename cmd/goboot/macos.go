//go:build godeep

package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"godeep/assets/dtb"
	"godeep/board/goboot"
	"godeep/drivers/apple/spi"
	"godeep/fs/apfs"
	"godeep/kernel/block"
	"godeep/kernel/fdt"
	"godeep/kernel/mmio"
	"godeep/pkg/goboot/adtx"
	"godeep/pkg/goboot/nvram"
)

const apfsRoleSystem = 0x0001

// bootMacOS sets Apple NVRAM's one-shot system:alt-boot-volume variable to the
// macOS APFS System volume on the internal SSD and reboots immediately into
// macOS without asking the user to hold the power button.
func bootMacOS(pl *platform, d *disk) error {
	partUUID, vgUUID, volName, err := findMacOSVolume(d)
	if err != nil {
		return fmt.Errorf("macos: %w", err)
	}
	bootStr, err := nvram.FormatBootVolume(partUUID, vgUUID)
	if err != nil {
		return fmt.Errorf("macos: format boot-volume: %w", err)
	}
	say("macos: target %q -> %s\n", volName, bootStr)

	spiNode := pl.tree.Find("/arm-io/spi0")
	if spiNode == nil {
		return errors.New("macos: /arm-io/spi0 not in ADT")
	}
	spiBase, _, err := adtx.Reg(spiNode, "reg", 0)
	if err != nil {
		return fmt.Errorf("macos: spi0 reg: %w", err)
	}
	bus := goboot.Bus()
	if err := pl.pmgr.PowerOnNode(bus, spiNode); err != nil {
		return fmt.Errorf("macos: power on spi0: %w", err)
	}

	ctrl := spi.Controller{R: mmio.Window{Base: spiBase}}
	ctrl.Init()
	ctrl.SetSpeed(200_000_000, 8_000_000)

	nvOff, nvSize := nvramPartitionFromFDT()
	nor, err := nvram.NewNOR(ctrl, nvOff, nvSize)
	if err != nil {
		return fmt.Errorf("macos: nor fence: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	id, err := nor.ReadJEDECID(ctx)
	if err != nil {
		return fmt.Errorf("macos: spi0 nor flash: %w", err)
	}
	say("macos: spi0 NOR JEDEC %02x %02x %02x, reading nvram %#x+%#x\n", id[0], id[1], id[2], nvOff, nvSize)

	raw, err := nor.ReadPartition(ctx)
	if err != nil {
		return fmt.Errorf("macos: read nvram: %w", err)
	}
	store, err := nvram.Parse(raw)
	if err != nil {
		return fmt.Errorf("macos: parse nvram: %w", err)
	}
	idx, gen := store.ActiveBank()
	say("macos: nvram v3 active bank %d (gen %d)\n", idx, gen)

	store.Set(nvram.AltBootVolumeKey, []byte(bootStr), nvram.VarSystem)
	plan, err := store.PlanWrite()
	if err != nil {
		return fmt.Errorf("macos: plan nvram write: %w", err)
	}
	if err := nor.Apply(ctx, raw, plan); err != nil {
		return fmt.Errorf("macos: write nvram: %w", err)
	}
	say("macos: set system:%s (bank offset %#x, erase=%v); rebooting into macOS...\n",
		nvram.AltBootVolumeKey, plan.Offset, plan.NeedErase)
	return nil
}

// findMacOSVolume scans GPT APFS containers on d for the macOS System volume
// (preferring "Macintosh HD", skipping Asahi/GoDeep stub containers).
func findMacOSVolume(d *disk) (partUUID, vgUUID, volName string, err error) {
	var fallbackPart, fallbackVG, fallbackName string
	for _, p := range d.parts {
		if p.Type != "APFS" && !strings.EqualFold(p.Type, block.TypeAPFS) {
			continue
		}
		r := block.NewReader(context.Background(), p)
		vols, verr := apfs.Volumes(r)
		if verr != nil {
			continue
		}
		for _, v := range vols {
			if v.Role != apfsRoleSystem || v.VolumeGroupUUID == "" {
				continue
			}
			lower := strings.ToLower(v.Name)
			if lower == "godeep" || lower == "omarchy" || strings.Contains(lower, "asahi") {
				continue
			}
			if strings.EqualFold(v.Name, "Macintosh HD") {
				return p.UUID, v.VolumeGroupUUID, v.Name, nil
			}
			if fallbackVG == "" {
				fallbackPart, fallbackVG, fallbackName = p.UUID, v.VolumeGroupUUID, v.Name
			}
		}
	}
	if fallbackVG != "" {
		return fallbackPart, fallbackVG, fallbackName, nil
	}
	return "", "", "", errors.New("no macOS APFS System volume found on SSD")
}

// nvramPartitionFromFDT locates the "nvram" fixed-partition offset and size
// from GoBoot's compiled-in J316s FDT, falling back to 0x700000..0x800000.
func nvramPartitionFromFDT() (uint32, uint32) {
	root, err := fdt.Parse(dtb.J316s)
	if err != nil {
		return nvram.DefaultNVRAMOffset, nvram.DefaultNVRAMSize
	}
	var off, sz uint32
	root.Walk(func(n *fdt.Node) {
		if sz != 0 {
			return
		}
		if labels := n.Strings("label"); len(labels) > 0 && labels[0] == "nvram" {
			if reg := n.U32s("reg"); len(reg) >= 2 && reg[1] >= nvram.PartitionSize {
				off, sz = reg[0], reg[1]
			}
		}
	})
	if sz == 0 {
		return nvram.DefaultNVRAMOffset, nvram.DefaultNVRAMSize
	}
	return off, sz
}
