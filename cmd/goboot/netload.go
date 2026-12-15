//go:build godeep

package main

import (
	"context"
	"crypto/sha256"
	"fmt"
	"net"
	"strings"

	"godeep/board/goboot"
	"godeep/fs/fat"
	"godeep/kernel/block"
	"godeep/pkg/goboot/netload"
	"godeep/pkg/goboot/netslot"
)

// diskStore writes netload slots onto GODEEPDATA (or a PARTUUID).
type diskStore struct {
	d      *disk
	partID string // GPT UUID, name, or "GODEEPDATA"
	listen string
}

func (s *diskStore) WriteSlot(slot netslot.Slot, image []byte, info string) error {
	if err := s.d.WriteFile(s.partID, netslot.Image(slot), image); err != nil {
		return err
	}
	return s.d.WriteFile(s.partID, netslot.Info(slot), []byte(info))
}

func (s *diskStore) Select(slot netslot.Slot) error {
	if _, err := s.d.ReadFile(s.partID, netslot.Image(slot)); err != nil {
		return fmt.Errorf("slot %s has no Image.gz: %w", slot, err)
	}
	return s.d.WriteFile(s.partID, netslot.ActiveFile, []byte(netslot.FormatActive(slot)))
}

func (s *diskStore) Status() (netload.Status, error) {
	st := netload.Status{Listen: s.listen}
	if b, err := s.d.ReadFile(s.partID, netslot.ActiveFile); err == nil {
		if a, ok := netslot.ParseActive(b); ok {
			st.Active = a
		}
	}
	for _, slot := range netslot.All() {
		si := netload.SlotInfo{Slot: slot}
		if img, err := s.d.ReadFile(s.partID, netslot.Image(slot)); err == nil {
			si.Present = true
			si.Bytes = len(img)
			si.SHA256 = sha256.Sum256(img)
		}
		if info, err := s.d.ReadFile(s.partID, netslot.Info(slot)); err == nil {
			si.Info = string(info)
		}
		st.Slots = append(st.Slots, si)
	}
	return st, nil
}

type wdtBooter struct{ pl *platform }

func (b wdtBooter) Boot() error {
	say("netload: rebooting into active slot\n")
	b.pl.wdt.Reboot(goboot.Bus())
	return nil
}

// dataPartID picks GODEEPDATA for netload storage: prefer the volume label,
// then a partition named bootgodeep2.
func dataPartID(d *disk) string {
	for _, p := range d.parts {
		r := block.NewReader(context.Background(), p)
		if !fat.Probe(r) {
			continue
		}
		if _, _, label, err := openPartFS(p); err == nil && strings.EqualFold(label, "GODEEPDATA") {
			return p.UUID
		}
	}
	for _, p := range d.parts {
		if strings.EqualFold(p.Name, "bootgodeep2") {
			return p.UUID
		}
	}
	return "GODEEPDATA"
}

// serveNetload listens for destation pushes. Networking in GoBoot is not
// brought up yet (Wi-Fi/PCIe + DHCP + optional Tailscale/sshd still need to
// be wired from board/applem1 into cmd/goboot); until then Listen fails and
// the screen says what is missing. The protocol and FAT slot store are ready.
func serveNetload(pl *platform) error {
	d, err := openDiskWritable(pl)
	if err != nil {
		return err
	}
	defer d.Close()
	part := dataPartID(d)
	addr := fmt.Sprintf(":%d", netslot.DefaultPort)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("netload listen %s: %w (Wi-Fi/netstack not up in GoBoot yet)", addr, err)
	}
	defer ln.Close()
	store := &diskStore{d: d, partID: part, listen: ln.Addr().String()}
	say("netload: listening on %s, storing slots on %s (%s / %s)\n",
		ln.Addr(), part, netslot.SlotOmarchy, netslot.SlotMacOS)
	say("netload: from the destation: godeep goboot push -addr <this-ip>:%d -slot omarchy|macos IMAGE\n", netslot.DefaultPort)
	srv := &netload.Server{Store: store, Booter: wdtBooter{pl: pl}, Listen: ln.Addr().String()}
	if err := srv.Serve(ln); err != nil {
		return err
	}
	return nil // ErrBooted already mapped to nil by Serve
}

// activeNetSlot reads godeep/netslots/active from the data partition.
func activeNetSlot(d *disk, partID string) (netslot.Slot, bool) {
	b, err := d.ReadFile(partID, netslot.ActiveFile)
	if err != nil {
		return "", false
	}
	return netslot.ParseActive(b)
}
