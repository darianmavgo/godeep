package ave

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"time"

	"godeep/kernel/dma"
)

// The memory shared with the firmware: channel descriptors and rings, the
// start-up block, one command buffer of each kind, and memory it borrows.
const (
	ipcSize     = 0x700000
	channelsAt  = 0x4000
	handshakeAt = 0x24000
	startAt     = 0x40000
	scalarAt    = 0x74000 // scalars buffers of scalarRoom bytes
	scalarRoom  = 0x100
	scalars     = 16
	processAt   = 0x78000 // frameSlots buffers of processRoom bytes
	processRoom = 0x10000
	commandsEnd = processAt + 14*processRoom
	lendAt      = 0x400000
	lendSize    = 0x300000
	lendUnit    = 0x1000

	descriptors = 7
	descSize    = 0x100
	slotSize    = 64
	logLine     = 0x200
	logFree     = 3 // a log slot handed back

	statusOK = 0xee0000

	replyTimeout = 5 * time.Second
	startTimeout = 10 * time.Second
	pollEvery    = 4 * time.Millisecond // in case an interrupt gets lost
)

// hello is the firmware's first message: version, bytes for the channels,
// bytes a descriptor. The fourth word is the heap it wants.
var hello = [3]uint32{7, 0x9bc0, descSize}

// ring is one channel. Bit 0 of a slot's first word says whose turn it is.
// -1: empty (consumer) or full (producer).
type ring struct {
	slots, at          int
	doorbell           uint32
	toHost             bool
	consumer, producer int
}

// opReplies are the firmware's answer to each command.
var opReplies = map[uint16]uint16{
	cmdConfig: 0xe01, cmdOpen: 0xe02, cmdStart: 0xe04, cmdStartHEVC: 0xe04, cmdStop: 0xe05,
	cmdClose: 0xe0a, cmdComplete: 0xe0b,
}

const processReply = 0xe06

// link is the running firmware's side of things. The driver's goroutine owns it.
type link struct {
	e      *Encoder
	ipc    *dma.Buffer
	heap   *dma.Buffer
	fwBase uint64 // the window, as the firmware addresses it

	io, toHost, lend, log ring

	lent    map[int]int     // first unit: units
	unacked map[int]bool    // command buffers, by offset
	want    map[uint16]bool // replies due
	refused error
	next    int // scalar buffer
	lines   []string
}

func (l *link) word(off int) uint64       { return dma.Load64(l.ipc.Bytes, off) }
func (l *link) setWord(off int, v uint64) { dma.Store64(l.ipc.Bytes, off, v) }

// offset is where the firmware's address addr lies in the window.
func (l *link) offset(addr uint64, size int) (int, error) {
	if addr < l.fwBase || addr-l.fwBase > ipcSize || size < 0 || uint64(size) > ipcSize-(addr-l.fwBase) {
		return 0, fmt.Errorf("ave: the firmware names %#x+%#x, outside the shared memory", addr, size)
	}
	return int(addr - l.fwBase), nil
}

// send writes four words to the mailbox and rings it; receive waits for the
// firmware's four.
func (e *Encoder) send(w [4]uint32) {
	for i, v := range w {
		e.mbox.Write32(SCRATCH+4*uint64(i), v)
	}
	e.mbox.Write32(DOORBELL, 1)
}

func (e *Encoder) receive(what string) (w [4]uint32, err error) {
	for t0 := time.Now(); e.mbox.Read32(MBOX_STATUS)&1 == 0; time.Sleep(50 * time.Microsecond) {
		if time.Since(t0) > replyTimeout {
			return w, fmt.Errorf("ave: %s: %w: %s", what, errSilent, e.state())
		}
	}
	e.mbox.Write32(MBOX_STATUS, 1)
	for i := range w {
		w[i] = e.mbox.Read32(SCRATCH + 4*uint64(i))
	}
	return w, nil
}

