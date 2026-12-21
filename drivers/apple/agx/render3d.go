package agx

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"image/color"
	"math"
	"sync"
	"time"

	"godeep/drivers/apple/agx/fw"
)

// Stage 5 Apple AGX 3D Render / Tiler Pipeline Foundation.
//
// Firmware ABI ported from Asahi Linux's drivers/gpu/drm/asahi (buffer.rs,
// queue/render.rs, fw/vertex.rs, fw/fragment.rs — MIT) and hardware descriptor
// encodings from Mesa's src/asahi/genxml/cmdbuf.xml (MIT).

// TVB (Tiled Vertex Buffer) / Buffer Manager geometry constants (Asahi: buffer.rs).
const (
	TVBPageShift     = 15
	TVBPageSize      = 1 << TVBPageShift // 32 KiB per TVB page
	TVBPagesPerBlock = 4                 // 4 pages = 128 KiB per TVB block
	TVBBlockSize     = TVBPageSize * TVBPagesPerBlock
	TVBInitBlocks    = 8
	TVBMaxBlocks     = 64
	TVBMaxPages      = TVBMaxBlocks * TVBPagesPerBlock

	// Standard 1× MSAA centered sample positions: (0.5, 0.5) = 0x88 per byte.
	DefaultPPPMultisampleCtl uint64 = 0x8888_8888_8888_8888

	// Default tile dimensions for 32-bit BGRA8888, 1× MSAA.
	TileWidth  uint32 = 32
	TileHeight uint32 = 32

	// Hardware VDM (Vertex Data Master) block types (Mesa: cmdbuf.xml).
	VDMBlockBarrier         uint32 = 0
	VDMBlockPPPStateUpdate  uint32 = 1
	VDMBlockVDMStateUpdate  uint32 = 2
	VDMBlockIndexList       uint32 = 3
	VDMBlockStreamLink      uint32 = 4
	VDMBlockStreamTerminate uint32 = 5

	// VDM primitive topologies (Mesa: cmdbuf.xml enum "Primitive").
	VDMPrimTriangles uint32 = 6

	// USC texture/PBE control tag (Mesa: cmdbuf.xml enum "USC Control").
	uscTagTexture = 0x5d

	// PBE (Pixel Backend) constants for linear BGRA8888 (Mesa: cmdbuf.xml).
	pbeDim2D        uint32 = 2
	pbeLayoutLinear uint32 = 0
	pbeChanR8G8B8A8 uint32 = 0x38
	pbeTypeUNORM    uint32 = 0
)

// RenderJob describes a 3D vertex/tiler + fragment render pass into a linear
// BGRA8888 color target mapped in VM (Stage 5).
type RenderJob struct {
	VM          *VM
	Width       uint32
	Height      uint32
	ColorVA     uint64
	ColorStride uint32
	ClearColor  color.RGBA
	VertexCount uint32 // 0 = clear-only pass (empty VDM stream + BG clear + EOT store)
	VDMBaseVA   uint64 // optional explicit VDM control stream VA (0 = build automatically)
	BGShader    Shader // optional override for background clear shader
	EOTShader   Shader // optional override for end-of-tile store shader
}

// RenderResult reports timing and stamp info from a completed 3D render pass.
type RenderResult struct {
	VtxStamp    uint32
	FragStamp   uint32
	VtxStartTS  uint64
	VtxEndTS    uint64
	FragStartTS uint64
	FragEndTS   uint64
	Duration    time.Duration
}

// Minimal Stage 5 fragment/EOT shaders (`stop` + 8× `trap` footer).
// Ready to be expanded with full G13 `st_tile` / tile-buffer ISA in Stage 5b.
var (
	ShaderBGClear = Shader{
		Name:            "bg_clear",
		Code:            buildShaderNop(),
		ThreadsPerGroup: [3]uint32{1, 1, 1},
		Registers:       8,
		UniformHalfs:    8, // 4× float32 RGBA clear color (16 bytes = 8 half-regs)
	}
	ShaderEOTStore = Shader{
		Name:            "eot_store",
		Code:            buildShaderNop(),
		ThreadsPerGroup: [3]uint32{1, 1, 1},
		Registers:       8,
		UniformHalfs:    0,
	}
)

// --- Tiling & Macro-tile Geometry (Asahi: queue/render.rs) ---

// TilingConfig holds derived AGX tile and macro-tile parameters for a
// framebuffer of (Width × Height) pixels.
type TilingConfig struct {
	Width            uint32
	Height           uint32
	Layers           uint32
	Samples          uint32
	TileW            uint32
	TileH            uint32
	TilesX           uint32
	TilesY           uint32
	TilesPerMTileX   uint32
	TilesPerMTileY   uint32
	TilesPerMTile    uint32
	RgnSize          uint32
	TEScreen         uint32
	TEMTile1         uint32
	TEMTile2         uint32
	TPCStride        uint32
	TPCSize          uint32
	MTileStrideDW    uint64
	TileCounts       uint32
	UTileConfig      uint32
	TileConfig       uint64
	TIBBlocks        uint32
	ISPMergeUpperX   float32
	ISPMergeUpperY   float32
	TVBTilemapSize   uint32
	TVBHeapMetaSize  uint32
	TVBLayerMetaSize uint32
	AuxFBSize        uint32
}

func alignUp32(v, a uint32) uint32 {
	if a <= 1 {
		return v
	}
	return (v + a - 1) &^ (a - 1)
}

func u64(v uint64) int64 { return int64(v) }

// ComputeTilingConfig computes the AGX tiler, macro-tile, TPC, and TVB sizes
// for a 32-bit BGRA8888 render target (Asahi: queue/render.rs TileInfo::new).
func ComputeTilingConfig(width, height, layers, samples uint32) (TilingConfig, error) {
	if width == 0 || height == 0 || width > 16384 || height > 16384 {
		return TilingConfig{}, fmt.Errorf("agx: invalid render dimensions %dx%d", width, height)
	}
	if layers == 0 {
		layers = 1
	}
	if samples == 0 {
		samples = 1
	}
	if samples != 1 && samples != 2 && samples != 4 {
		return TilingConfig{}, fmt.Errorf("agx: unsupported MSAA sample count %d", samples)
	}

	tileW, tileH := TileWidth, TileHeight
	tilesX := (width + tileW - 1) / tileW
	tilesY := (height + tileH - 1) / tileH

	// AGX divides the screen into 4×4 macro-tiles; each macro-tile dimension is
	// rounded up to a multiple of 4 tiles (minimum 4).
	mtileX := alignUp32((tilesX+3)/4, 4)
	if mtileX < 4 {
		mtileX = 4
	}
	mtileY := alignUp32((tilesY+3)/4, 4)
	if mtileY < 4 {
		mtileY = 4
	}
	tilesPerMTile := mtileX * mtileY

	teScreen := ((tilesY - 1) << 12) | (tilesX - 1)
	teMTile1 := mtileX | ((2 * mtileX) << 9) | ((3 * mtileX) << 18)
	teMTile2 := mtileY | ((2 * mtileY) << 9) | ((3 * mtileY) << 18)

	// Tail Pointer Cache (TPC): 8 bytes per tile × tilesPerMTile × 16 macro-tiles.
	tpcStride := tilesPerMTile * 8
	tpcSize := alignUp32(16*tpcStride*layers, PageSize)

	// Region header size in 64-byte blocks (1 block = 64 bytes for 1 layer).
	rgnSize := alignUp32(tilesPerMTile*4, 64) / 64

	// TVB tilemap holds 16 macro-tiles × rgnSize × 64 bytes per layer.
	mtileStrideBytes := rgnSize * 64
	tvbTilemapSize := alignUp32(16*mtileStrideBytes*layers, PageSize)

	// Tile Image Block (TIB) allocation for 1× BGRA8888 (4 bytes/pixel × 32×32 = 4 KiB -> 1 block).
	tibBlocks := uint32(1) * samples
	tileConfig := uint64(0)

	return TilingConfig{
		Width:            width,
		Height:           height,
		Layers:           layers,
		Samples:          samples,
		TileW:            tileW,
		TileH:            tileH,
		TilesX:           tilesX,
		TilesY:           tilesY,
		TilesPerMTileX:   mtileX,
		TilesPerMTileY:   mtileY,
		TilesPerMTile:    tilesPerMTile,
		RgnSize:          rgnSize,
		TEScreen:         teScreen,
		TEMTile1:         teMTile1,
		TEMTile2:         teMTile2,
		TPCStride:        tpcStride,
		TPCSize:          tpcSize,
		MTileStrideDW:    uint64(mtileStrideBytes / 4),
		TileCounts:       (tilesY << 12) | tilesX,
		UTileConfig:      0, // 32×32 microtiles
		TileConfig:       tileConfig,
		TIBBlocks:        tibBlocks,
		ISPMergeUpperX:   float32(width),
		ISPMergeUpperY:   float32(height),
		TVBTilemapSize:   tvbTilemapSize,
		TVBHeapMetaSize:  0x1000,
		TVBLayerMetaSize: 0x1000,
		AuxFBSize:        alignUp32(tilesX*tilesY*64, PageSize),
	}, nil
}

