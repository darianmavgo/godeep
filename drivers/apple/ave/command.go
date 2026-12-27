package ave

import (
	"encoding/binary"

	"godeep/kernel/dma"
)

// The firmware's commands: one little-endian structure each, at fixed
// offsets worked out by omacom/linux-aurora (ave-layout.c, firmware
// 6070.11.1). Everything not named here stays zero.

// Operation numbers on firmware 6070.11.1 (H.264 and HEVC).
const (
	cmdConfig      = 1
	cmdOpen        = 2
	cmdStart       = 4
	cmdStartHEVC   = 5
	cmdStop        = 6
	cmdProcess     = 7
	cmdProcessHEVC = 8
	cmdClose       = 12
	cmdComplete    = 13
	cmdHalt        = 14
)

// What the firmware calls a command in its "subtype" field, and echoes.
const (
	subGlobal   = 0xffffffff
	subOpen     = 3
	subClose    = 4
	subStart    = 6
	subStop     = 7
	subComplete = 9
	subProcess  = 0x15 // + the frame slot
)

const (
	startSize       = 0x10e10
	processSize     = 0x1940
	hevcStartSize   = 0x32dc8
	hevcProcessSize = 0x6838
	configSize      = 0x70
	scalarSize      = 0x40
	closeSize       = 0x48

	tokenBase = 300
	tokenStep = 100

	sharedSize         = 0x12c000 // the session's header buffer
	clientSize         = 0x100000
	paramSetSize       = 0x1000
	resultSize         = 0x23000
	stateSize          = 0x984
	hevcSliceBytes     = 0x5570
	hevcStateSize      = 0x5884
	hevcSliceHdrOffset = 0x398
	hevcShdrEntries    = 256
	hevcShdrStride     = 0x400

	timescale = 14400000
)

// Picture types.
const (
	typeP   = 1
	typeIDR = 3
)

type command []byte

func (c command) p8(off int, v uint8)   { c[off] = v }
func (c command) p16(off int, v uint16) { binary.LittleEndian.PutUint16(c[off:], v) }
func (c command) p32(off int, v uint32) { binary.LittleEndian.PutUint32(c[off:], v) }
func (c command) p64(off int, v uint64) { binary.LittleEndian.PutUint64(c[off:], v) }

// header starts a command; client and token are 0 for a global one.
func (c command) header(op uint16, client uint32, token uint64, subtype uint32) {
	c.headerCodec(op, CodecH264, client, token, subtype)
}

func (c command) headerCodec(op uint16, codec Codec, client uint32, token uint64, subtype uint32) {
	c.p16(0x00, op)
	c.p64(0x08, token)
	c.p32(0x1c, subtype)
	if subtype != subGlobal {
		c.p32(0x10, client)
		c.p32(0x18, uint32(codec))
		c.p32(0x20, 0xc8)
	}
}

// stamp says when the command was made and how long it may take, in
// microseconds of the coprocessor's clock.
func (c command) stamp(timeout, now uint64) {
	c.p64(0x28, timeout)
	c.p64(0x30, now)
}

// slot is one picture's buffers.
type slot struct {
	in, coded, result, stats *dma.Buffer
	busy                     bool
	status                   uint32
}

// buffers are a session's, all 16 KB aligned.
type buffers struct {
	shared, client, paramSets  *dma.Buffer
	recon, colocated, lowres   [refSlots]*dma.Buffer
	search                     [lowresSets]*dma.Buffer
	rowInfo, rowPixel, rowData [workSets]*dma.Buffer
	rowFW                      [workSets]*dma.Buffer
	entropy, entropyAux        [workSets][entropyPair]*dma.Buffer
	hevcExtra                  [2]*dma.Buffer
	hevcTranscoded             [2]*dma.Buffer
	slots                      [frameSlots]slot
	all                        []*dma.Buffer
}

