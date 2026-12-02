package block

import (
	"context"
	"errors"
	"sync"
)

// Flusher is a device with a volatile write cache: Flush returns once
// every completed write is on stable media (NVMe Flush, macOS
// DKIOCSYNCHRONIZECACHE). Devices without one write through.
type Flusher interface {
	Flush(ctx context.Context) error
}

// Discarder is a device that can be told blocks no longer hold data
// (NVMe Dataset Management deallocate, TRIM), so the flash translation
// layer can reuse them. Reads of discarded blocks return zeros.
type Discarder interface {
	Discard(ctx context.Context, lba, count uint64) error
}

// Flush flushes d's write cache if it has one (through a partition to its
// disk); nil if it has none.
func Flush(ctx context.Context, d Device) error {
	if p, ok := d.(*Partition); ok {
		return Flush(ctx, p.parent)
	}
	if f, ok := d.(Flusher); ok {
		return f.Flush(ctx)
	}
	return nil
}

// Discard tells d that count blocks from lba are free, if it can be told
// (a partition passes it to its disk, offset); nil if it can't.
func Discard(ctx context.Context, d Device, lba, count uint64) error {
	if count == 0 {
		return nil
	}
	if p, ok := d.(*Partition); ok {
		if lba+count > p.Count || lba+count < lba {
			return errors.New("block: discard past the end of the partition")
		}
		if !Writable(p) {
			return ErrReadOnly
		}
		return Discard(ctx, p.parent, p.Start+lba, count)
	}
	if f, ok := d.(Discarder); ok {
		return f.Discard(ctx, lba, count)
	}
	return nil
}

// Mem is a RAM disk: a Writer, Flusher and Discarder over a byte slice.
// For tests, and for volumes that live only until the next boot.
type Mem struct {
	bs int

	mu  sync.RWMutex
	buf []byte

	Flushes, Discards int // counted, for tests
}

// NewMem returns a RAM disk of blocks blocks of bs bytes (bs a power of two).
func NewMem(bs int, blocks uint64) *Mem {
	return &Mem{bs: bs, buf: make([]byte, uint64(bs)*blocks)}
}

func (m *Mem) BlockSize() int { return m.bs }
func (m *Mem) Blocks() uint64 { return uint64(len(m.buf) / m.bs) }
func (m *Mem) ReadOnly() bool { return false }
func (m *Mem) Bytes() []byte {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return append([]byte(nil), m.buf...)
}
func (m *Mem) String() string     { return "ram disk" }
func (m *Mem) off(lba uint64) int { return int(lba) * m.bs }

func (m *Mem) ReadBlocks(ctx context.Context, lba uint64, p []byte) error {
	if err := Check(m, lba, p); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	copy(p, m.buf[m.off(lba):])
	return nil
}

func (m *Mem) WriteBlocks(ctx context.Context, lba uint64, p []byte) error {
	if err := Check(m, lba, p); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	copy(m.buf[m.off(lba):], p)
	return nil
}

func (m *Mem) Flush(ctx context.Context) error {
	m.mu.Lock()
	m.Flushes++
	m.mu.Unlock()
	return ctx.Err()
}

func (m *Mem) Discard(ctx context.Context, lba, count uint64) error {
	if lba+count > m.Blocks() || lba+count < lba {
		return errors.New("block: discard past the end of the disk")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.Discards++
	clear(m.buf[m.off(lba):m.off(lba+count)])
	return ctx.Err()
}