// FillTilingParameters populates vertex.TilingParameters from tc
// (Asahi: queue/render.rs).
func FillTilingParameters(L fw.Layouts, dst []byte, tc TilingConfig, pppCtrl, helperCfg uint32) {
	w := L.Writer("vertex.TilingParameters", dst)
	w.Set("rgn_size", int64(tc.RgnSize))
	w.Set("unk_4", 0x88)
	w.Set("ppp_ctrl", int64(pppCtrl))
	w.Set("x_max", int64(tc.Width-1))
	w.Set("y_max", int64(tc.Height-1))
	w.Set("te_screen", int64(tc.TEScreen))
	w.Set("te_mtile1", int64(tc.TEMTile1))
	w.Set("te_mtile2", int64(tc.TEMTile2))
	w.Set("tiles_per_mtile", int64(tc.TilesPerMTile))
	w.Set("tpc_stride", int64(tc.TPCStride))
	w.Set("unk_24", 0x100)
	w.Set("unk_28", 0xe000)
	w.Set("helper_cfg", int64(helperCfg))
}

// --- TVB / Buffer Manager Encoders (Asahi: buffer.rs) ---

// BufferInfoArgs holds the GPU VAs and pool limits for FillBufferInfo.
type BufferInfoArgs struct {
	PageListVA  uint64
	BlockListVA uint64
	BlockCtlVA  uint64
	CounterVA   uint64
	InitBlocks  uint32
	MaxBlocks   uint32
}

// InitBlockControl initializes a buffer.BlockControl struct with the initial
// block count.
func InitBlockControl(L fw.Layouts, dst []byte, initBlocks uint32) {
	w := L.Writer("buffer.BlockControl", dst)
	w.Set("total", int64(initBlocks))
	w.Set("wptr", int64(initBlocks))
	w.Set("unk", 0)
}

// FillBufferInfo populates a buffer.Info firmware structure for a TVB pool
// (Asahi: buffer.rs Buffer::new).
func FillBufferInfo(L fw.Layouts, dst []byte, a BufferInfoArgs) {
	initPages := a.InitBlocks * TVBPagesPerBlock
	maxPages := a.MaxBlocks * TVBPagesPerBlock

	w := L.Writer("buffer.Info", dst)
	w.Set("last_id", -1)
	w.Set("cur_id", -1)
	w.Ptr("page_list", a.PageListVA)
	w.Set("page_list_size", int64(maxPages))
	w.Set("page_count", int64(initPages))
	w.Set("max_blocks", int64(a.MaxBlocks))
	w.Set("block_count", int64(a.InitBlocks))
	w.Ptr("block_list", a.BlockListVA)
	w.Ptr("block_ctl", a.BlockCtlVA)
	if initPages > 0 {
		w.Set("last_page", int64(initPages-1))
	}
	w.Set("block_size", int64(TVBBlockSize))
	w.Ptr("counter", a.CounterVA)
	w.Set("max_pages", int64(maxPages))
	w.Set("max_pages_nomemless", int64(maxPages))
}

// FillScene populates a buffer.Scene firmware structure linking a user TVB
// backing buffer and stats block (Asahi: buffer.rs Scene).
func FillScene(L fw.Layouts, dst []byte, userBufVA, statsVA uint64) {
	w := L.Writer("buffer.Scene", dst)
	w.Ptr("user_buffer", userBufVA)
	w.Ptr("stats", statsVA)
}

// --- Hardware 3D Descriptor Encoders (Mesa: src/asahi/genxml/cmdbuf.xml) ---

// EncodeScissor encodes an 8-byte AGX Scissor descriptor:
// Word 0: minX[15:0] | maxX[31:16], Word 1: minY[15:0] | maxY[31:16].
func EncodeScissor(minX, minY, maxX, maxY uint16) [8]byte {
	var out [8]byte
	binary.LittleEndian.PutUint32(out[0:4], uint32(minX)|(uint32(maxX)<<16))
	binary.LittleEndian.PutUint32(out[4:8], uint32(minY)|(uint32(maxY)<<16))
	return out
}

// EncodeDepthBias encodes a 12-byte AGX Depth Bias descriptor:
// constantFactor, slopeFactor, clamp (3 × IEEE float32).
func EncodeDepthBias(constant, slope, clamp float32) [12]byte {
	var out [12]byte
	binary.LittleEndian.PutUint32(out[0:4], math.Float32bits(constant))
	binary.LittleEndian.PutUint32(out[4:8], math.Float32bits(slope))
	binary.LittleEndian.PutUint32(out[8:12], math.Float32bits(clamp))
	return out
}

// PPPStateConfig configures a minimal Parameter Pre-Processor (PPP) state packet.
type PPPStateConfig struct {
	Width         uint32
	Height        uint32
	TilesX        uint32
	TilesY        uint32
	ScissorIndex  uint16
	DBiasIndex    uint16
	DepthClip     bool
	ScissorEnable bool
}

// PPP Header presence bits (Mesa: cmdbuf.xml struct "PPP Header").
const (
	pppBitFragmentControl  uint32 = 1 << 0
	pppBitControl          uint32 = 1 << 1
	pppBitFragmentControl2 uint32 = 1 << 2
	pppBitDepthBiasScissor uint32 = 1 << 5
	pppBitRegionClip       uint32 = 1 << 6
	pppBitViewport         uint32 = 1 << 7
	pppBitWClamp           uint32 = 1 << 8
	pppBitOutputSelect     uint32 = 1 << 9
	pppBitOutputSize       uint32 = 1 << 17
)

// BuildPPPState encodes a Parameter Pre-Processor (PPP) state update packet
// containing Header + Control + DepthBias/Scissor + RegionClip + Viewport +
// WClamp + OutputSelect + OutputSize (56 bytes = 14 dwords).
func BuildPPPState(cfg PPPStateConfig) []byte {
	header := pppBitControl |
		pppBitDepthBiasScissor |
		pppBitRegionClip |
		pppBitViewport |
		pppBitWClamp |
		pppBitOutputSelect |
		pppBitOutputSize

	var out []byte
	// 1. PPP Header (4 bytes)
	out = binary.LittleEndian.AppendUint32(out, header)

	// 2. Control (4 bytes): scissor enable bit 1, depth clip bit 2.
	var ctrl uint32
	if cfg.ScissorEnable {
		ctrl |= 1 << 1
	}
	if cfg.DepthClip {
		ctrl |= 1 << 2
	}
	out = binary.LittleEndian.AppendUint32(out, ctrl)

	// 3. Depth Bias / Scissor indices (4 bytes): dbias[15:0] | scissor[31:16].
	out = binary.LittleEndian.AppendUint32(out, uint32(cfg.DBiasIndex)|(uint32(cfg.ScissorIndex)<<16))

	// 4. Region Clip (8 bytes): X min/max (in tiles) + enable bit 31; Y min/max.
	maxTX := uint32(0)
	if cfg.TilesX > 0 {
		maxTX = cfg.TilesX - 1
	}
	maxTY := uint32(0)
	if cfg.TilesY > 0 {
		maxTY = cfg.TilesY - 1
	}
	out = binary.LittleEndian.AppendUint32(out, (maxTX<<16)|(1<<31))
	out = binary.LittleEndian.AppendUint32(out, maxTY<<16)

	// 5. Viewport (24 bytes): scaleX, translateX, scaleY, translateY, minZ, zScale.
	halfW := float32(cfg.Width) * 0.5
	halfH := float32(cfg.Height) * 0.5
	out = binary.LittleEndian.AppendUint32(out, math.Float32bits(halfW))
	out = binary.LittleEndian.AppendUint32(out, math.Float32bits(halfW))
	out = binary.LittleEndian.AppendUint32(out, math.Float32bits(-halfH))
	out = binary.LittleEndian.AppendUint32(out, math.Float32bits(halfH))
	out = binary.LittleEndian.AppendUint32(out, math.Float32bits(0.0))
	out = binary.LittleEndian.AppendUint32(out, math.Float32bits(1.0))

	// 6. W Clamp (4 bytes): 1e-10f.
	out = binary.LittleEndian.AppendUint32(out, math.Float32bits(1e-10))

	// 7. Output Select (4 bytes): default 0 (position only).
	out = binary.LittleEndian.AppendUint32(out, 0)

	// 8. Output Size (4 bytes): 4 (vec4 position).
	out = binary.LittleEndian.AppendUint32(out, 4)

	return out
}

