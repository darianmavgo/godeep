package mp4

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"encoding/binary"
	"errors"
	"io"
)

// Encrypted samples (ISO/IEC 23001-7), as Chromium's
// media/formats/mp4/track_run_iterator.cc and media/cdm read them.

// Crypt is how a sample is encrypted.
type Crypt struct {
	Scheme string // cenc (AES-CTR) or cbcs (AES-CBC, in a pattern)
	Key    []byte // the key's id
	IV     [16]byte
	// Of cbcs: so many blocks of 16 bytes are encrypted, then so many aren't.
	// Two zeros are that all are.
	Blocks, Skip int
	Parts        []Part // none: the whole sample is encrypted
}

// Part is some bytes that are not encrypted, and then some that are.
type Part struct{ Clear, Sealed int }

// ErrCrypt is that a sample doesn't fit what is said of its encryption.
var ErrCrypt = errors.New("mp4: a sample doesn't fit its encryption")

// Open returns data decrypted, in new memory.
func (c *Crypt) Open(key, data []byte) ([]byte, error) {
	block, err := aes.NewCipher(key)
	if err != nil || len(key) != 16 {
		return nil, errors.New("mp4: a key needs 16 bytes")
	}
	out := bytes.Clone(data)
	if c.Parts != nil && !c.fits(len(data)) {
		return nil, ErrCrypt
	}
	parts := c.Parts
	if parts == nil {
		parts = []Part{{0, len(data)}}
	}
	rest := out
	if c.Scheme == "cbcs" {
		for _, p := range parts {
			c.pattern(block, rest[p.Clear:][:p.Sealed])
			rest = rest[p.Clear+p.Sealed:]
		}
		return out, nil
	}
	stream := cipher.NewCTR(block, c.IV[:]) // one, over all parts
	for _, p := range parts {
		sealed := rest[p.Clear:][:p.Sealed]
		stream.XORKeyStream(sealed, sealed)
		rest = rest[p.Clear+p.Sealed:]
	}
	return out, nil
}

// pattern decrypts one part of a cbcs sample. An end shorter than a block is
// not encrypted.
func (c *Crypt) pattern(block cipher.Block, b []byte) {
	b = b[:len(b)/16*16]
	run, skip := 16*c.Blocks, 16*c.Skip
	if run == 0 && skip == 0 {
		run = len(b)
	}
	if run == 0 {
		return
	}
	mode := cipher.NewCBCDecrypter(block, c.IV[:])
	for len(b) > 0 {
		n := min(run, len(b))
		mode.CryptBlocks(b[:n], b[:n])
		b = b[min(n+skip, len(b)):]
	}
}

// fits reports whether the parts are n bytes together.
func (c *Crypt) fits(n int) bool {
	for _, p := range c.Parts {
		if p.Clear < 0 || p.Sealed < 0 || p.Clear > n || p.Sealed > n-p.Clear {
			return false
		}
		n -= p.Clear + p.Sealed
	}
	return n == 0
}

// sealing is what a track (tenc) or a group of its samples (seig) says.
type sealing struct {
	scheme       string // empty: none, or one that isn't known
	on           bool
	iv           int // the size of each sample's own, 0 if all have the one below
	key          []byte
	all          []byte
	blocks, skip int
}

// readSealing reads the body of tenc, or an entry of seig, from its second
// byte: they are the same.
func readSealing(b []byte, pattern bool) (s sealing, n int, err error) {
	if len(b) < 19 {
		return s, 0, errShort
	}
	s.on, s.iv, s.key, n = b[1] != 0, int(b[2]), bytes.Clone(b[3:19]), 19
	bad := errors.New("mp4: an initialization vector of a wrong size")
	switch {
	case !s.on:
		if s.iv != 0 {
			return s, 0, bad
		}
		return s, n, nil
	case pattern:
		s.blocks, s.skip = int(b[0]>>4), int(b[0]&15)
	}
	switch s.iv {
	case 8, 16:
	case 0:
		if len(b) < 20 {
			return s, 0, errShort
		}
		size := int(b[19])
		if size != 8 && size != 16 {
			return s, 0, bad
		}
		if n = 20 + size; len(b) < n {
			return s, 0, errShort
		}
		s.all = bytes.Clone(b[20:n])
	default:
		return s, 0, bad
	}
	return s, n, nil
}

