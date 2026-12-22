// Package vfs is the file namespace a Proc is given: named volumes, each an
// io/fs.FS, addressed with macOS-style root and volume paths ("/ram/notes.txt",
// "/Volumes/GODEEPDATA/godeep/godeep.db", "/proc", "/sys").
//
// A namespace is a value passed to whoever may use it (sh.Env, sshd), not a
// global. Its volumes are those mounted into it (the RAM filesystem "ram")
// plus the volumes devices publish by name (a host share, "host"), plus
// every block volume the device manager has, a whole disk ("nvme0") or
// a partition ("nvme0p2"), whose filesystem (FAT, ext2/3/4, read-only) is
// recognized when it's opened.
package vfs

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"godeep/fs/apfs"
	"godeep/fs/btrfs"
	"godeep/fs/ext4"
	"godeep/fs/fat"
	"godeep/fs/sqlfs"
	"godeep/kernel/block"
	"godeep/kernel/dev"
)

// Volume is a filesystem in the namespace.
type Volume interface {
	fs.FS
	Type() string
	Label() string
}

// Writable is a volume that can be changed (fs/memfs).
type Writable interface {
	Volume
	WriteFile(name string, data []byte) error
	Create(name string) (io.WriteCloser, error)
	WriteAt(name string, p []byte, off int64) (int, error)
	ReadAt(name string, p []byte, off int64) (int, error) // the live contents
	Truncate(name string, size int64) error
	Mkdir(name string) error
	Remove(name string) error
	Rename(from, to string) error
}

// Named is a volume a device publishes under its own name: a host share
// (drivers/virtio/p9, named by its tag, e.g. "host").
type Named interface {
	Volume
	VolumeName() string
}

// IsWritable reports whether v accepts writes now: it implements Writable,
// and (if it says) is open for writing: a FAT on a read-only disk has the
// methods but refuses.
func IsWritable(v Volume) bool {
	if _, ok := v.(Writable); !ok {
		return false
	}
	if w, ok := v.(interface{ Writable() bool }); ok {
		return w.Writable()
	}
	return true
}

// ErrReadOnly is returned for writes to a read-only volume.
var ErrReadOnly = errors.New("read-only filesystem")

// NS is a namespace.
type NS struct {
	ctx context.Context // the namespace's lifetime: opened volumes read with it
	dev *dev.Manager    // nil: no block volumes

	mu      sync.Mutex
	mounts  map[string]Volume
	open    map[string]openVol // block volumes already opened (keyed by raw name, e.g. "nvme0p2")
	aliases map[string]string  // friendly volume name -> raw block name ("Macintosh HD" -> "nvme0p2")

	// A view (View) narrows base: it sees only allow (nil: every volume),
	// read-only if ro, and can't mount or unmount.
	base  *NS
	allow map[string]bool
	ro    bool

	clock atomic.Pointer[func() time.Time] // SetClock; nil: time.Now
}

// clocked is a volume that dates what it writes (fs/fat).
type clocked interface{ SetClock(func() time.Time) }

// SetClock makes the namespace's volumes date files with now (the
// kernel's wall clock: the SMC's RTC, then NTP), including volumes
// opened before the clock was known.
func (n *NS) SetClock(now func() time.Time) {
	for n.base != nil {
		n = n.base
	}
	n.clock.Store(&now)
}

// now is the namespace's clock, read at each call.
func (n *NS) now() time.Time {
	for n.base != nil {
		n = n.base
	}
	if c := n.clock.Load(); c != nil {
		return (*c)()
	}
	return time.Now()
}

// date gives v the namespace's clock if it dates files.
func (n *NS) date(v Volume) {
	if c, ok := v.(clocked); ok {
		c.SetClock(n.now)
	}
}

// ErrPermission is returned by a view for what it withholds.
var ErrPermission = errors.New("not permitted in this namespace")

