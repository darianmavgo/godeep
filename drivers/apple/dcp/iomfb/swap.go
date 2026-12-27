package iomfb

import "image"

// The swap_submit request for firmware 13.x (packed, little-endian), with
// its layout worked out from Asahi's iomfb_template.h and iomfb_plane.h for
// DCP_FW_VER 13.3.0. Offsets are checked by tests against the field sizes.
const (
	SwapSurfaces = 4 // surfaces per swap (planes); apple,iomfb-surfaces says which work
	surf2Count   = 5

	swapSize    = 0x468 // struct dcp_swap
	surfaceBase = 509   // struct dcp_surface
	surfaceSize = surfaceBase + 47
	rectSize    = 16

	// struct dcp_swap fields
	swSwapID        = 0x50
	swSurfIDs       = 0x54
	swSrcRect       = 0x64
	swSurfFlags     = 0xa4
	swDstRect       = 0xc4
	swSwapEnabled   = 0x104
	swSwapCompleted = 0x108
	swBgColor       = 0x10c
	swTS1, swTS2    = 0x00, 0x08
	swTS3           = 0x30
	swBLUnk         = 0x2e7
	swBLValue       = 0x2ef
	swBLPower       = 0x2f3

	// struct dcp_surface fields
	sfPremultiplied = 2
	sfPlaneCnt      = 3
	sfPlaneCnt2     = 7
	sfFormat        = 11
	sfXferFunc      = 19
	sfColorspace    = 20
	sfStride        = 21
	sfPixSize       = 25
	sfPelW          = 27
	sfPelH          = 28
	sfWidth         = 33
	sfHeight        = 37
	sfBufSize       = 41
	sfSurfaceID     = 53
	sfHasComp       = 81
	sfPlanes        = 89 // 3 x dcp_plane_info (80 bytes)
	sfHasPlanes     = 329
	sfHasComprInfo  = 493
	planeInfoSize   = 80

	// struct dcp_plane_info fields
	piWidth      = 0
	piHeight     = 4
	piStride     = 16
	piSize       = 20
	piTileSize   = 24
	piTileW      = 26
	piTileH      = 27
	piAddressFmt = 41

	// struct dcp_swap_submit_req (13.x)
	ssSurf       = swapSize
	ssSurfIOVA   = ssSurf + SwapSurfaces*surfaceSize
	ssUnkU64A    = ssSurfIOVA + 8*SwapSurfaces
	ssSurf2      = ssUnkU64A + 8*SwapSurfaces
	ssSurf2IOVA  = ssSurf2 + surf2Count*surfaceSize
	ssUnkBool    = ssSurf2IOVA + 8*surf2Count
	ssUnkDouble  = ssUnkBool + 1
	ssUnkU64     = ssUnkDouble + 8
	ssUnkBool2   = ssUnkU64 + 8
	ssClear      = ssUnkBool2 + 1
	ssUnkU32Ptr  = ssClear + 4
	ssSwapNull   = ssUnkU32Ptr + 4
	ssSurfNull   = ssSwapNull + 1
	ssSurf2Null  = ssSurfNull + SwapSurfaces
	ssOutNull    = ssSurf2Null + surf2Count
	ssU32PtrNull = ssOutNull + 1
	ssU32OutNull = ssU32PtrNull + 1

	SwapSubmitReqSize  = ssU32OutNull + 1 + 1 // + padding[1]
	swapSubmitRespSize = 1 + 4 + 4 + 3        // {u8 unkoutbool; u32 unkU32out; u32 ret; pad[3]}

	// SetBackground in swap_enabled: also paint BgColor where no surface is.
	SetBackground = 1 << 31
)

// DCP pixel formats (fourcc, stored little-endian).
// Linux's fourcc_code(a, b, c, d) is a | b<<8 | c<<16 | d<<24.
const (
	FormatBGRA uint32 = 'A' | 'R'<<8 | 'G'<<16 | 'B'<<24 // DRM XRGB8888: B, G, R, X bytes in memory
	FormatRGBA uint32 = 'A' | 'B'<<8 | 'G'<<16 | 'R'<<24 // DRM XBGR8888
	FormatL10R uint32 = 'r' | '0'<<8 | '1'<<16 | 'l'<<24 // DRM XRGB2101010 (m1n1's framebuffer)

	colorspaceNative = 12
	xferSDR          = 13

	// Exported transfer-function and colorspace values for HDR/EDR surfaces.
	XferSDR          uint8 = 13
	XferPQ           uint8 = 16
	XferHLG          uint8 = 18
	ColorspaceBT2020 uint8 = 9
	ColorspaceNative uint8 = 12
	ColorspaceP3     uint8 = 12
)