// BuildVDMStreamTerminate encodes an 8-byte VDM Stream Terminate command
// (used for clear-only render passes with no vertex geometry).
func BuildVDMStreamTerminate() []byte {
	var out [8]byte
	binary.LittleEndian.PutUint32(out[0:4], VDMBlockStreamTerminate<<29)
	binary.LittleEndian.PutUint32(out[4:8], 0)
	return out[:]
}

// BuildVDMDraw builds a minimal non-indexed triangle VDM control stream:
// PPP State Update (8 B) + VDM State Update (8 B) + Index List (16 B) +
// Barrier (4 B) + Stream Terminate (8 B) = 44 bytes (Mesa: cmdbuf.xml).
func BuildVDMDraw(pppVA uint64, pppWords uint32, vdmPipeOff uint32, vertexCount uint32) ([]byte, error) {
	if pppVA&3 != 0 || pppVA >= 1<<40 {
		return nil, fmt.Errorf("agx: bad PPP state VA %#x", pppVA)
	}
	if pppWords == 0 || pppWords > 255 {
		return nil, fmt.Errorf("agx: invalid PPP word count %d", pppWords)
	}
	if vdmPipeOff&0x3f != 0 {
		return nil, fmt.Errorf("agx: VDM pipeline offset %#x not 64-byte aligned", vdmPipeOff)
	}
	if vertexCount == 0 {
		return nil, errors.New("agx: VDM draw vertexCount must be > 0")
	}

	var out []byte
	// 1. PPP State Update (8 bytes):
	//    Word 0: [29..31]=block, [28]=pointer_hi_present, [20..27]=size_words, [0..7]=addr[39:32]
	//    Word 1: addr[31:0]
	pppW0 := (VDMBlockPPPStateUpdate << 29) | ((pppWords & 0xff) << 20) | uint32((pppVA>>32)&0xff)
	out = binary.LittleEndian.AppendUint32(out, pppW0)
	out = binary.LittleEndian.AppendUint32(out, uint32(pppVA))

	// 2. VDM State Update (8 bytes):
	//    Word 0: [29..31]=block, [2]=vertex_shader_present
	//    Word 1: 64-byte-aligned USC pipeline offset
	vdmW0 := (VDMBlockVDMStateUpdate << 29) | (1 << 2)
	out = binary.LittleEndian.AppendUint32(out, vdmW0)
	out = binary.LittleEndian.AppendUint32(out, vdmPipeOff)

	// 3. Index List (16 bytes): header + vertex count + instance count + start vertex.
	idxW0 := (VDMBlockIndexList << 29) |
		(VDMPrimTriangles << 0) |
		(1 << 8) | // vertex_count_present
		(1 << 9) | // instance_count_present
		(1 << 10) // start_present
	out = binary.LittleEndian.AppendUint32(out, idxW0)
	out = binary.LittleEndian.AppendUint32(out, vertexCount)
	out = binary.LittleEndian.AppendUint32(out, 1) // 1 instance
	out = binary.LittleEndian.AppendUint32(out, 0) // start vertex 0

	// 4. VDM Barrier (4 bytes)
	out = binary.LittleEndian.AppendUint32(out, (VDMBlockBarrier<<29)|0x0000001f)

	// 5. VDM Stream Terminate (8 bytes)
	out = append(out, BuildVDMStreamTerminate()...)
	return out, nil
}

// EncodePBEBGRA8888Linear encodes a 24-byte AGX Pixel Backend (PBE) descriptor
// for a linear BGRA8888 render target (Mesa: cmdbuf.xml struct "PBE").
func EncodePBEBGRA8888Linear(va uint64, width, height, stride uint32) ([24]byte, error) {
	var out [24]byte
	if va&0xf != 0 || va >= 1<<40 {
		return out, fmt.Errorf("agx: PBE buffer VA %#x must be 16-byte aligned and < 1 TiB", va)
	}
	if width == 0 || height == 0 || width > 16384 || height > 16384 {
		return out, fmt.Errorf("agx: invalid PBE dimensions %dx%d", width, height)
	}
	if stride < width*4 || stride&0xf != 0 {
		return out, fmt.Errorf("agx: PBE linear stride %d must be >= %d and 16-byte aligned", stride, width*4)
	}

	// Word 0: dimension[1:0], layout[5:4], channels[12:6], type[15:13],
	//         swizzle R=2(B), G=1(G), B=0(R), A=3(A) at bits [16..23].
	const swizBGRA = (2 << 0) | (1 << 2) | (0 << 4) | (3 << 6)
	w0 := pbeDim2D |
		(pbeLayoutLinear << 4) |
		(pbeChanR8G8B8A8 << 6) |
		(pbeTypeUNORM << 13) |
		(swizBGRA << 16)
	// Word 1..2: 40-bit buffer GPU VA (bits [0..39] across w1 and w2[7:0]).
	w1 := uint32(va)
	w2 := uint32((va >> 32) & 0xff)
	// Word 3: (width-1) [13:0] | ((height-1) << 14) [27:14].
	w3 := ((width - 1) & 0x3fff) | (((height - 1) & 0x3fff) << 14)
	// Word 4: linear stride in 16-byte units minus 1.
	w4 := (stride / 16) - 1
	// Word 5: levels/layers (0 for single 2D surface).
	w5 := uint32(0)

	binary.LittleEndian.PutUint32(out[0:4], w0)
	binary.LittleEndian.PutUint32(out[4:8], w1)
	binary.LittleEndian.PutUint32(out[8:12], w2)
	binary.LittleEndian.PutUint32(out[12:16], w3)
	binary.LittleEndian.PutUint32(out[16:20], w4)
	binary.LittleEndian.PutUint32(out[20:24], w5)
	return out, nil
}

// PackClearColorBGRA packs c into 16 bytes of 4× IEEE float32 (R, G, B, A in
// [0.0, 1.0]) suitable for a background clear shader's uniform buffer.
func PackClearColorBGRA(c color.RGBA) [16]byte {
	var out [16]byte
	binary.LittleEndian.PutUint32(out[0:4], math.Float32bits(float32(c.R)/255.0))
	binary.LittleEndian.PutUint32(out[4:8], math.Float32bits(float32(c.G)/255.0))
	binary.LittleEndian.PutUint32(out[8:12], math.Float32bits(float32(c.B)/255.0))
	binary.LittleEndian.PutUint32(out[12:16], math.Float32bits(float32(c.A)/255.0))
	return out
}

// BuildUSCEOTPipeline encodes a USC control word stream for an End-of-Tile
// (EOT) store shader binding 1 PBE descriptor at pbeVA (Mesa: agx_usc.h).
func BuildUSCEOTPipeline(codeOff uint32, regs uint32, pbeVA uint64) ([]byte, error) {
	if pbeVA&0xf != 0 || pbeVA >= 1<<40 {
		return nil, fmt.Errorf("agx: bad PBE descriptor VA %#x", pbeVA)
	}
	if regs == 0 {
		regs = 8
	}
	var out []byte
	// 1. USC Texture/PBE binding (8 bytes): tag=0x5d, start=0, count=1, base=pbeVA.
	tex := uint64(uscTagTexture) |
		(uint64(1) << 20) |
		((pbeVA >> 4) << 26)
	out = binary.LittleEndian.AppendUint64(out, tex)

	// 2. USC Shared (4 bytes): none.
	shared := uint32(uscTagShared) | (uscSharedLayoutVertexCompute << 10) | (toGroups(65536, 256, 8) << 24)
	out = binary.LittleEndian.AppendUint32(out, shared)

	// 3. USC Shader (6 bytes).
	out = binary.LittleEndian.AppendUint16(out, uint16(uscTagShader)|(3<<10))
	out = binary.LittleEndian.AppendUint32(out, codeOff)

	// 4. USC Registers (4 bytes).
	out = binary.LittleEndian.AppendUint32(out, uint32(uscTagRegisters)|(toGroups(regs, 8, 5)<<8))

	// 5. USC No Preshader (2 bytes).
	out = binary.LittleEndian.AppendUint16(out, uscTagNoPreshader)
	return out, nil
}