// allocate gets a session's buffers.
func (p *params) allocate(a *dma.Allocator) (_ *buffers, err error) {
	b := &buffers{}
	get := func(to **dma.Buffer, size int) {
		if err != nil {
			return
		}
		var m *dma.Buffer
		if m, err = a.Alloc(alignUp(size, pageSize), pageSize); err == nil {
			*to = m
			b.all = append(b.all, m)
		}
	}
	get(&b.shared, sharedSize)
	get(&b.client, clientSize)
	get(&b.paramSets, paramSetSize)
	for i := 0; i < p.refs; i++ {
		get(&b.recon[i], p.recon().size)
		get(&b.colocated[i], p.colocatedSize()*5/4) // the engine writes past the size it is told
		get(&b.lowres[i], p.lowresSize())
	}
	for i := range b.search {
		get(&b.search[i], p.searchSize())
	}
	for i := 0; i < workSets; i++ {
		get(&b.rowInfo[i], p.rowInfoSize())
		get(&b.rowPixel[i], p.rowPixelSize())
		get(&b.rowData[i], p.rowDataSize())
		get(&b.rowFW[i], p.rowFWSize())
	}
	for i := 0; i < workSets; i++ {
		for j := 0; j < entropyPair; j++ {
			get(&b.entropy[i][j], p.entropySize())
			get(&b.entropyAux[i][j], p.entropySize())
		}
	}
	if p.codec == CodecHEVC {
		for i := 0; i < 2; i++ {
			get(&b.hevcExtra[i], p.hevcExtraSize())
			get(&b.hevcTranscoded[i], p.hevcTranscodedSize())
		}
	}
	for i := range b.slots {
		s := &b.slots[i]
		get(&s.coded, p.codedCap)
		get(&s.result, resultSize)
		get(&s.stats, p.statsSize())
	}
	for i := range b.slots {
		get(&b.slots[i].in, p.pictureSize())
	}
	if err != nil {
		b.free()
		return nil, err
	}
	return b, nil
}

func (b *buffers) free() {
	for _, m := range b.all {
		m.Free()
	}
	b.all = nil
}

