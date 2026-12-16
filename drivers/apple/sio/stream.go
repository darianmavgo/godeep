package sio

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"sync/atomic"
	"time"

	"godeep/drivers/apple/dart"
	"godeep/kernel/dma"
)

// Playback, as Linux's apple-sio.c does it (checked against its messages on
// this Mac): the channel is configured once, then each period of a ring
// buffer has a descriptor in the shared buffer and is issued again and
// again. The firmware acknowledges an issue at once and reports when the
// period has been sent, with the bytes it sent.
const (
	descBase  = 56 // in the shared buffer, after the channel configuration
	descSize  = 48
	descSlots = 64
	MaxQueued = 4 // periods the firmware holds at a time (Linux's number)

	shape32   = 2 // the peripheral takes 32-bit words
	fifoWords = 0x800
)

// Stream is one playback channel and its ring buffer.
type Stream struct {
	s      *SIO
	ch     uint8
	buf    *dma.Buffer
	period int
	slots  []int
	done   chan uint32 // a report's bytes, one per period
	sent   atomic.Uint64
}

// channelConfig is the configuration of a channel in the shared buffer.
func channelConfig() []byte {
	var b []byte
	for _, v := range []uint32{shape32, 0, fifoWords, fifoWords, fifoWords} { // shape, timeout, fifo, threshold, limit
		b = binary.LittleEndian.AppendUint32(b, v)
	}
	return b
}

// descriptor is one period's: where it is and how long.
func descriptor(iova uint64, size int) []byte {
	b := make([]byte, descSize)
	binary.LittleEndian.PutUint32(b[4:], 1) // Linux: "not sure what's up with this"
	binary.LittleEndian.PutUint64(b[16:], iova)
	binary.LittleEndian.PutUint64(b[24:], uint64(size))
	return b
}

// Open takes channel ch (even: memory to peripheral) for one playback of
// periods of period bytes. Close gives it back.
func (s *SIO) Open(ctx context.Context, ch uint8, periods, period int) (*Stream, error) {
	if ch&1 != 0 || periods < 2 || period <= 0 || period%64 != 0 {
		return nil, fmt.Errorf("sio: channel %d, %d periods of %d bytes", ch, periods, period)
	}
	st := &Stream{s: s, ch: ch, period: period, done: make(chan uint32, 4*MaxQueued)}
	s.streamMu.Lock()
	if s.streams[ch] != nil {
		s.streamMu.Unlock()
		return nil, fmt.Errorf("sio: channel %d is in use", ch)
	}
	for i := range s.slots {
		if !s.slots[i] && len(st.slots) < periods {
			s.slots[i] = true
			st.slots = append(st.slots, i)
		}
	}
	s.streams[ch] = st
	s.streamMu.Unlock()
	fail := func(err error) (*Stream, error) {
		st.release()
		return nil, err
	}
	if len(st.slots) < periods {
		return fail(errors.New("sio: out of descriptors"))
	}
	n := (periods*period + dart.PageSize - 1) &^ (dart.PageSize - 1)
	var err error
	if st.buf, err = s.alloc.Alloc(n, dart.PageSize); err != nil {
		return fail(err)
	}
	clear(st.buf.Bytes)
	if err := s.configure(ctx, ch); err != nil {
		return fail(err)
	}
	for i, slot := range st.slots {
		copy(s.shmem.Bytes[descBase+slot*descSize:], descriptor(st.buf.Bus+uint64(i*period), period))
	}
	return st, nil
}

// configure sets channel ch up. The configuration goes through one place in
// the shared buffer: one channel at a time.
func (s *SIO) configure(ctx context.Context, ch uint8) error {
	s.cfgMu.Lock()
	defer s.cfgMu.Unlock()
	copy(s.shmem.Bytes, channelConfig())
	if _, err := s.call(ctx, Msg{EP: ch, Type: MsgConfigure}); err != nil {
		return fmt.Errorf("sio: configure channel %d: %w", ch, err)
	}
	return nil
}

func (st *Stream) report(bytes uint32) {
	select {
	case st.done <- bytes:
	default: // nobody reads any more
	}
}

// Sent is how many bytes the firmware has reported sent.
func (st *Stream) Sent() uint64 { return st.sent.Load() }

// Run plays: fill writes the next period and says false once there is
// nothing more. It returns when everything has been sent, when ctx ends, or
// when the firmware sends nothing for stall.
func (st *Stream) Run(ctx context.Context, stall time.Duration, fill func(period []byte) bool) error {
	next, queued, more := 0, 0, true
	issue := func() error {
		b := st.buf.Bytes[next*st.period : (next+1)*st.period]
		if more = fill(b); !more {
			return nil
		}
		if _, err := st.s.call(ctx, Msg{EP: st.ch, Type: MsgIssue, Data: uint32(st.slots[next] * 4)}); err != nil {
			return err
		}
		next = (next + 1) % len(st.slots)
		queued++
		return nil
	}
	t := time.NewTimer(stall)
	defer t.Stop()
	for {
		// One period stays free: the one being filled is never being sent.
		for more && queued < min(MaxQueued, len(st.slots)-1) {
			if err := issue(); err != nil {
				return err
			}
		}
		if queued == 0 {
			return nil
		}
		t.Reset(stall)
		select {
		case n := <-st.done:
			queued--
			st.sent.Add(uint64(n))
		case <-t.C:
			return fmt.Errorf("sio: channel %d sent nothing for %v (%d periods queued, %d bytes sent)", st.ch, stall, queued, st.Sent())
		case <-ctx.Done():
			return ctx.Err()
		case <-st.s.gone:
			return errors.New("sio: endpoint closed")
		}
	}
}

// Close stops the channel and frees the ring. If the firmware doesn't
// confirm, the channel and the ring stay taken: it may still be reading.
func (st *Stream) Close() error {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if _, err := st.s.call(ctx, Msg{EP: st.ch, Type: MsgTerminate}); err != nil {
		return fmt.Errorf("sio: stop channel %d: %w", st.ch, err)
	}
	// Its last reports come right behind the answer (50 µs under Linux).
	time.Sleep(5 * time.Millisecond)
	st.release()
	return nil
}

func (st *Stream) release() {
	st.s.streamMu.Lock()
	delete(st.s.streams, st.ch)
	for _, i := range st.slots {
		st.s.slots[i] = false
	}
	st.s.streamMu.Unlock()
	if st.buf != nil {
		st.buf.Free()
	}
}
