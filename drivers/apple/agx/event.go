package agx

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"sync"
)

// Firmware event manager (Asahi: event.rs, fw/channels.rs).
const (
	NumEvents = 128
	StampStep = 0x100 // EventValue increments by 0x100 per command

	// EventMsg discriminants (Asahi: fw/channels.rs EventMsg).
	EventTagFault        uint32 = 0
	EventTagFlag         uint32 = 1
	EventTagTimeout      uint32 = 4
	EventTagGrowTVB      uint32 = 7
	EventTagChannelError uint32 = 8
)

// EventMsg is one decoded message from the firmware's Event receive channel.
type EventMsg struct {
	Tag        uint32
	Firing     [4]uint32 // EventTagFlag: 128-bit bitmap of fired event slots
	Counter    uint32    // EventTagTimeout / EventTagGrowTVB
	EventSlot  int32     // EventTagTimeout / EventTagChannelError
	ErrorType  uint32    // EventTagChannelError
	PipeType   uint32    // EventTagChannelError
	EventValue uint32    // EventTagChannelError
	VMSlot     uint32    // EventTagGrowTVB
	BufferSlot uint32    // EventTagGrowTVB
}

// ParseEventMsg decodes a raw EventMsgSize-byte entry from Channels.Event.
func ParseEventMsg(b []byte) EventMsg {
	if len(b) < 20 {
		return EventMsg{Tag: 0xffffffff}
	}
	m := EventMsg{Tag: binary.LittleEndian.Uint32(b[0:])}
	switch m.Tag {
	case EventTagFlag:
		for i := range m.Firing {
			m.Firing[i] = binary.LittleEndian.Uint32(b[4+4*i:])
		}
	case EventTagTimeout:
		m.Counter = binary.LittleEndian.Uint32(b[4:])
		m.EventSlot = int32(binary.LittleEndian.Uint32(b[12:]))
	case EventTagGrowTVB:
		m.VMSlot = binary.LittleEndian.Uint32(b[4:])
		m.BufferSlot = binary.LittleEndian.Uint32(b[8:])
		m.Counter = binary.LittleEndian.Uint32(b[12:])
	case EventTagChannelError:
		m.ErrorType = binary.LittleEndian.Uint32(b[4:])
		m.PipeType = binary.LittleEndian.Uint32(b[8:])
		m.EventSlot = int32(binary.LittleEndian.Uint32(b[12:]))
		m.EventValue = binary.LittleEndian.Uint32(b[16:])
	}
	return m
}

func channelErrorName(t uint32) string {
	switch t {
	case 0:
		return "MemoryError"
	case 1:
		return "DMKill"
	case 2:
		return "Aborted"
	case 3:
		return "Unk3"
	default:
		return fmt.Sprintf("Unknown(%d)", t)
	}
}

// stampReached reports whether cur has reached or passed target (wrapping, in
// units of StampStep, matching Asahi EventValue::delta).
func stampReached(cur, target uint32) bool {
	return (int32(cur-target) >> 8) >= 0
}

type stampWaiter struct {
	target uint32
	ch     chan error
}

// EventManager manages the 128 firmware event slots and their shared/firmware
// stamp arrays (Asahi: event.rs EventManager).
type EventManager struct {
	mu       sync.Mutex
	stamps   *Object // Shared: [NumEvents]uint32 (driver-visible stamps)
	fwStamps *Object // Private: [NumEvents]uint32 (firmware-internal stamps)
	used     [NumEvents]bool
	waiters  [NumEvents][]*stampWaiter
}

// NewEventManager allocates the shared and firmware-internal stamp arrays and
// initializes each slot's stamp to slot<<24 (Asahi: event.rs:160-164).
func NewEventManager(k *KernelAlloc) (*EventManager, error) {
	stamps, err := k.Alloc(Shared, NumEvents*4)
	if err != nil {
		return nil, err
	}
	fwStamps, err := k.Alloc(Private, NumEvents*4)
	if err != nil {
		return nil, err
	}
	for slot := uint32(0); slot < NumEvents; slot++ {
		stamps.Buf.Store32(int(slot*4), slot<<24)
	}
	return &EventManager{stamps: stamps, fwStamps: fwStamps}, nil
}

// Acquire reserves a free event slot (0..127).
func (m *EventManager) Acquire() (uint32, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := uint32(0); i < NumEvents; i++ {
		if !m.used[i] {
			m.used[i] = true
			return i, nil
		}
	}
	return 0, errors.New("agx: all 128 event slots in use")
}

// Release returns an event slot to the pool.
func (m *EventManager) Release(slot uint32) {
	if slot >= NumEvents {
		return
	}
	m.mu.Lock()
	m.used[slot] = false
	m.mu.Unlock()
}

// StampVA returns the GPU virtual address of slot's driver-visible stamp.
func (m *EventManager) StampVA(slot uint32) uint64 { return m.stamps.VA + uint64(slot)*4 }

// FwStampVA returns the GPU virtual address of slot's firmware-internal stamp.
func (m *EventManager) FwStampVA(slot uint32) uint64 { return m.fwStamps.VA + uint64(slot)*4 }

// Current reads the latest firmware-written stamp for slot.
func (m *EventManager) Current(slot uint32) uint32 {
	if slot >= NumEvents {
		return 0
	}
	return m.stamps.Buf.Load32(int(slot * 4))
}

// Signal checks slot's stamp and wakes every waiter whose target was reached.
func (m *EventManager) Signal(slot uint32) {
	if m == nil || slot >= NumEvents {
		return
	}
	cur := m.Current(slot)
	m.mu.Lock()
	rem := m.waiters[slot][:0]
	for _, w := range m.waiters[slot] {
		if stampReached(cur, w.target) {
			w.ch <- nil
			close(w.ch)
		} else {
			rem = append(rem, w)
		}
	}
	m.waiters[slot] = rem
	m.mu.Unlock()
}

// Fail delivers err to every waiter on slot.
func (m *EventManager) Fail(slot uint32, err error) {
	if m == nil || slot >= NumEvents {
		return
	}
	m.mu.Lock()
	list := m.waiters[slot]
	m.waiters[slot] = nil
	m.mu.Unlock()
	for _, w := range list {
		w.ch <- err
		close(w.ch)
	}
}

// FailAll delivers err to every waiter across all slots (e.g. GPU fault).
func (m *EventManager) FailAll(err error) {
	if m == nil {
		return
	}
	for slot := uint32(0); slot < NumEvents; slot++ {
		m.Fail(slot, err)
	}
}

// Wait blocks until slot's stamp reaches target, an error arrives on the event
// channel, or ctx expires.
func (m *EventManager) Wait(ctx context.Context, slot, target uint32) error {
	if stampReached(m.Current(slot), target) {
		return nil
	}
	w := &stampWaiter{target: target, ch: make(chan error, 1)}
	m.mu.Lock()
	if stampReached(m.Current(slot), target) {
		m.mu.Unlock()
		return nil
	}
	m.waiters[slot] = append(m.waiters[slot], w)
	m.mu.Unlock()

	select {
	case err := <-w.ch:
		return err
	case <-ctx.Done():
		m.mu.Lock()
		list := m.waiters[slot]
		for i, x := range list {
			if x == w {
				m.waiters[slot] = append(list[:i], list[i+1:]...)
				break
			}
		}
		m.mu.Unlock()
		// Re-check in case the stamp completed concurrently with timeout.
		if stampReached(m.Current(slot), target) {
			return nil
		}
		return fmt.Errorf("%w (event slot %d cur %#x want %#x)", ctx.Err(), slot, m.Current(slot), target)
	}
}