// start fills in Start: the buffers, the rate control and the SPS and PPS.
func (p *params) start(c command, b *buffers, client uint32, token uint64) {
	c.header(cmdStart, client, token, subStart)
	surface := func(off int, m *dma.Buffer, size int) {
		c.p64(off, m.Bus)
		c.p32(off+8, uint32(size))
	}
	surface(0x40, b.shared, sharedSize)
	surface(0x50, b.client, clientSize)
	surface(0xfb30, b.paramSets, paramSetSize)
	r := p.recon()
	for bank := 0; bank < 2; bank++ {
		for i := 0; i < p.refs; i++ {
			at := 0x88 + bank*0x110 + i*0x10
			c.p64(at, b.recon[i].Bus+uint64(r.luma))
			c.p64(at+8, b.recon[i].Bus+uint64(r.lumaMeta))
			c.p64(0xf6b0+bank*0x88+i*8, b.colocated[i].Bus)
			c.p64(0x2a8+bank*0x88+i*8, b.lowres[i].Bus)
		}
		for i, m := range b.search {
			c.p64(0x3b8+bank*0x88+i*8, m.Bus)
		}
	}
	for i := range b.slots {
		c.p64(0x4b8+i*8, b.slots[i].coded.Bus)
		c.p32(0x558+i*4, uint32(p.codedCap))
		c.p64(0x5c0+i*8, b.slots[i].result.Bus)
		c.p32(0x660+i*4, resultSize)
	}
	for i := 0; i < workSets; i++ {
		c.p64(0xf7d0+i*8, b.rowInfo[i].Bus)
		c.p64(0xf7f0+i*8, b.rowPixel[i].Bus)
		c.p64(0xf810+i*8, b.rowData[i].Bus)
		c.p64(0xfed0+i*8, b.rowFW[i].Bus)
		for j := 0; j < entropyPair; j++ {
			for k, m := range []*dma.Buffer{b.entropy[i][j], b.entropyAux[i][j]} {
				n := 2*j + k
				c.p64(0xf830+n*0x20+i*8, m.Bus)
				c.p32(0xfa30+n*0x10+i*4, uint32(p.entropySize()))
			}
		}
	}

	c.p32(0x60, uint32(p.cw))
	c.p32(0x64, uint32(p.ch))
	maxMVs := 64
	if p.levelIDC >= 31 {
		maxMVs = 16
	} else if p.levelIDC == 30 {
		maxMVs = 32
	}
	c.p32(0x70, uint32(maxMVs))
	high := uint8(0)
	if p.profile == High {
		high = 1
	}
	c.p8(0xfce8, 1) // pixel packing
	c.p32(0xfcec, 2*uint32(high))
	c.p16(0xfcf0, 3) // skip mode
	c.p32(0xfd20, 8) // bits a sample
	c.p8(0xfd7d, 1)  // compressed reconstruction
	c.p32(0xfda4, 1) // parameter sets
	c.p32(0xfdac, 1) // slices
	c.p32(0xfdb4, uint32(p.h))
	c.p32(0xfeb4, 16) // input format: as the SPS says
	for i := 0; i < 4; i++ {
		c.p32(0xff04+4*i, 0xffffffff) // no second pass
	}
	c.p32(0xff24, 1)
	c.p32(0xff28, 1)
	c.p32(0xff34, uint32(p.gop))
	c.p32(0xff48, uint32(p.fpsDen))
	c.p32(0xff4c, uint32(p.fpsNum))
	if p.bitRate > 0 {
		c.p32(0xff50, 1) // firmware hardware rate control
		c.p32(0xff30, uint32(p.bitRate))
		c.p32(0xff88, uint32(p.minQP))
		c.p32(0xff8c, uint32(p.maxQP))
		c.p32(0xff90, uint32(p.minQP))
		c.p32(0xff94, uint32(p.maxQP))
		c.p32(0x105a8, 1)
		c.p32(0x10588, uint32(p.bitRate/4)) // 2x average over 1 s in bytes
		c.p32(0x10590, 1)
	} else {
		c.p32(0xff50, 2)  // constant QP
		c.p32(0xff8c, 51) // highest QP, twice
		c.p32(0xff94, 51)
	}
	for i := 0; i < 3; i++ {
		c.p32(0xffb4+4*i, uint32(p.qp))
	}
	if p.thrifty {
		// Grows the cost of P pictures' choices, by its effect a motion or
		// mode cost (lambda): 0x10 to 0x10000 make them ever cheaper,
		// 0x100 about right. Linux leaves it 0.
		c.p32(0xffa4, 0x100)
	}

	// SPS
	c.p32(0x105b4, uint32(p.profile))
	c.p32(0x105d0, uint32(p.levelIDC))
	c.p32(0x105d8, 1) // 4:2:0
	for i := 0; i < 6*16+6*64; i++ {
		c.p16(0x1060a+2*i, 16) // flat scaling lists
	}
	c.p32(0x109d0, 2) // picture order follows decoding order
	c.p32(0x109dc, uint32(p.refs-1))
	c.p32(0x109e4, uint32(p.cw/16-1))
	c.p32(0x109e8, uint32(p.ch/16-1))
	c.p32(0x109ec, 1)
	c.p32(0x109f0, 1)
	if p.ch != p.h {
		c.p8(0x10a40, 1)
		c.p32(0x10a50, uint32(p.ch-p.h)/2)
	}
	c.p8(0x10a54, 1) // the firmware writes the SPS
	// PPS
	if p.profile != Baseline {
		c.p32(0x10c68, 1) // CABAC
	}
	c.p8(0x10cb0, 1) // deblocking fields
	c.p8(0x10cb3, high)
	c.p8(0x10cd8, 1) // the firmware writes the PPS
	c.p32(0x10de8, 1)
}

// process fills in Process for picture n of the session, in slot n modulo
// the slots.
func (p *params) process(c command, b *buffers, client uint32, token uint64, n uint32, qp int) {
	p.processEx(c, b, client, token, n, qp, false)
}

