// Package pmgr turns on Apple Silicon power domains ("apple,pmgr-pwrstate"),
// after Linux's apple-pmgr-pwrstate.c and U-Boot's apple-pmgr.c.
//
// Each domain is one 32-bit register inside a PMGR block. Software writes a
// target power state; the hardware reports the state it reached. Domains
// form a tree ("power-domains" points at the parents) and a child can only
// be on if its parents are. Off is for blocks that must be power-cycled
// (Thunderbolt's ACIO, between cables); everything else stays on.
package pmgr

import (
	"context"
	"errors"
	"fmt"
	"time"

	"godeep/kernel/fdt"
	"godeep/kernel/mmio"
)

// Register bits.
const (
	RESET        = 1 << 31
	DEV_DISABLE  = 1 << 10
	WAS_CLKGATED = 1 << 9 // write 1 to clear
	WAS_PWRGATED = 1 << 8 // write 1 to clear
	PS_RESET     = 1 << 12
	BUSY         = 1 << 11
	PS_ACTUAL    = 0xf << 4
	PS_TARGET    = 0xf

	ACTIVE  = 0xf
	PWRGATE = 0x0
)

// Timeout for a domain to reach the target state.
const Timeout = 100 * time.Millisecond

// Domain is one power domain register.
type Domain struct {
	Name string // device-tree node name, e.g. "power-controller@208"
	Addr uint64 // physical address of its register

	// What Off must respect (Linux's apple-pmgr-pwrstate properties).
	Keep         bool  // apple,always-on or apple,firmware-owned: never off
	MinState     uint8 // apple,min-state: never below this
	ForceDisable bool  // apple,force-disable: set DEV_DISABLE before power-down
	ForceReset   bool  // apple,force-reset: set reset before power-down
}

// On brings the domain at r to ACTIVE. It writes only if the domain isn't
// already active, never sets the write-1-to-clear WAS_* bits, and releases
// RESET and DEV_DISABLE. switched reports whether it had to write.
func On(ctx context.Context, r mmio.Regs) (switched bool, err error) {
	v := r.Read32(0)
	if (v&PS_ACTUAL)>>4 == ACTIVE && v&(RESET|DEV_DISABLE) == 0 {
		return false, nil
	}
	v &^= WAS_CLKGATED | WAS_PWRGATED | PS_TARGET | RESET | DEV_DISABLE
	r.Write32(0, v|ACTIVE)
	deadline := time.Now().Add(Timeout)
	for {
		v = r.Read32(0)
		if (v&PS_ACTUAL)>>4 == ACTIVE {
			return true, nil
		}
		if time.Now().After(deadline) {
			return true, fmt.Errorf("still in state %#x after %v (register %#x)", (v&PS_ACTUAL)>>4, Timeout, v)
		}
		if err := ctx.Err(); err != nil {
			return true, err
		}
		time.Sleep(50 * time.Microsecond)
	}
}

