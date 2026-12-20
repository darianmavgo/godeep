package anylinuxfs

import (
	"container/list"
	"errors"
	"io"
	"math"
	"os"
	"sync"
)

const (
	// DefaultAlign is the sector alignment used for raw macOS block devices (/dev/rdisk*).
	DefaultAlign = 4096

	defaultCacheBlocks = 256 // 256 * 4 KiB = 1 MiB
	maxBatchBlocks     = 64  // 64 * 4 KiB = 256 KiB
)

type cacheEntry struct {
	block int64
	data  []byte // up to align bytes; shorter than align implies EOF was reached inside this block
}

// alignedReaderAt wraps an io.ReaderAt so every underlying ReadAt uses
// align-byte aligned offsets and lengths. On macOS, /dev/rdisk* requires
// 4096-byte aligned reads; caching individual aligned blocks also speeds up
// filesystem metadata traversals. It is safe for concurrent use.
type alignedReaderAt struct {
	r          io.ReaderAt
	align      int64
	maxEntries int

	mu    sync.Mutex
	lru   *list.List
	index map[int64]*list.Element
}

func newAlignedReaderAt(r io.ReaderAt, align int) *alignedReaderAt {
	if align <= 0 || align&(align-1) != 0 {
		align = DefaultAlign
	}
	return &alignedReaderAt{
		r:          r,
		align:      int64(align),
		maxEntries: defaultCacheBlocks,
		lru:        list.New(),
		index:      make(map[int64]*list.Element, defaultCacheBlocks),
	}
}

func (a *alignedReaderAt) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 {
		return 0, errors.New("anylinuxfs: negative read offset")
	}
	if len(p) == 0 {
		return 0, nil
	}

	// Fast path for large multi-block reads: issue aligned batch reads instead of
	// one 4 KiB syscall per block.
	if int64(len(p)) > a.align {
		return a.readBatch(p, off)
	}

	copied := 0
	for copied < len(p) {
		cur := off + int64(copied)
		if cur < 0 {
			return copied, errors.New("anylinuxfs: read offset overflow")
		}
		blk := cur / a.align
		inBlk := int(cur % a.align)

		data, err := a.getBlock(blk)
		if err != nil {
			if len(data) == 0 {
				return copied, err
			}
			if inBlk >= len(data) {
				return copied, err
			}
			n := copy(p[copied:], data[inBlk:])
			copied += n
			if copied < len(p) {
				return copied, err
			}
			return copied, nil
		}
		if inBlk >= len(data) {
			return copied, io.EOF
		}
		n := copy(p[copied:], data[inBlk:])
		copied += n
		if int64(len(data)) < a.align && copied < len(p) {
			return copied, io.EOF
		}
	}
	return copied, nil
}

func (a *alignedReaderAt) readBatch(p []byte, off int64) (int, error) {
	align := a.align
	maxSpan := maxBatchBlocks * align
	copied := 0

	for copied < len(p) {
		cur := off + int64(copied)
		if cur < 0 {
			return copied, errors.New("anylinuxfs: read offset overflow")
		}
		rem := int64(len(p) - copied)
		alignedStart := (cur / align) * align
		inFirst := int(cur - alignedStart)
		need := int64(inFirst) + rem
		span := ((need + align - 1) / align) * align
		if span > maxSpan {
			span = maxSpan
		}

		// Read directly into p when offset and span align with p.
		if inFirst == 0 && span <= rem {
			n, err := a.r.ReadAt(p[copied:copied+int(span)], alignedStart)
			if n > int(span) {
				n = int(span)
			}
			copied += n
			if err != nil {
				if copied >= len(p) && errors.Is(err, io.EOF) {
					return copied, nil
				}
				return copied, err
			}
			if n < int(span) {
				return copied, io.EOF
			}
			continue
		}

		buf := make([]byte, span)
		n, err := a.r.ReadAt(buf, alignedStart)
		if n > len(buf) {
			n = len(buf)
		}
		if n > inFirst {
			take := copy(p[copied:], buf[inFirst:n])
			copied += take
		}
		if err != nil {
			if copied >= len(p) && errors.Is(err, io.EOF) {
				return copied, nil
			}
			return copied, err
		}
		if n < len(buf) && copied < len(p) {
			return copied, io.EOF
		}
	}
	return copied, nil
}

func (a *alignedReaderAt) getBlock(blk int64) ([]byte, error) {
	a.mu.Lock()
	if elem, ok := a.index[blk]; ok {
		a.lru.MoveToFront(elem)
		data := elem.Value.(*cacheEntry).data
		a.mu.Unlock()
		return data, nil
	}
	a.mu.Unlock()

	buf := make([]byte, a.align)
	n, err := a.r.ReadAt(buf, blk*a.align)
	if err != nil && !errors.Is(err, io.EOF) {
		return buf[:n], err
	}
	data := buf[:n]
	if n == 0 {
		return nil, io.EOF
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	if elem, ok := a.index[blk]; ok {
		return elem.Value.(*cacheEntry).data, nil
	}
	entry := &cacheEntry{block: blk, data: data}
	a.index[blk] = a.lru.PushFront(entry)
	for a.lru.Len() > a.maxEntries {
		old := a.lru.Remove(a.lru.Back()).(*cacheEntry)
		delete(a.index, old.block)
	}
	return data, nil
}

// offsetReaderAt exposes a sub-slice of r starting at byte offset base.
type offsetReaderAt struct {
	r    io.ReaderAt
	base int64
}

func newOffsetReaderAt(r io.ReaderAt, base int64) (io.ReaderAt, error) {
	if base < 0 {
		return nil, errors.New("anylinuxfs: negative partition offset")
	}
	if base == 0 {
		return r, nil
	}
	return &offsetReaderAt{r: r, base: base}, nil
}

func (o *offsetReaderAt) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 {
		return 0, errors.New("anylinuxfs: negative read offset")
	}
	if off > math.MaxInt64-o.base {
		return 0, errors.New("anylinuxfs: read offset overflow")
	}
	return o.r.ReadAt(p, o.base+off)
}

// openDevice opens path read-only and wraps it with a 4096-byte aligned reader
// so both regular image files and macOS /dev/rdisk* raw devices work reliably.
func openDevice(path string) (io.ReaderAt, *os.File, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	return newAlignedReaderAt(f, DefaultAlign), f, nil
}
