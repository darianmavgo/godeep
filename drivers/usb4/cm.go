package usb4

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"sync"
)

// ConfigSpace abstracts USB4/Thunderbolt control-channel config-space access
// (implemented by acio's ctl over NHI ring 0).
type ConfigSpace interface {
	Read(ctx context.Context, r Route, sp Space, port uint8, off uint16, n int) ([]uint32, error)
	Write(ctx context.Context, r Route, sp Space, port uint8, off uint16, data []uint32) error
}

// TunnelKind identifies a tunneled USB4/Thunderbolt protocol path.
type TunnelKind uint8

const (
	TunnelPCIe TunnelKind = iota + 1
	TunnelUSB3
	TunnelDP
)

func (k TunnelKind) String() string {
	switch k {
	case TunnelPCIe:
		return "PCIe"
	case TunnelUSB3:
		return "USB3"
	case TunnelDP:
		return "DP"
	}
	return fmt.Sprintf("tunnel(%d)", k)
}

// Router represents an enumerated USB4/Thunderbolt router in the topology.
type Router struct {
	Route    Route
	Header   SwitchHeader
	Ports    []PortHeader
	Children map[uint8]*Router
}

// Tunnel tracks one active bidirectional protocol tunnel.
type Tunnel struct {
	Kind     TunnelKind
	SrcRoute Route
	SrcPort  uint8
	DstRoute Route
	DstPort  uint8
	SrcHop   uint16
	DstHop   uint16
	Active   bool
}

type hopKey struct {
	route Route
	port  uint8
}

// CM is the USB4/Thunderbolt connection manager responsible for downstream
// router enumeration, hop-ID allocation, bidirectional path programming,
// protocol-adapter auto-pairing, and hotplug teardown.
type CM struct {
	cs ConfigSpace

	mu      sync.Mutex
	routers map[Route]*Router
	tunnels []*Tunnel
	hops    map[hopKey]map[uint16]bool
}

// NewCM returns a connection manager operating over cs.
func NewCM(cs ConfigSpace) *CM {
	return &CM{
		cs:      cs,
		routers: map[Route]*Router{},
		hops:    map[hopKey]map[uint16]bool{},
	}
}

// Enumerate reads and configures the router at r, unlocks its lane adapters,
// and recursively enumerates any plugged downstream routers up to MaxDepth.
func (cm *CM) Enumerate(ctx context.Context, r Route) (*Router, error) {
	if r.Depth() > MaxDepth {
		return nil, fmt.Errorf("usb4: route %s exceeds max depth %d", r, MaxDepth)
	}
	w, err := cm.cs.Read(ctx, r, SpaceSwitch, 0, 0, HeaderDwords)
	if err != nil {
		return nil, fmt.Errorf("usb4: router %s header: %w", r, err)
	}
	hdr, err := ParseSwitchHeader(w)
	if err != nil {
		return nil, err
	}
	cfg := hdr.Configure().Words()
	if err := cm.cs.Write(ctx, r, SpaceSwitch, 0, RouterCS1, cfg[:]); err != nil {
		return nil, fmt.Errorf("usb4: configure router %s: %w", r, err)
	}
	rt := &Router{Route: r, Header: hdr, Children: map[uint8]*Router{}}
	var plugged []uint8
	for port := uint8(1); port <= hdr.MaxPort; port++ {
		pw, err := cm.cs.Read(ctx, r, SpacePort, port, 0, PortHeaderDwords)
		if err != nil {
			continue
		}
		ph, err := ParsePortHeader(pw)
		if err != nil {
			continue
		}
		rt.Ports = append(rt.Ports, ph)
		if ph.Type != PortLane || port == hdr.UpstreamPort {
			continue
		}
		cs4, err := cm.cs.Read(ctx, r, SpacePort, port, AdpCS4, 1)
		if err != nil {
			continue
		}
		if cs4[0]&AdpCS4Lck != 0 && hdr.USB4Version() > 0 {
			_ = cm.cs.Write(ctx, r, SpacePort, port, AdpCS4, []uint32{cs4[0] &^ AdpCS4Lck})
		}
		if cs4[0]&AdpCS4Plugged != 0 {
			plugged = append(plugged, port)
		}
	}

	cm.mu.Lock()
	cm.routers[r] = rt
	cm.mu.Unlock()

	for _, port := range plugged {
		childRoute := r.Child(port)
		if childRoute.Depth() > MaxDepth {
			continue
		}
		child, err := cm.Enumerate(ctx, childRoute)
		if err != nil {
			continue
		}
		cm.mu.Lock()
		rt.Children[port] = child
		cm.mu.Unlock()
		_, _ = cm.AutoPair(ctx, childRoute)
	}
	return rt, nil
}

