package table

import (
	"errors"
	"io"
	"sync"
)

// Decoder reads headers. It may be used by several goroutines.
type Decoder struct {
	mu      sync.Mutex
	t       entries
	more    chan struct{}    // closed when there are more entries
	waiting map[*uint64]bool // how many entries those need that wait
	blocked uint64           // so many may
	known   uint64           // of so many entries the other side knows that they came
	out     []byte
	wake    chan struct{}
}

// NewDecoder has a table of at most room bytes, for which blocked streams may
// wait: what the settings said.
func NewDecoder(room, blocked uint64) *Decoder {
	return &Decoder{t: entries{most: room}, blocked: blocked, more: make(chan struct{}), waiting: map[*uint64]bool{}, wake: make(chan struct{}, 1)}
}

// Answers are those for the decoder's stream since the last call.
func (d *Decoder) Answers() []byte {
	d.mu.Lock()
	defer d.mu.Unlock()
	b := d.out
	d.out = nil
	return b
}

// Wake has something when there are Answers.
func (d *Decoder) Wake() <-chan struct{} { return d.wake }

func (d *Decoder) answer(first byte, bits uint, v uint64) {
	d.out = appendInt(d.out, first, bits, v)
	select {
	case d.wake <- struct{}{}:
	default:
	}
}

// Cancel says that a stream's headers aren't read any more.
func (d *Decoder) Cancel(stream int64) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.t.most > 0 {
		d.answer(0x40, 6, uint64(stream))
	}
}

var errEncoderStream = errors.New("qpack: the encoder's stream names what isn't there")

// Instruct takes what the other side's encoder said, and gives back the end of
// p, which isn't complete yet.
func (d *Decoder) Instruct(p []byte) ([]byte, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	had := d.t.count()
	defer func() {
		if d.t.count() > had {
			close(d.more)
			d.more = make(chan struct{})
		}
	}()
	for len(p) > 0 {
		rest, err := d.instruct(p)
		if errors.Is(err, io.ErrUnexpectedEOF) {
			return p, nil
		} else if err != nil {
			return p, err
		}
		p = rest
	}
	return nil, nil
}

func (d *Decoder) instruct(p []byte) ([]byte, error) {
	var f Field
	first := p[0]
	switch {
	case first&0x80 != 0: // a value for a name of a table
		i, rest, err := readInt(p, 6)
		if err != nil {
			return p, err
		}
		if f.Value, rest, err = readString(rest, 7); err != nil {
			return p, err
		}
		name, ok := Field{}, false
		if first&0x40 != 0 {
			name, ok = fixed(i)
		} else if i < d.t.count() {
			name, ok = d.t.at(d.t.count() - 1 - i)
		}
		if !ok {
			return p, errEncoderStream
		}
		f.Name, p = name.Name, rest
	case first&0x40 != 0: // a name and a value
		name, rest, err := readString(p, 5)
		if err != nil {
			return p, err
		}
		if f.Value, rest, err = readString(rest, 7); err != nil {
			return p, err
		}
		f.Name, p = name, rest
	case first&0x20 != 0: // the size of the table
		n, rest, err := readInt(p, 5)
		if err != nil {
			return p, err
		}
		if !d.t.setRoom(n) {
			return p, errEncoderStream
		}
		return rest, nil
	default: // an entry once more
		i, rest, err := readInt(p, 5)
		if err != nil {
			return p, err
		}
		ok := i < d.t.count()
		if ok {
			f, ok = d.t.at(d.t.count() - 1 - i)
		}
		if !ok {
			return p, errEncoderStream
		}
		p = rest
	}
	if _, ok := d.t.add(f); !ok {
		return p, errEncoderStream
	}
	return p, nil
}

func fixed(i uint64) (Field, bool) {
	if i >= uint64(len(static)) {
		return Field{}, false
	}
	return static[i], true
}

var (
	errHeaders = errors.New("qpack: the headers name what isn't there")
	errWaiting = errors.New("qpack: too many streams wait for the table")

	// ErrStopped is Decode's when done was closed while it waited.
	ErrStopped = errors.New("qpack: the stream ended before the table was complete")
)

