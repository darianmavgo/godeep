package bluetooth

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

// UseStore loads the bonds in s (once per store) and saves to s from now
// on; bonded devices are then reconnected whenever they advertise.
func (h *Host) UseStore(ctx context.Context, s BondStore) error {
	h.mu.Lock()
	same := h.store == s
	h.mu.Unlock()
	if same {
		return nil
	}
	bonds, err := s.Load(ctx)
	if err != nil {
		return err
	}
	h.mu.Lock()
	h.store = s
	for i := range bonds {
		b := bonds[i]
		a, err := b.address()
		if err != nil {
			continue
		}
		h.bonds[a] = &b
	}
	h.mu.Unlock()
	h.kick()
	return nil
}

// HasStore reports whether UseStore has been given a store.
func (h *Host) HasStore() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.store != nil
}

// Bonds lists the bonds.
func (h *Host) Bonds() []Bond {
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []Bond
	for _, b := range h.bonds {
		out = append(out, *b)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Addr < out[j].Addr })
	return out
}

// AddBond adds or replaces a bond (an import) and saves.
func (h *Host) AddBond(ctx context.Context, b Bond) error {
	a, err := b.address()
	if err != nil {
		return err
	}
	if _, err := b.key(); err != nil {
		return err
	}
	h.mu.Lock()
	h.bonds[a] = &b
	h.mu.Unlock()
	h.kick()
	return h.save(ctx)
}

// Forget removes a bond, disconnecting the device.
func (h *Host) Forget(ctx context.Context, peer Addr) error {
	h.mu.Lock()
	var found bool
	for a := range h.bonds {
		if a.B == peer.B {
			delete(h.bonds, a)
			found = true
		}
	}
	h.mu.Unlock()
	if !found {
		return fmt.Errorf("bluetooth: %s isn't bonded", peer)
	}
	h.kick()
	if c := h.connTo(peer); c != nil {
		c.Disconnect(ctx)
	}
	return h.save(ctx)
}

func (h *Host) save(ctx context.Context) error {
	h.mu.Lock()
	s := h.store
	var bs []Bond
	for _, b := range h.bonds {
		bs = append(bs, *b)
	}
	h.mu.Unlock()
	if s == nil {
		return errors.New("bluetooth: no bond store (bonds last until reboot)")
	}
	sort.Slice(bs, func(i, j int) bool { return bs[i].Addr < bs[j].Addr })
	return s.Save(ctx, bs)
}

func (h *Host) bondFor(peer Addr) *Bond {
	h.mu.Lock()
	defer h.mu.Unlock()
	for a, b := range h.bonds {
		if a.B == peer.B {
			return b
		}
	}
	return nil
}

// kick makes autoconnect start over (the bond list changed, or someone
// needs the initiator).
func (h *Host) kick() {
	h.mu.Lock()
	cancel := h.cancelIni
	h.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// holdKeeper takes the initiator from autoconnect until the returned
// release is called (Pair and Connect use it).
func (h *Host) holdKeeper() (release func()) {
	h.mu.Lock()
	h.hold++
	if h.hold == 1 {
		h.holdDone = make(chan struct{})
	}
	cancel := h.cancelIni
	h.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	h.initMu.Lock() // autoconnect has let go of the initiator
	h.initMu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			h.mu.Lock()
			h.hold--
			if h.hold == 0 {
				close(h.holdDone)
			}
			h.mu.Unlock()
		})
	}
}