// Surface is one plane of a swap: a linear buffer at IOVA in the display
// DART, its source rectangle and where it goes on the panel (panel rows
// include the notch: y = 0 is the top row beside it).
type Surface struct {
	ID         uint32 // nonzero, stable per plane
	IOVA       uint64
	Format     uint32
	Width      int
	Height     int
	Stride     int // bytes per row
	Src, Dst   image.Rectangle
	Opaque     bool  // not premultiplied
	XferFunc   uint8 // 0 defaults to XferSDR
	Colorspace uint8 // 0 defaults to ColorspaceNative
}

// Swap describes one swap_submit.
type Swap struct {
	ID         uint32
	Surfaces   [SwapSurfaces]*Surface // nil: unchanged (bit off) unless Clear
	Clear      uint32                 // surfaces to switch off this swap (bitmask)
	Background bool                   // paint BgColor behind the surfaces
	BgColor       uint32                 // 0xAARRGGBB
	Brightness    uint32                 // backlight DAC value (NitsToDAC)
	SetBrightness bool                   // true: encode Brightness even when 0 (MinNits)
	Timestamps    bool                   // the 120 Hz hint (Linux sets ts1..3 to 120)
}

func putRect(b []byte, r image.Rectangle) {
	le.PutUint32(b, uint32(r.Min.X))
	le.PutUint32(b[4:], uint32(r.Min.Y))
	le.PutUint32(b[8:], uint32(r.Dx()))
	le.PutUint32(b[12:], uint32(r.Dy()))
}

// SwapSubmitReq encodes s as a swap_submit request.
func SwapSubmitReq(s Swap) []byte {
	b := make([]byte, SwapSubmitReqSize)
	le.PutUint32(b[swSwapID:], s.ID)
	var enabled uint32 = s.Clear
	for i := range SwapSurfaces {
		b[ssSurfNull+i] = 1
	}
	for i := range surf2Count {
		b[ssSurf2Null+i] = 1
	}
	b[ssU32PtrNull], b[ssU32OutNull] = 1, 1
	for i, sf := range s.Surfaces {
		if sf == nil {
			continue
		}
		enabled |= 1 << i
		b[ssSurfNull+i] = 0
		le.PutUint32(b[swSurfIDs+4*i:], sf.ID)
		putRect(b[swSrcRect+rectSize*i:], sf.Src)
		putRect(b[swDstRect+rectSize*i:], sf.Dst)
		le.PutUint64(b[ssSurfIOVA+8*i:], sf.IOVA)
		putSurface(b[ssSurf+surfaceSize*i:], sf)
	}
	if s.Background {
		enabled |= SetBackground
		le.PutUint32(b[swBgColor:], s.BgColor)
	}
	le.PutUint32(b[swSwapEnabled:], enabled)
	le.PutUint32(b[swSwapCompleted:], enabled)
	if s.Timestamps {
		le.PutUint64(b[swTS1:], 120)
		le.PutUint64(b[swTS2:], 120)
		le.PutUint64(b[swTS3:], 120)
	}
	if s.SetBrightness || s.Brightness != 0 {
		le.PutUint64(b[swBLUnk:], 1)
		le.PutUint32(b[swBLValue:], s.Brightness)
		b[swBLPower] = 0x40
	}
	return b
}

func putSurface(b []byte, s *Surface) {
	if !s.Opaque {
		b[sfPremultiplied] = 1
	}
	le.PutUint32(b[sfPlaneCnt:], 1)
	le.PutUint32(b[sfPlaneCnt2:], 1)
	le.PutUint32(b[sfFormat:], s.Format)
	xfer := s.XferFunc
	if xfer == 0 {
		xfer = xferSDR
	}
	cs := s.Colorspace
	if cs == 0 {
		cs = colorspaceNative
	}
	b[sfXferFunc] = xfer
	b[sfColorspace] = cs
	le.PutUint32(b[sfStride:], uint32(s.Stride))
	le.PutUint16(b[sfPixSize:], 1)
	b[sfPelW], b[sfPelH] = 1, 1
	le.PutUint32(b[sfWidth:], uint32(s.Width))
	le.PutUint32(b[sfHeight:], uint32(s.Height))
	size := uint32(s.Stride * s.Height)
	le.PutUint32(b[sfBufSize:], size)
	le.PutUint32(b[sfSurfaceID:], s.ID)
	le.PutUint64(b[sfHasComp:], 1)
	le.PutUint64(b[sfHasPlanes:], 1)
	le.PutUint64(b[sfHasComprInfo:], 1)
	p := b[sfPlanes:]
	le.PutUint32(p[piWidth:], uint32(s.Width))
	le.PutUint32(p[piHeight:], uint32(s.Height))
	le.PutUint32(p[piStride:], uint32(s.Stride))
	le.PutUint32(p[piSize:], size)
	le.PutUint16(p[piTileSize:], 1)
	p[piTileW], p[piTileH] = 1, 1
	p[piAddressFmt] = 0 // linear
}

// SwapSubmitRet reads swap_submit's ret.
func SwapSubmitRet(out []byte) uint32 {
	if len(out) < 9 {
		return 0
	}
	return le.Uint32(out[5:])
}