// protection reads a sample entry's sinf, and the name the entry has without it.
func protection(b []byte) (seal sealing, codec string, err error) {
	var scheme string
	var info []byte
	if err := each(b, func(kind string, body []byte) error {
		switch kind {
		case "frma":
			if len(body) < 4 {
				return errShort
			}
			codec = string(body[:4])
		case "schm":
			if len(body) < 12 {
				return errShort
			}
			scheme = string(body[4:8])
		case "schi":
			info = body
		}
		return nil
	}); err != nil {
		return seal, codec, err
	}
	if codec == "" || scheme == "" {
		return seal, codec, errors.New("mp4: an encrypted track doesn't say what is in it")
	}
	if scheme != "cenc" && scheme != "cbcs" {
		return seal, codec, nil // as if it weren't encrypted, which gives noise
	}
	found := false
	if err := each(info, func(kind string, body []byte) (err error) {
		if kind == "tenc" && !found {
			if len(body) < 5 {
				return errShort
			}
			found = true
			seal, _, err = readSealing(body[5:], body[0] > 0)
		}
		return err
	}); err != nil {
		return seal, codec, err
	}
	if !found {
		return seal, codec, errors.New("mp4: an encrypted track without its key's id")
	}
	seal.scheme = scheme
	return seal, codec, nil
}

// descriptions reads how samples are encrypted that have another description
// than the first: often they aren't, as those of a film's beginning.
func (t *Track) descriptions(b []byte) {
	if t.seals == nil {
		t.seals = make([]sealing, 1)
	}
	for len(b) > 0 && len(t.seals) < 64 {
		_, body, rest, err := box(b)
		if err != nil {
			return
		}
		skip := 28
		if t.Kind == "vide" {
			skip = 78
		}
		var seal sealing
		if len(body) >= skip {
			_ = each(body[skip:], func(kind string, body []byte) (err error) {
				if kind == "sinf" {
					seal, _, err = protection(body)
				}
				return err
			})
		}
		t.seals = append(t.seals, seal)
		t.Sealed = t.Sealed || seal.on
		b = rest
	}
}

// readGroups reads the descriptions of groups of samples that have a key of
// their own (sgpd). Other kinds of groups give nothing.
func readGroups(b []byte) (out []sealing, err error) {
	if len(b) < 8 {
		return nil, errShort
	}
	if string(b[4:8]) != "seig" {
		return nil, nil
	}
	version, length := b[0], 0
	b = b[8:]
	next := func() (n int, err error) {
		if len(b) < 4 {
			return 0, errShort
		}
		n = int(binary.BigEndian.Uint32(b))
		b = b[4:]
		return n, nil
	}
	if version == 1 {
		if length, err = next(); err != nil {
			return nil, err
		}
	}
	count, err := next()
	if err != nil {
		return nil, err
	}
	for ; count > 0; count-- {
		if version == 1 && length == 0 {
			if _, err = next(); err != nil {
				return nil, err
			}
		}
		if len(b) < 1 {
			return nil, errShort
		}
		s, n, err := readSealing(b[1:], true)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
		b = b[1+n:]
	}
	return out, nil
}

// boxes of a track fragment that say how its samples are encrypted.
type sealBoxes struct {
	senc, saiz, saio, sbgp []byte
	groups                 []sealing
	description            int // from 1, 0 if none is named
}

func (s *sealBoxes) take(kind string, body []byte) (err error) {
	switch kind {
	case "senc":
		s.senc = body
	case "saiz":
		s.saiz = body
	case "saio":
		s.saio = body
	case "sbgp":
		if len(body) < 8 {
			return errShort
		}
		if string(body[4:8]) == "seig" {
			s.sbgp = body
		}
	case "sgpd":
		var got []sealing
		if got, err = readGroups(body); got != nil {
			s.groups = got
		}
	}
	return err
}

