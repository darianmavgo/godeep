package content

import (
	"context"
	"errors"
	"io"
	"time"

	"github.com/darianmavgo/puremedia/mp4"
	"github.com/darianmavgo/puremedia/webm"
)

// mediaStream is a file without a list of all its samples: it is read from
// a moment on.
type mediaStream interface {
	tracks() []*mp4.Track
	// play says which tracks next is to return.
	play([]*mp4.Track)
	// length can become more exact once the end was read.
	length() time.Duration
	// seek goes to t, or before it as far as decoding needs.
	seek(t time.Duration) error
	// next returns the samples that follow, and io.EOF after the last. The
	// end of one may be missing: then it lasts until the next.
	next() ([]mediaSample, error)
}

// readAll is every sample of a stream with one track.
func readAll(st mediaStream) ([]mediaSample, error) {
	var out []mediaSample
	for {
		s, err := st.next()
		if err == io.EOF {
			return out, nil
		}
		if err != nil {
			return nil, err
		}
		out = append(out, s...)
	}
}

type webmStream struct {
	r    io.ReaderAt
	s    *webm.Stream
	want []*mp4.Track
}

func openWebM(r io.ReaderAt, size int64) (mediaStream, error) {
	s, err := webm.OpenStream(r, size)
	if err != nil {
		return nil, err
	}
	return &webmStream{r: r, s: s}, nil
}

func (w *webmStream) tracks() []*mp4.Track       { return w.s.Tracks() }
func (w *webmStream) play(t []*mp4.Track)        { w.want = t }
func (w *webmStream) length() time.Duration      { return w.s.Length }
func (w *webmStream) seek(t time.Duration) error { return w.s.Seek(t) }

func (w *webmStream) next() ([]mediaSample, error) {
	blocks, err := w.s.Next()
	if err != nil {
		return nil, err
	}
	var out []mediaSample
	for _, b := range blocks {
		for _, t := range w.want {
			if t != b.Track {
				continue
			}
			data := make([]byte, b.Size)
			if _, err := w.r.ReadAt(data, b.Offset); err != nil {
				return nil, err
			}
			out = append(out, mediaSample{track: t, decode: b.Decode, show: b.Show, end: b.End, key: b.Key, data: data, crypt: b.Crypt})
		}
	}
	return out, nil
}

// loadStream keeps what is around the clock in the buffers, until ctx ends.
func (pl *mediaPlayer) loadStream(ctx context.Context, st mediaStream) error {
	tracks, err := pl.playable(st.tracks())
	if err != nil {
		return err
	}
	st.play(tracks)
	bufs := map[*mp4.Track]*mediaBuffer{}
	last := map[*mp4.Track]*mediaSample{} // read, and its end isn't known yet
	pl.mu.Lock()
	for _, t := range tracks {
		b := &mediaBuffer{pl: pl, audio: t.Kind == "soun", track: t}
		pl.bufs = append(pl.bufs, b)
		bufs[t] = b
	}
	pl.meetKeys(tracks)
	pl.duration = st.length()
	gen := pl.gen - 1
	pl.mu.Unlock()
	var to time.Duration // what was read
	for ctx.Err() == nil {
		pl.mu.Lock()
		now, ahead := pl.now(), fileAhead
		if pl.resting {
			ahead = restingAhead
		}
		if gen != pl.gen {
			first := gen == pl.gen-1 && to == 0 && !pl.eos
			gen = pl.gen
			here := !first
			for _, b := range bufs {
				here = here && b.covers(now)
			}
			if !here {
				for _, b := range bufs {
					b.samples, b.size, b.ranges = nil, 0, nil
				}
				pl.eos, to = false, now
				clear(last)
				pl.mu.Unlock()
				if err := st.seek(now); err != nil {
					return err
				}
				pl.mu.Lock()
				if gen != pl.gen {
					pl.mu.Unlock()
					continue
				}
			}
		}
		full := pl.eos || to >= now+ahead
		for _, b := range bufs {
			most := b.most()
			if b.size > most/2 {
				b.cut(0, b.keyTime(now-keepBehind))
			}
			if pl.resting {
				most = restingFile
			}
			full = full || b.size >= most
		}
		if full {
			if !pl.running && !pl.closed {
				rest := pl.resting
				for !pl.running && !pl.closed && pl.gen == gen && pl.resting == rest {
					pl.wake.Wait()
				}
				pl.mu.Unlock()
				continue
			}
			pl.mu.Unlock()
			select {
			case <-time.After(50 * time.Millisecond):
			case <-ctx.Done():
			}
			continue
		}
		pl.mu.Unlock()

		// About a second at a time.
		var got []mediaSample
		begin, size, eof := to, 0, false
		for size < fileBlock && to < begin+time.Second && !eof {
			samples, err := st.next()
			if eof = err == io.EOF; err != nil && !eof {
				return err
			}
			for _, s := range samples {
				if len(s.data) > maxVideoBuffer {
					return errors.New("the file is damaged")
				}
				to = max(to, s.decode)
				size += len(s.data)
				if l := last[s.track]; l != nil {
					l.end = max(l.decode, s.decode)
					got = append(got, *l)
				}
				last[s.track] = &s
			}
		}
		if eof {
			for _, t := range tracks {
				if l := last[t]; l != nil {
					l.end = max(l.end, l.decode, st.length())
					got = append(got, *l)
				}
			}
			clear(last)
		}
		pl.mu.Lock()
		if pl.gen != gen {
			// The user is elsewhere now, and what was read is lost: so is
			// what is in the buffers, which it would have followed.
			for _, b := range bufs {
				b.samples, b.size, b.ranges = nil, 0, nil
			}
			pl.mu.Unlock()
			continue
		}
		for _, s := range got {
			b := bufs[s.track]
			b.samples = append(b.samples, s)
			b.size += len(s.data)
			b.ranges = nil
		}
		if eof {
			pl.eos, pl.duration = true, st.length()
		}
		pl.wake.Broadcast()
		pl.mu.Unlock()
	}
	return ctx.Err()
}

// covers reports whether decoding for the moment t can begin with what is
// there. After a jump, sound may begin a little later: a cluster's first sound
// isn't always as early as its first picture.
func (b *mediaBuffer) covers(t time.Duration) bool {
	if len(b.samples) == 0 || !b.has(t) {
		return false
	}
	first := &b.samples[0]
	if b.audio {
		return t >= first.decode-gapAllowed
	}
	return t >= first.decode && (first.key || b.keyBefore(t) > 0)
}
