package content

import (
	_ "embed"
	"encoding/hex"
	"errors"
	"slices"
	"time"

	"github.com/darianmavgo/puremedia/mp4"
)

// Encrypted Media Extensions with Clear Key: the page itself gives the keys.
// The classes that scripts see are in encrypted.js.

//go:embed encrypted.js
var encryptedJS string

// keyRing is the keys of a MediaKeys. Its players' mu guards what they read of
// it, and only the page's goroutine changes it: see changeKeys.
type keyRing struct {
	keys map[string][]heldKey // by the key's id, the newest last
	turn int                  // counts changes
}

type heldKey struct {
	session int
	key     []byte
}

func (r *keyRing) find(id []byte) []byte {
	if l := r.keys[string(id)]; len(l) > 0 {
		return l[len(l)-1].key
	}
	return nil
}

func (r *keyRing) drop(session int) {
	for id, l := range r.keys {
		if l = slices.DeleteFunc(slices.Clone(l), func(k heldKey) bool { return k.session == session }); len(l) == 0 {
			delete(r.keys, id)
		} else {
			r.keys[id] = l
		}
	}
}

// changeKeys has f change a ring while none of its players reads it.
func (h *mediaHost) changeKeys(r *keyRing, f func()) {
	var with []*mediaPlayer
	for _, pl := range h.players {
		if pl.keys == r {
			pl.mu.Lock()
			with = append(with, pl)
		}
	}
	f()
	r.turn++
	for _, pl := range with {
		pl.wake.Broadcast()
		pl.mu.Unlock()
	}
}

// keyCall is what encrypted.js asks for: [what, ring, ...].
func (h *mediaHost) keyCall(what string, id int, num func(int) float64, bytes func(int) []byte) int {
	switch what {
	case "ring":
		h.last++
		if h.rings == nil {
			h.rings = map[int]*keyRing{}
		}
		h.rings[h.last] = &keyRing{keys: map[string][]heldKey{}}
		return h.last
	case "ring+": // [ring, session, the key's id, the key]
		if r, key := h.rings[id], bytes(4); r != nil && len(key) == 16 {
			session, name := int(num(2)), string(bytes(3))
			h.changeKeys(r, func() {
				l := slices.DeleteFunc(slices.Clone(r.keys[name]), func(k heldKey) bool { return k.session == session })
				r.keys[name] = append(l, heldKey{session, slices.Clone(key)})
			})
		}
	case "ring-": // [ring, session]
		if r := h.rings[id]; r != nil {
			h.changeKeys(r, func() { r.drop(int(num(2))) })
		}
	case "keys": // [element, ring or 0]
		r := h.rings[int(num(2))]
		if h.ringOf == nil {
			h.ringOf = map[int]*keyRing{}
		}
		if h.ringOf[id] = r; r == nil {
			delete(h.ringOf, id)
		}
		if pl := h.players[id]; pl != nil {
			pl.mu.Lock()
			pl.keys = r
			pl.wake.Broadcast()
			pl.mu.Unlock()
		}
	}
	return 0
}

// The methods below are called with pl.mu held.

// shut is that nothing plays yet: a stream is encrypted, and the element has no
// MediaKeys.
func (pl *mediaPlayer) shut() bool {
	return pl.keys == nil && slices.ContainsFunc(pl.bufs, func(b *mediaBuffer) bool { return b.track != nil && b.track.Sealed })
}

// locked is that the key for s isn't there.
func (pl *mediaPlayer) locked(s *mediaSample) bool {
	return s.crypt != nil && (pl.keys == nil || pl.keys.find(s.crypt.Key) == nil) || pl.shut()
}

// lockedAt is whether what plays at t is locked, in any stream.
func (pl *mediaPlayer) lockedAt(t time.Duration) bool {
	for _, b := range pl.bufs {
		if b.track == nil || !b.track.Sealed {
			continue
		}
		if i := b.after(t+1) - 1; i >= 0 && pl.locked(&b.samples[i]) || i < 0 && len(b.samples) > 0 && pl.locked(&b.samples[0]) {
			return true
		}
	}
	return pl.shut()
}

// lockAhead is how much earlier than it plays a sample is decoded, about.
const lockAhead = 300 * time.Millisecond

// lock is what was locked when the page was told of it.
type lock struct {
	at   time.Duration
	turn int
	told bool
}

// waiting is how many waitingforkey events there are to fire: one for each
// stream that comes to a sample without its key.
func (pl *mediaPlayer) waiting() (n int) {
	if pl.ready < 1 || pl.broken || pl.sealed {
		return 0
	}
	if pl.shut() {
		if !pl.toldShut {
			pl.toldShut = true
			return 1
		}
		return 0
	}
	now := pl.now()
	for _, b := range pl.bufs {
		if b.track == nil || !b.track.Sealed || pl.keys == nil {
			continue
		}
		for i := max(b.after(now+1)-1, 0); i < len(b.samples) && b.samples[i].decode <= now+lockAhead; i++ {
			if s := &b.samples[i]; pl.locked(s) {
				if l := (lock{s.decode, pl.keys.turn, true}); b.lock != l {
					b.lock = l
					n++
				}
				break
			}
		}
	}
	return n
}

// open is a sample's data, decrypted if it is encrypted. The key is taken while
// pl.mu is held, and used after that.
func (s *mediaSample) opened(key []byte) ([]byte, error) {
	if s.crypt == nil {
		return s.data, nil
	}
	if key == nil {
		return nil, errors.New("media: a sample's key is missing")
	}
	return s.crypt.Open(key, s.data)
}

// keyOf is the key for s, or nil.
func (pl *mediaPlayer) keyOf(s *mediaSample) []byte {
	if s.crypt == nil || pl.keys == nil {
		return nil
	}
	return pl.keys.find(s.crypt.Key)
}

// meetKeys has the page told of what a WebM stream says of its keys.
func (pl *mediaPlayer) meetKeys(tracks []*mp4.Track) {
	for _, kind := range []string{"soun", "vide"} {
		for _, t := range tracks {
			if t.Kind == kind && len(t.KeyID) > 0 {
				pl.meetKey("webm", t.KeyID)
			}
		}
	}
}

// meetBoxes is meetKeys for the boxes of an MP4 segment.
func (pl *mediaPlayer) meetBoxes(pssh []byte) {
	pl.mu.Lock()
	pl.meetKey("cenc", pssh)
	pl.mu.Unlock()
}

func (pl *mediaPlayer) meetKey(kind string, data []byte) {
	if len(data) > 0 && len(pl.met) < 1000 {
		pl.met = append(pl.met, kind+" "+hex.EncodeToString(data))
	}
}

// errSealedFile is an encrypted MP4 file that isn't fed by a script. Chromium's
// own demuxer for those says no more of it.
var errSealedFile = errors.New("PipelineStatus::PIPELINE_ERROR_OUT_OF_MEMORY")
