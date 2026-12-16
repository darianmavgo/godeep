package dwc3

import (
	"context"
	"encoding/binary"
	"fmt"
	"net"
	"net/netip"
	"strings"
	"sync"
	"time"
)

// peer is what the frames from the other computer say about it.
type peer struct {
	mu      sync.Mutex
	mac     [6]byte
	ip      netip.Addr // from its ARP packets
	frames  int
	replies int // ARP replies to us: proof that our frames arrive there
}

// saw looks at a frame from the other computer; ours is our MAC.
func (p *peer) saw(f []byte, ours [6]byte) {
	if len(f) < 14 {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.frames++
	copy(p.mac[:], f[6:12])
	if binary.BigEndian.Uint16(f[12:]) != 0x0806 || len(f) < 42 {
		return
	}
	from := netip.AddrFrom4([4]byte(f[28:32]))
	if from.IsUnspecified() { // a probe for the address it is about to take
		from = netip.AddrFrom4([4]byte(f[38:42]))
	}
	p.ip = from
	if binary.BigEndian.Uint16(f[20:]) == 2 && [6]byte(f[:6]) == ours {
		p.replies++
	}
}

// arpRequest asks who has ip, as GadgetAddr at mac.
func arpRequest(mac [6]byte, ip netip.Addr) []byte {
	f := make([]byte, 60) // the Ethernet minimum, without its checksum
	for i := 0; i < 6; i++ {
		f[i] = 0xff
	}
	copy(f[6:], mac[:])
	copy(f[12:], []byte{8, 6, 0, 1, 8, 0, 6, 4, 0, 1})
	copy(f[22:], mac[:])
	me, to := GadgetAddr.Addr().As4(), ip.As4()
	copy(f[28:], me[:])
	copy(f[38:], to[:])
	return f
}

// LinkTest (selftest TestUSBLink) passes when the computer at the other end
// set the network adapter up, sent frames, and answered an ARP request: so
// frames go both ways. With no DHCP server on the cable the computer takes
// a 169.254 address first, which takes Windows up to a minute.
func (g *Gadget) LinkTest(ctx context.Context) (string, error) {
	t0 := time.Now()
	var up, heard time.Duration
	for {
		g.peer.mu.Lock()
		mac, ip, frames, replies := g.peer.mac, g.peer.ip, g.peer.frames, g.peer.replies
		g.peer.mu.Unlock()
		if up == 0 && g.LinkUp() {
			up = time.Since(t0)
		}
		if heard == 0 && frames > 0 {
			heard = time.Since(t0)
		}
		if replies > 0 {
			return fmt.Sprintf("%v (%v) answered ARP after %v; link up after %v, first frame after %v; %s",
				ip, net.HardwareAddr(mac[:]), time.Since(t0).Round(time.Millisecond),
				up.Round(time.Millisecond), heard.Round(time.Millisecond), g.Devices()[0]), nil
		}
		if ip.IsValid() && g.LinkUp() {
			g.Send(ctx, arpRequest(g.mac, ip))
		}
		if sleep(ctx, 500*time.Millisecond) != nil {
			what := "the computer never set the adapter up"
			switch {
			case ip.IsValid():
				what = fmt.Sprintf("%v never answered ARP", ip)
			case frames > 0:
				what = "the computer took no address"
			case up > 0:
				what = "the computer set the adapter up and sent nothing"
			}
			return "", fmt.Errorf("%s; %s\n%s", what, g.Devices()[0], g.history())
		}
	}
}

// history is the last things the host did on the bus, for a link that
// doesn't come up.
type history struct {
	mu    sync.Mutex
	t0    time.Time
	lines []string
}

const historyMax = 60

func (g *Gadget) trace(s string) {
	h := &g.hist
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.t0.IsZero() {
		h.t0 = time.Now()
	}
	if len(h.lines) == historyMax {
		h.lines = h.lines[1:]
	}
	h.lines = append(h.lines, fmt.Sprintf("%.3f %s", time.Since(h.t0).Seconds(), s))
}

func (g *Gadget) history() string {
	g.hist.mu.Lock()
	defer g.hist.mu.Unlock()
	return strings.Join(g.hist.lines, "\n")
}