// keeper keeps bonded devices connected: the controller's accept list
// holds the bonded addresses, and one LE Create Connection waits for
// whichever of them advertises (a mouse does when it's moved).
func (h *Host) keeper(ctx context.Context) {
	for ctx.Err() == nil {
		var want []Addr
		h.mu.Lock()
		if h.hold > 0 { // Pair or Connect has the initiator
			done := h.holdDone
			h.mu.Unlock()
			select {
			case <-done:
			case <-ctx.Done():
			}
			continue
		}
		for a, b := range h.bonds {
			if h.parked[a.B] {
				continue
			}
			if b.Classic() { // classic devices connect to us (page scan)
				continue
			}
			connected := false
			for _, c := range h.conns {
				if c.Peer.B == a.B {
					connected = true
				}
			}
			if !connected {
				want = append(want, a)
			}
		}
		ictx, cancel := context.WithCancel(ctx)
		h.cancelIni = cancel
		h.mu.Unlock()
		if len(want) == 0 {
			select { // until a bond appears or a connection drops
			case <-ictx.Done():
			case <-time.After(2 * time.Second):
			}
			cancel()
			continue
		}
		c, err := h.connectAcceptList(ictx, want)
		cancel()
		if err != nil {
			if ctx.Err() == nil && !errors.Is(err, context.Canceled) {
				h.cfg.Logf("bluetooth: autoconnect: %v", err)
				sleep(ctx, 2*time.Second)
			}
			continue
		}
		if err := h.attach(ctx, c, ""); err != nil {
			h.cfg.Logf("bluetooth: %s: %v", c.Peer, err)
			c.Disconnect(ctx)
			sleep(ctx, 2*time.Second)
		}
	}
}

func sleep(ctx context.Context, d time.Duration) {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
	case <-ctx.Done():
	}
}

func (h *Host) connectAcceptList(ctx context.Context, peers []Addr) (*Conn, error) {
	h.initMu.Lock()
	h.syncResolving(ctx, peers)
	_, err := h.Command(ctx, OpLEClearAcceptList, nil)
	for _, a := range peers {
		if err != nil {
			break
		}
		_, err = h.Command(ctx, OpLEAddAcceptList, append([]byte{a.typeByte()}, a.B[:]...))
	}
	h.initMu.Unlock()
	if err != nil {
		return nil, err
	}
	return h.connect(ctx, nil)
}

// syncResolving puts the IRKs of the bonds among peers into the
// controller's resolving list and turns address resolution on, so a
// device that advertises from resolvable private addresses (phones, Apple
// and many newer peripherals) matches its identity address on the accept
// list. Runs with initMu held and no connection attempt pending; a
// controller that refuses (no LL privacy, or a scan running) only loses
// reconnection of such devices, so it is logged, not fatal.
func (h *Host) syncResolving(ctx context.Context, peers []Addr) {
	type entry struct {
		a   Addr
		irk [16]byte
	}
	var es []entry
	var key strings.Builder
	for _, a := range peers {
		b := h.bondFor(a)
		if b == nil || b.IRK == "" {
			continue
		}
		v, err := hex.DecodeString(b.IRK)
		if err != nil || len(v) != 16 {
			continue
		}
		var e entry
		e.a = a
		copy(e.irk[:], v)
		es = append(es, e)
		fmt.Fprintf(&key, "%s/%s/%s;", a, a.TypeName(), b.IRK)
	}
	h.mu.Lock()
	same := h.resolving == key.String()
	h.mu.Unlock()
	if same {
		return
	}
	err := func() error {
		if _, err := h.Command(ctx, OpLESetResolution, []byte{0}); err != nil {
			return err
		}
		if _, err := h.Command(ctx, OpLEClearResolving, nil); err != nil {
			return err
		}
		for _, e := range es {
			p := make([]byte, 39) // identity type, identity, peer IRK, local IRK (zero: we use no privacy)
			p[0] = e.a.typeByte()
			copy(p[1:7], e.a.B[:])
			copy(p[7:23], e.irk[:])
			if _, err := h.Command(ctx, OpLEAddResolving, p); err != nil {
				return err
			}
		}
		if len(es) > 0 {
			if _, err := h.Command(ctx, OpLESetResolution, []byte{1}); err != nil {
				return err
			}
		}
		return nil
	}()
	if err != nil {
		h.cfg.Logf("bluetooth: resolving list: %v (devices with private addresses won't reconnect)", err)
		return
	}
	h.mu.Lock()
	h.resolving = key.String()
	h.mu.Unlock()
}