// View returns a narrowed namespace over n: only the volumes named in allow
// (nil or empty: all of them), every one read-only if readOnly. A view
// can't mount or unmount, and viewing a view only narrows it further: it is
// what a less trusted Proc is handed instead of the whole namespace.
func (n *NS) View(allow []string, readOnly bool) *NS {
	v := &NS{base: n, ro: readOnly}
	if len(allow) > 0 {
		v.allow = map[string]bool{}
		for _, a := range allow {
			v.allow[a] = true
		}
	}
	return v
}

// visible reports whether a view (and every view under it) shows name.
func (n *NS) visible(name string) bool {
	for v := n; v.base != nil; v = v.base {
		if v.allow != nil && !v.allow[name] {
			return false
		}
	}
	return true
}

func (n *NS) readOnly() bool {
	for v := n; v.base != nil; v = v.base {
		if v.ro {
			return true
		}
	}
	return false
}

func (n *NS) root() *NS {
	for n.base != nil {
		n = n.base
	}
	return n
}

// CanMount reports whether Mount and Unmount work here (not on a view).
func (n *NS) CanMount() bool { return n.base == nil }

// openVol is a block volume's filesystem, kept so every user shares one
// (two writers through separate FAT objects would corrupt it), with the
// disk it came from (a restarted driver means a new one).
type openVol struct {
	disk block.Device
	v    Volume
}

// New returns a namespace with the device manager's block volumes. ctx is
// its lifetime (the kernel's): volumes opened through it stay open, shared
// by every user, and do their I/O with it, not with the ctx of whichever
// command happened to open them first.
func New(ctx context.Context, mgr *dev.Manager) *NS {
	return &NS{ctx: ctx, dev: mgr, mounts: map[string]Volume{}, open: map[string]openVol{}, aliases: map[string]string{}}
}

// Context returns the namespace's lifetime context. Mounted volumes (such
// as TCP 9P shares) use it for background/later I/O so they outlive the
// command that mounted them.
func (n *NS) Context() context.Context { return n.root().ctx }

// Mount adds (or replaces) a volume under name. If an existing mounted
// volume is replaced and implements io.Closer, it is closed.
func (n *NS) Mount(name string, v Volume) {
	if !n.CanMount() {
		return // a view can't change the namespace (check CanMount)
	}
	n.date(v)
	n.mu.Lock()
	prev := n.mounts[name]
	n.mounts[name] = v
	n.mu.Unlock()
	if prev != nil && prev != v {
		if cl, ok := prev.(io.Closer); ok {
			cl.Close()
		}
	}
}

// Unmount removes a mounted volume and closes it if it implements io.Closer.
func (n *NS) Unmount(name string) error {
	if !n.CanMount() {
		return fmt.Errorf("umount %s: %w", name, ErrPermission)
	}
	n.mu.Lock()
	v, ok := n.mounts[name]
	if ok {
		delete(n.mounts, name)
	}
	n.mu.Unlock()
	if !ok {
		return fmt.Errorf("%s: not a mounted volume", name)
	}
	if cl, ok := v.(io.Closer); ok {
		return cl.Close()
	}
	return nil
}

// Open returns the named volume.
func (n *NS) Open(ctx context.Context, name string) (Volume, error) {
	if n.base != nil {
		if !n.visible(name) {
			return nil, fmt.Errorf("%s: no such volume", name)
		}
		v, err := n.root().Open(ctx, name)
		if err != nil || !n.readOnly() {
			return v, err
		}
		return ReadOnly(v), nil
	}
	n.mu.Lock()
	v, ok := n.mounts[name]
	n.mu.Unlock()
	if ok {
		return v, nil
	}
	if n.dev == nil {
		return nil, fmt.Errorf("%s: no such volume", name)
	}
	if v := named(n.dev)[name]; v != nil {
		return v, nil
	}
	rawName := name
	disk := diskOf(n.dev, rawName)
	if disk == nil {
		n.mu.Lock()
		mapped, ok := n.aliases[name]
		n.mu.Unlock()
		if !ok {
			n.blockEntries(ctx)
			n.mu.Lock()
			mapped, ok = n.aliases[name]
			n.mu.Unlock()
		}
		if ok {
			rawName = mapped
			disk = diskOf(n.dev, rawName)
		}
	}
	n.mu.Lock()
	if o, ok := n.open[rawName]; ok && same(o.disk, disk) {
		n.mu.Unlock()
		return o.v, nil
	}
	n.mu.Unlock()
	d, err := BlockVolume(ctx, n.dev, rawName)
	if err != nil {
		return nil, err
	}
	f, err := OpenFS(n.ctx, d)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	n.date(f)
	n.mu.Lock()
	defer n.mu.Unlock()
	if o, ok := n.open[rawName]; ok && same(o.disk, disk) {
		return o.v, nil // opened concurrently: share that one
	}
	n.open[rawName] = openVol{disk: disk, v: f}
	return f, nil
}

