// Package vp8 decodes VP8 video (RFC 6386), all of it in Go. The parts that a
// key picture needs are from golang.org/x/image/vp8, which decodes only still
// images (WebP); prediction from earlier pictures and what else video needs
// were added here.
package vp8

import (
	"errors"

	"image"
)

// Limits are of what a stream may ask for.
const maxPixels = 1 << 25

var (
	errShort  = errors.New("vp8: the picture is cut short")
	errFormat = errors.New("vp8: not a VP8 picture")
	errNoKey  = errors.New("vp8: no key picture came before")
)

const (
	nSegment     = 4
	nSegmentProb = 3
	nRef         = 4 // intra, last, golden, alternate
)

const (
	refIntra = iota
	refLast
	refGolden
	refAlt
)

// segmentHeader holds segment-related header information.
type segmentHeader struct {
	useSegment     bool
	updateMap      bool
	relativeDelta  bool
	quantizer      [nSegment]int8
	filterStrength [nSegment]int8
	prob           [nSegmentProb]uint8
}

// filterHeader holds filter-related header information.
type filterHeader struct {
	simple      bool
	level       int8
	sharpness   uint8
	useLFDelta  bool
	refLFDelta  [nRef]int8
	modeLFDelta [4]int8
}

// mb is the per-macroblock decode state. A decoder maintains mbw+1 of these
// as it is decoding macroblocks left-to-right and top-to-bottom: mbw for the
// macroblocks in the row above, and one for the macroblock to the left.
type mb struct {
	// pred is the predictor mode for the 4 bottom or right 4x4 luma regions.
	pred [4]uint8
	// nzMask is a mask of 8 bits: 4 for the bottom or right 4x4 luma regions,
	// and 2 + 2 for the bottom or right 4x4 chroma regions. A 1 bit indicates
	// that region has non-zero coefficients.
	nzMask uint8
	// nzY16 is a 0/1 value that is 1 if the macroblock used Y16 prediction and
	// had non-zero coefficients.
	nzY16 uint8
}

// probs are the probabilities that a picture passes on to the next.
type probs struct {
	token  [nPlane][nBand][nContext][nProb]uint8
	yMode  [4]uint8
	uvMode [3]uint8
	mv     [2][nMVProb]uint8
}

// Decoder decodes the pictures of one stream, in their order. The zero value
// is ready for a key picture.
type Decoder struct {
	width, height int
	mbw, mbh      int
	key           bool
	version       uint8

	// img is the picture being decoded, refs those it is predicted from.
	img  *image.YCbCr
	refs [nRef]*image.YCbCr
	pool []*image.YCbCr

	segmentHeader segmentHeader
	filterHeader  filterHeader
	// There is 1 "first partition" and between 1 and 8 "other partitions" for
	// coefficient data.
	fp                              partition
	op                              [8]partition
	nOP                             int
	quant                           [nSegment]quant
	probs, saved                    probs
	useSkipProb                     bool
	skipProb                        uint8
	probIntra, probLast, probGolden uint8
	signBias                        [nRef]bool
	filterParams                    [nSegment][nRef][4]filterParam
	perMBFilterParams               []filterParam
	segments                        []uint8  // of each macroblock, kept between pictures
	motion                          []motion // with a border above and on the left
	refreshLast                     bool
	refreshGolden, refreshAlt       bool
	copyToGolden, copyToAlt         uint32

	// The fields below relate to the current macroblock being decoded.
	segment int
	leftMB  mb
	upMB    []mb
	// Bitmasks for which 4x4 regions of coeff contain non-zero coefficients.
	nzDCMask, nzACMask uint32
	// usePredY16 is whether the luma's DC coefficients come apart, in a block
	// of their own: for all but 4x4 modes.
	usePredY16 bool
	predY16    uint8
	predC8     uint8
	predY4     [4][4]uint8

	// The two fields below form a workspace for reconstructing a macroblock.
	// Their specific sizes are documented in reconstruct.go.
	coeff [1*16*16 + 2*8*8 + 1*4*4]int16
	ybr   [1 + 16 + 1 + 8][32]uint8
	tmp   [(16 + 5) * 16]uint8
	edge  [(16 + 5) * (16 + 5)]uint8
}