// attach makes a fresh connection useful: with a bond it encrypts, then
// sets up HID. A device that lost our key reports Key Missing.
func (h *Host) attach(ctx context.Context, c *Conn, name string) error {
	b := h.bondFor(c.Peer)
	if b == nil {
		return errors.New("not bonded")
	}
	ltk, err := b.key()
	if err != nil {
		return err
	}
	if err := c.Encrypt(ctx, ltk, b.EDiv, b.Rand); err != nil {
		var se *StatusError
		if errors.As(err, &se) && se.Status == errKeyMissing {
			return fmt.Errorf("it no longer has our key (pair again: bt pair %s): %w", c.Peer, err)
		}
		return fmt.Errorf("encrypting: %w", err)
	}
	if name == "" {
		name = b.Name
	}
	if err := h.setupHID(ctx, c, name); err != nil {
		return err
	}
	c.watchBattery(ctx)
	h.cfg.Logf("bluetooth: %s %s ready (%s)", c.Peer, name, c.hidLine())
	return nil
}

func (c *Conn) hidLine() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.hid
}

// Connect connects to a bonded device now (autoconnect would when it
// advertises) and sets it up.
func (h *Host) Connect(ctx context.Context, peer Addr) error {
	if h.isOff() {
		return ErrOff
	}
	h.park(peer, false)
	if c := h.connTo(peer); c != nil {
		return nil
	}
	if b := h.bondFor(peer); b != nil && b.Classic() {
		return h.connectClassic(ctx, peer)
	} else if b != nil {
		if a, err := b.address(); err == nil {
			peer = a
		}
	} else {
		return fmt.Errorf("bluetooth: %s isn't bonded (bt pair %s)", peer, peer)
	}
	release := h.holdKeeper()
	defer release()
	c, err := h.connect(ctx, &peer)
	if err != nil {
		return err
	}
	if err := h.attach(ctx, c, ""); err != nil {
		c.Disconnect(ctx)
		return err
	}
	return nil
}

// Pair connects to peer (advertising and in pairing mode), pairs, saves
// the bond and sets the device up. agent shows or asks for a passkey or
// a number to compare (nil: Just Works only).
func (h *Host) Pair(ctx context.Context, peer Addr, name string, agent Agent) (*Bond, error) {
	if h.isOff() {
		return nil, ErrOff
	}
	h.park(peer, false)
	h.mu.Lock()
	seen := h.adv[peer]
	classic := seen != nil && seen.Classic
	h.mu.Unlock()
	if classic {
		return h.PairClassic(ctx, peer, name, agent)
	}
	if c := h.connTo(peer); c != nil {
		c.Disconnect(ctx)
		sleep(ctx, 500*time.Millisecond)
	}
	release := h.holdKeeper()
	defer release()
	c, err := h.connect(ctx, &peer)
	if err != nil {
		return nil, err
	}
	b, err := c.Pair(ctx, agent)
	if err != nil {
		c.Disconnect(ctx)
		return nil, err
	}
	b.Name = name
	a, err := b.address()
	if err != nil {
		return nil, err
	}
	h.mu.Lock()
	for old := range h.bonds { // the identity address may differ from the one paired at
		if old.B == peer.B || old.B == a.B {
			delete(h.bonds, old)
		}
	}
	h.bonds[a] = b
	h.mu.Unlock()
	serr := h.save(ctx)
	if err := h.setupHID(ctx, c, name); err != nil {
		return b, fmt.Errorf("paired, but HID: %w", err)
	}
	c.watchBattery(ctx)
	h.cfg.Logf("bluetooth: paired with %s %s (%s)", c.Peer, name, c.hidLine())
	return b, serr
}

// Disconnect ends the connection to peer and leaves it: autoconnect doesn't
// bring the device back until Connect asks for it.
func (h *Host) Disconnect(ctx context.Context, peer Addr) error {
	c := h.connTo(peer)
	if c == nil {
		return fmt.Errorf("bluetooth: %s isn't connected", peer)
	}
	h.park(peer, true)
	return c.Disconnect(ctx)
}