// Forget drops name's cached block volume, closing it if it can be
// closed, so the next Open reads the disk afresh (after mkfs.sqlfs
// reformatted it). A no-op for a name that isn't open.
func (n *NS) Forget(name string) error {
	r := n.root()
	r.mu.Lock()
	key := name
	if mapped, ok := r.aliases[name]; ok {
		key = mapped
	}
	o, ok := r.open[key]
	delete(r.open, key)
	if key != name {
		delete(r.open, name)
	}
	r.mu.Unlock()
	if !ok {
		return nil
	}
	if cl, ok := o.v.(io.Closer); ok {
		return cl.Close()
	}
	return nil
}

// same reports whether two disk services are the same one (services that
// aren't comparable values never match: such a volume isn't cached).
func same(a, b block.Device) bool {
	if a == nil || b == nil || !reflect.TypeOf(a).Comparable() || !reflect.TypeOf(b).Comparable() {
		return false
	}
	return a == b
}

// diskOf is the disk service a volume name lives on ("nvme0p2" → nvme0).
func diskOf(mgr *dev.Manager, name string) block.Device {
	all := Disks(mgr)
	if d, ok := all[name]; ok {
		return d
	}
	if i := strings.LastIndexByte(name, 'p'); i > 0 {
		return all[name[:i]]
	}
	return nil
}

// blockEntry pairs a collision-free human-readable volume name with its raw
// block device name ("nvme0" or "nvme0p2").
type blockEntry struct {
	friendly string
	raw      string
}

// blockEntries discovers readable whole disks and partitions on n.dev, assigns
// collision-free friendly names via FriendlyName, and updates n.aliases.
func (n *NS) blockEntries(ctx context.Context) []blockEntry {
	if n.dev == nil {
		return nil
	}
	used := map[string]bool{}
	var mountedVols []Volume
	n.mu.Lock()
	for name, v := range n.mounts {
		used[name] = true
		if v != nil && reflect.TypeOf(v).Comparable() {
			mountedVols = append(mountedVols, v)
		}
	}
	openSnap := make(map[string]openVol, len(n.open))
	for k, o := range n.open {
		openSnap[k] = o
	}
	n.mu.Unlock()

	for name := range named(n.dev) {
		used[name] = true
	}

	isMountedVol := func(v Volume) bool {
		if v == nil || !reflect.TypeOf(v).Comparable() {
			return false
		}
		for _, mv := range mountedVols {
			if mv == v {
				return true
			}
		}
		return false
	}

	identifyOrCached := func(raw string, parentDisk, dev block.Device) (fsType, label string, alreadyMounted, ok bool) {
		if o, found := openSnap[raw]; found && same(o.disk, parentDisk) {
			if isMountedVol(o.v) {
				return o.v.Type(), o.v.Label(), true, true
			}
			return o.v.Type(), o.v.Label(), false, true
		}
		t, l, err := Identify(ctx, dev)
		if err != nil {
			return "", "", false, false
		}
		return t, l, false, true
	}

	disks := Disks(n.dev)
	names := make([]string, 0, len(disks))
	for name := range disks {
		names = append(names, name)
	}
	sort.Strings(names)

	var entries []blockEntry
	aliases := map[string]string{}
	for _, name := range names {
		d := disks[name]
		if !used[name] {
			if t, l, mounted, ok := identifyOrCached(name, d, d); ok && !mounted {
				friendly := UniqueFriendlyName(FriendlyName(nil, t, l), name, used)
				used[friendly] = true
				aliases[friendly] = name
				entries = append(entries, blockEntry{friendly: friendly, raw: name})
			}
		}
		parts, _, _ := block.Partitions(ctx, d)
		for _, p := range parts {
			pn := fmt.Sprintf("%sp%d", name, p.Index)
			t, l, mounted, ok := identifyOrCached(pn, d, p)
			if !ok || mounted {
				continue
			}
			friendly := UniqueFriendlyName(FriendlyName(p, t, l), pn, used)
			used[friendly] = true
			aliases[friendly] = pn
			entries = append(entries, blockEntry{friendly: friendly, raw: pn})
		}
	}

	n.mu.Lock()
	n.aliases = aliases
	n.mu.Unlock()
	return entries
}

