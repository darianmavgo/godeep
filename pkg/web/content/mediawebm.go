package content

import (
	"errors"
	"io"
	"time"

	"github.com/darianmavgo/puremedia/mp4"
	"github.com/darianmavgo/puremedia/webm"
)

// appendWebM takes the next bytes of a WebM stream, cut anywhere: a header
// with the tracks, then clusters.
func (b *mediaBuffer) appendWebM(data []byte) error {
	if b.skip > 0 {
		n := min(b.skip, int64(len(data)))
		data, b.skip = data[n:], b.skip-n
	}
	if len(b.pending)+len(data) > 2*maxVideoBuffer {
		return errors.New("QuotaExceededError: the segment is too large")
	}
	// A new slice: the samples from the last one are parts of it.
	all := append(append(make([]byte, 0, len(b.pending)+len(data)), b.pending...), data...)
	d := b.webm
	d.Feed(all)
	got := map[*mp4.Track][]mediaSample{}
	var order []*mp4.Track
	var failed error
	at := int64(0)
	for at < int64(len(all)) {
		had := len(d.Tracks()) > 0
		next, blocks, err := d.Step(at)
		if errors.Is(err, webm.ErrShort) || err == io.EOF {
			break
		}
		if err != nil {
			failed = err
			break
		}
		at = next
		if !had && len(d.Tracks()) > 0 {
			if failed = errors.Join(b.pl.refused(d.Tracks()), b.fits(d.Tracks())); failed != nil {
				break
			}
			b.start(d.Tracks(), d.Duration())
			b.pl.mu.Lock()
			b.pl.meetKeys(d.Tracks())
			b.pl.mu.Unlock()
		}
		for _, s := range blocks {
			to := b.of(s.Track)
			if to == nil {
				continue
			}
			if len(order) == 0 {
				b.place(s.Decode)
			}
			decode := s.Decode + b.offset
			if decode < 0 {
				continue
			}
			if got[s.Track] == nil {
				order = append(order, s.Track)
			}
			got[s.Track] = append(got[s.Track], mediaSample{track: s.Track, decode: decode, show: decode, end: s.End + b.offset, key: s.Key, crypt: s.Crypt,
				data: all[s.Offset : s.Offset+int64(s.Size) : s.Offset+int64(s.Size)]})
		}
	}
	b.inside = d.Rebase(at)
	if at > int64(len(all)) {
		b.skip, at = at-int64(len(all)), int64(len(all))
	}
	b.pending = all[at:]
	if len(b.pending) == 0 || failed != nil {
		b.pending = nil
	}
	for _, t := range order {
		to := b.of(t)
		lead(got[t], b.group.from(to, got[order[0]][0].show))
		if err := to.insertRuns(got[t]); err != nil {
			return err
		}
	}
	return failed
}

// insertRuns inserts samples that say when they begin, and not when they end.
func (b *mediaBuffer) insertRuns(add []mediaSample) error {
	step := 20 * time.Millisecond
	if !b.audio {
		step = 33 * time.Millisecond
	}
	from := 0
	for i := range add {
		s := &add[i]
		last := i+1 == len(add)
		jump := !last && (add[i+1].decode < s.decode || add[i+1].decode > s.decode+gapAllowed*10)
		switch {
		case !last && !jump:
			s.end = add[i+1].decode
			if s.end > s.decode {
				step = s.end - s.decode
			}
			continue
		case s.end <= s.decode: // as long as the one before
			s.end = s.decode + step
		}
		run := add[from : i+1 : i+1]
		from = i + 1
		// What is behind it stays, though this end is a guess.
		if err := b.insert(run, s.decode+1); err != nil {
			return err
		}
		b.pl.mu.Lock()
		if n := b.after(run[0].decode); n > 0 {
			if p := &b.samples[n-1]; (p.end - run[0].decode).Abs() <= gapAllowed {
				p.end = run[0].decode
				b.ranges = nil
			}
		}
		b.pl.mu.Unlock()
	}
	return nil
}
