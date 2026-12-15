//go:build godeep

package main

import (
	"crypto/sha256"
	"fmt"
	"net"
	"strings"

	"godeep/board/goboot"
	"godeep/pkg/goboot/netload"
	"godeep/pkg/goboot/netslot"
)

// diskStore writes each GoDeep netload slot onto its own boot partition
// (BOOTGODEEP1 / BOOTGODEEP2). The active pointer lives on BOOTGODEEP1.
type diskStore struct {
	d      *disk
	listen string
}

func (s *diskStore) partFor(slot netslot.Slot) string {
	return netslot.Label(slot)
}

func (s *diskStore) WriteSlot(slot netslot.Slot, image []byte, info string) error {
	part := s.partFor(slot)
	if err := s.d.WriteFile(part, netslot.ImageRel, image); err != nil {
		return fmt.Errorf("%s: %w", part, err)
	}
	return s.d.WriteFile(part, netslot.InfoRel, []byte(info))
}

func (s *diskStore) Select(slot netslot.Slot) error {
	part := s.partFor(slot)
	if _, err := s.d.ReadFile(part, netslot.ImageRel); err != nil {
		return fmt.Errorf("slot %s (%s) has no %s: %w", slot, part, netslot.ImageRel, err)
	}
	// Active pointer always on BOOTGODEEP1 (stage-2 GoBoot lives there today).
	return s.d.WriteFile(netslot.Label1, netslot.ActiveRel, []byte(netslot.FormatActive(slot)))
}

func (s *diskStore) Status() (netload.Status, error) {
	st := netload.Status{Listen: s.listen}
	if b, err := s.d.ReadFile(netslot.Label1, netslot.ActiveRel); err == nil {
		if a, ok := netslot.ParseActive(b); ok {
			st.Active = a
		}
	}
	for _, slot := range netslot.All() {
		si := netload.SlotInfo{Slot: slot}
		part := s.partFor(slot)
		if img, err := s.d.ReadFile(part, netslot.ImageRel); err == nil {
			si.Present = true
			si.Bytes = len(img)
			si.SHA256 = sha256.Sum256(img)
		}
		if info, err := s.d.ReadFile(part, netslot.InfoRel); err == nil {
			si.Info = string(info)
		}
		st.Slots = append(st.Slots, si)
	}
	return st, nil
}

type wdtBooter struct{ pl *platform }

func (b wdtBooter) Boot() error {
	say("netload: rebooting into active GoDeep slot\n")
	b.pl.wdt.Reboot(goboot.Bus())
	return nil
}

// serveNetload listens for destation pushes onto BOOTGODEEP1/BOOTGODEEP2.
// Networking in GoBoot is not brought up yet (Wi-Fi/PCIe + DHCP + optional
// Tailscale/sshd still need to be wired from board/applem1); until then
// Listen fails and the console says what is missing.
func serveNetload(pl *platform) error {
	d, err := openDiskWritable(pl)
	if err != nil {
		return err
	}
	defer d.Close()
	addr := fmt.Sprintf(":%d", netslot.DefaultPort)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("netload listen %s: %w (Wi-Fi/netstack not up in GoBoot yet)", addr, err)
	}
	defer ln.Close()
	store := &diskStore{d: d, listen: ln.Addr().String()}
	say("netload: listening on %s; slots %s and %s (%s / %s)\n",
		ln.Addr(), netslot.Slot1, netslot.Slot2, netslot.Label1, netslot.Label2)
	say("netload: destation: godeep goboot push -addr <ip>:%d [-slot 1|2] IMAGE\n", netslot.DefaultPort)
	srv := &netload.Server{Store: store, Booter: wdtBooter{pl: pl}, Listen: ln.Addr().String()}
	return srv.Serve(ln)
}

// activeNetSlot reads godeep/active from BOOTGODEEP1.
func activeNetSlot(d *disk) (netslot.Slot, bool) {
	b, err := d.ReadFile(netslot.Label1, netslot.ActiveRel)
	if err != nil {
		return "", false
	}
	return netslot.ParseActive(b)
}

// findSlotPart resolves a slot to a PARTUUID when the volume is present.
func findSlotPart(d *disk, slot netslot.Slot) (string, bool) {
	want := netslot.Label(slot)
	gpt := netslot.GPTName(slot)
	for _, p := range d.parts {
		if strings.EqualFold(p.Name, gpt) || strings.EqualFold(p.Name, want) {
			return p.UUID, true
		}
		if _, _, label, err := openPartFS(p); err == nil && strings.EqualFold(label, want) {
			return p.UUID, true
		}
	}
	return "", false
}