// Names lists the volumes that hold a filesystem: mounts, named shares, then
// disks and partitions with friendly names godeep can read.
func (n *NS) Names(ctx context.Context) []string {
	if n.base != nil {
		var out []string
		for _, name := range n.root().Names(ctx) {
			if n.visible(name) {
				out = append(out, name)
			}
		}
		return out
	}
	seen := map[string]bool{}
	n.mu.Lock()
	var out []string
	for name := range n.mounts {
		seen[name] = true
		out = append(out, name)
	}
	n.mu.Unlock()
	sort.Strings(out)
	if n.dev == nil {
		return out
	}
	var shares []string
	for name := range named(n.dev) {
		if !seen[name] {
			seen[name] = true
			shares = append(shares, name)
		}
	}
	sort.Strings(shares)
	out = append(out, shares...)
	for _, e := range n.blockEntries(ctx) {
		if !seen[e.friendly] {
			seen[e.friendly] = true
			out = append(out, e.friendly)
		}
	}
	return out
}

// IsRootVolume reports whether name is a root-level system/user directory
// mounted directly at /<name> (like macOS /Applications, /Documents, /Users)
// rather than an external/disk drive mounted under /Volumes/<name>.
func IsRootVolume(name string) bool {
	switch name {
	case "ram", "proc", "sys", "tmp", "etc",
		"Applications", "Desktop", "Documents", "Downloads", "Library", "Users":
		return true
	}
	return false
}

// MountPoint returns the canonical macOS-style mount path for vol:
// "/<vol>" for root-level system/user directories (ram, proc, sys, Documents)
// and "/Volumes/<vol>" for mounted drives/partitions/shares (GODEEPDATA, host, nvme0p2).
func MountPoint(vol string) string {
	vol = strings.Trim(vol, "/")
	if vol == "" {
		return "/"
	}
	if IsRootVolume(vol) {
		return "/" + vol
	}
	return "/Volumes/" + vol
}

// FormatPath formats vol and rel as a canonical macOS-style path
// (e.g. "/Volumes/GODEEPDATA/godeep/godeep.db" or "/ram/notes.txt").
func FormatPath(vol, rel string) string {
	mp := MountPoint(vol)
	c := Clean(rel)
	if c == "." {
		return mp
	}
	if mp == "/" {
		return "/" + c
	}
	return mp + "/" + c
}

