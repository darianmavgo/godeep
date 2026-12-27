package netstack

import (
	"errors"
	"fmt"
	"net/netip"

	"gvisor.dev/gvisor/pkg/tcpip/network/ipv4"
)

// Setup is what a person chose for the network the interface is on. Its
// zero value is all automatic.
type Setup struct {
	Addr    netip.Prefix // a fixed address; invalid: DHCP gives one
	Gateway netip.Addr   // with a fixed address
	DNS     []netip.Addr // instead of DHCP's
}

// Check reports what is wrong with a setup, in words for people.
func (s Setup) Check() error {
	if s.Addr.IsValid() {
		a := s.Addr.Addr()
		switch {
		case !a.Is4():
			return errors.New("the address must be IPv4, like 192.168.1.20/24")
		case s.Addr.Bits() < 1 || s.Addr.Bits() > 30:
			return fmt.Errorf("/%d leaves no room for other computers; most networks are /24", s.Addr.Bits())
		case a == s.Addr.Masked().Addr() || a.IsMulticast() || a.IsLoopback() || a.IsUnspecified():
			return fmt.Errorf("%s isn't an address a computer can have", a)
		case s.Gateway.IsValid() && (!s.Gateway.Is4() || !s.Addr.Contains(s.Gateway) || s.Gateway == a):
			return fmt.Errorf("the router %s isn't another address in %s", s.Gateway, s.Addr.Masked())
		}
	} else if s.Gateway.IsValid() {
		return errors.New("a router goes with a fixed address")
	}
	for _, d := range s.DNS {
		if !d.Is4() || d.IsUnspecified() {
			return fmt.Errorf("the DNS server %s must be an IPv4 address", d)
		}
	}
	return nil
}

func (s Setup) equal(o Setup) bool {
	if s.Addr != o.Addr || s.Gateway != o.Gateway || len(s.DNS) != len(o.DNS) {
		return false
	}
	for i := range s.DNS {
		if s.DNS[i] != o.DNS[i] {
			return false
		}
	}
	return true
}

var errPinned = errors.New("netstack: the address was set at boot and stays")

// SetUp takes the person's choices. A fixed address or other name servers
// count at once; going back to automatic wakes whoever runs DHCP (Changed).
func (st *Stack) SetUp(s Setup) error {
	if err := s.Check(); err != nil {
		return err
	}
	st.mu.Lock()
	if st.pinned {
		st.mu.Unlock()
		return errPinned
	}
	if st.setup.equal(s) {
		st.mu.Unlock()
		return nil
	}
	old := st.setup
	st.setup = s
	cfg, lease, source := st.cfg, st.lease, st.source
	st.mu.Unlock()

	var err error
	switch {
	case s.Addr.IsValid():
		err = st.Configure(Config{Addr: s.Addr, Gateway: s.Gateway, DNS: s.DNS}, "manual")
	case old.Addr.IsValid(): // DHCP takes over; until it answers, as it was
	case cfg.Addr.IsValid():
		if cfg.DNS = s.DNS; len(cfg.DNS) == 0 {
			cfg.DNS = lease.DNS
		}
		err = st.Configure(cfg, source)
	}
	select {
	case st.changed <- struct{}{}:
	default:
	}
	return err
}

// SetupNow is the person's choices.
func (st *Stack) SetupNow() Setup { st.mu.Lock(); defer st.mu.Unlock(); return st.setup }

// Changed receives after SetUp changed something.
func (st *Stack) Changed() <-chan struct{} { return st.changed }

// Manual reports whether the address is fixed: DHCP has nothing to do.
func (st *Stack) Manual() bool {
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.pinned || st.setup.Addr.IsValid()
}

// RenewDHCP wakes the DHCP follower to request a fresh lease immediately.
func (st *Stack) RenewDHCP() error {
	if st.Manual() {
		return errors.New("netstack: address is manual or pinned; switch to automatic to use DHCP")
	}
	select {
	case st.changed <- struct{}{}:
	default:
	}
	return nil
}

// Source says where the address comes from: "dhcp from ...", "manual", ...
func (st *Stack) Source() string { st.mu.Lock(); defer st.mu.Unlock(); return st.source }

// Reassert puts the fixed address back if a lease that was under way when
// the person chose it took its place.
func (st *Stack) Reassert() {
	st.mu.Lock()
	s, cfg, pinned := st.setup, st.cfg, st.pinned
	st.mu.Unlock()
	if !pinned && s.Addr.IsValid() && cfg.Addr != s.Addr {
		_ = st.Configure(Config{Addr: s.Addr, Gateway: s.Gateway, DNS: s.DNS}, "manual")
	}
}

// NewNetwork forgets the hardware addresses of the neighbors: after moving
// to another network the router's address may belong to another router.
func (st *Stack) NewNetwork() { _ = st.s.ClearNeighbors(nicID, ipv4.ProtocolNumber) }