// AllocHop reserves the lowest unused non-reserved hop ID on (r, port).
func (cm *CM) AllocHop(r Route, port uint8) (uint16, error) {
	cm.mu.Lock()
	defer cm.mu.Unlock()
	limit := uint16(31)
	if rt := cm.routers[r]; rt != nil {
		for _, p := range rt.Ports {
			if p.Number == port && p.MaxOutHop >= FirstHopID {
				limit = p.MaxOutHop
				break
			}
		}
	}
	k := hopKey{r, port}
	used := cm.hops[k]
	if used == nil {
		used = map[uint16]bool{}
		cm.hops[k] = used
	}
	for h := uint16(FirstHopID); h <= limit; h++ {
		if !used[h] {
			used[h] = true
			return h, nil
		}
	}
	return 0, fmt.Errorf("usb4: no free hop IDs on route %s port %d", r, port)
}

// FreeHop releases a previously reserved hop ID.
func (cm *CM) FreeHop(r Route, port uint8, hop uint16) {
	cm.mu.Lock()
	defer cm.mu.Unlock()
	if used := cm.hops[hopKey{r, port}]; used != nil {
		delete(used, hop)
	}
}

func (cm *CM) setAdapterEnabled(ctx context.Context, r Route, port uint8, kind TunnelKind, on bool) error {
	var off uint16
	var bits uint32
	switch kind {
	case TunnelPCIe:
		off, bits = AdpPCIeCS0, AdpPCIeEnable
	case TunnelUSB3:
		off, bits = AdpUSB3CS0, AdpUSB3Enable|AdpUSB3Valid
	case TunnelDP:
		off, bits = AdpDPCS0, AdpDPVideoEnable|AdpDPAudioEnable|AdpDPAuxEnable
	default:
		return fmt.Errorf("usb4: unknown tunnel kind %d", kind)
	}
	cur, err := cm.cs.Read(ctx, r, SpacePort, port, off, 1)
	if err != nil {
		return err
	}
	val := cur[0] &^ bits
	if on {
		val |= bits
	}
	return cm.cs.Write(ctx, r, SpacePort, port, off, []uint32{val})
}

func (cm *CM) writePath(ctx context.Context, r Route, port uint8, hop uint16, e PathEntry) error {
	w := e.Encode()
	return cm.cs.Write(ctx, r, SpaceHops, port, hop*2, w[:])
}