// --- Firmware RunVertex (CmdTA) & RunFragment (Cmd3D) Encoders ---

// RunVertexArgs holds all addresses and metadata for FillRunVertex (CmdTA).
type RunVertexArgs struct {
	VMSlot           uint32
	BufferSlot       uint32
	QueueID          uint32
	UUID             uint32
	JobCounter       uint64
	NotifierVA       uint64
	BufferInfoVA     uint64
	SceneVA          uint64
	UnkBufferBufVA   uint64
	TVBTilemapVA     uint64
	TVBHeapMetaVA    uint64
	TVBLayerMetaVA   uint64
	TPCVA            uint64
	TPCSize          uint64
	PreemptBuf1VA    uint64
	PreemptBuf2VA    uint64
	PreemptBuf3VA    uint64
	VDMBaseVA        uint64
	USCExecBase      uint64
	CoreMask         [2]uint32
	Tiling           TilingConfig
	PPPCtrl          uint32
	MicroseqVA       uint64
	MicroseqSize     uint32
	FragStampSlot    uint32
	FragStampValue   uint32
	StampVA          uint64
	FwStampVA        uint64
	NextStamp        uint32
	EventSlot        uint32
	EventSeq         uint32
	TimestampsVA     uint64
}

// FillRunVertex populates a vertex.RunVertex (CmdTA) firmware command buffer
// (Asahi: queue/render.rs).
func FillRunVertex(L fw.Layouts, dst []byte, a RunVertexArgs) {
	w := L.Writer("vertex.RunVertex", dst)
	w.Set("tag", int64(CmdRunVertex))
	w.Set("counter", int64(a.JobCounter))
	w.Set("vm_slot", int64(a.VMSlot))
	w.Ptr("notifier", a.NotifierVA)
	w.Set("buffer_slot", int64(a.BufferSlot))
	w.Ptr("buffer", a.BufferInfoVA)
	w.Ptr("scene", a.SceneVA)
	w.Ptr("unk_buffer_buf", a.UnkBufferBufVA)

	jp1 := w.At("job_params1", "vertex.JobParameters1", L)
	jp1.Ptr("tvb_tilemap", a.TVBTilemapVA)
	jp1.Ptr("tpc", a.TPCVA)
	jp1.Ptr("tvb_heapmeta", a.TVBHeapMetaVA)
	jp1.Set("iogpu_unk_54", 0x6b0003)
	jp1.Set("iogpu_unk_56", 1)
	jp1.Set("utile_config", int64(a.Tiling.UTileConfig))
	jp1.Set("ppp_multisamplectl", u64(DefaultPPPMultisampleCtl))
	jp1.Ptr("tvb_layermeta", a.TVBLayerMetaVA)
	jp1.SetAt("core_mask", 0, int64(a.CoreMask[0]))
	jp1.SetAt("core_mask", 1, int64(a.CoreMask[1]))
	jp1.Ptr("preempt_buf1", a.PreemptBuf1VA)
	jp1.Ptr("preempt_buf2", a.PreemptBuf2VA)
	jp1.Ptr("preempt_buf3", a.PreemptBuf3VA)
	jp1.Set("vdm_ctrl_stream_base", int64(a.VDMBaseVA))
	jp1.Set("usc_exec_base_ta", int64(a.USCExecBase))

	tpOff := L.Get("vertex.RunVertex").Off("tiling_params")
	FillTilingParameters(L, dst[tpOff:], a.Tiling, a.PPPCtrl, 0)

	w.Ptr("tpc", a.TPCVA)
	w.Set("tpc_size", int64(a.TPCSize))
	w.Ptr("microsequence", a.MicroseqVA)
	w.Set("microsequence_size", int64(a.MicroseqSize))
	w.Set("fragment_stamp_slot", int64(a.FragStampSlot))
	w.Set("fragment_stamp_value", int64(a.FragStampValue))

	jp2 := w.At("job_params2", "vertex.JobParameters2", L)
	jp2.Ptr("preempt_buf1", a.PreemptBuf1VA)

	ep := w.At("encoder_params", "job.EncoderParams", L)
	ep.Set("unk_mask", 0xffffffff)
	ep.Set("sampler_max", 1)

	meta := w.At("meta", "job.JobMeta", L)
	meta.Ptr("stamp", a.StampVA)
	meta.Ptr("fw_stamp", a.FwStampVA)
	meta.Set("stamp_value", int64(a.NextStamp))
	meta.Set("stamp_slot", int64(a.EventSlot))
	meta.Set("flush_stamps", 1)
	meta.Set("uuid", int64(a.UUID))
	meta.Set("event_seq", int64(a.EventSeq))

	ts := w.At("timestamp_pointers", "job.TimestampPointers", L)
	ts.Ptr("start_addr", a.TimestampsVA)
	ts.Ptr("end_addr", a.TimestampsVA+8)

	w.Set("client_sequence", int64(uint8(a.QueueID)))
}

// RunFragmentArgs holds all addresses and metadata for FillRunFragment (Cmd3D).
type RunFragmentArgs struct {
	VMSlot           uint32
	QueueID          uint32
	UUID             uint32
	JobCounter       uint64
	NotifierVA       uint64
	BufferInfoVA     uint64
	SceneVA          uint64
	UnkBufferBufVA   uint64
	TVBTilemapVA     uint64
	TVBHeapMetaVA    uint64
	TVBLayerMetaVA   uint64
	AuxFBVA          uint64
	ScissorBaseVA    uint64
	DBiasBaseVA      uint64
	USCExecBase      uint64
	BGPipeOff        uint32
	BGRsrcSpec       uint32
	EOTPipeOff       uint32
	EOTRsrcSpec      uint32
	Tiling           TilingConfig
	ProcessEmpty     bool
	MicroseqVA       uint64
	MicroseqSize     uint32
	StampVA          uint64
	FwStampVA        uint64
	NextStamp        uint32
	EventSlot        uint32
	EventSeq         uint32
	TimestampsVA     uint64
}