// connect answers the firmware's hello with the shared memory and reads
// where it put the rings.
func (l *link) connect(h [4]uint32) error {
	e := l.e
	if [3]uint32(h[:3]) != hello || h[3] > 4<<20 {
		return fmt.Errorf("ave: the firmware said hello with %#x, want %#x: another version", h, hello)
	}
	var err error
	if h[3] > 0 {
		if l.heap, err = e.alloc.Alloc(alignUp(int(h[3]), pageSize), pageSize); err != nil {
			return err
		}
	}
	e.mbox.Write32(MBOX_STATUS, 1)
	e.send([4]uint32{uint32(l.ipc.Bus), uint32(l.ipc.Bus >> 32), ipcSize, 0})
	r, err := e.receive("no answer to the shared memory")
	if err != nil {
		return err
	}
	l.fwBase = uint64(r[1])<<32 | uint64(r[0])
	if l.fwBase == 0 || l.fwBase%pageSize != 0 || l.fwBase+ipcSize < l.fwBase {
		return fmt.Errorf("ave: the firmware sees the shared memory at %#x", l.fwBase)
	}
	hs := command(l.ipc.Bytes[handshakeAt:])
	hs.p64(0x08, l.fwBase+channelsAt)
	if l.heap != nil {
		hs.p64(0x1c, l.heap.Bus)
		hs.p32(0x24, h[3])
	}
	hs.p32(0x28, deviceType)
	at := l.fwBase + handshakeAt
	e.send([4]uint32{uint32(at), uint32(at >> 32), 0, 0})
	if r, err = e.receive("no answer to the start-up block"); err != nil {
		return err
	}
	if got := uint64(r[1])<<32 | uint64(r[0]); got != l.fwBase+channelsAt {
		return fmt.Errorf("ave: the firmware put its channels at %#x, want %#x", got, l.fwBase+channelsAt)
	}
	if err := l.channels(); err != nil {
		return err
	}
	e.mbox.Write32(READY, bootMagic) // the firmware clears it once it has the rings
	for t0 := time.Now(); e.mbox.Read32(READY) != 0; time.Sleep(50 * time.Microsecond) {
		if err := l.serve(); err != nil {
			return err
		}
		if time.Since(t0) > replyTimeout {
			return fmt.Errorf("ave: the firmware didn't take the rings: %s", e.state())
		}
	}
	return nil
}

// channels reads the descriptors the firmware wrote.
func (l *link) channels() error {
	area := l.ipc.Bytes[channelsAt : channelsAt+int(hello[1])]
	rings := map[string]*ring{"IO": &l.io, "IO_T2H": &l.toHost, "SHAREDMALLOC": &l.lend, "TERMINAL": &l.log}
	found := 0
	var seen []string
	for i := 0; i < descriptors; i++ {
		d := append([]byte(nil), area[i*descSize:i*descSize+0x54]...) // once: the firmware may write it
		le := binary.LittleEndian
		dir, bell, slots, addr := le.Uint32(d[0x40:]), le.Uint32(d[0x44:]), le.Uint32(d[0x48:]), le.Uint64(d[0x4c:])
		name, _, _ := strings.Cut(string(d[:0x40]), "\x00")
		seen = append(seen, fmt.Sprintf("%q dir %d bell %d slots %d at %#x", name, dir, bell, slots, addr))
		at, err := l.offset(addr, int(slots&0xffff)*slotSize)
		if err != nil || slots > hello[1]/slotSize || addr%slotSize != 0 || at < channelsAt+descriptors*descSize ||
			at+int(slots)*slotSize > channelsAt+int(hello[1]) {
			return fmt.Errorf("ave: channel %s lies outside the channel area", seen[i])
		}
		if dir == 0 { // a slot left at zero would read as a message
			for n := 0; n < int(slots); n++ {
				l.setWord(at+n*slotSize+8, 0)
				l.setWord(at+n*slotSize+16, 0)
				l.setWord(at+n*slotSize, 1)
			}
		}
		r := rings[name]
		if r == nil {
			continue
		}
		if r.slots != 0 || slots == 0 || bell > 31 || (dir == 0) != (name == "IO") {
			return fmt.Errorf("ave: bad channel %s", seen[i])
		}
		*r = ring{slots: int(slots), at: at, doorbell: bell, toHost: dir != 0}
		if r.toHost {
			r.producer = -1
		} else {
			r.consumer = -1
		}
		found++
	}
	if found != len(rings) {
		return fmt.Errorf("ave: the firmware's channels are %s", strings.Join(seen, "; "))
	}
	return nil
}

