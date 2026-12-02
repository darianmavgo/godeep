package sqlraw

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/ncruces/go-sqlite3"
	"github.com/ncruces/go-sqlite3/vfs"

	"godeep/kernel/block"
)

// Device is a raw device holding one SQLite database: its superblock, the
// main database region and the WAL region. Register it with SQLite (VFS)
// and open its database with sqlite3.Open(d.URI()).
type Device struct {
	name  string // the VFS name in SQLite's registry
	dev   block.Writer
	st    *store
	ctx   context.Context
	ro    bool
	slots [2]uint64 // byte offsets of slots A and B

	mu      sync.Mutex
	sb      Superblock // in memory: lengths may be ahead of the device's
	dirty   bool       // sb differs from the newest slot on the device
	opened  [2]bool    // a handle is open on the db / the WAL
	journal map[string]*memFile
	lock    lockState
}

var seq atomic.Int64

// Format writes a fresh, empty layout on dev (both superblock slots,
// generation 1 in A) and returns it opened. Everything on dev is lost.
func Format(ctx context.Context, dev block.Writer, label string) (*Device, error) {
	if !block.Writable(dev) {
		return nil, block.ErrReadOnly
	}
	sb, err := Layout(uint64(block.Size(dev)), dev.BlockSize(), label)
	if err != nil {
		return nil, err
	}
	d := newDevice(ctx, dev, sb, false)
	// clear slot B first so a half-formatted device has one valid slot at most
	if err := d.st.writeAt(make([]byte, sbBytes), slotB); err != nil {
		return nil, err
	}
	d.sb.Generation = 0
	if err := d.persist(); err != nil { // generation 1, slot A
		return nil, err
	}
	// the old WAL region may hold a valid-looking WAL from a past life
	if err := d.st.discard(sb.WALOffset, sb.WALOffset+sb.WALCapacity); err != nil {
		return nil, err
	}
	return d, nil
}

// Open reads dev's superblocks and returns the device. A device that
// can't be written (read-only medium, or fenced) opens read-only.
func Open(ctx context.Context, dev block.Device) (*Device, error) {
	w, ok := dev.(block.Writer)
	ro := !ok || !block.Writable(dev)
	if !ok {
		w = readOnly{dev}
	}
	st := newStore(ctx, w)
	if Align%st.bs != 0 {
		return nil, fmt.Errorf("sqlraw: block size %d doesn't divide %d", st.bs, Align)
	}
	var best Superblock
	var errs []error
	found := false
	for _, off := range []uint64{slotA, slotB} {
		b := make([]byte, sbBytes)
		if err := st.readAt(b, off); err != nil {
			return nil, err
		}
		s, err := unmarshal(b)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if !found || s.Generation > best.Generation {
			best, found = s, true
		}
	}
	if !found {
		return nil, errors.Join(append([]error{errBadSlot}, errs...)...)
	}
	if best.DeviceBytes > uint64(block.Size(dev)) {
		return nil, fmt.Errorf("sqlraw: formatted for %d bytes, device has %d", best.DeviceBytes, block.Size(dev))
	}
	d := newDevice(ctx, w, best, ro)
	if err := d.recoverLengths(); err != nil {
		d.Close()
		return nil, err
	}
	return d, nil
}

// recoverLengths makes the lengths at least what the data shows, so a
// superblock that lags (a torn newest slot, so the older one was loaded)
// can't cut committed data off: the database's length from its header's
// page count, the WAL's from its frames whose salts match its header
// (SQLite then checks their checksums). The superblock lengths are kept if
// larger; grown ones mark the superblock dirty.
func (d *Device) recoverLengths() error {
	sb := d.Superblock()
	h := make([]byte, 100)
	if sb.DBCapacity >= 100 {
		if err := d.st.readAt(h, sb.DBOffset); err != nil {
			return err
		}
		if string(h[:16]) == "SQLite format 3\x00" {
			ps := uint64(binary.BigEndian.Uint16(h[16:]))
			if ps == 1 {
				ps = 65536
			}
			pages := uint64(binary.BigEndian.Uint32(h[28:]))
			valid := binary.BigEndian.Uint32(h[24:]) == binary.BigEndian.Uint32(h[92:])
			if valid && ps >= 512 && pages*ps <= sb.DBCapacity && pages*ps > sb.DBLength {
				d.setLength(regDB, pages*ps)
			}
		}
	}
	if n := d.scanWAL(sb); n > sb.WALLength {
		d.setLength(regWAL, n)
	}
	return nil // grown lengths are written back at the next sync
}