// FillRunFragment populates a fragment.RunFragment (Cmd3D) firmware command
// buffer (Asahi: queue/render.rs).
func FillRunFragment(L fw.Layouts, dst []byte, a RunFragmentArgs) {
	w := L.Writer("fragment.RunFragment", dst)
	w.Set("tag", int64(CmdRunFragment))
	w.Set("counter", int64(a.JobCounter))
	w.Set("vm_slot", int64(a.VMSlot))
	w.Ptr("microsequence", a.MicroseqVA)
	w.Set("microsequence_size", int64(a.MicroseqSize))
	w.Ptr("notifier", a.NotifierVA)
	w.Ptr("buffer", a.BufferInfoVA)
	w.Ptr("scene", a.SceneVA)
	w.Ptr("unk_buffer_buf", a.UnkBufferBufVA)
	w.Ptr("tvb_tilemap", a.TVBTilemapVA)
	w.Set("ppp_multisamplectl", u64(DefaultPPPMultisampleCtl))
	w.Set("samples", int64(a.Tiling.Samples))
	w.Set("tiles_per_mtile_y", int64(a.Tiling.TilesPerMTileY))
	w.Set("tiles_per_mtile_x", int64(a.Tiling.TilesPerMTileX))
	w.F32("isp_merge_upper_x", a.Tiling.ISPMergeUpperX)
	w.F32("isp_merge_upper_y", a.Tiling.ISPMergeUpperY)
	w.Set("tile_count", int64(uint64(a.Tiling.TilesX)*uint64(a.Tiling.TilesY)))

	jp1 := w.At("job_params1", "fragment.JobParameters1", L)
	jp1.Set("utile_config", int64(a.Tiling.UTileConfig))
	bg := jp1.At("bg", "fragment.BackgroundProgram", L)
	bg.Set("rsrc_spec", int64(a.BGRsrcSpec))
	bg.Set("address", int64(a.BGPipeOff))
	jp1.Set("ppp_multisamplectl", u64(DefaultPPPMultisampleCtl))
	jp1.Set("isp_scissor_base", int64(a.ScissorBaseVA))
	jp1.Set("isp_dbias_base", int64(a.DBiasBaseVA))
	aux1 := jp1.At("aux_fb_info", "fragment.AuxFBInfo", L)
	aux1.Set("isp_ctl", 0x4)
	aux1.Set("width", int64(a.Tiling.Width))
	aux1.Set("height", int64(a.Tiling.Height))
	jp1.Ptr("tvb_tilemap", a.TVBTilemapVA)
	jp1.Ptr("tvb_layermeta", a.TVBLayerMetaVA)
	jp1.Set("mtile_stride_dwords", int64(a.Tiling.MTileStrideDW))
	jp1.Ptr("tvb_heapmeta", a.TVBHeapMetaVA)
	jp1.Set("tile_config", int64(a.Tiling.TileConfig))
	jp1.Ptr("aux_fb", a.AuxFBVA)
	jp1.Set("usc_exec_base_isp", int64(a.USCExecBase))

	jp2 := w.At("job_params2", "fragment.JobParameters2", L)
	jp2.Set("eot_rsrc_spec", int64(a.EOTRsrcSpec))
	jp2.Set("eot_usc", int64(a.EOTPipeOff))
	jp2.F32("isp_merge_upper_x", a.Tiling.ISPMergeUpperX)
	jp2.F32("isp_merge_upper_y", a.Tiling.ISPMergeUpperY)
	jp2.Set("utiles_per_mtile_y", int64(a.Tiling.TilesPerMTileY))
	jp2.Set("utiles_per_mtile_x", int64(a.Tiling.TilesPerMTileX))
	jp2.Set("tile_counts", int64(a.Tiling.TileCounts))
	jp2.Set("tib_blocks", int64(a.Tiling.TIBBlocks))
	jp2.Set("isp_bgobjdepth", int64(math.Float32bits(1.0)))

	jp3 := w.At("job_params3", "fragment.JobParameters3", L)
	jp3.At("isp_dbias_base", "fragment.ArrayAddr", L).Set("ptr", int64(a.DBiasBaseVA))
	jp3.At("isp_scissor_base", "fragment.ArrayAddr", L).Set("ptr", int64(a.ScissorBaseVA))
	pbg := jp3.At("partial_bg", "fragment.BackgroundProgram", L)
	pbg.Set("rsrc_spec", int64(a.BGRsrcSpec))
	pbg.Set("address", int64(a.BGPipeOff))
	jp3.Set("tib_blocks", int64(a.Tiling.TIBBlocks))
	aux3 := jp3.At("aux_fb_info", "fragment.AuxFBInfo", L)
	aux3.Set("isp_ctl", 0x4)
	aux3.Set("width", int64(a.Tiling.Width))
	aux3.Set("height", int64(a.Tiling.Height))
	jp3.Set("tile_config", int64(a.Tiling.TileConfig))
	peot := jp3.At("partial_eot", "fragment.EotProgram", L)
	peot.Set("rsrc_spec", int64(a.EOTRsrcSpec))
	peot.Set("address", int64(a.EOTPipeOff))
	jp3.Set("isp_bgobjdepth", int64(math.Float32bits(1.0)))
	jp3.Set("sample_size", 4)

	ep := w.At("encoder_params", "job.EncoderParams", L)
	ep.Set("unk_mask", 0xffffffff)
	ep.Set("sampler_max", 1)

	if a.ProcessEmpty {
		w.Set("process_empty_tiles", 1)
	}
	w.Set("no_clear_pipeline_textures", 1)

	meta := w.At("meta", "job.JobMeta", L)
	meta.Ptr("stamp", a.StampVA)
	meta.Ptr("fw_stamp", a.FwStampVA)
	meta.Set("stamp_value", int64(a.NextStamp))
	meta.Set("stamp_slot", int64(a.EventSlot))
	meta.Set("flush_stamps", 1)
	meta.Set("uuid", int64(a.UUID))
	meta.Set("event_seq", int64(a.EventSeq))

	ts := w.At("timestamp_pointers", "job.TimestampPointers", L)
	ts.Ptr("start_addr", a.TimestampsVA)
	ts.Ptr("end_addr", a.TimestampsVA+8)

	w.Set("client_sequence", int64(uint8(a.QueueID)))
}

// --- RenderQueue & Stage 5 3D Submission ---

type pipeWorkQueue struct {
	id           uint32
	priority     uint32
	size         uint32
	wptr         uint32
	isNew        bool
	eventSlot    uint32
	curStamp     uint32
	eventSeq     uint64
	jobCounter   uint64
	notifierList *Object
	threshold    *Object
	notifier     *Object
	gpuContext   *Object
	gpuBuf       *Object
	ringState    *Object
	ring         *Object
	queueInfo    *Object
	cpuWptrOff   int
}

func newPipeWorkQueue(k *KernelAlloc, L fw.Layouts, evMgr *EventManager, priority uint32) (*pipeWorkQueue, error) {
	slot, err := evMgr.Acquire()
	if err != nil {
		return nil, err
	}
	qid := nextQueueID.Add(1)

	nl, err := k.Alloc(Shared, L.Get("event.NotifierList").Size)
	if err != nil {
		evMgr.Release(slot)
		return nil, err
	}
	InitNotifierList(L, nl.Bytes(), nl.VA)

	thresh, err := k.Alloc(Shared, L.Get("event.Threshold").Size)
	if err != nil {
		evMgr.Release(slot)
		return nil, err
	}

	notif, err := k.Alloc(Private, L.Get("event.Notifier").Size)
	if err != nil {
		evMgr.Release(slot)
		return nil, err
	}
	InitNotifier(L, notif.Bytes(), thresh.VA, qid)

	gctx, err := k.Alloc(Shared, L.Get("workqueue.GpuContextData").Size)
	if err != nil {
		evMgr.Release(slot)
		return nil, err
	}
	InitGpuContextData(L, gctx.Bytes())

	gbuf, err := k.Alloc(Private, gpuBufSize)
	if err != nil {
		evMgr.Release(slot)
		return nil, err
	}

	rstate, err := k.Alloc(Shared, L.Get("workqueue.RingState").Size)
	if err != nil {
		evMgr.Release(slot)
		return nil, err
	}
	L.Writer("workqueue.RingState", rstate.Bytes()).Set("rb_size", workQueueSize)

	ring, err := k.Alloc(Shared, workQueueSize*8)
	if err != nil {
		evMgr.Release(slot)
		return nil, err
	}

	qinfo, err := k.Alloc(Shared, L.Get("workqueue.QueueInfo").Size)
	if err != nil {
		evMgr.Release(slot)
		return nil, err
	}
	InitQueueInfo(L, qinfo.Bytes(), rstate.VA, ring.VA, nl.VA, gbuf.VA, gctx.VA, qid, priority)

	return &pipeWorkQueue{
		id:           qid,
		priority:     priority,
		size:         workQueueSize,
		isNew:        true,
		eventSlot:    slot,
		curStamp:     evMgr.Current(slot),
		notifierList: nl,
		threshold:    thresh,
		notifier:     notif,
		gpuContext:   gctx,
		gpuBuf:       gbuf,
		ringState:    rstate,
		ring:         ring,
		queueInfo:    qinfo,
		cpuWptrOff:   L.Get("workqueue.RingState").Off("cpu_wptr"),
	}, nil
}

func (q *pipeWorkQueue) push(cmdVA uint64) {
	binary.LittleEndian.PutUint64(q.ring.Bytes()[int(q.wptr)*8:], cmdVA)
	q.wptr = (q.wptr + 1) % q.size
}

func (q *pipeWorkQueue) commit() {
	curThresh := binary.LittleEndian.Uint64(q.threshold.Bytes()[0:8])
	binary.LittleEndian.PutUint64(q.threshold.Bytes()[0:8], curThresh+1)
	q.ringState.Buf.Store32(q.cpuWptrOff, q.wptr)
}