// Decode gives the headers of a stream, whose block is p. It waits for entries
// that haven't come yet, until done is closed. When the headers have more than
// limit bytes, as their size is counted, it stops after the one that is too much.
func (d *Decoder) Decode(stream int64, p []byte, limit int, done <-chan struct{}) ([]Field, error) {
	n, p, err := readInt(p, 8)
	if err != nil {
		return nil, err
	}
	if len(p) == 0 {
		return nil, io.ErrUnexpectedEOF
	}
	negative := p[0]&0x80 != 0
	delta, p, err := readInt(p, 7)
	if err != nil {
		return nil, err
	}

	d.mu.Lock()
	defer d.mu.Unlock()
	need, ok := d.needed(n)
	if !ok {
		return nil, errHeaders
	}
	base := need + delta
	if negative {
		if need < delta+1 {
			return nil, errHeaders
		}
		base = need - delta - 1
	}
	if need > d.t.count() {
		// Who has its entries and only didn't wake up yet doesn't wait.
		n := uint64(0)
		for w := range d.waiting {
			if *w > d.t.count() {
				n++
			}
		}
		if n >= d.blocked {
			return nil, errWaiting
		}
		d.waiting[&need] = true
		defer delete(d.waiting, &need)
		for need > d.t.count() {
			more := d.more
			d.mu.Unlock()
			stopped := false
			select {
			case <-more:
			case <-done:
				stopped = true
			}
			d.mu.Lock()
			if stopped {
				return nil, ErrStopped
			}
		}
	}

	var fields []Field
	named := uint64(0) // one more than the newest entry that was named
	entry := func(i uint64, before bool) (Field, bool) {
		if before {
			if i >= base {
				return Field{}, false
			}
			i = base - 1 - i
		} else {
			i += base
		}
		if i >= need {
			return Field{}, false
		}
		named = max(named, i+1)
		return d.t.at(i)
	}
	total := 0
	for len(p) > 0 {
		var f Field
		var i uint64
		ok, value := true, true
		switch first := p[0]; {
		case first&0x80 != 0:
			if i, p, err = readInt(p, 6); err != nil {
				return nil, err
			}
			if first&0x40 != 0 {
				f, ok = fixed(i)
			} else {
				f, ok = entry(i, true)
			}
			value = false
		case first&0x40 != 0:
			if i, p, err = readInt(p, 4); err != nil {
				return nil, err
			}
			if first&0x10 != 0 {
				f, ok = fixed(i)
			} else {
				f, ok = entry(i, true)
			}
		case first&0x20 != 0:
			if f.Name, p, err = readString(p, 3); err != nil {
				return nil, err
			}
		case first&0x10 != 0:
			if i, p, err = readInt(p, 4); err != nil {
				return nil, err
			}
			f, ok = entry(i, false)
			value = false
		default:
			if i, p, err = readInt(p, 3); err != nil {
				return nil, err
			}
			f, ok = entry(i, false)
		}
		if !ok {
			return nil, errHeaders
		}
		if value {
			if f.Value, p, err = readString(p, 7); err != nil {
				return nil, err
			}
		}
		fields = append(fields, f)
		if total += int(size(f)); total > limit {
			return fields, nil // Cancel follows
		}
	}
	if named != need {
		return nil, errHeaders
	}
	if need > 0 {
		d.answer(0x80, 7, uint64(stream))
		d.known = max(d.known, need)
	}
	if n := d.t.count(); d.known < n {
		d.answer(0, 6, n-d.known)
		d.known = n
	}
	return fields, nil
}

// needed is how many entries headers need that say n (RFC 9204, 4.5.1.1).
func (d *Decoder) needed(n uint64) (uint64, bool) {
	most := d.t.most / 32
	if n == 0 {
		return 0, true
	}
	if n > 2*most {
		return 0, false
	}
	newest := d.t.count() + most
	need := newest/(2*most)*(2*most) + n - 1
	if need > newest {
		if need <= 2*most {
			return 0, false
		}
		need -= 2 * most
	}
	return need, need != 0
}