// put posts (addr, size) to r and rings its doorbell.
func (l *link) put(r *ring, addr uint64, size int) error {
	if r.producer < 0 {
		return errors.New("ave: a ring is full")
	}
	at := r.at + r.producer*slotSize
	l.setWord(at+8, uint64(size))
	l.setWord(at+16, 0)
	if r.toHost {
		addr |= 1
	}
	l.setWord(at, addr)
	if r.consumer < 0 {
		r.consumer = r.producer
	}
	if r.producer = (r.producer + 1) % r.slots; r.producer == r.consumer {
		r.producer = -1
	}
	l.e.mbox.Write32(DOORBELL, 1<<r.doorbell)
	return nil
}

// take gets the next message from r.
func (l *link) take(r *ring) (addr uint64, size int, ok bool) {
	if r.consumer < 0 {
		return 0, 0, false
	}
	at := r.at + r.consumer*slotSize
	w := l.word(at)
	if (w&1 == 0) != r.toHost {
		return 0, 0, false
	}
	size = int(uint32(l.word(at + 8)))
	if r.producer < 0 {
		r.producer = r.consumer
	}
	if r.consumer = (r.consumer + 1) % r.slots; r.consumer == r.producer {
		r.consumer = -1
	}
	return w &^ 3, size, true
}

// serve handles the firmware's log and its requests for shared memory.
func (l *link) serve() error {
	for n := 0; n < l.log.slots; n++ {
		at := l.log.at + l.log.consumer*slotSize
		w := l.word(at)
		if w&1 != 0 {
			break
		}
		size := min(int(uint32(l.word(at+8))), logLine)
		if off, err := l.offset(w&^3, size); err == nil && w&^3 != 0 && size > 0 {
			line, _, _ := bytes.Cut(append([]byte(nil), l.ipc.Bytes[off:off+size]...), []byte{0})
			if l.lines = append(l.lines, strings.TrimSpace(string(line))); len(l.lines) > 20 {
				l.lines = l.lines[1:]
			}
		}
		l.setWord(at, logFree)
		l.log.consumer = (l.log.consumer + 1) % l.log.slots
	}
	for {
		addr, size, ok := l.take(&l.lend)
		if !ok {
			return nil
		}
		if addr != 0 { // given back
			if off, err := l.offset(addr, 0); err == nil {
				delete(l.lent, (off-lendAt)/lendUnit)
			}
			size = 0
		} else {
			off, err := l.borrow(size)
			if err != nil {
				return err
			}
			addr = l.fwBase + uint64(off)
		}
		if err := l.put(&l.lend, addr, size); err != nil {
			return err
		}
	}
}

// borrow finds size free bytes of the part kept for the firmware.
func (l *link) borrow(size int) (int, error) {
	units := divUp(size, lendUnit)
	if size <= 0 || units > lendSize/lendUnit {
		return 0, fmt.Errorf("ave: the firmware asks for %d bytes", size)
	}
search:
	for first := 0; first+units <= lendSize/lendUnit; first++ {
		for at, n := range l.lent {
			if first < at+n && at < first+units {
				continue search
			}
		}
		l.lent[first] = units
		off := lendAt + first*lendUnit
		clear(l.ipc.Bytes[off : off+units*lendUnit])
		return off, nil
	}
	return 0, fmt.Errorf("ave: no shared memory left for the firmware's %d bytes", size)
}

// poll handles one event. It clears the mailbox first: whatever the
// firmware posts from then on raises the interrupt again.
func (l *link) poll() (bool, error) {
	if st := l.e.mbox.Read32(MBOX_STATUS); st != 0 {
		l.e.mbox.Write32(MBOX_STATUS, st)
	}
	if addr, size, ok := l.take(&l.io); ok { // a command's buffer comes back
		off, err := l.offset(addr, 0)
		if err != nil || size != 0 || !l.unacked[off] {
			return false, fmt.Errorf("ave: the firmware acknowledged %#x+%d, which isn't a command", addr, size)
		}
		delete(l.unacked, off)
		return true, nil
	}
	if err := l.serve(); err != nil {
		return false, err
	}
	addr, size, ok := l.take(&l.toHost)
	if !ok {
		return false, nil
	}
	off, err := l.offset(addr, size)
	if err != nil {
		return false, err
	}
	if size < 0x40 || size > 0x100 || off < commandsEnd && off+size > startAt {
		return false, fmt.Errorf("ave: a message of %d bytes at %#x", size, off)
	}
	m := append([]byte(nil), l.ipc.Bytes[off:off+size]...)
	if err := l.put(&l.toHost, addr, size); err != nil {
		return false, err
	}
	return true, l.message(m)
}