// RenderQueue holds the persistent vertex (TA) and fragment (3D) firmware
// workqueues, TVB buffer manager metadata, and reusable command objects.
type RenderQueue struct {
	mu           sync.Mutex
	vtx          *pipeWorkQueue
	frag         *pipeWorkQueue
	bufferSlot   uint32
	bufInited    bool
	uuidSeq      uint32
	tsObj        *Object // Shared job.RenderTimestamps (vtx + frag)
	rvObj        *Object // GPURO vertex.RunVertex
	rfObj        *Object // GPURO fragment.RunFragment
	barObj       *Object // GPURO workqueue.Barrier
	initBufObj   *Object // GPURO buffer.InitBuffer
	vtxMSObj     *Object // Private vertex microsequence
	fragMSObj    *Object // Private fragment microsequence
	bufInfoObj   *Object // Private buffer.Info
	bufBlockCtl  *Object // Shared buffer.BlockControl
	bufCounter   *Object // Shared buffer.Counter
	bufStats     *Object // Shared buffer.Stats
	bufScene     *Object // Private buffer.Scene
	bufPageList  *Object // GPUShared [TVBMaxPages]uint32
	bufBlockList *Object // GPUShared [TVBMaxBlocks]uint32
	unkBufObj    *Object // Private scratch
	tsSize       int
	rvSize       int
	rfSize       int
	barSize      int
	initBufSize  int
}

func (g *GPU) getRenderQueue() (*RenderQueue, error) {
	g.mu.Lock()
	if g.renderQ != nil {
		q := g.renderQ
		g.mu.Unlock()
		return q, nil
	}
	k, L, evMgr := g.kalloc, g.layouts, g.eventsMgr
	g.mu.Unlock()
	if k == nil || L == nil || evMgr == nil {
		return nil, errors.New("agx: GPU firmware not initialized")
	}

	vtx, err := newPipeWorkQueue(k, L, evMgr, workQueuePriority)
	if err != nil {
		return nil, err
	}
	frag, err := newPipeWorkQueue(k, L, evMgr, workQueuePriority)
	if err != nil {
		evMgr.Release(vtx.eventSlot)
		return nil, err
	}

	alloc := func(c Class, sz int) (*Object, error) { return k.Alloc(c, sz) }
	tsSize := L.Get("job.RenderTimestamps").Size
	rvSize := L.Get("vertex.RunVertex").Size
	rfSize := L.Get("fragment.RunFragment").Size
	barSize := L.Get("workqueue.Barrier").Size
	initBufSize := L.Get("buffer.InitBuffer").Size

	tsObj, err := alloc(Shared, tsSize)
	if err != nil {
		return nil, err
	}
	rvObj, err := alloc(GPURO, rvSize)
	if err != nil {
		return nil, err
	}
	rfObj, err := alloc(GPURO, rfSize)
	if err != nil {
		return nil, err
	}
	barObj, err := alloc(GPURO, barSize)
	if err != nil {
		return nil, err
	}
	initBufObj, err := alloc(GPURO, initBufSize)
	if err != nil {
		return nil, err
	}
	vtxMSObj, err := alloc(Private, PageSize)
	if err != nil {
		return nil, err
	}
	fragMSObj, err := alloc(Private, PageSize)
	if err != nil {
		return nil, err
	}
	bufInfoObj, err := alloc(Private, L.Get("buffer.Info").Size)
	if err != nil {
		return nil, err
	}
	bufBlockCtl, err := alloc(Shared, L.Get("buffer.BlockControl").Size)
	if err != nil {
		return nil, err
	}
	bufCounter, err := alloc(Shared, L.Get("buffer.Counter").Size)
	if err != nil {
		return nil, err
	}
	bufStats, err := alloc(Shared, L.Get("buffer.Stats").Size)
	if err != nil {
		return nil, err
	}
	bufScene, err := alloc(Private, L.Get("buffer.Scene").Size)
	if err != nil {
		return nil, err
	}
	bufPageList, err := alloc(GPUShared, TVBMaxPages*4)
	if err != nil {
		return nil, err
	}
	bufBlockList, err := alloc(GPUShared, TVBMaxBlocks*4)
	if err != nil {
		return nil, err
	}
	unkBufObj, err := alloc(Private, PageSize)
	if err != nil {
		return nil, err
	}

	InitBlockControl(L, bufBlockCtl.Bytes(), TVBInitBlocks)
	FillBufferInfo(L, bufInfoObj.Bytes(), BufferInfoArgs{
		PageListVA:  bufPageList.VA,
		BlockListVA: bufBlockList.VA,
		BlockCtlVA:  bufBlockCtl.VA,
		CounterVA:   bufCounter.VA,
		InitBlocks:  TVBInitBlocks,
		MaxBlocks:   TVBMaxBlocks,
	})

	q := &RenderQueue{
		vtx:          vtx,
		frag:         frag,
		bufferSlot:   0,
		tsObj:        tsObj,
		rvObj:        rvObj,
		rfObj:        rfObj,
		barObj:       barObj,
		initBufObj:   initBufObj,
		vtxMSObj:     vtxMSObj,
		fragMSObj:    fragMSObj,
		bufInfoObj:   bufInfoObj,
		bufBlockCtl:  bufBlockCtl,
		bufCounter:   bufCounter,
		bufStats:     bufStats,
		bufScene:     bufScene,
		bufPageList:  bufPageList,
		bufBlockList: bufBlockList,
		unkBufObj:    unkBufObj,
		tsSize:       tsSize,
		rvSize:       rvSize,
		rfSize:       rfSize,
		barSize:      barSize,
		initBufSize:  initBufSize,
	}

	g.mu.Lock()
	if g.renderQ == nil {
		g.renderQ = q
	} else {
		evMgr.Release(vtx.eventSlot)
		evMgr.Release(frag.eventSlot)
		q = g.renderQ
	}
	g.mu.Unlock()
	return q, nil
}