// Decode decodes one picture. It returns nil for one that is not to be shown.
// What it returns is valid until the next call.
func (d *Decoder) Decode(b []byte) (*image.YCbCr, error) {
	if len(b) == 0 { // a picture that was dropped: the last one stays
		if d.refs[refLast] == nil {
			return nil, errNoKey
		}
		return d.refs[refLast], nil
	}
	if len(b) < 3 {
		return nil, errShort
	}
	d.key = b[0]&1 == 0
	d.version = b[0] >> 1 & 7
	show := b[0]>>4&1 == 1
	first := int(b[0])>>5 | int(b[1])<<3 | int(b[2])<<11
	b = b[3:]
	if d.key {
		if len(b) < 7 {
			return nil, errShort
		}
		if b[0] != 0x9d || b[1] != 0x01 || b[2] != 0x2a {
			return nil, errFormat
		}
		if err := d.resize(int(b[4]&0x3f)<<8|int(b[3]), int(b[6]&0x3f)<<8|int(b[5])); err != nil {
			return nil, err
		}
		b = b[7:]
		d.segmentHeader = segmentHeader{}
		d.filterHeader = filterHeader{}
		d.signBias = [nRef]bool{}
		d.probs = probs{token: defaultTokenProb, yMode: defaultYModeProb, uvMode: defaultUVModeProb, mv: defaultMVProb}
	} else if d.refs[refLast] == nil {
		return nil, errNoKey
	}
	if first == 0 || first > len(b) {
		return nil, errShort
	}
	d.fp.init(b[:first])
	keep, err := d.parseHeaders(b[first:])
	if err != nil {
		return nil, err
	}
	d.img = d.free()
	clear(d.upMB)
	for mby := range d.mbh {
		d.leftMB = mb{}
		for mbx := range d.mbw {
			d.reconstruct(mbx, mby)
		}
	}
	// Pictures made of such data are wrong, and those after them.
	short := d.fp.overrun()
	for i := range d.nOP {
		short = short || d.op[i].overrun()
	}
	if short {
		return nil, errShort
	}
	// "Loop filtering must be skipped entirely if loop_filter_level at either
	// the frame header level or macroblock override level is 0" (section 15).
	if d.filterHeader.level != 0 {
		if d.filterHeader.simple {
			d.simpleFilter()
		} else {
			d.normalFilter()
		}
	}
	if !keep {
		d.probs = d.saved
	}
	d.updateRefs()
	if !show {
		return nil, nil
	}
	return d.img, nil
}

func (d *Decoder) resize(w, h int) error {
	if w == 0 || h == 0 || w*h > maxPixels {
		return errFormat
	}
	if w == d.width && h == d.height {
		return nil
	}
	d.width, d.height = w, h
	d.mbw, d.mbh = (w+15)>>4, (h+15)>>4
	d.refs, d.pool = [nRef]*image.YCbCr{}, nil
	d.perMBFilterParams = make([]filterParam, d.mbw*d.mbh)
	d.segments = make([]uint8, d.mbw*d.mbh)
	d.motion = make([]motion, (d.mbw+1)*(d.mbh+1))
	d.upMB = make([]mb, d.mbw)
	return nil
}

// free is a picture that nothing is predicted from.
func (d *Decoder) free() *image.YCbCr {
	for _, m := range d.pool {
		if m != d.refs[refLast] && m != d.refs[refGolden] && m != d.refs[refAlt] {
			return m
		}
	}
	m := image.NewYCbCr(image.Rect(0, 0, 16*d.mbw, 16*d.mbh), image.YCbCrSubsampleRatio420)
	m.Rect = image.Rect(0, 0, d.width, d.height)
	d.pool = append(d.pool, m)
	return m
}

// updateRefs has the next pictures predicted from this one (section 9.7).
func (d *Decoder) updateRefs() {
	switch d.copyToAlt {
	case 1:
		d.refs[refAlt] = d.refs[refLast]
	case 2:
		d.refs[refAlt] = d.refs[refGolden]
	}
	switch d.copyToGolden {
	case 1:
		d.refs[refGolden] = d.refs[refLast]
	case 2:
		d.refs[refGolden] = d.refs[refAlt]
	}
	if d.refreshGolden {
		d.refs[refGolden] = d.img
	}
	if d.refreshAlt {
		d.refs[refAlt] = d.img
	}
	if d.refreshLast {
		d.refs[refLast] = d.img
	}
}