// Off powers a domain down (Linux's apple_pmgr_ps_power_off): its
// disable and reset bits first if the tree asks for them, then the target
// state PWRGATE (or its minimum state), waiting for the hardware to get
// there. Domains marked always-on or firmware-owned are left alone.
func Off(ctx context.Context, r mmio.Regs, d Domain) error {
	if d.Keep {
		return nil
	}
	v := r.Read32(0)
	if d.ForceDisable || d.ForceReset {
		pre := v &^ (WAS_CLKGATED | WAS_PWRGATED | BUSY)
		if d.ForceDisable {
			pre |= DEV_DISABLE
		}
		if d.ForceReset {
			pre |= PS_RESET
		}
		r.Write32(0, pre)
		v = r.Read32(0)
	}
	target := uint32(PWRGATE)
	if uint32(d.MinState) > target {
		target = uint32(d.MinState)
	}
	v &^= DEV_DISABLE | PS_RESET | WAS_CLKGATED | WAS_PWRGATED | BUSY | PS_TARGET
	r.Write32(0, v|target)
	deadline := time.Now().Add(Timeout)
	for {
		v = r.Read32(0)
		if (v&PS_ACTUAL)>>4 == target {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("pmgr: %s still in state %#x after %v (register %#x)", d.Name, (v&PS_ACTUAL)>>4, Timeout, v)
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		time.Sleep(50 * time.Microsecond)
	}
}

// isPMPReport reports whether n is an Apple PMP power/bandwidth-reporting
// genpd wrapper (e.g. "apple,t6000-pmp-v2-report-entry") rather than an
// apple,pmgr-pwrstate register. Its own power-domains property points to
// the underlying PMGR power-state domain(s).
func isPMPReport(n *fdt.Node) bool {
	for _, c := range n.Strings("compatible") {
		if c == "apple,pmp-report-entry" || c == "apple,t6000-pmp-v2-report-entry" ||
			(len(c) > len("-pmp-v2-report-entry") && c[len(c)-len("-pmp-v2-report-entry"):] == "-pmp-v2-report-entry") ||
			(len(c) > len("-pmp-report-entry") && c[len(c)-len("-pmp-report-entry"):] == "-pmp-report-entry") {
			return true
		}
	}
	return false
}

// Listed returns only the domains dev names in its own "power-domains"
// (not their parents): the ones a driver that power-cycles its block
// turns off, children before parents being the caller's order. PMP report
// wrapper nodes are unwrapped to their underlying PMGR power-state domains.
func Listed(dev *fdt.Node) ([]Domain, error) {
	var out []Domain
	var collect func(n *fdt.Node, depth int, keep bool) error
	collect = func(n *fdt.Node, depth int, keep bool) error {
		if depth > 32 {
			return errors.New("pmgr: power-domains loop")
		}
		refs, err := n.Refs("power-domains", "#power-domain-cells")
		if err != nil {
			return err
		}
		for _, ref := range refs {
			if isPMPReport(ref.Node) {
				k := keep || has(ref.Node, "apple,always-on") || has(ref.Node, "apple,firmware-owned")
				if err := collect(ref.Node, depth+1, k); err != nil {
					return err
				}
				continue
			}
			d, err := domain(ref.Node)
			if err != nil {
				return err
			}
			if keep {
				d.Keep = true
			}
			out = append(out, d)
		}
		return nil
	}
	if err := collect(dev, 0, false); err != nil {
		return nil, err
	}
	return out, nil
}

func has(n *fdt.Node, prop string) bool { _, ok := n.Props[prop]; return ok }

func domain(n *fdt.Node) (Domain, error) {
	addr, err := regAddr(n)
	if err != nil {
		return Domain{}, err
	}
	d := Domain{Name: n.Name, Addr: addr,
		Keep:         has(n, "apple,always-on") || has(n, "apple,firmware-owned"),
		ForceDisable: has(n, "apple,force-disable"), ForceReset: has(n, "apple,force-reset")}
	if m := n.U32s("apple,min-state"); len(m) == 1 {
		d.MinState = uint8(m[0] & 0xf)
	}
	return d, nil
}

// Reset pulses the domain's reset (Linux's apple_pmgr_reset_assert and
// _deassert): device disable, reset, then both released. The domain stays
// in its power state.
func Reset(ctx context.Context, r mmio.Regs) error {
	keep := func() uint32 { return r.Read32(0) &^ (WAS_CLKGATED | WAS_PWRGATED) }
	r.Write32(0, keep()|DEV_DISABLE)
	r.Write32(0, keep()|RESET)
	t := time.NewTimer(time.Millisecond)
	select {
	case <-ctx.Done():
		t.Stop()
		return ctx.Err()
	case <-t.C:
	}
	r.Write32(0, keep()&^RESET)
	r.Write32(0, keep()&^DEV_DISABLE)
	return nil
}

// FromFDT returns the domains a device needs, parents first, following
// "power-domains" up the tree. A domain's "reg" is an offset into its PMGR
// block (the parent node's first "reg" window). Each domain appears once.
func FromFDT(dev *fdt.Node) ([]Domain, error) {
	var out []Domain
	seen := map[*fdt.Node]bool{}
	var visit func(n *fdt.Node, depth int) error
	visit = func(n *fdt.Node, depth int) error {
		if depth > 32 {
			return errors.New("pmgr: power-domains loop")
		}
		refs, err := n.Refs("power-domains", "#power-domain-cells")
		if err != nil {
			return err
		}
		for _, ref := range refs {
			d := ref.Node
			if seen[d] {
				continue
			}
			seen[d] = true
			if err := visit(d, depth+1); err != nil { // parents first
				return err
			}
			if isPMPReport(d) {
				continue
			}
			dom, err := domain(d)
			if err != nil {
				return err
			}
			out = append(out, dom)
		}
		return nil
	}
	if err := visit(dev, 0); err != nil {
		return nil, err
	}
	return out, nil
}

// Address is the register of a power domain node, as a "resets" property
// names it.
func Address(d *fdt.Node) (uint64, error) { return regAddr(d) }

func regAddr(d *fdt.Node) (uint64, error) {
	if !d.Compatible("apple,pmgr-pwrstate") {
		return 0, fmt.Errorf("pmgr: %s is not an apple,pmgr-pwrstate node", d.Path)
	}
	// The PMGR block has no "ranges", so Reg leaves the offset as it is
	// (the soc bus above it maps 1:1).
	reg, block := d.Reg(), d.Parent.Reg()
	if len(reg) == 0 || len(block) == 0 {
		return 0, fmt.Errorf("pmgr: %s: no reg, or its PMGR block has none", d.Path)
	}
	return block[0].Base + reg[0].Base, nil
}