// SubmitRender submits a Stage 5 3D vertex/tiler (TA) + fragment (3D) render
// pass on the GPU's PipeVertex and PipeFragment workqueues, synchronized by a
// firmware workqueue Barrier, and waits for the fragment completion stamp.
func (g *GPU) SubmitRender(ctx context.Context, job RenderJob) (RenderResult, error) {
	if job.VM == nil {
		return RenderResult{}, errors.New("agx: render job requires a VM")
	}
	tc, err := ComputeTilingConfig(job.Width, job.Height, 1, 1)
	if err != nil {
		return RenderResult{}, err
	}
	stride := job.ColorStride
	if stride == 0 {
		stride = alignUp32(job.Width*4, 16)
	}
	pbeDesc, err := EncodePBEBGRA8888Linear(job.ColorVA, job.Width, job.Height, stride)
	if err != nil {
		return RenderResult{}, err
	}

	g.mu.Lock()
	ch, k, L, init, evMgr, hw, id := g.ch, g.kalloc, g.layouts, g.init, g.eventsMgr, g.hw, g.id
	g.mu.Unlock()
	if ch == nil || k == nil || L == nil || init == nil || evMgr == nil {
		return RenderResult{}, errors.New("agx: GPU firmware not initialized")
	}
	if init.StatsVtx == nil || init.StatsFrag == nil {
		return RenderResult{}, errors.New("agx: vertex/fragment stats not initialized")
	}
	q, err := g.getRenderQueue()
	if err != nil {
		return RenderResult{}, err
	}

	q.mu.Lock()
	defer q.mu.Unlock()

	// Allocate TVB user backing pool and populate page/block lists in VM.
	tvbPool, err := job.VM.Alloc(TVBInitBlocks*TVBBlockSize, ProtGPUSharedRW)
	if err != nil {
		return RenderResult{}, fmt.Errorf("agx: TVB pool alloc: %w", err)
	}
	pageListBytes := q.bufPageList.Bytes()
	blockListBytes := q.bufBlockList.Bytes()
	for b := uint32(0); b < TVBInitBlocks; b++ {
		blkVA := tvbPool.VA + uint64(b)*TVBBlockSize
		binary.LittleEndian.PutUint32(blockListBytes[b*4:], uint32(blkVA>>TVBPageShift))
		for p := uint32(0); p < TVBPagesPerBlock; p++ {
			idx := b*TVBPagesPerBlock + p
			pgVA := blkVA + uint64(p)*TVBPageSize
			binary.LittleEndian.PutUint32(pageListBytes[idx*4:], uint32(pgVA>>TVBPageShift))
		}
	}
	FillScene(L, q.bufScene.Bytes(), tvbPool.VA, q.bufStats.VA)

	// Allocate per-pass tiler metadata buffers in VM.
	tilemapObj, err := job.VM.Alloc(int(tc.TVBTilemapSize), ProtGPUSharedRW)
	if err != nil {
		return RenderResult{}, fmt.Errorf("agx: TVB tilemap alloc: %w", err)
	}
	heapMetaObj, err := job.VM.Alloc(int(tc.TVBHeapMetaSize), ProtGPUSharedRW)
	if err != nil {
		return RenderResult{}, fmt.Errorf("agx: TVB heapmeta alloc: %w", err)
	}
	layerMetaObj, err := job.VM.Alloc(int(tc.TVBLayerMetaSize), ProtGPUSharedRW)
	if err != nil {
		return RenderResult{}, fmt.Errorf("agx: TVB layermeta alloc: %w", err)
	}
	tpcObj, err := job.VM.Alloc(int(tc.TPCSize), ProtGPUSharedRW)
	if err != nil {
		return RenderResult{}, fmt.Errorf("agx: TPC alloc: %w", err)
	}
	auxFBObj, err := job.VM.Alloc(int(tc.AuxFBSize), ProtGPUSharedRW)
	if err != nil {
		return RenderResult{}, fmt.Errorf("agx: auxFB alloc: %w", err)
	}

	// Vertex preemption buffers.
	vtxPreempt1 := hw.VertexPreempt1Size
	if vtxPreempt1 == 0 {
		vtxPreempt1 = 0x1b400
	}
	preemptObj, err := job.VM.PreemptBuf(vtxPreempt1 + 0x200)
	if err != nil {
		return RenderResult{}, fmt.Errorf("agx: vertex preempt alloc: %w", err)
	}

	// Upload scissor, depth bias, PBE descriptor, and clear color uniforms.
	scissorObj, err := job.VM.Alloc(PageSize, ProtGPUSharedRO)
	if err != nil {
		return RenderResult{}, err
	}
	sc := EncodeScissor(0, 0, uint16(job.Width), uint16(job.Height))
	db := EncodeDepthBias(0, 0, 0)
	clearCol := PackClearColorBGRA(job.ClearColor)
	sb := scissorObj.Bytes()
	copy(sb[0:8], sc[:])
	copy(sb[0x100:0x10c], db[:])
	copy(sb[0x200:0x218], pbeDesc[:])
	copy(sb[0x300:0x310], clearCol[:])

	scissorVA := scissorObj.VA
	dbiasVA := scissorObj.VA + 0x100
	pbeVA := scissorObj.VA + 0x200
	clearUniVA := scissorObj.VA + 0x300

	// Upload BG clear & EOT store shaders + USC pipelines into shader heap.
	bgShader := job.BGShader
	if len(bgShader.Code) == 0 {
		bgShader = ShaderBGClear
	}
	eotShader := job.EOTShader
	if len(eotShader.Code) == 0 {
		eotShader = ShaderEOTStore
	}
	bgCodeObj, err := job.VM.UploadShader(bgShader.Code)
	if err != nil {
		return RenderResult{}, err
	}
	eotCodeObj, err := job.VM.UploadShader(eotShader.Code)
	if err != nil {
		return RenderResult{}, err
	}
	bgUSC, err := BuildUSCPipeline(uint32(bgCodeObj.VA-job.VM.ShaderBase()), bgShader.Registers, clearUniVA, bgShader.UniformHalfs)
	if err != nil {
		return RenderResult{}, err
	}
	eotUSC, err := BuildUSCEOTPipeline(uint32(eotCodeObj.VA-job.VM.ShaderBase()), eotShader.Registers, pbeVA)
	if err != nil {
		return RenderResult{}, err
	}
	bgUSCObj, err := job.VM.AllocShader(len(bgUSC))
	if err != nil {
		return RenderResult{}, err
	}
	copy(bgUSCObj.Bytes(), bgUSC)
	eotUSCObj, err := job.VM.AllocShader(len(eotUSC))
	if err != nil {
		return RenderResult{}, err
	}
	copy(eotUSCObj.Bytes(), eotUSC)

	// VDM control stream: explicit or clear-only stream terminate.
	vdmVA := job.VDMBaseVA
	if vdmVA == 0 {
		vdmBytes := BuildVDMStreamTerminate()
		vdmObj, err := job.VM.Alloc(len(vdmBytes), ProtGPUSharedRO)
		if err != nil {
			return RenderResult{}, err
		}
		copy(vdmObj.Bytes(), vdmBytes)
		vdmVA = vdmObj.VA
	}

	// Prepare stamps, UUIDs, and command objects.
	clear(q.tsObj.Bytes()[:q.tsSize])
	clear(q.rvObj.Bytes()[:q.rvSize])
	clear(q.rfObj.Bytes()[:q.rfSize])
	clear(q.barObj.Bytes()[:q.barSize])

	q.uuidSeq++
	uuid := q.uuidSeq
	vtxStamp := q.vtx.curStamp + StampStep
	fragStamp := q.frag.curStamp + StampStep
	vtxEventSeq := q.vtx.eventSeq
	fragEventSeq := q.frag.eventSeq
	vtxJobCount := q.vtx.jobCounter
	fragJobCount := q.frag.jobCounter
	q.vtx.eventSeq++
	q.vtx.jobCounter++
	q.frag.eventSeq++
	q.frag.jobCounter++

	vtxMS := BuildVertexMicroseq(L, VertexMicroseqArgs{
		RunVertexVA:  q.rvObj.VA,
		BufferInfoVA: q.bufInfoObj.VA,
		SceneVA:      q.bufScene.VA,
		StatsVtxVA:   init.StatsVtx.VA,
		WorkQueueVA:  q.vtx.queueInfo.VA,
		NotifierVA:   q.vtx.notifier.VA,
		FwStampVA:    evMgr.FwStampVA(q.vtx.eventSlot),
		VMSlot:       uint32(job.VM.Slot()),
		BufferSlot:   q.bufferSlot,
		QueueID:      q.vtx.id,
		UUID:         uuid,
		EventSeq:     vtxEventSeq,
		JobCounter:   vtxJobCount,
		NextStamp:    vtxStamp,
	})
	copy(q.vtxMSObj.Bytes(), vtxMS)

	fragMS := BuildFragmentMicroseq(L, FragmentMicroseqArgs{
		RunFragmentVA: q.rfObj.VA,
		BufferInfoVA:  q.bufInfoObj.VA,
		SceneVA:       q.bufScene.VA,
		StatsFragVA:   init.StatsFrag.VA,
		WorkQueueVA:   q.frag.queueInfo.VA,
		NotifierVA:    q.frag.notifier.VA,
		FwStampVA:     evMgr.FwStampVA(q.frag.eventSlot),
		VMSlot:        uint32(job.VM.Slot()),
		BufferSlot:    q.bufferSlot,
		QueueID:       q.frag.id,
		UUID:          uuid,
		EventSeq:      fragEventSeq,
		JobCounter:    fragJobCount,
		NextStamp:     fragStamp,
	})
	copy(q.fragMSObj.Bytes(), fragMS)

	var coreMask [2]uint32
	for i := 0; i < len(id.CoreMasks) && i < 2; i++ {
		coreMask[i] = id.CoreMasks[i]
	}
	if coreMask[0] == 0 {
		coreMask[0] = 0xff
	}

	FillRunVertex(L, q.rvObj.Bytes(), RunVertexArgs{
		VMSlot:         uint32(job.VM.Slot()),
		BufferSlot:     q.bufferSlot,
		QueueID:        q.vtx.id,
		UUID:           uuid,
		JobCounter:     vtxJobCount,
		NotifierVA:     q.vtx.notifier.VA,
		BufferInfoVA:   q.bufInfoObj.VA,
		SceneVA:        q.bufScene.VA,
		UnkBufferBufVA: q.unkBufObj.VA,
		TVBTilemapVA:   tilemapObj.VA,
		TVBHeapMetaVA:  heapMetaObj.VA,
		TVBLayerMetaVA: layerMetaObj.VA,
		TPCVA:          tpcObj.VA,
		TPCSize:        uint64(tc.TPCSize),
		PreemptBuf1VA:  preemptObj.VA,
		PreemptBuf2VA:  preemptObj.VA + uint64(vtxPreempt1),
		PreemptBuf3VA:  preemptObj.VA + uint64(vtxPreempt1) + 0x100,
		VDMBaseVA:      vdmVA,
		USCExecBase:    job.VM.ShaderBase(),
		CoreMask:       coreMask,
		Tiling:         tc,
		MicroseqVA:     q.vtxMSObj.VA,
		MicroseqSize:   uint32(len(vtxMS)),
		FragStampSlot:  q.frag.eventSlot,
		FragStampValue: fragStamp,
		StampVA:        evMgr.StampVA(q.vtx.eventSlot),
		FwStampVA:      evMgr.FwStampVA(q.vtx.eventSlot),
		NextStamp:      vtxStamp,
		EventSlot:      q.vtx.eventSlot,
		EventSeq:       uint32(vtxEventSeq),
		TimestampsVA:   q.tsObj.VA,
	})

	FillBarrier(L, q.barObj.Bytes(), BarrierArgs{
		WaitFwStampVA: evMgr.FwStampVA(q.vtx.eventSlot),
		WaitValue:     vtxStamp,
		WaitSlot:      q.vtx.eventSlot,
		SelfStamp:     fragStamp,
		UUID:          uuid,
	})

	FillRunFragment(L, q.rfObj.Bytes(), RunFragmentArgs{
		VMSlot:         uint32(job.VM.Slot()),
		QueueID:        q.frag.id,
		UUID:           uuid,
		JobCounter:     fragJobCount,
		NotifierVA:     q.frag.notifier.VA,
		BufferInfoVA:   q.bufInfoObj.VA,
		SceneVA:        q.bufScene.VA,
		UnkBufferBufVA: q.unkBufObj.VA,
		TVBTilemapVA:   tilemapObj.VA,
		TVBHeapMetaVA:  heapMetaObj.VA,
		TVBLayerMetaVA: layerMetaObj.VA,
		AuxFBVA:        auxFBObj.VA,
		ScissorBaseVA:  scissorVA,
		DBiasBaseVA:    dbiasVA,
		USCExecBase:    job.VM.ShaderBase(),
		BGPipeOff:      uint32(bgUSCObj.VA - job.VM.ShaderBase()),
		BGRsrcSpec:     toGroups(bgShader.UniformHalfs, 64, 3) << 1,
		EOTPipeOff:     uint32(eotUSCObj.VA - job.VM.ShaderBase()),
		EOTRsrcSpec:    (1 << 4), // 1 texture/PBE state register group
		Tiling:         tc,
		ProcessEmpty:   true,
		MicroseqVA:     q.fragMSObj.VA,
		MicroseqSize:   uint32(len(fragMS)),
		StampVA:        evMgr.StampVA(q.frag.eventSlot),
		FwStampVA:      evMgr.FwStampVA(q.frag.eventSlot),
		NextStamp:      fragStamp,
		EventSlot:      q.frag.eventSlot,
		EventSeq:       uint32(fragEventSeq),
		TimestampsVA:   q.tsObj.VA + 16,
	})

	jctx, cancel := context.WithTimeout(ctx, JobTimeout)
	defer cancel()

	endOp, err := g.startOp(jctx)
	if err != nil {
		return RenderResult{}, err
	}
	defer endOp()

	// Enqueue InitBuffer on first vertex submission.
	if !q.bufInited {
		clear(q.initBufObj.Bytes()[:q.initBufSize])
		FillInitBuffer(L, q.initBufObj.Bytes(), InitBufferArgs{
			VMSlot:       uint32(job.VM.Slot()),
			BufferSlot:   q.bufferSlot,
			BlockCount:   TVBInitBlocks,
			BufferInfoVA: q.bufInfoObj.VA,
			StampValue:   vtxStamp,
		})
		q.vtx.push(q.initBufObj.VA)
		q.bufInited = true
	}
	q.vtx.push(q.rvObj.VA)
	q.vtx.commit()

	q.frag.push(q.barObj.VA)
	q.frag.push(q.rfObj.VA)
	q.frag.commit()

	// Submit vertex workqueue message + ring PipeVertex doorbell.
	vtxMsg := make([]byte, PipeMsgSize)
	FillRunWorkQueueMsg(L, vtxMsg, PipeVertex, q.vtx.queueInfo.VA, q.vtx.wptr, q.vtx.eventSlot, q.vtx.isNew)
	if _, err := ch.Pipes[q.vtx.priority][PipeVertex].Put(jctx, vtxMsg); err != nil {
		return RenderResult{}, err
	}
	q.vtx.isNew = false
	q.vtx.curStamp = vtxStamp

	// Submit fragment workqueue message + ring PipeFragment doorbell.
	fragMsg := make([]byte, PipeMsgSize)
	FillRunWorkQueueMsg(L, fragMsg, PipeFragment, q.frag.queueInfo.VA, q.frag.wptr, q.frag.eventSlot, q.frag.isNew)
	if _, err := ch.Pipes[q.frag.priority][PipeFragment].Put(jctx, fragMsg); err != nil {
		return RenderResult{}, err
	}
	q.frag.isNew = false
	q.frag.curStamp = fragStamp

	start := time.Now()
	if err := g.ringDoorbell(jctx, MsgTxDoorbell|uint64(PipeVertex)|(uint64(q.vtx.priority)<<2)); err != nil {
		return RenderResult{}, err
	}
	if err := g.ringDoorbell(jctx, MsgTxDoorbell|uint64(PipeFragment)|(uint64(q.frag.priority)<<2)); err != nil {
		return RenderResult{}, err
	}

	if err := evMgr.Wait(jctx, q.frag.eventSlot, fragStamp); err != nil {
		return RenderResult{}, err
	}
	dur := time.Since(start)
	tsBytes := q.tsObj.Bytes()
	res := RenderResult{
		VtxStamp:    vtxStamp,
		FragStamp:   fragStamp,
		VtxStartTS:  binary.LittleEndian.Uint64(tsBytes[0:8]),
		VtxEndTS:    binary.LittleEndian.Uint64(tsBytes[8:16]),
		FragStartTS: binary.LittleEndian.Uint64(tsBytes[16:24]),
		FragEndTS:   binary.LittleEndian.Uint64(tsBytes[24:32]),
		Duration:    dur,
	}

	g.mu.Lock()
	g.renderJobs++
	g.lastRender = fmt.Sprintf("%dx%d in %v (ta %#x, 3d %#x)", job.Width, job.Height, dur.Round(time.Microsecond), vtxStamp, fragStamp)
	g.mu.Unlock()
	return res, nil
}