// Split parses a macOS-style VFS path ("/Volumes/GODEEPDATA/godeep/log.txt" or
// "/ram/notes.txt") into its volume name and io/fs path ("godeep/log.txt"; "."
// for the volume root). Legacy "VOLUME:PATH" strings are still accepted as a
// compatibility fallback.
func Split(arg string) (vol, path string, err error) {
	if strings.HasPrefix(arg, "/") {
		trimmed := strings.TrimPrefix(arg, "/")
		if trimmed == "" || trimmed == "Volumes" || trimmed == "Volumes/" {
			return "", "", fmt.Errorf("%q: is a directory, not a volume path (e.g. /Volumes/GODEEPDATA/godeep/log.txt or /ram/notes.txt)", arg)
		}
		if strings.HasPrefix(trimmed, "Volumes/") {
			trimmed = strings.TrimPrefix(trimmed, "Volumes/")
		}
		vol, rest, _ := strings.Cut(trimmed, "/")
		if vol == "" {
			return "", "", fmt.Errorf("%q: expected path starting with /, e.g. /Volumes/GODEEPDATA/godeep/log.txt or /ram/notes.txt", arg)
		}
		return vol, Clean(rest), nil
	}
	if v, p, ok := strings.Cut(arg, ":"); ok && v != "" {
		return v, Clean(p), nil
	}
	return "", "", fmt.Errorf("%q: expected path starting with /, e.g. /Volumes/GODEEPDATA/godeep/log.txt or /ram/notes.txt", arg)
}

// Clean turns a slash path ("/a/b/", "") into an io/fs path ("a/b", ".").
func Clean(p string) string {
	p = strings.Trim(p, "/")
	if p == "" {
		return "."
	}
	return p
}

// Resolve opens a macOS-style path ("/Volumes/GODEEPDATA/..." or "/ram/...")'s volume.
func (n *NS) Resolve(ctx context.Context, arg string) (Volume, string, error) {
	vol, path, err := Split(arg)
	if err != nil {
		return nil, "", err
	}
	v, err := n.Open(ctx, vol)
	if err != nil {
		return nil, "", err
	}
	return v, path, nil
}

// named returns the volumes devices publish, by name.
func named(mgr *dev.Manager) map[string]Volume {
	out := map[string]Volume{}
	for _, s := range mgr.List() {
		if v, ok := s.Service.(Named); ok && s.State == dev.Ready {
			out[v.VolumeName()] = v
		}
	}
	return out
}

// Disks returns the device manager's ready block devices, by name.
func Disks(mgr *dev.Manager) map[string]block.Device {
	out := map[string]block.Device{}
	for _, s := range mgr.List() {
		if d, ok := s.Service.(block.Device); ok && s.State == dev.Ready {
			out[s.Name] = d
		}
	}
	return out
}

// FriendlyName returns a clean human-readable name for a partition using its
// filesystem label, GPT partition name, partition type, or filesystem type.
func FriendlyName(p *block.Partition, fsType, label string) string {
	clean := func(s string) string {
		s = strings.TrimSpace(strings.TrimRight(s, "\x00"))
		s = strings.ReplaceAll(s, "/", "-")
		s = strings.ReplaceAll(s, ":", "-")
		if s == "." || s == ".." {
			return ""
		}
		return s
	}
	if l := clean(label); l != "" && !strings.EqualFold(l, "NO NAME") {
		return l
	}
	if p != nil {
		if n := clean(p.Name); n != "" {
			if strings.EqualFold(n, "Apple_APFS") {
				return "Apple APFS"
			}
			return n
		}
		if t := clean(p.Type); t != "" {
			if t == "APFS" {
				return "Apple APFS"
			}
			return t
		}
	}
	if f := clean(fsType); f != "" {
		if strings.EqualFold(f, "apfs") {
			return "Apple APFS"
		}
		return f
	}
	return ""
}

// UniqueFriendlyName returns a collision-free volume name derived from base
// (falling back to raw if base is empty or conflicts with root/reserved names).
func UniqueFriendlyName(base, raw string, used map[string]bool) string {
	if base == "" || base == "Volumes" || IsRootVolume(base) {
		base = raw
	}
	if !used[base] {
		return base
	}
	for i := 2; ; i++ {
		cand := fmt.Sprintf("%s %d", base, i)
		if !used[cand] {
			return cand
		}
	}
}