func (p *params) processEx(c command, b *buffers, client uint32, token uint64, n uint32, qp int, forceKey bool) {
	at := int(n % frameSlots)
	s := &b.slots[at]
	c.header(cmdProcess, client, token, subProcess+uint32(at))

	pos := n % uint32(p.gop)
	cur, prev := int(n)%p.refs, int(n-1)%p.refs
	key := pos == 0 || forceKey

	// The slice header, which starts with its own size.
	slice := c[0x40 : 0x40+stateSize]
	slice.p32(0x000, stateSize)
	slice.p32(0x004, 1) // nal_ref_idc
	if key {
		slice.p32(0x008, 5) // nal_unit_type
		slice.p32(0x010, 2) // slice_type I
		slice.p8(0x022, 1)
	} else {
		slice.p32(0x008, 1)
		slice.p32(0x040, 1)
	}
	slice.p32(0x01c, pos&15)                // frame_num
	slice.p32(0x024, 1^(n/uint32(p.gop))&1) // idr_pic_id
	slice.p32(0x028, 2*pos&0xff)            // pic_order_cnt_lsb
	slice.p8(0x03c, 1)                      // direct_spatial_mv_pred
	slice.p32(0x050, uint32(int32(qp)-26))  // slice_qp_delta
	slice.p32(0x980, 0xffffffff)            // automatic variance

	c.p32(0x9c8, 0xf68) // the picture structure's size
	if p.bitRate > 0 {
		c.p32(0x9d0, uint32(p.bitRate))
		c.p32(0x9d8, 1)
		c.p32(0x9e0, uint32(p.bitRate/4))
		c.p32(0x9e8, 1)
	}
	c.p32(0x9d4, p.fpsInt())
	c.p64(0x9f0, double(p.fpsNum, p.fpsDen))
	c.p32(0x1000, 0xffffffff)
	c.p32(0x108c, 0xffff)
	c.p32(0x1098, 100)
	if n == 0 {
		c.p8(0x10a0, 1)
	}
	if forceKey {
		c.p32(0x10b4, 1)
	}

	r := p.recon()
	picture := func(i int, luma, lumaMeta, chroma, chromaMeta int) {
		base := b.recon[i].Bus
		c.p64(luma, base+uint64(r.luma))
		c.p64(lumaMeta, base+uint64(r.lumaMeta))
		c.p64(chroma, base+uint64(r.chroma))
		c.p64(chromaMeta, base+uint64(r.chromaMeta))
	}
	if !key {
		picture(prev, 0x10c0, 0x10e0, 0x1100, 0x1120)
		c.p64(0x1140, b.lowres[prev].Bus)
	}
	picture(cur, 0x1260, 0x1268, 0x1270, 0x1278)
	c.p64(0x1280, b.colocated[cur].Bus)

	c.p64(0x1288, s.in.Bus)
	c.p32(0x1290, uint32(p.w))
	c.p64(0x1298, s.in.Bus+uint64(p.w*p.h))
	c.p32(0x12a0, uint32(p.w))
	c.p64(0x12b8, s.stats.Bus)
	c.p32(0x132c, uint32(p.w))
	c.p32(0x1330, uint32(p.h))
	for i := 0; i < workSets; i++ {
		c.p64(0x1348+i*8, b.rowInfo[i].Bus)
		c.p64(0x1368+i*8, b.rowPixel[i].Bus)
		c.p64(0x1388+i*8, b.rowData[i].Bus)
		c.p64(0x13a8+i*8, b.rowFW[i].Bus)
	}
	c.p32(0x15cc, uint32(at))
	c.p64(0x15d0, s.coded.Bus)
	c.p64(0x15d8, s.result.Bus)
	c.p32(0x15e0, uint32(p.codedCap))
	c.p64(0x15e8, b.lowres[cur].Bus)
	for i, m := range b.search {
		c.p64(0x15f0+i*8, m.Bus)
	}
	c.p32(0x1670, n)
	if key {
		c.p32(0x1674, typeIDR)
	} else {
		c.p32(0x1674, typeP)
	}
	c.p64(0x1680, uint64(n)*p.fpsDen*timescale/p.fpsNum)
	c.p64(0x1688, timescale)
}