// crypts says of the samples of a fragment how they are encrypted. runs has how
// many each run has, base is what the offsets in saio count from.
func (t *Track) crypts(r io.ReaderAt, base int64, samples []Sample, runs []int, s *sealBoxes) error {
	usual := &sealing{}
	if n := max(s.description, 1); n <= len(t.seals) {
		usual = &t.seals[n-1]
	}
	if usual.scheme == "" {
		return nil
	}
	u32 := binary.BigEndian.Uint32

	// What each sample's group says.
	of := make([]*sealing, len(samples))
	for i := range of {
		of[i] = usual
	}
	if b := s.sbgp; b != nil {
		if b = b[8:]; s.sbgp[0] == 1 {
			b = b[min(4, len(b)):]
		}
		if len(b) < 4 {
			return errShort
		}
		n, at := int(u32(b)), 0
		if b = b[4:]; n > len(b)/8 {
			return errShort
		}
		for ; n > 0; n-- {
			count, index := int(u32(b)), int(u32(b[4:]))
			b = b[8:]
			var g *sealing
			switch {
			case index == 0:
				g = usual
			case index > 0x10000 && index-0x10000 <= len(s.groups):
				g = &s.groups[index-0x10001]
			case index <= len(t.groups):
				g = &t.groups[index-1]
			default:
				return errors.New("mp4: a sample's group isn't there")
			}
			if count > len(samples)-at {
				return errors.New("mp4: groups of more samples than there are")
			}
			for ; count > 0; count-- {
				of[at] = g
				at++
			}
		}
	}

	set := func(i int, info []byte, parts bool) (rest []byte, err error) {
		g := of[i]
		c := &Crypt{Scheme: usual.scheme, Key: g.key}
		if len(info) < g.iv {
			return nil, errShort
		}
		copy(c.IV[:], info[:g.iv])
		if info = info[g.iv:]; g.on && g.iv == 0 {
			copy(c.IV[:], g.all)
		}
		if usual.scheme == "cbcs" {
			c.Blocks, c.Skip = g.blocks, g.skip
		}
		if parts {
			if len(info) < 2 {
				return nil, errShort
			}
			n := int(binary.BigEndian.Uint16(info))
			if info = info[2:]; n == 0 || n > len(info)/6 {
				return nil, errShort
			}
			c.Parts = make([]Part, n)
			for k := range c.Parts {
				c.Parts[k] = Part{int(binary.BigEndian.Uint16(info)), int(u32(info[2:]))}
				info = info[6:]
			}
			if g.on && samples[i].Size > 0 && !c.fits(samples[i].Size) {
				return nil, ErrCrypt
			}
		}
		if g.on {
			samples[i].Crypt = c
		}
		return info, nil
	}

	if b := s.senc; len(b) >= 8 && u32(b[4:]) > 0 {
		if uint64(u32(b[4:])) < uint64(len(samples)) {
			return errShort
		}
		parts, err := b[3]&2 != 0, error(nil)
		b = b[8:]
		for i := range samples {
			if b, err = set(i, b, parts); err != nil {
				return err
			}
		}
		return nil
	}

	var offsets []int64
	if b := s.saio; b != nil {
		if len(b) < 4 {
			return errShort
		}
		wide := 4
		if b[0] == 1 {
			wide = 8
		}
		skip := 4
		if b[3]&1 != 0 {
			skip = 12
		}
		if len(b) < skip+4 {
			return errShort
		}
		n := int(u32(b[skip:]))
		if b = b[skip+4:]; n > len(b)/wide {
			return errShort
		}
		for i := range n {
			if wide == 4 {
				offsets = append(offsets, int64(u32(b[4*i:])))
			} else {
				offsets = append(offsets, int64(binary.BigEndian.Uint64(b[8*i:])))
			}
		}
	}
	var sizes []byte
	same, known := 0, 0
	if b := s.saiz; b != nil {
		if len(b) < 4 {
			return errShort
		}
		skip := 4
		if b[3]&1 != 0 {
			skip = 12
		}
		if len(b) < skip+5 {
			return errShort
		}
		same, known = int(b[skip]), int(u32(b[skip+1:]))
		if sizes = b[skip+5:]; same == 0 && known > len(sizes) {
			return errShort
		}
	}
	at := 0
	for run, count := range runs {
		var info []byte
		size := func(i int) int {
			if same > 0 {
				return same
			}
			return int(sizes[i])
		}
		if run < len(offsets) {
			if known < at+count {
				return errShort
			}
			total := 0
			for i := at; i < at+count; i++ {
				total += size(i)
			}
			if total > 64<<20 || offsets[run] < 0 || offsets[run] > 1<<62 {
				return errShort
			}
			info = make([]byte, total)
			if n, err := r.ReadAt(info, base+offsets[run]); n < total {
				return errors.Join(errShort, err)
			}
		}
		for i := at; i < at+count; i++ {
			if len(info) == 0 { // then all of the sample is, with the track's vector
				if of[i].on && of[i].iv != 0 {
					return errors.New("mp4: how a sample is encrypted isn't said")
				}
				if _, err := set(i, nil, false); err != nil {
					return err
				}
				continue
			}
			n := size(i)
			if of[i].on {
				if _, err := set(i, info[:n], n > of[i].iv); err != nil {
					return err
				}
			}
			info = info[n:]
		}
		at += count
	}
	return nil
}