// scanWAL returns the end of the last frame in the WAL region that belongs
// to the WAL's current header (same salts), or 0 if there's no WAL header.
func (d *Device) scanWAL(sb Superblock) uint64 {
	const hdr, fhdr = 32, 24
	h := make([]byte, hdr)
	if sb.WALCapacity < hdr || d.st.readAt(h, sb.WALOffset) != nil {
		return 0
	}
	if m := binary.BigEndian.Uint32(h); m != 0x377f0682 && m != 0x377f0683 {
		return 0
	}
	ps := uint64(binary.BigEndian.Uint32(h[8:]))
	if ps < 512 || ps > 65536 || ps&(ps-1) != 0 {
		return 0
	}
	salt := h[16:24]
	end := uint64(hdr)
	f := make([]byte, fhdr)
	for off := uint64(hdr); off+fhdr+ps <= sb.WALCapacity; off += fhdr + ps {
		if d.st.readAt(f, sb.WALOffset+off) != nil || !bytes.Equal(f[8:16], salt) {
			break
		}
		end = off + fhdr + ps
	}
	return end
}

func newDevice(ctx context.Context, dev block.Writer, sb Superblock, ro bool) *Device {
	d := &Device{name: fmt.Sprintf("sqlraw%d", seq.Add(1)), dev: dev, st: newStore(ctx, dev), ctx: ctx, ro: ro,
		slots: [2]uint64{slotA, slotB}, sb: sb, journal: map[string]*memFile{}}
	vfs.Register(d.name, d)
	return d
}

// URI opens the device's database; with readOnly, no write is attempted
// (immutable=1: SQLite reads the main database only, so a WAL that wasn't
// checkpointed is ignored; Close checkpoints, so a clean unmount has none).
func (d *Device) URI() string {
	if d.ro {
		return "file:/main.db?vfs=" + d.name + "&mode=ro&immutable=1"
	}
	return "file:/main.db?vfs=" + d.name
}

// ReadOnly reports whether the device opened read-only.
func (d *Device) ReadOnly() bool { return d.ro }

// Superblock returns the current (in-memory) superblock.
func (d *Device) Superblock() Superblock {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.sb
}

// WALPages is the wal_autocheckpoint that keeps the WAL in its region:
// the design's 4000 pages (~64 MiB), or half the region if that's less.
func (d *Device) WALPages() int {
	return min(4000, int(d.Superblock().WALCapacity/Align/2))
}

// Close unregisters the VFS. Close the database connection first.
func (d *Device) Close() error {
	vfs.Unregister(d.name)
	return nil
}

// persist writes the superblock into the slot not holding the newest
// generation, after the data it describes is on the device. Callers hold
// no lock; d.mu protects the superblock.
func (d *Device) persist() error {
	d.mu.Lock()
	d.sb.Generation++
	s := d.sb
	d.dirty = false
	d.mu.Unlock()
	if err := d.st.writeAt(s.marshal(), d.slots[(s.Generation+1)%2]); err != nil { // gen 1: A, 2: B, ...
		d.mu.Lock()
		d.dirty = true
		d.mu.Unlock()
		return err
	}
	return d.st.flush()
}

// sync makes everything written so far durable: staged blocks out, the
// device's cache flushed, then the superblock (its lengths) written and
// flushed. A crash between the two leaves the older superblock, whose
// lengths only cover data that was already durable.
func (d *Device) sync() error {
	if d.ro {
		return nil
	}
	if err := d.st.flush(); err != nil {
		return err
	}
	if err := block.Flush(d.ctx, d.dev); err != nil {
		return err
	}
	d.mu.Lock()
	dirty := d.dirty
	d.mu.Unlock()
	if !dirty {
		return nil
	}
	if err := d.persist(); err != nil {
		return err
	}
	return block.Flush(d.ctx, d.dev)
}

// region identifies the database or the WAL.
type region int

const (
	regDB region = iota
	regWAL
)

func (d *Device) bounds(r region) (off, capacity, length uint64) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if r == regDB {
		return d.sb.DBOffset, d.sb.DBCapacity, d.sb.DBLength
	}
	return d.sb.WALOffset, d.sb.WALCapacity, d.sb.WALLength
}

func (d *Device) setLength(r region, n uint64) {
	d.mu.Lock()
	defer d.mu.Unlock()
	p := &d.sb.DBLength
	if r == regWAL {
		p = &d.sb.WALLength
	}
	if *p != n {
		*p, d.dirty = n, true
	}
}

// classify maps an SQLite file to where it lives.
func classify(name string, flags vfs.OpenFlag) (region, bool) {
	switch {
	case flags&vfs.OPEN_MAIN_DB != 0:
		return regDB, true
	case flags&vfs.OPEN_WAL != 0 || strings.HasSuffix(name, "-wal"):
		return regWAL, true
	}
	return 0, false
}

