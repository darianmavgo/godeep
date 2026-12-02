package sqlraw

import (
	"context"
	"slices"
	"sync"

	"godeep/kernel/block"
)

// stageLimit bounds the staged (partially written) blocks kept in memory
// before they're written out early.
const stageLimit = 4 << 20

// store does byte-addressed I/O on a block device, whose reads and writes
// must be whole, aligned blocks (like /dev/rdisk* or O_DIRECT):
//
//   - reads are rounded out to block boundaries and the requested bytes
//     sliced out;
//   - aligned whole blocks are written straight through;
//   - a write that covers part of a block (WAL frames: a 24-byte header
//     before each 16 KiB page) changes a staged copy of that block in
//     memory, read from the device first; flush writes the staged blocks
//     out, which Sync does before anything is declared durable.
//
// Reads see staged blocks, so SQLite reads back what it wrote.
type store struct {
	ctx context.Context
	dev block.Writer
	bs  int

	mu     sync.Mutex
	staged map[uint64][]byte // lba -> block
}

func newStore(ctx context.Context, dev block.Writer) *store {
	return &store{ctx: ctx, dev: dev, bs: dev.BlockSize(), staged: map[uint64][]byte{}}
}

// readAt fills p from byte offset off.
func (s *store) readAt(p []byte, off uint64) error {
	if len(p) == 0 {
		return nil
	}
	bs := uint64(s.bs)
	first, last := off/bs, (off+uint64(len(p))-1)/bs
	buf := make([]byte, (last-first+1)*bs)
	if err := s.dev.ReadBlocks(s.ctx, first, buf); err != nil {
		return err
	}
	s.mu.Lock()
	for lba, b := range s.staged {
		if lba >= first && lba <= last {
			copy(buf[(lba-first)*bs:], b)
		}
	}
	s.mu.Unlock()
	copy(p, buf[off-first*bs:])
	return nil
}

// writeAt writes p at byte offset off.
func (s *store) writeAt(p []byte, off uint64) error {
	bs := uint64(s.bs)
	for len(p) > 0 {
		lba, in := off/bs, off%bs
		if in == 0 && uint64(len(p)) >= bs { // whole blocks: straight through
			n := uint64(len(p)) / bs * bs
			if err := s.dev.WriteBlocks(s.ctx, lba, p[:n]); err != nil {
				return err
			}
			s.mu.Lock()
			for i := lba; i < lba+n/bs; i++ {
				delete(s.staged, i) // superseded
			}
			s.mu.Unlock()
			p, off = p[n:], off+n
			continue
		}
		n := min(bs-in, uint64(len(p))) // part of one block: stage it
		if err := s.stage(lba, int(in), p[:n]); err != nil {
			return err
		}
		p, off = p[n:], off+n
	}
	s.mu.Lock()
	over := len(s.staged)*s.bs > stageLimit
	s.mu.Unlock()
	if over {
		return s.flush()
	}
	return nil
}

func (s *store) stage(lba uint64, in int, p []byte) error {
	s.mu.Lock()
	b, ok := s.staged[lba]
	s.mu.Unlock()
	if !ok {
		b = make([]byte, s.bs)
		if err := s.dev.ReadBlocks(s.ctx, lba, b); err != nil {
			return err
		}
	}
	copy(b[in:], p)
	s.mu.Lock()
	s.staged[lba] = b
	s.mu.Unlock()
	return nil
}

// flush writes the staged blocks out, contiguous runs in one request.
func (s *store) flush() error {
	s.mu.Lock()
	lbas := make([]uint64, 0, len(s.staged))
	for lba := range s.staged {
		lbas = append(lbas, lba)
	}
	slices.Sort(lbas)
	blocks := make([][]byte, len(lbas))
	for i, lba := range lbas {
		blocks[i] = s.staged[lba]
	}
	s.mu.Unlock()
	for i := 0; i < len(lbas); {
		j := i + 1
		for j < len(lbas) && lbas[j] == lbas[j-1]+1 {
			j++
		}
		run := make([]byte, 0, (j-i)*s.bs)
		for _, b := range blocks[i:j] {
			run = append(run, b...)
		}
		if err := s.dev.WriteBlocks(s.ctx, lbas[i], run); err != nil {
			return err
		}
		i = j
	}
	s.mu.Lock()
	for i, lba := range lbas {
		if b, ok := s.staged[lba]; ok && &b[0] == &blocks[i][0] {
			delete(s.staged, lba) // unless it was restaged meanwhile
		}
	}
	s.mu.Unlock()
	return nil
}

// discard drops whole blocks in [from, to) bytes, staged or on the device.
func (s *store) discard(from, to uint64) error {
	bs := uint64(s.bs)
	first, end := (from+bs-1)/bs, to/bs
	if end <= first {
		return nil
	}
	s.mu.Lock()
	for lba := range s.staged {
		if lba >= first && lba < end {
			delete(s.staged, lba)
		}
	}
	s.mu.Unlock()
	return block.Discard(s.ctx, s.dev, first, end-first)
}
