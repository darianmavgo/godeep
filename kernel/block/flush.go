package block

import (
	"context"
	"errors"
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
