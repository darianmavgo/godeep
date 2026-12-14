package agx

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"sync"

	"godeep/kernel/mmio"
)

// RTKit endpoints and messages of the GPU firmware (Asahi: gpu.rs).
const (
	EPFirmware = 0x20
	EPDoorbell = 0x21

	MsgInit         = 0x81 << 48
	initDataMask    = 1<<44 - 1
	MsgTxDoorbell   = 0x83 << 48
	MsgFwCtl        = 0x84 << 48
	MsgRxDoorbell   = 0x42 << 48
	DoorbellKickFW  = 0x10
	DoorbellDevCtrl = 0x11
)

// initializeOp is the DeviceControlMsg discriminant of Initialize: the
// enum's last variant, which moved when 13.3 added Unk0d.
func initializeOp(compat [3]uint32) uint32 {
	if compat[0] > 13 || compat[0] == 13 && compat[1] >= 3 {
		return 0x1a
	}
	return 0x19
}

// fwLog keeps the firmware's log for lsdev and the shell.
type fwLog struct {
	mu      sync.Mutex
	lines   []string // last maxLog
	total   int
	dropped int          // malformed entries
	emit    func(string) // a copy of each line, for the kernel log
}

const maxLog = 64

var logLevels = []string{"debug", "info", "notice", "warn", "err", "crit"}

func (l *fwLog) add(sub int, s string) {
	line := fmt.Sprintf("[%s] %s", logLevels[sub], s)
	l.mu.Lock()
	l.total++
	l.lines = append(l.lines, line)
	if len(l.lines) > maxLog {
		l.lines = l.lines[len(l.lines)-maxLog:]
	}
	emit := l.emit
	l.mu.Unlock()
	if emit != nil {
		emit(line)
	}
}

// pollLog drains the firmware log channel (Asahi: FwLogChannel::poll).
// Each message names an entry in the payload buffer: per sub-channel
// (severity), 0x100 entries of {type 3, seq, timestamp, text[0xc8]}.
func pollLog(ch *Channels, l *fwLog) {
	payload := ch.FwLogPayload.Bytes()
	for sub := 0; sub < 6; sub++ {
		for {
			msg, ok := ch.FwLog.Get(sub)
			if !ok {
				break
			}
			typ := binary.LittleEndian.Uint32(msg)
			idx := binary.LittleEndian.Uint64(msg[8:])
			if typ != 2 || idx >= 0x100 {
				l.mu.Lock()
				l.dropped++
				l.mu.Unlock()
				continue
			}
			p := payload[(sub*0x100+int(idx))*FwLogPayloadSize:][:FwLogPayloadSize]
			text := p[0x10:]
			end := bytes.IndexByte(text, 0)
			if binary.LittleEndian.Uint32(p) != 3 || end < 0 {
				l.mu.Lock()
				l.dropped++
				l.mu.Unlock()
				continue
			}
			l.add(sub, string(text[:end]))
		}
	}
}

// pollEvents drains and dispatches firmware event messages (Asahi: EventChannel::poll).
func pollEvents(ch *Channels, sgx mmio.Regs64, g *GPU, logf func(string, ...any)) (n int) {
	for {
		raw, ok := ch.Event.Get(0)
		if !ok {
			return n
		}
		n++
		ev := ParseEventMsg(raw)
		g.mu.Lock()
		mgr := g.eventsMgr
		g.mu.Unlock()
		switch ev.Tag {
		case EventTagFlag:
			if mgr != nil {
				for i, word := range ev.Firing {
					for bit := uint32(0); bit < 32; bit++ {
						if word&(1<<bit) != 0 {
							mgr.Signal(uint32(i)*32 + bit)
						}
					}
				}
			}
		case EventTagFault:
			detail := "unknown GPU fault"
			if sgx != nil {
				if f, ok := DecodeFault(sgx.Read64(FAULT_INFO)); ok {
					detail = f.String()
					g.mu.Lock()
					g.faults++
					g.lastFault = detail
					g.mu.Unlock()
				}
			}
			if logf != nil {
				logf("event: GPU fault: %s", detail)
			}
			if mgr != nil {
				mgr.FailAll(fmt.Errorf("agx: GPU fault: %s", detail))
			}
		case EventTagTimeout:
			err := fmt.Errorf("agx: GPU job timeout (slot %d, counter %d)", ev.EventSlot, ev.Counter)
			if logf != nil {
				logf("event: %v", err)
			}
			if mgr != nil {
				if ev.EventSlot >= 0 && ev.EventSlot < NumEvents {
					mgr.Fail(uint32(ev.EventSlot), err)
				} else {
					mgr.FailAll(err)
				}
			}
		case EventTagChannelError:
			err := fmt.Errorf("agx: GPU channel error %s (pipe %d, slot %d, val %#x)",
				channelErrorName(ev.ErrorType), ev.PipeType, ev.EventSlot, ev.EventValue)
			if logf != nil {
				logf("event: %v", err)
			}
			if mgr != nil && ev.EventSlot >= 0 && ev.EventSlot < NumEvents {
				mgr.Fail(uint32(ev.EventSlot), err)
			}
		default:
			if logf != nil {
				logf("event: unhandled tag %d", ev.Tag)
			}
		}
	}
}

// drain empties a receive channel, counting its messages.
func drain(c *RxChannel) (n int) {
	for {
		if _, ok := c.Get(0); !ok {
			return n
		}
		n++
	}
}

// firmwareLoop handles the firmware's doorbells until ctx ends.
func firmwareLoop(ctx context.Context, recv <-chan uint64, ch *Channels, sgx mmio.Regs64, g *GPU, logf func(string, ...any)) {
	for {
		select {
		case <-ctx.Done():
			return
		case m := <-recv:
			if m != MsgRxDoorbell {
				g.mu.Lock()
				g.unknownMsgs++
				g.mu.Unlock()
				continue
			}
			pollLog(ch, &g.log)
			ev := pollEvents(ch, sgx, g, logf)
			st, kt := drain(ch.Stats), drain(ch.KTrace)
			g.mu.Lock()
			g.doorbells++
			g.events += ev
			g.stats += st
			g.ktrace += kt
			g.mu.Unlock()
		}
	}
}