// ActivateTunnel programs a bidirectional protocol tunnel from (0, hostPort)
// to (devRoute, devPort), activating destination-to-source per USB4 CM spec.
func (cm *CM) ActivateTunnel(ctx context.Context, kind TunnelKind, hostPort uint8, devRoute Route, devPort uint8) (*Tunnel, error) {
	if devRoute == 0 {
		return nil, errors.New("usb4: cannot tunnel to host router itself")
	}
	srcHop, err := cm.AllocHop(0, hostPort)
	if err != nil {
		return nil, err
	}
	dstHop, err := cm.AllocHop(devRoute, devPort)
	if err != nil {
		cm.FreeHop(0, hostPort, srcHop)
		return nil, err
	}
	cm.mu.Lock()
	devRouter := cm.routers[devRoute]
	var devUp uint8
	if devRouter != nil {
		devUp = devRouter.Header.UpstreamPort
	}
	cm.mu.Unlock()
	if devUp == 0 {
		devUp = 1
	}

	parent, hostLane := devRoute.Parent()
	if parent != 0 {
		cm.FreeHop(0, hostPort, srcHop)
		cm.FreeHop(devRoute, devPort, dstHop)
		return nil, fmt.Errorf("usb4: multi-hop tunnel to route %s not yet wired", devRoute)
	}

	// Destination -> host entry, then host -> destination entry.
	if err := cm.writePath(ctx, devRoute, devPort, dstHop, PathEntry{
		OutPort: devUp, NextHop: srcHop, Valid: true, Priority: 3, Weight: 1, Credits: 4, EgressFlowControl: true,
	}); err != nil {
		cm.FreeHop(0, hostPort, srcHop)
		cm.FreeHop(devRoute, devPort, dstHop)
		return nil, err
	}
	if err := cm.writePath(ctx, 0, hostPort, srcHop, PathEntry{
		OutPort: hostLane, NextHop: dstHop, Valid: true, Priority: 3, Weight: 1, Credits: 4, EgressFlowControl: true,
	}); err != nil {
		_ = cm.writePath(ctx, devRoute, devPort, dstHop, PathEntry{})
		cm.FreeHop(0, hostPort, srcHop)
		cm.FreeHop(devRoute, devPort, dstHop)
		return nil, err
	}
	if err := cm.setAdapterEnabled(ctx, devRoute, devPort, kind, true); err != nil {
		return nil, err
	}
	if err := cm.setAdapterEnabled(ctx, 0, hostPort, kind, true); err != nil {
		_ = cm.setAdapterEnabled(ctx, devRoute, devPort, kind, false)
		return nil, err
	}
	t := &Tunnel{
		Kind: kind, SrcRoute: 0, SrcPort: hostPort,
		DstRoute: devRoute, DstPort: devPort,
		SrcHop: srcHop, DstHop: dstHop, Active: true,
	}
	cm.mu.Lock()
	cm.tunnels = append(cm.tunnels, t)
	cm.mu.Unlock()
	return t, nil
}

// DeactivateTunnel disables protocol adapters and clears Path CS entries
// source-to-destination, then frees reserved hop IDs.
func (cm *CM) DeactivateTunnel(ctx context.Context, t *Tunnel) error {
	if t == nil || !t.Active {
		return nil
	}
	_ = cm.setAdapterEnabled(ctx, t.SrcRoute, t.SrcPort, t.Kind, false)
	_ = cm.setAdapterEnabled(ctx, t.DstRoute, t.DstPort, t.Kind, false)
	_ = cm.writePath(ctx, t.SrcRoute, t.SrcPort, t.SrcHop, PathEntry{})
	_ = cm.writePath(ctx, t.DstRoute, t.DstPort, t.DstHop, PathEntry{})
	cm.FreeHop(t.SrcRoute, t.SrcPort, t.SrcHop)
	cm.FreeHop(t.DstRoute, t.DstPort, t.DstHop)
	cm.mu.Lock()
	t.Active = false
	for i, x := range cm.tunnels {
		if x == t {
			cm.tunnels = append(cm.tunnels[:i], cm.tunnels[i+1:]...)
			break
		}
	}
	cm.mu.Unlock()
	return nil
}