// parseHeaders parses what comes before the macroblocks. rest is what follows
// the first partition. keep is whether the next picture goes on with this
// one's probabilities.
func (d *Decoder) parseHeaders(rest []byte) (keep bool, err error) {
	if d.key {
		d.fp.readBit(uniformProb) // the colour space, which is always the same
		d.fp.readBit(uniformProb) // whether samples need clamping, which never hurts
	}
	d.parseSegmentHeader()
	d.parseFilterHeader()
	if err := d.parseOtherPartitions(rest); err != nil {
		return false, err
	}
	d.parseQuant()
	bit := func() bool { return d.fp.readBit(uniformProb) }
	d.refreshGolden, d.refreshAlt, d.refreshLast = d.key, d.key, d.key
	d.copyToGolden, d.copyToAlt = 0, 0
	if !d.key {
		d.refreshGolden, d.refreshAlt = bit(), bit()
		if !d.refreshGolden {
			d.copyToGolden = d.fp.readUint(uniformProb, 2)
		}
		if !d.refreshAlt {
			d.copyToAlt = d.fp.readUint(uniformProb, 2)
		}
		d.signBias[refGolden], d.signBias[refAlt] = bit(), bit()
	}
	if keep = bit(); !keep {
		d.saved = d.probs
	}
	if !d.key {
		d.refreshLast = bit()
	}
	d.parseTokenProb()
	if d.useSkipProb = bit(); d.useSkipProb {
		d.skipProb = uint8(d.fp.readUint(uniformProb, 8))
	}
	if !d.key {
		d.parseInterHeader()
	}
	return keep, nil
}

// parseSegmentHeader parses the segment header, as specified in section 9.3.
func (d *Decoder) parseSegmentHeader() {
	h := &d.segmentHeader
	h.useSegment, h.updateMap = d.fp.readBit(uniformProb), false
	if !h.useSegment {
		return
	}
	h.updateMap = d.fp.readBit(uniformProb)
	if d.fp.readBit(uniformProb) {
		h.relativeDelta = !d.fp.readBit(uniformProb)
		for i := range h.quantizer {
			h.quantizer[i] = int8(d.fp.readOptionalInt(uniformProb, 7))
		}
		for i := range h.filterStrength {
			h.filterStrength[i] = int8(d.fp.readOptionalInt(uniformProb, 6))
		}
	}
	if !h.updateMap {
		return
	}
	for i := range h.prob {
		h.prob[i] = 0xff
		if d.fp.readBit(uniformProb) {
			h.prob[i] = uint8(d.fp.readUint(uniformProb, 8))
		}
	}
}

// parseFilterHeader parses the filter header, as specified in section 9.6.
func (d *Decoder) parseFilterHeader() {
	h := &d.filterHeader
	h.simple = d.fp.readBit(uniformProb)
	h.level = int8(d.fp.readUint(uniformProb, 6))
	h.sharpness = uint8(d.fp.readUint(uniformProb, 3))
	h.useLFDelta = d.fp.readBit(uniformProb)
	if h.useLFDelta && d.fp.readBit(uniformProb) {
		for _, deltas := range []*[4]int8{&h.refLFDelta, &h.modeLFDelta} {
			for i := range deltas {
				if d.fp.readBit(uniformProb) {
					deltas[i] = int8(d.fp.readInt(uniformProb, 6))
				}
			}
		}
	}
	if h.level != 0 {
		d.computeFilterParams()
	}
}

// parseOtherPartitions finds the other partitions, as specified in section
// 9.5. None may be empty or cut short.
func (d *Decoder) parseOtherPartitions(b []byte) error {
	d.nOP = 1 << d.fp.readUint(uniformProb, 2)
	sizes := b
	if len(b) < 3*(d.nOP-1) {
		return errShort
	}
	b = b[3*(d.nOP-1):]
	for i := range d.nOP {
		n := len(b)
		if i < d.nOP-1 {
			n = int(sizes[3*i]) | int(sizes[3*i+1])<<8 | int(sizes[3*i+2])<<16
		}
		if n == 0 || n > len(b) {
			return errShort
		}
		d.op[i].init(b[:n])
		b = b[n:]
	}
	return nil
}