// The SQLite VFS.

func (d *Device) Open(name string, flags vfs.OpenFlag) (vfs.File, vfs.OpenFlag, error) {
	r, onDevice := classify(name, flags)
	if !onDevice {
		// rollback journals (only before WAL mode is set, at format),
		// temporary files: memory
		if name == "" || flags&(vfs.OPEN_TEMP_DB|vfs.OPEN_TEMP_JOURNAL|vfs.OPEN_TRANSIENT_DB|vfs.OPEN_SUBJOURNAL) != 0 {
			return &memFile{}, flags, nil
		}
		d.mu.Lock()
		defer d.mu.Unlock()
		f := d.journal[name]
		if f == nil {
			if flags&vfs.OPEN_CREATE == 0 {
				return nil, flags, sqlite3.CANTOPEN
			}
			f = &memFile{}
			d.journal[name] = f
		}
		return f, flags, nil
	}
	if d.ro && flags&vfs.OPEN_READWRITE != 0 {
		flags = flags&^vfs.OPEN_READWRITE | vfs.OPEN_READONLY
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.opened[r] {
		return nil, flags, sqlite3.BUSY // one connection per device (EXCLUSIVE)
	}
	d.opened[r] = true
	return &file{d: d, r: r, ro: d.ro || flags&vfs.OPEN_READONLY != 0}, flags, nil
}

func (d *Device) Delete(name string, _ bool) error {
	if r, ok := classify(name, 0); ok && r == regWAL {
		if d.ro {
			return sqlite3.READONLY
		}
		_, capacity, length := d.bounds(regWAL)
		d.setLength(regWAL, 0)
		if err := d.sync(); err != nil {
			return err
		}
		off, _, _ := d.bounds(regWAL)
		return d.st.discard(off, off+min(capacity, length+Align))
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if _, ok := d.journal[name]; !ok {
		return sqlite3.IOERR_DELETE_NOENT
	}
	delete(d.journal, name)
	return nil
}

func (d *Device) Access(name string, _ vfs.AccessFlag) (bool, error) {
	switch {
	case strings.HasSuffix(name, "-wal"):
		_, _, n := d.bounds(regWAL)
		return n > 0, nil
	case strings.HasSuffix(name, "main.db"):
		return true, nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.journal[name] != nil, nil
}

func (d *Device) FullPathname(name string) (string, error) {
	return "/" + strings.TrimLeft(name, "/"), nil
}

// file is the main database or the WAL, in its region.
type file struct {
	d    *Device
	r    region
	ro   bool
	lock vfs.LockLevel
}

func (f *file) Close() error {
	f.Unlock(vfs.LOCK_NONE)
	f.d.mu.Lock()
	f.d.opened[f.r] = false
	f.d.mu.Unlock()
	if f.ro {
		return nil
	}
	return f.d.sync()
}

func (f *file) ReadAt(p []byte, off int64) (int, error) {
	base, _, length := f.d.bounds(f.r)
	if off < 0 {
		return 0, sqlite3.IOERR_READ
	}
	if uint64(off) >= length {
		return 0, io.EOF
	}
	n := min(uint64(len(p)), length-uint64(off))
	if err := f.d.st.readAt(p[:n], base+uint64(off)); err != nil {
		return 0, err
	}
	if int(n) < len(p) {
		return int(n), io.EOF
	}
	return int(n), nil
}

func (f *file) WriteAt(p []byte, off int64) (int, error) {
	if f.ro {
		return 0, sqlite3.READONLY
	}
	base, capacity, length := f.d.bounds(f.r)
	end := uint64(off) + uint64(len(p))
	if off < 0 || end > capacity {
		return 0, sqlite3.FULL // the region is full: SQLite fails the transaction
	}
	if err := f.d.st.writeAt(p, base+uint64(off)); err != nil {
		return 0, err
	}
	if end > length {
		f.d.setLength(f.r, end)
	}
	return len(p), nil
}

func (f *file) Truncate(size int64) error {
	if f.ro {
		return sqlite3.READONLY
	}
	base, capacity, length := f.d.bounds(f.r)
	if size < 0 || uint64(size) > capacity {
		return sqlite3.FULL
	}
	f.d.setLength(f.r, uint64(size))
	if uint64(size) < length { // tell the SSD the freed tail is free (TRIM)
		return f.d.st.discard(base+uint64(size), base+length)
	}
	return nil
}

func (f *file) Sync(vfs.SyncFlag) error {
	if f.ro {
		return nil
	}
	return f.d.sync()
}

func (f *file) Size() (int64, error) {
	_, _, n := f.d.bounds(f.r)
	return int64(n), nil
}

// SectorSize is the device block: SQLite pads a WAL commit to it, so the
// next transaction's frames never share a block with committed ones.
func (f *file) SectorSize() int { return f.d.st.bs }

// DeviceCharacteristics: no POWERSAFE_OVERWRITE, because a partial block
// is written back whole; with it unset SQLite pads WAL commits to whole
// sectors.
func (f *file) DeviceCharacteristics() vfs.DeviceCharacteristic { return 0 }

func (f *file) LockState() vfs.LockLevel { return f.lock }

// Locks live in the process: EXCLUSIVE locking mode and one connection per
// device, so they only order SQLite's own steps.
func (f *file) Lock(l vfs.LockLevel) error {
	if f.lock >= l {
		return nil
	}
	if f.ro && l >= vfs.LOCK_RESERVED {
		return sqlite3.IOERR_LOCK
	}
	f.d.mu.Lock()
	defer f.d.mu.Unlock()
	if err := f.d.lock.lock(f.lock, l); err != nil {
		return err
	}
	f.lock = l
	return nil
}

func (f *file) Unlock(l vfs.LockLevel) error {
	if f.lock <= l {
		return nil
	}
	f.d.mu.Lock()
	defer f.d.mu.Unlock()
	f.d.lock.unlock(f.lock, l)
	f.lock = l
	return nil
}

func (f *file) CheckReservedLock() (bool, error) {
	f.d.mu.Lock()
	defer f.d.mu.Unlock()
	return f.d.lock.reserved || f.d.lock.pending || f.d.lock.excl, nil
}

// lockState is SQLite's lock ladder for the database (os_unix's rules).
type lockState struct {
	shared                  int
	reserved, pending, excl bool
}

func (s *lockState) lock(from, to vfs.LockLevel) error {
	switch to {
	case vfs.LOCK_SHARED:
		if s.pending || s.excl {
			return sqlite3.BUSY
		}
		s.shared++
	case vfs.LOCK_RESERVED:
		if s.reserved {
			return sqlite3.BUSY
		}
		s.reserved = true
	case vfs.LOCK_EXCLUSIVE:
		if from < vfs.LOCK_RESERVED && (s.reserved || s.pending) {
			return sqlite3.BUSY
		}
		s.pending = true
		if s.shared > 1 {
			return sqlite3.BUSY
		}
		s.excl = true
	default:
		return sqlite3.IOERR_LOCK
	}
	return nil
}

func (s *lockState) unlock(from, to vfs.LockLevel) {
	if from >= vfs.LOCK_RESERVED {
		s.reserved = false
	}
	if from >= vfs.LOCK_PENDING {
		s.pending = false
	}
	if from >= vfs.LOCK_EXCLUSIVE {
		s.excl = false
	}
	if to < vfs.LOCK_SHARED && from >= vfs.LOCK_SHARED {
		s.shared--
	}
}

// memFile is a temporary file or rollback journal, in memory.
type memFile struct {
	mu   sync.Mutex
	b    []byte
	lock vfs.LockLevel
}

func (m *memFile) Close() error { return nil }

func (m *memFile) ReadAt(p []byte, off int64) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if off >= int64(len(m.b)) {
		return 0, io.EOF
	}
	n := copy(p, m.b[off:])
	if n < len(p) {
		return n, io.EOF
	}
	return n, nil
}

func (m *memFile) WriteAt(p []byte, off int64) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if end := off + int64(len(p)); end > int64(len(m.b)) {
		m.b = append(m.b, make([]byte, end-int64(len(m.b)))...)
	}
	return copy(m.b[off:], p), nil
}

func (m *memFile) Truncate(size int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if size < int64(len(m.b)) {
		m.b = m.b[:size]
	} else {
		m.b = append(m.b, make([]byte, size-int64(len(m.b)))...)
	}
	return nil
}

func (m *memFile) Sync(vfs.SyncFlag) error { return nil }
func (m *memFile) Size() (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return int64(len(m.b)), nil
}
func (m *memFile) Lock(l vfs.LockLevel) error                      { m.lock = max(m.lock, l); return nil }
func (m *memFile) Unlock(l vfs.LockLevel) error                    { m.lock = min(m.lock, l); return nil }
func (m *memFile) CheckReservedLock() (bool, error)                { return false, nil }
func (m *memFile) SectorSize() int                                 { return 512 }
func (m *memFile) DeviceCharacteristics() vfs.DeviceCharacteristic { return 0 }

// readOnly lets a device without WriteBlocks be read through a store.
type readOnly struct{ block.Device }

func (readOnly) WriteBlocks(context.Context, uint64, []byte) error { return block.ErrReadOnly }