// startHEVC encodes the 6070.11.1 HEVC Start command (0x32dc8 bytes) using
// the verified register layout offsets for firmware 6070.11.1.
func (p *params) startHEVC(c command, b *buffers, client uint32, token uint64) {
	c.headerCodec(cmdStartHEVC, CodecHEVC, client, token, subStart)
	surface := func(off int, m *dma.Buffer, size int) {
		c.p64(off, m.Bus)
		c.p32(off+8, uint32(size))
	}
	surface(0x40, b.shared, sharedSize)
	surface(0x50, b.client, clientSize)
	surface(0xfb30, b.paramSets, paramSetSize)
	for i := 0; i < 2; i++ {
		if b.hevcTranscoded[i] != nil {
			c.p64(0x5a8+i*8, b.hevcTranscoded[i].Bus)
		}
		if b.hevcExtra[i] != nil {
			c.p64(0xfcc8+i*8, b.hevcExtra[i].Bus)
		}
	}
	c.p32(0x5b8, uint32(p.hevcTranscodedSize()))
	r := p.recon()
	for bank := 0; bank < 2; bank++ {
		for i := 0; i < p.refs; i++ {
			at := 0x88 + bank*0x110 + i*0x10
			c.p64(at, b.recon[i].Bus+uint64(r.luma))
			c.p64(at+8, b.recon[i].Bus+uint64(r.lumaMeta))
			c.p64(0xf6b0+bank*0x88+i*8, b.colocated[i].Bus)
			c.p64(0x2a8+bank*0x88+i*8, b.lowres[i].Bus)
		}
		for i, m := range b.search {
			c.p64(0x3b8+bank*0x88+i*8, m.Bus)
		}
	}
	for i := range b.slots {
		c.p64(0x4b8+i*8, b.slots[i].coded.Bus)
		c.p32(0x558+i*4, uint32(p.codedCap))
		c.p64(0x5c0+i*8, b.slots[i].result.Bus)
		c.p32(0x660+i*4, resultSize)
	}
	for i := 0; i < workSets; i++ {
		c.p64(0xf7d0+i*8, b.rowInfo[i].Bus)
		c.p64(0xf7f0+i*8, b.rowPixel[i].Bus)
		c.p64(0xf810+i*8, b.rowData[i].Bus)
		c.p64(0xfed0+i*8, b.rowFW[i].Bus)
	}
	for set := 0; set < hevcEntropySets; set++ {
		for tile := 0; tile < workSets; tile++ {
			main, aux := 2*tile, 2*tile+1
			c.p64(0xf830+main*0x20+set*8, b.entropy[tile][set].Bus)
			c.p32(0xfa30+main*0x10+set*4, uint32(p.entropySize()))
			c.p64(0xf830+aux*0x20+set*8, b.entropyAux[tile][set].Bus)
			c.p32(0xfa30+aux*0x10+set*4, uint32(p.entropySize()))
		}
	}

	c.p32(0x60, uint32(p.cw))
	c.p32(0x64, uint32(p.ch))
	c.p8(0xfce8, 1) // pixel packing
	c.p32(0xfd10, 0xffff)
	c.p32(0xfd1c, 0xffffffff)
	c.p32(0xfd20, 8)
	c.p32(0xfd2c, uint32(p.refs-1))
	c.p8(0xfd7d, 1) // compressed reconstruction
	c.p32(0xfda4, 1)
	c.p32(0xfdac, 1)
	c.p32(0xfdb4, uint32(p.ch))
	c.p32(0xfeb4, 16)
	c.p32(0xff24, 1)
	c.p32(0xff28, 1)
	c.p32(0xff34, uint32(p.gop))
	c.p32(0xff48, uint32(p.fpsDen))
	c.p32(0xff4c, uint32(p.fpsNum))
	if p.bitRate > 0 {
		c.p32(0xfcd8, 0x736) // rc_flags
		c.p32(0xfcec, 30)    // rc_310
		c.p32(0xff50, 1)
		c.p32(0xff30, uint32(p.bitRate))
		c.p32(0xff88, uint32(p.minQP))
		c.p32(0xff8c, uint32(p.maxQP))
		c.p32(0xff90, uint32(p.minQP))
		c.p32(0xff94, uint32(p.maxQP))
		c.p32(0x105a8, 1)
		c.p32(0x10588, uint32(p.bitRate/4))
		c.p32(0x10590, 1)
	} else {
		c.p32(0xff50, 2)
		c.p32(0xff8c, 51)
		c.p32(0xff94, 51)
	}
	for i := 0; i < 3; i++ {
		c.p32(0xffb4+4*i, uint32(p.qp))
	}

	// VPS
	c.p8(0x105b8, 1) // base_layer_internal
	c.p8(0x105b9, 1) // base_layer_available
	c.p8(0x105c4, 1) // temporal_id_nesting
	c.p32(0x105d0, uint32(p.profile))
	c.p8(0x105d4+1, 1) // profile_compatibility_flag (8-bit Main)
	c.p8(0x105d4+2, 1)
	c.p8(0x105f4+0, 1) // hevc_8bit_a
	c.p8(0x105f4+2, 1)
	c.p8(0x105f4+3, 1)
	c.p32(0x10604, uint32(p.levelIDC))
	c.p8(0x10c28, 1)
	c.p32(0x10c2c, uint32(p.refs-1)) // hevc_vps_max_dec_buffering
	c.p32(0x10c4c, 0)                // num_reorder_pics

	// SPS
	c.p8(0x246a0, 1)
	c.p32(0x246ac, uint32(p.profile))
	c.p8(0x246b0+1, 1) // hevc_compat_b
	c.p8(0x246b0+2, 1)
	c.p8(0x246d0+0, 1) // hevc_8bit_b
	c.p8(0x246d0+2, 1)
	c.p8(0x246d0+3, 1)
	c.p32(0x246e0, uint32(p.levelIDC))
	c.p32(0x248c8, 1) // 4:2:0
	c.p32(0x248d0, uint32(p.cw))
	c.p32(0x248d4, uint32(p.ch))
	c.p32(0x248d8, uint32(divUp(p.cw, 32))) // 32x32 CTB on t6000
	c.p32(0x248dc, uint32(divUp(p.ch, 32)))
	if p.ch != p.h {
		c.p8(0x248e0, 1)
		c.p32(0x248f0, uint32(p.ch-p.h)/2)
	}
	c.p32(0x248f4, 0) // bit_depth_luma_minus8
	c.p32(0x248f8, 0) // bit_depth_chroma_minus8
	c.p32(0x248fc, 4) // log2_max_pic_order_cnt_lsb_minus4
	c.p8(0x24900, 1)
	c.p32(0x24904, uint32(p.refs-1)) // hevc_dpb_minus1
	c.p32(0x24958, 0)                // log2_min_luma_coding_block_size_minus3 (8x8)
	c.p32(0x2495c, 2)                // log2_diff_max_min_luma_coding_block_size (32x32)
	c.p32(0x24960, 0)                // log2_min_transform_block_size_minus2 (4x4)
	c.p32(0x24964, 3)                // log2_diff_max_min_transform_block_size (32x32)
	c.p32(0x24968, 1)                // max_transform_hierarchy_depth_inter
	c.p32(0x2496c, 0)                // max_transform_hierarchy_depth_intra
	c.p8(0x2621d, 1)                 // sample_adaptive_offset_enabled
	c.p8(0x262b8, 0)                 // sps_temporal_mvp_enabled
	c.p8(0x26375, 1)                 // firmware writes SPS header

	// PPS
	c.p32(0x2849c, 0) // init_qp_minus26
	c.p8(0x284a2, 0)  // cu_qp_delta_enabled
	c.p32(0x284a4, 0) // diff_cu_qp_delta_depth
	c.p8(0x284ed, 1)  // entropy_coding_sync_enabled (WPP)
	c.p8(0x28cfe, 1)  // deblocking_filter_control_present
	c.p8(0x2a60c, 1)  // firmware writes PPS header

	// Short-term RPS list (4 low-delay sets: {-1})
	c.p32(0x2cfbc, 4)
	for i := 0; i < 4; i++ {
		entry := 0x2cfbc + 4 + i*0x164
		c.p32(entry+0x030, 1)          // num_negative_pics
		c.p16(entry+0x038, 0)          // delta_poc_s0_minus1[0]
		c.p8(entry+0x058, 1)           // used_by_curr_pic_s0_flag[0]
		c.p32(entry+0x0b8, 1)          // NumNegativePics
		c.p8(entry+0x0c0, 1)           // UsedByCurrPicS0[0]
		c.p32(entry+0x0e0, 0xffffffff) // DeltaPocS0[0] = -1
		c.p32(entry+0x160, 1)          // NumDeltaPocs
	}
	c.p32(0x32d9c, 1) // sve_count
}

