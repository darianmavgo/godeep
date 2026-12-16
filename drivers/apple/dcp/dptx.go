package dcp

import (
	"context"
	"fmt"
	"sync"
	"time"
)

// The DisplayPort port service (Asahi's dptxep.c): godeep tells the
// firmware which PHY the display hangs on, and the firmware trains the link
// by calling back for everything that touches the PHY.
const (
	EPDPAVServ = 0x28 // the sink's services (a DP-to-HDMI converter's among them)
	EPDisp0    = 0x23
	EPDPTX     = 0x2a

	dptxClass = "AppleDCPDPTXRemotePort"

	dptxSetDrive       = 3 // the firmware's calls
	dptxGetDrive       = 4
	dptxMaxDrive       = 2
	dptxWillChange     = 5
	dptxDidChange      = 6
	dptxMaxRate        = 7
	dptxGetRate        = 8
	dptxSetRate        = 9
	dptxMaxLanes       = 10
	dptxSetActiveLanes = 12

	rateHBR3 = 0x1e
	phyLanes = 4 // the HDMI port's PHY gives DisplayPort all four
)

// linkRateMHz is a DisplayPort link rate code in MHz per lane.
func linkRateMHz(code uint32) (int, bool) {
	switch code {
	case 0x06, 0x0a, 0x14, rateHBR3:
		return int(code) * 270, true
	}
	return 0, code == 0
}

// dptxTarget names the PHY a port connects to (DCPDPTX_REMOTE_PORT_*).
func dptxTarget(core, atc, die uint32) uint32 {
	return core&0xf | atc&0xf<<4 | die&0xf<<8 | 1<<15
}

// dptxPort is one port of the firmware's DisplayPort transmitter. apcall
// runs on the endpoint's goroutine; mu is for the readers.
type dptxPort struct {
	logf    func(string, ...any)
	setRate func(mhz int) error // programs the PHY's link rate

	mu     sync.Mutex
	rate   uint32
	lanes  uint32
	drive  [2]uint32
	phyErr error
	linked chan struct{} // closed once the firmware has set lanes
}

func newDPTXPort(logf func(string, ...any), setRate func(int) error) *dptxPort {
	return &dptxPort{logf: logf, setRate: setRate, linked: make(chan struct{})}
}

// answer replies to call: {u32 retcode, pad[12], value}, as long as the
// request. Firmware 13.5 uses other groups with the same numbers; only
// group 1's calls 3 and 4 differ (Linux's dptxport_call_group1).
func (p *dptxPort) answer(group uint16, call uint32, req []byte) []byte {
	if group == 1 && (call == dptxSetDrive || call == dptxGetDrive) {
		return answerGroup1(call, req)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([]byte, len(req))
	put := func(off int, v uint32) {
		if off+4 <= len(out) {
			le.PutUint32(out[off:], v)
		}
	}
	get := func(off int) uint32 {
		if off+4 <= len(req) {
			return le.Uint32(req[off:])
		}
		return 0
	}
	switch call {
	case dptxMaxDrive:
		put(16, 3)
		put(20, 3)
	case dptxSetDrive: // the lanes keep their tunables' levels; remember the request
		copy(out, req)
		put(0, 0)
		p.drive = [2]uint32{get(32), get(40)}
	case dptxGetDrive:
		copy(out, req[:min(len(req), 44)])
		put(0, phyLanes) // where a return code would be, the firmware wants lanes
		put(32, p.drive[0])
		put(36, 0)
		put(40, p.drive[1])
	case dptxWillChange:
	case dptxDidChange:
		time.Sleep(10 * time.Millisecond) // as Linux, for the link to settle
	case dptxMaxRate:
		put(16, rateHBR3)
	case dptxGetRate:
		put(16, p.rate)
	case dptxSetRate:
		code := get(16)
		mhz, ok := linkRateMHz(code)
		switch {
		case !ok:
			p.logf("dptx: the firmware wants link rate %#x", code)
			code = 0
		case mhz != 0:
			if err := p.setRate(mhz); err != nil {
				p.phyErr = err
				p.logf("dptx: link rate %d MHz: %v", mhz, err)
				put(0, 1)
				return out
			}
		}
		p.rate = code
		p.logf("dptx: link rate %d MHz", mhz)
		put(16, code)
	case dptxMaxLanes:
		put(16, phyLanes)
	case dptxSetActiveLanes:
		n := get(16)
		if n > phyLanes || n == 3 {
			put(0, 1)
			return out
		}
		p.lanes = n
		put(16, n)
		p.logf("dptx: %d lanes", n)
		if n > 0 {
			select {
			case <-p.linked:
			default:
				close(p.linked)
			}
		}
	case 13, 18: // no down-spread, no hotplug detection of its own: zeros
	default: // activate, deactivate, hints: acknowledged
		copy(out, req)
		put(0, 0)
	}
	return out
}

// answerGroup1 echoes the first 32 bytes (all of them for call 3) with the
// result word cleared.
func answerGroup1(call uint32, req []byte) []byte {
	out := make([]byte, len(req))
	copy(out, req)
	if call == dptxSetDrive {
		clear(out[:min(4, len(out))])
		return out
	}
	if len(out) > 16 {
		clear(out[16:min(20, len(out))])
	}
	if len(out) > 32 {
		clear(out[32:])
	}
	return out
}

func (p *dptxPort) String() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	mhz, _ := linkRateMHz(p.rate)
	s := fmt.Sprintf("link: %d lanes at %d MHz", p.lanes, mhz)
	if p.phyErr != nil {
		s += ", PHY: " + p.phyErr.Error()
	}
	return s
}

// dptxConnect attaches the port to its PHY and asks for the display
// (Linux's dcp_dptx_connect).
func dptxConnect(ctx context.Context, e *epicEndpoint, s epicService, atc, die uint32) error {
	target := dptxTarget(0, atc, die)
	for _, c := range []struct {
		name  string
		cmd   uint32
		attrs uint32
		n     int
	}{{"validate", 12, 0x100, 48}, {"connect", 11, 0, 32}} {
		in := make([]byte, 8)
		le.PutUint32(in, c.attrs)
		le.PutUint32(in[4:], target)
		out, err := e.Call(ctx, s, 0, c.cmd, in, c.n)
		if err != nil {
			return fmt.Errorf("dptx %s: %w", c.name, err)
		}
		if len(out) < 8 || le.Uint32(out[4:]) != target {
			return fmt.Errorf("dptx %s: target %#x answered % x", c.name, target, out[:min(len(out), 8)])
		}
	}
	if _, err := e.Call(ctx, s, 0, 6, nil, 16); err != nil {
		return fmt.Errorf("dptx request display: %w", err)
	}
	return nil
}