// message handles an answer.
func (l *link) message(m []byte) error {
	le := binary.LittleEndian
	id, client, sub, status := le.Uint16(m), le.Uint32(m[0x10:]), le.Uint32(m[0x1c:]), le.Uint32(m[0x38:])
	s := l.e.session
	if id == processReply {
		n := int(sub) - subProcess
		if s == nil || client != s.client || n < 0 || n >= frameSlots || !s.b.slots[n].busy {
			return fmt.Errorf("ave: an answer for a picture nobody sent (client %d, subtype %#x, status %#x)", client, sub, status)
		}
		s.b.slots[n].busy, s.b.slots[n].status = false, status
		return nil
	}
	if !l.want[id] {
		return fmt.Errorf("ave: unexpected message %#x (client %d, subtype %#x, status %#x)", id, client, sub, status)
	}
	delete(l.want, id)
	if status != statusOK {
		l.refused = fmt.Errorf("ave: the firmware refused command %#x: status %#x", id, status)
	}
	return nil
}

// wait handles events until done holds.
func (l *link) wait(what string, limit time.Duration, done func() bool) error {
	end := time.Now().Add(limit)
	poll := time.NewTicker(pollEvery)
	defer poll.Stop()
	var fired <-chan struct{}
	if l.e.line != nil {
		fired = l.e.line.C
	}
	for {
		for {
			if done() {
				return nil
			}
			more, err := l.poll()
			if err != nil {
				return err
			}
			if !more {
				break
			}
		}
		if time.Now().After(end) {
			return fmt.Errorf("ave: %s: nothing for %v: %s", what, limit, l.e.state())
		}
		select {
		case <-fired:
			if st := l.e.mbox.Read32(MBOX_STATUS); st != 0 { // or the line stays up
				l.e.mbox.Write32(MBOX_STATUS, st)
			}
			l.e.line.Done()
			l.e.interrupts.Add(1)
		case <-poll.C:
			l.e.polls.Add(1)
		}
	}
}

// post sends the command in the buffer at off.
func (l *link) post(off, size int, timeout uint64) error {
	c := command(l.ipc.Bytes[off : off+size])
	c.stamp(timeout, l.e.clock())
	if err := l.put(&l.io, l.fwBase+uint64(off), size); err != nil {
		return err
	}
	l.unacked[off] = true
	return nil
}

// Time limits the firmware is told, in microseconds.
const (
	scalarLimit  = 3000000
	startLimit   = 94400000
	processLimit = 46400000
)

// scalar sends one of the small commands; unless it is Halt it waits for
// the answer. fill, if any, adds to the header.
func (l *link) scalar(what string, op uint16, size int, client uint32, token uint64, sub uint32, fill func(command)) error {
	return l.scalarCodec(what, op, CodecH264, size, client, token, sub, fill)
}

func (l *link) scalarCodec(what string, op uint16, codec Codec, size int, client uint32, token uint64, sub uint32, fill func(command)) error {
	off := scalarAt + l.next*scalarRoom
	if err := l.wait(what+" (free buffer)", replyTimeout, func() bool { return !l.unacked[off] }); err != nil {
		return err
	}
	l.next = (l.next + 1) % scalars
	c := command(l.ipc.Bytes[off : off+size])
	clear(c)
	c.headerCodec(op, codec, client, token, sub)
	if fill != nil {
		fill(c)
	}
	return l.call(what, op, off, size, scalarLimit, replyTimeout)
}

// call sends the command at off and waits for its answer.
func (l *link) call(what string, op uint16, off, size int, limit uint64, wait time.Duration) error {
	id, answered := opReplies[op]
	if answered {
		l.want[id] = true
	}
	if err := l.post(off, size, limit); err != nil {
		return err
	}
	if !answered {
		return nil
	}
	l.refused = nil
	if err := l.wait(what, wait, func() bool { return !l.want[id] && !l.unacked[off] }); err != nil {
		return err
	}
	if l.refused != nil {
		return fmt.Errorf("%s: %w", what, l.refused)
	}
	return nil
}
