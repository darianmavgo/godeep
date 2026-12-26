//go:build godeep

package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"godeep/board/goboot"
	"godeep/drivers/apple/spi"
	"godeep/fs/apfs"
	"godeep/kernel/block"
	"godeep/kernel/mmio"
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

	loc, err := nvram.FindInADT(pl.tree)
	if err != nil {
		return fmt.Errorf("macos: %w", err)
	}
	bus := goboot.Bus()
	if err := pl.pmgr.PowerOnNode(bus, loc.SPINode); err != nil {
		return fmt.Errorf("macos: power on %s: %w", loc.SPINode.Name, err)
	}

	ctrl := spi.Controller{R: mmio.Window{Base: loc.SPIBase}}
	ctrl.Init()
	ctrl.SetSpeed(200_000_000, 8_000_000)

	nor, err := nvram.NewNOR(ctrl, loc.Offset, loc.Size)
	if err != nil {
		return fmt.Errorf("macos: nor fence: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	id, err := nor.ReadJEDECID(ctx)
	if err != nil {
		return fmt.Errorf("macos: %s nor flash: %w", loc.SPINode.Name, err)
	}
	say("macos: %s (%#x) NOR JEDEC %02x %02x %02x, reading nvram %#x+%#x\n",
		loc.SPINode.Name, loc.SPIBase, id[0], id[1], id[2], loc.Offset, loc.Size)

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