// BlockVolume finds "nvme0" (a whole disk) or "nvme0p2" (its 2nd partition).
func BlockVolume(ctx context.Context, mgr *dev.Manager, name string) (block.Device, error) {
	all := Disks(mgr)
	if d, ok := all[name]; ok {
		return d, nil
	}
	if i := strings.LastIndexByte(name, 'p'); i > 0 {
		if d, ok := all[name[:i]]; ok {
			n, err := strconv.Atoi(name[i+1:])
			if err != nil {
				return nil, fmt.Errorf("%s: bad partition number", name)
			}
			parts, _, err := block.Partitions(ctx, d)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", name[:i], err)
			}
			for _, p := range parts {
				if p.Index == n {
					return p, nil
				}
			}
			return nil, fmt.Errorf("%s: no partition %d", name[:i], n)
		}
	}
	return nil, fmt.Errorf("%s: no such volume (see lsblk)", name)
}

// OpenFS recognizes the filesystem on a block volume. On a writable device
// FAT (fs/fat) and ext4 with extents (fs/ext4: Writable says whether its
// features allow writing) open for writing; ext2/3 and read-only devices
// are read-only.
// Identify names the filesystem on d and its label without keeping it
// open. sqlfs is identified from its superblock alone: mounting it opens a
// database, and a device must have only one mount (the namespace's).
func Identify(ctx context.Context, d block.Device) (fsType, label string, err error) {
	r := block.NewReader(ctx, d)
	if label, ok := sqlfs.Identify(r); ok {
		return "sqlfs", label, nil
	}
	if label, ok := apfs.Identify(r); ok {
		return "apfs", label, nil
	}
	if label, ok := btrfs.Identify(r); ok {
		return "btrfs", label, nil
	}
	v, err := OpenFS(ctx, d)
	if err != nil {
		return "", "", err
	}
	return v.Type(), v.Label(), nil
}

func OpenFS(ctx context.Context, d block.Device) (Volume, error) {
	r := block.NewReader(ctx, d)
	switch {
	case sqlfs.Probe(r):
		// read-only if d can't be written (fenced, or a read-only medium)
		f, err := sqlfs.Mount(ctx, d)
		if err != nil {
			return nil, err
		}
		return f, nil
	case apfs.Probe(r):
		f, err := apfs.Open(r)
		if err != nil {
			return nil, err
		}
		return f, nil
	case btrfs.Probe(r):
		f, err := btrfs.Open(r)
		if err != nil {
			return nil, err
		}
		return f, nil
	case ext4.Probe(r):
		var f *ext4.FS
		var err error
		if block.Writable(d) {
			f, err = ext4.NewWritable(r, r)
		} else {
			f, err = ext4.New(r)
		}
		if err != nil {
			return nil, err // not a typed nil in a non-nil Volume
		}
		return f, nil
	case fat.Probe(r):
		var f *fat.FS
		var err error
		if block.Writable(d) {
			f, err = fat.NewWritable(r, r)
		} else {
			f, err = fat.New(r)
		}
		if err != nil {
			return nil, err
		}
		return f, nil
	}
	return nil, errors.New("no filesystem godeep can read (sqlfs, ext2/3/4, FAT, APFS)")
}

// ReadOnly returns v without its write methods (it no longer implements
// Writable, so every write path refuses it).
func ReadOnly(v Volume) Volume {
	if _, ok := v.(Writable); !ok {
		return v
	}
	return roVolume{v}
}

type roVolume struct{ v Volume }

func (r roVolume) Open(name string) (fs.File, error)          { return r.v.Open(name) }
func (r roVolume) ReadDir(name string) ([]fs.DirEntry, error) { return fs.ReadDir(r.v, name) }
func (r roVolume) Stat(name string) (fs.FileInfo, error)      { return fs.Stat(r.v, name) }
func (r roVolume) ReadFile(name string) ([]byte, error)       { return fs.ReadFile(r.v, name) }
func (r roVolume) Type() string                               { return r.v.Type() + ",ro" }
func (r roVolume) Label() string                              { return r.v.Label() }
