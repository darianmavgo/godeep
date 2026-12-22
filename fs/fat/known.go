package fat

// ReadAt and WriteAt name their file each time, and SQLite calls them for
// every page. Finding the file again means reading its directories, and
// finding a page means walking its cluster chain from the start: 6,300
// steps for a database of 52 MB, some 25 times to read one setting (150 ms
// on the Mac, 2026-12-17). So the files used last are remembered, with
// their chains.
//
// The rules that keep this true:
//   - Every node in known is a regular file whose chain is loaded, so
//     readers, who share f.mu, only read it.
//   - Whoever changes a file holds f.mu alone and changes the known node
//     itself (WriteAt), or forgets it (everything else, and any error).
//   - A file is in known once: names that differ only in case share a node,
//     told by the place of its directory entry.

const maxKnown = 8

// find is lookup for a regular file that is used again and again. Called
// with f.mu held, shared or not. A directory is returned but not kept.
func (f *FS) find(name string) (*node, error) {
	f.knownMu.Lock()
	n := f.known[name]
	f.knownMu.Unlock()
	if n != nil {
		return n, nil
	}
	_, n, err := f.lookup(name)
	if err != nil || n.isDir() {
		return n, err
	}
	if _, err := n.clusters(); err != nil {
		return nil, err
	}
	f.knownMu.Lock()
	defer f.knownMu.Unlock()
	for _, k := range f.known {
		if k.entOff == n.entOff {
			n = k
			break
		}
	}
	if f.known == nil || len(f.known) >= maxKnown {
		f.known = map[string]*node{}
	}
	f.known[name] = n
	return n, nil
}

// forget drops n, whose entry or chain changes. Called with f.mu held
// alone.
func (f *FS) forget(n *node) {
	f.knownMu.Lock()
	defer f.knownMu.Unlock()
	for name, k := range f.known {
		if k.entOff == n.entOff {
			delete(f.known, name)
		}
	}
}

// forgetAll is for what moves entries about.
func (f *FS) forgetAll() {
	f.knownMu.Lock()
	f.known = nil
	f.knownMu.Unlock()
}