// AutoPair pairs a downstream router's PCIe Up, USB3 Up, and DP Out adapters
// with free host router PCIe Down, USB3 Down, and DP In adapters.
func (cm *CM) AutoPair(ctx context.Context, devRoute Route) ([]*Tunnel, error) {
	cm.mu.Lock()
	host := cm.routers[0]
	dev := cm.routers[devRoute]
	if host == nil || dev == nil {
		cm.mu.Unlock()
		return nil, nil
	}
	hostBusy := map[uint8]bool{}
	for _, t := range cm.tunnels {
		if t.SrcRoute == 0 && t.Active {
			hostBusy[t.SrcPort] = true
		}
	}
	type pair struct {
		kind     TunnelKind
		hostPort uint8
		devPort  uint8
	}
	var todo []pair
	findHost := func(want PortType) uint8 {
		for _, p := range host.Ports {
			if p.Type == want && !hostBusy[p.Number] {
				hostBusy[p.Number] = true
				return p.Number
			}
		}
		return 0
	}
	for _, p := range dev.Ports {
		switch p.Type {
		case PortPCIeUp:
			if hp := findHost(PortPCIeDown); hp != 0 {
				todo = append(todo, pair{TunnelPCIe, hp, p.Number})
			}
		case PortUSB3Up:
			if hp := findHost(PortUSB3Down); hp != 0 {
				todo = append(todo, pair{TunnelUSB3, hp, p.Number})
			}
		case PortDPOut:
			if hp := findHost(PortDPIn); hp != 0 {
				todo = append(todo, pair{TunnelDP, hp, p.Number})
			}
		}
	}
	cm.mu.Unlock()

	var created []*Tunnel
	for _, pr := range todo {
		t, err := cm.ActivateTunnel(ctx, pr.kind, pr.hostPort, devRoute, pr.devPort)
		if err == nil {
			created = append(created, t)
		}
	}
	return created, nil
}

// HandleHotplug processes a plug or unplug notification on (r, port).
func (cm *CM) HandleHotplug(ctx context.Context, r Route, port uint8, unplug bool) error {
	childRoute := r.Child(port)
	if !unplug {
		if _, err := cm.Enumerate(ctx, childRoute); err != nil {
			return err
		}
		_, err := cm.AutoPair(ctx, childRoute)
		return err
	}
	cm.mu.Lock()
	var drop []*Tunnel
	for _, t := range cm.tunnels {
		if t.DstRoute == childRoute {
			drop = append(drop, t)
		}
	}
	delete(cm.routers, childRoute)
	if p := cm.routers[r]; p != nil {
		delete(p.Children, port)
	}
	cm.mu.Unlock()
	for _, t := range drop {
		_ = cm.DeactivateTunnel(ctx, t)
	}
	return nil
}

// Close tears down all active tunnels cleanly.
func (cm *CM) Close(ctx context.Context) {
	cm.mu.Lock()
	all := append([]*Tunnel(nil), cm.tunnels...)
	cm.mu.Unlock()
	for _, t := range all {
		_ = cm.DeactivateTunnel(ctx, t)
	}
}

// Summary returns human-readable topology and tunnel lines for lsdev.
func (cm *CM) Summary() []string {
	cm.mu.Lock()
	defer cm.mu.Unlock()
	if len(cm.routers) == 0 {
		return nil
	}
	routes := make([]Route, 0, len(cm.routers))
	for r := range cm.routers {
		routes = append(routes, r)
	}
	sort.Slice(routes, func(i, j int) bool { return routes[i] < routes[j] })
	var out []string
	out = append(out, fmt.Sprintf("  CM: %d router(s), %d active tunnel(s)", len(cm.routers), len(cm.tunnels)))
	for _, r := range routes {
		rt := cm.routers[r]
		out = append(out, fmt.Sprintf("    router %s: %04x:%04x USB4 v%d (%d ports)",
			r, rt.Header.Vendor, rt.Header.Device, rt.Header.USB4Version(), len(rt.Ports)))
	}
	for _, t := range cm.tunnels {
		out = append(out, fmt.Sprintf("    tunnel %s: %s:%d (hop %d) <-> %s:%d (hop %d)",
			t.Kind, t.SrcRoute, t.SrcPort, t.SrcHop, t.DstRoute, t.DstPort, t.DstHop))
	}
	return out
}
