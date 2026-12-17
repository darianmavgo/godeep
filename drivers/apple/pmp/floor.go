package pmp

import (
	"bytes"
	"errors"
	"fmt"
)

// The memory's speed for the processors. The PMP raises the memory and the
// fabric for what devices ask; nothing raises it for the processors unless
// the OS does, with a request in their names (Linux aurora's
// drivers/pmdomain/apple/pmp-report.c, "memory floor", on this Mac: 430 ns
// a load without, 152 ns with). Each request is a word in the report block:
// bit 61 makes it valid, and it has a level for each class of fabric.

const (
	floorValid = 1 << 61
	floorFirst = 0x21 // class whose level is in bits 35:32; four bits each
	floorLast  = 0x25

	deviceRecord = 0x7c // apple,tunable-soc-device: a name of 8 bytes ends each
	deviceName   = 0x74
	rangeRecord  = 32 // apple,tunable-ptd-range: id, first, count, -, name
	rangeName    = 16
	rangeClients = 12 // SOC-DEV-DVFS: one entry a device, the processors' first
	rangeState   = 3  // DVFS-STATE

	repUpdates = 0x10000 // entry i: read at 16*i, written at repUpdates+8*i
)

// defaultFloor is the levels this Mac's Linux asks for
// (apple,cpu-memory-floor), for a device tree that doesn't say.
var defaultFloor = []uint32{0x21, 3, 0x25, 2}

// floor is where the requests go. The entries are only ever written: a read
// can take back a request the firmware hasn't seen yet.
type floor struct {
	fast    uint64
	entries []uint64 // of the E cluster and both P clusters
	state   uint64
	end     uint64
}

// floorWord is the request for pairs of class and level.
func floorWord(pairs []uint32) (uint64, error) {
	w, seen := uint64(floorValid), map[uint32]bool{}
	for i := 0; i+1 < len(pairs); i += 2 {
		c, l := pairs[i], pairs[i+1]
		if c < floorFirst || c > floorLast || l > 15 || seen[c] {
			return 0, fmt.Errorf("pmp: memory floor: class %#x level %d", c, l)
		}
		seen[c] = true
		w |= uint64(l) << (32 + 4*(c-floorFirst))
	}
	if len(pairs)%2 != 0 || w == floorValid {
		return 0, fmt.Errorf("pmp: memory floor: %d cells", len(pairs))
	}
	return w, nil
}

// floorFrom finds the entries in the tables the firmware gets too.
func floorFrom(pairs []uint32, devices, ranges []byte) (*floor, error) {
	if len(pairs) == 0 {
		pairs = defaultFloor
	}
	w, err := floorWord(pairs)
	if err != nil {
		return nil, err
	}
	if len(devices) == 0 || len(devices)%deviceRecord != 0 || len(ranges) == 0 || len(ranges)%rangeRecord != 0 {
		return nil, fmt.Errorf("pmp: memory floor: tables of %d and %d bytes", len(devices), len(ranges))
	}
	// Linux found that the processors have the first entries, E cluster
	// first; the table has to know all three.
	clients := []string{"EACC0", "PACC0", "PACC1"}
	for i, want := range clients {
		n := 0
		for r := devices; len(r) > 0; r = r[deviceRecord:] {
			if name, _, _ := bytes.Cut(r[deviceName:deviceRecord], []byte{0}); string(name) == want {
				n++
			}
		}
		if n != 1 {
			return nil, fmt.Errorf("pmp: memory floor: %d devices named %s", n, clients[i])
		}
	}
	find := func(id uint32, name string, atLeast uint32) (uint64, error) {
		first, n := uint64(0), 0
		for r := ranges; len(r) > 0; r = r[rangeRecord:] {
			if le.Uint32(r) != id {
				continue
			}
			if got, _, _ := bytes.Cut(r[rangeName:rangeRecord], []byte{0}); string(got) != name || le.Uint32(r[8:]) < atLeast || le.Uint32(r[4:]) > 0x1000 {
				return 0, fmt.Errorf("pmp: memory floor: range %d is %q, %d entries from %d", id, got, le.Uint32(r[8:]), le.Uint32(r[4:]))
			}
			first = uint64(le.Uint32(r[4:]))
			n++
		}
		if n != 1 {
			return 0, fmt.Errorf("pmp: memory floor: %d ranges %s", n, name)
		}
		return first, nil
	}
	first, err := find(rangeClients, "SOC-DEV-DVFS", uint32(len(clients)))
	if err != nil {
		return nil, err
	}
	state, err := find(rangeState, "DVFS-STATE", 4)
	if err != nil {
		return nil, err
	}
	f := &floor{fast: w, state: 16 * state}
	for i := range clients {
		f.entries = append(f.entries, repUpdates+8*(first+uint64(i)))
	}
	f.end = max(f.entries[len(f.entries)-1], f.state) + 8
	return f, nil
}

// Speed is what the PMP is asked for while a device works: Linux aurora's
// "apple,dvfs" (entry, base level) and "apple,dvfs-request-levels" (pairs of
// class and level) of the device's report entry.
type Speed struct {
	entry uint32
	word  uint64
}

// defaultSpeeds are what this Mac's Linux has, for a device tree without
// them. (The video encoder does 106 1080p pictures a second without its
// request; under Linux 188.)
var defaultSpeeds = map[string][2][]uint32{
	"pmp-venc-sys": {{0x111, 3}, {0x21, 3}},
}

// speedFrom checks a request against the firmware's table of ranges.
func speedFrom(dvfs, levels []uint32, ranges []byte) (Speed, error) {
	if len(dvfs) != 2 || dvfs[1] > 31 {
		return Speed{}, fmt.Errorf("pmp: speed %#x", dvfs)
	}
	w, err := floorWord(levels)
	if err != nil {
		return Speed{}, err
	}
	for r := ranges; len(r) >= rangeRecord; r = r[rangeRecord:] {
		if first := le.Uint32(r[4:]); le.Uint32(r) == rangeClients && dvfs[0] >= first && dvfs[0]-first < le.Uint32(r[8:]) && dvfs[0] < 0x1000 {
			return Speed{dvfs[0], w | uint64(dvfs[1])}, nil
		}
	}
	return Speed{}, fmt.Errorf("pmp: speed: entry %#x isn't a device's", dvfs[0])
}

// DeviceSpeed asks for the speed the device with this label needs at work,
// or takes that back.
func (p *PMP) DeviceSpeed(label string, on bool) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	s, ok := p.speeds[label]
	if !ok {
		return fmt.Errorf("pmp: no speed known for %s", label)
	}
	if p.report.Read64(repStatus)&repReady == 0 {
		return errors.New("pmp: the firmware isn't ready")
	}
	w := uint64(floorValid)
	if on {
		w = s.word
	}
	p.report.Write64(repUpdates+8*uint64(s.entry), w)
	return nil
}

// FastMemory asks for fast memory and fabric on behalf of the processors,
// or takes that back. The firmware follows within milliseconds.
func (p *PMP) FastMemory(on bool) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.floor == nil {
		return p.floorErr
	}
	if p.report.Read64(repStatus)&repReady == 0 || p.report.Read64(p.floor.state) == 0 {
		return errors.New("pmp: the firmware doesn't manage the memory's speed yet")
	}
	w := uint64(floorValid)
	if on {
		w = p.floor.fast
	}
	for _, e := range p.floor.entries {
		p.report.Write64(e, w)
	}
	p.floorWord = w
	return nil
}

// MemoryState is the firmware's word on the speeds it has set.
func (p *PMP) MemoryState() uint64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.floor == nil {
		return 0
	}
	return p.report.Read64(p.floor.state)
}