// processHEVC encodes the 6070.11.1 HEVC Process command (0x6838 bytes).
func (p *params) processHEVC(c command, b *buffers, client uint32, token uint64, n uint32, qp int, forceKey bool) {
	at := int(n % frameSlots)
	s := &b.slots[at]
	c.headerCodec(cmdProcessHEVC, CodecHEVC, client, token, subProcess+uint32(at))

	pos := n % uint32(p.gop)
	cur, prev := int(n)%p.refs, int(n-1)%p.refs
	key := pos == 0 || forceKey

	// Retained HEVC slice object at +0x40.
	slice := c[0x40 : 0x40+hevcSliceBytes]
	slice.p32(0x000, hevcSliceBytes)
	slice.p8(0x00c, 1) // first_slice_segment_in_pic_flag
	slice.p32(0x010, 0)
	slice.p32(0x028, pos&0xff) // slice_pic_order_cnt_lsb
	slice.p8(0x11c, 0)         // slice_temporal_mvp_enabled_flag
	slice.p8(0x11d, 1)         // slice_sao_luma_flag
	slice.p8(0x11e, 1)         // slice_sao_chroma_flag
	slice.p8(0x11f, 0)         // num_ref_idx_active_override_flag
	slice.p8(0x1aa, 1)         // collocated_from_l0_flag
	slice.p32(0x3d4, 3)        // five_minus_max_num_merge_cand
	slice.p8(0x43c, 0)         // loop_filter_across_slices_enabled_flag
	slice.p32(0x54c, 0xffffffff)
	slice.p32(0x550, 0xffffffff)

	// Per-slot slice-header destination table (256 x 0x400 inside s.stats).
	for i := 0; i < hevcShdrEntries; i++ {
		c.p64(0x5a8+8*i, s.stats.Bus+uint64(i*hevcShdrStride))
	}

	c.p32(0x55b0, 0xf68) // picture structure size
	if p.bitRate > 0 {
		c.p32(0x55b8, uint32(p.bitRate))
		c.p32(0x55c0, 1)
		c.p32(0x55c8, uint32(p.bitRate/4))
		c.p32(0x55d0, 1)
	}
	c.p32(0x55bc, p.fpsInt())
	c.p64(0x55d8, double(p.fpsNum, p.fpsDen))
	if n == 0 {
		c.p8(0x5c88, 1) // first_process
	}
	if forceKey {
		c.p32(0x5c9c, 1)
	}
	r := p.recon()
	picture := func(i int, luma, lumaMeta, chroma, chromaMeta int) {
		base := b.recon[i].Bus
		c.p64(luma, base+uint64(r.luma))
		c.p64(lumaMeta, base+uint64(r.lumaMeta))
		c.p64(chroma, base+uint64(r.chroma))
		c.p64(chromaMeta, base+uint64(r.chromaMeta))
	}
	if !key {
		picture(prev, 0x5ca8, 0x5cc8, 0x5ce8, 0x5d08)
		c.p64(0x5d28, b.lowres[prev].Bus)
	}
	picture(cur, 0x5e48, 0x5e50, 0x5e58, 0x5e60)
	c.p64(0x5e68, b.colocated[cur].Bus)

	c.p64(0x5e70, s.in.Bus)
	c.p32(0x5e78, uint32(p.w))
	c.p64(0x5e80, s.in.Bus+uint64(p.w*p.h))
	c.p32(0x5e88, uint32(p.w))
	c.p32(0x5f14, uint32(p.w))
	c.p32(0x5f18, uint32(p.h))
	for i := 0; i < workSets; i++ {
		c.p64(0x5f30+i*8, b.rowInfo[i].Bus)
		c.p64(0x5f50+i*8, b.rowPixel[i].Bus)
		c.p64(0x5f70+i*8, b.rowData[i].Bus)
		c.p64(0x5f90+i*8, b.rowFW[i].Bus)
	}
	c.p32(0x61b4, uint32(at))
	c.p64(0x61b8, s.coded.Bus)
	c.p64(0x61c0, s.result.Bus)
	c.p32(0x61c8, uint32(p.codedCap))
	c.p64(0x61d0, b.lowres[cur].Bus)
	for i, m := range b.search {
		c.p64(0x61d8+i*8, m.Bus)
	}
	c.p32(0x6258, n)
	if key {
		c.p32(0x625c, typeIDR)
	} else {
		c.p32(0x625c, typeP)
	}
	c.p64(0x6268, uint64(n)*p.fpsDen*timescale/p.fpsNum)
	c.p64(0x6270, timescale)
	c.p32(0x6504, 0) // use SPS short-term RPS sets
	c.p8(0x6515, 1)  // single transcoder
	if !key {
		c.p8(0x6524, 1)   // short_term_ref_pic_set_sps_flag
		c.p32(0x6524+4, 0) // short_term_ref_pic_set_idx
	}
	_ = qp
}