// Clear3D submits a Stage 5 3D clear-only render pass (TA + 3D pipes) targeting
// colorObj (a linear BGRA8888 surface mapped in vm).
func (g *GPU) Clear3D(ctx context.Context, vm *VM, colorObj *Object, width, height, stride uint32, c color.RGBA) (RenderResult, error) {
	if colorObj == nil {
		return RenderResult{}, errors.New("agx: Clear3D requires a mapped color surface")
	}
	return g.SubmitRender(ctx, RenderJob{
		VM:          vm,
		Width:       width,
		Height:      height,
		ColorVA:     colorObj.VA,
		ColorStride: stride,
		ClearColor:  c,
	})
}

// SelfTest3D runs an opt-in Stage 5 3D render/tiler clear pass on a 64×64
// linear BGRA8888 surface mapped in a fresh UAT user VM (gated behind `agx test3d`).
func (g *GPU) SelfTest3D(ctx context.Context) (string, error) {
	if err := g.WaitReady(ctx); err != nil {
		return "", fmt.Errorf("agx: firmware not ready: %w", err)
	}
	vm, err := g.NewVM(ctx)
	if err != nil {
		return "", fmt.Errorf("agx: new VM: %w", err)
	}
	defer vm.Close(context.WithoutCancel(ctx))

	const (
		w      = 64
		h      = 64
		stride = w * 4
	)
	colorObj, err := vm.Alloc(stride*h, ProtGPUSharedRW)
	if err != nil {
		return "", fmt.Errorf("agx: color surface alloc: %w", err)
	}
	c := color.RGBA{R: 0x33, G: 0x66, B: 0x99, A: 0xff}
	res, err := g.Clear3D(ctx, vm, colorObj, w, h, stride, c)
	if err != nil {
		return "", fmt.Errorf("agx: Clear3D failed: %w", err)
	}
	return fmt.Sprintf("PASS: 3D clear %dx%d in %v (ta stamp %#x, 3d stamp %#x, ta dt %d, 3d dt %d ticks)",
		w, h, res.Duration.Round(time.Microsecond),
		res.VtxStamp, res.FragStamp,
		res.VtxEndTS-res.VtxStartTS, res.FragEndTS-res.FragStartTS), nil
}
