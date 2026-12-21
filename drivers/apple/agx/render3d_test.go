package agx

import (
	"encoding/binary"
	"image/color"
	"math"
	"testing"

	"godeep/drivers/apple/agx/fw"
)

func TestRender3DFirmwareStructSizesAndOffsets(t *testing.T) {
	// Verify exact Asahi firmware ABI sizes and critical field offsets for
	// G13 13.5 (t6000 target) and ensure G13 12.3 layouts are also present.
	L135, err := fw.For(int(G13), [3]uint32{13, 5, 0})
	if err != nil {
		t.Fatal(err)
	}
	wantSizes135 := map[string]int{
		"buffer.BlockControl":       0x40,
		"buffer.Counter":            0x40,
		"buffer.Info":               0xbc,
		"buffer.InitBuffer":         0x20,
		"buffer.Scene":              0x48,
		"buffer.Stats":              0x40,
		"vertex.TilingParameters":   0xa0,
		"vertex.JobParameters1":     0x384,
		"vertex.JobParameters2":     0xa0,
		"vertex.RunVertex":          0x608,
		"fragment.BackgroundProgram": 0x10,
		"fragment.EotProgram":       0x20,
		"fragment.AuxFBInfo":        0x18,
		"fragment.JobParameters1":   0x348,
		"fragment.JobParameters2":   0xf0,
		"fragment.JobParameters3":   0x2b8,
		"fragment.RunFragment":      0x96c,
		"microseq.StartVertex":      0x18c,
		"microseq.FinalizeVertex":   0x84,
		"microseq.StartFragment":    0x1ac,
		"microseq.FinalizeFragment": 0xb4,
		"workqueue.Barrier":         0x40,
		"job.RenderTimestamps":      0x20,
	}
	for name, want := range wantSizes135 {
		if got := L135.Get(name).Size; got != want {
			t.Errorf("13.5 %s size = %#x, want %#x", name, got, want)
		}
	}

	// Verify critical offsets in RunVertex, RunFragment, and microseq ops on 13.5.
	checkOff := func(strct, field string, want int) {
		t.Helper()
		if got := L135.Get(strct).Off(field); got != want {
			t.Errorf("13.5 %s.%s off = %#x, want %#x", strct, field, got, want)
		}
	}
	checkOff("vertex.RunVertex", "tag", 0x0)
	checkOff("vertex.RunVertex", "job_params1", 0x40)
	checkOff("vertex.RunVertex", "tiling_params", 0x3c4)
	checkOff("vertex.RunVertex", "microsequence", 0x474)
	checkOff("vertex.RunVertex", "job_params2", 0x490)
	checkOff("vertex.RunVertex", "meta", 0x56c)

	checkOff("fragment.RunFragment", "tag", 0x0)
	checkOff("fragment.RunFragment", "microsequence", 0x14)
	checkOff("fragment.RunFragment", "job_params1", 0x80)
	checkOff("fragment.RunFragment", "job_params2", 0x3c8)
	checkOff("fragment.RunFragment", "job_params3", 0x4b8)
	checkOff("fragment.RunFragment", "meta", 0x8d0)

	checkOff("microseq.StartVertex", "tiling_params", 0x4)
	checkOff("microseq.StartVertex", "job_params1", 0xc)
	checkOff("microseq.FinalizeVertex", "restart_branch_offset", 0x6c)
	checkOff("microseq.StartFragment", "job_params2", 0x4)
	checkOff("microseq.StartFragment", "job_params1", 0xc)
	checkOff("microseq.FinalizeFragment", "restart_branch_offset", 0x9c)
}

func TestMicroseq3DBuilders(t *testing.T) {
	for _, tc := range []struct {
		name   string
		compat [3]uint32
	}{
		{"12.3", [3]uint32{12, 3, 0}},
		{"13.5", [3]uint32{13, 5, 0}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			L, err := fw.For(int(G13), tc.compat)
			if err != nil {
				t.Fatal(err)
			}

			// 1. Vertex (TA) microsequence
			const rvVA = uint64(0xffffffa6_0001_0000)
			vtxMS := BuildVertexMicroseq(L, VertexMicroseqArgs{
				RunVertexVA:  rvVA,
				BufferInfoVA: 0xffffffa0_0002_0000,
				SceneVA:      0xffffffa0_0003_0000,
				StatsVtxVA:   0xffffffa0_0004_0000,
				WorkQueueVA:  0xffffffa8_0005_0000,
				NotifierVA:   0xffffffa0_0006_0000,
				FwStampVA:    0xffffffa0_0007_0000,
				VMSlot:       1,
				BufferSlot:   0,
				QueueID:      3,
				UUID:         42,
				EventSeq:     1,
				JobCounter:   7,
				NextStamp:    0x01000100,
			})
			svSize := L.Get("microseq.StartVertex").Size
			wSize := L.Get("microseq.WaitForIdle").Size
			fvSize := L.Get("microseq.FinalizeVertex").Size
			rSize := L.Get("microseq.RetireStamp").Size
			if len(vtxMS) != svSize+wSize+fvSize+rSize {
				t.Fatalf("vtxMS len = %d, want %d", len(vtxMS), svSize+wSize+fvSize+rSize)
			}
			if got := binary.LittleEndian.Uint32(vtxMS[0:4]); got != MicroOpStartVertex {
				t.Errorf("StartVertex header = %#x, want %#x", got, MicroOpStartVertex)
			}
			wantTilingVA := rvVA + uint64(L.Get("vertex.RunVertex").Off("tiling_params"))
			if got := binary.LittleEndian.Uint64(vtxMS[L.Get("microseq.StartVertex").Off("tiling_params"):]); got != wantTilingVA {
				t.Errorf("StartVertex.tiling_params = %#x, want %#x", got, wantTilingVA)
			}
			if got := binary.LittleEndian.Uint32(vtxMS[svSize : svSize+4]); got != MicroWaitVertex {
				t.Errorf("WaitForIdle(Vertex) header = %#x, want %#x", got, MicroWaitVertex)
			}
			finVOff := svSize + wSize
			if got := binary.LittleEndian.Uint32(vtxMS[finVOff : finVOff+4]); got != MicroOpFinalizeVertex {
				t.Errorf("FinalizeVertex header = %#x, want %#x", got, MicroOpFinalizeVertex)
			}
			brVOff := finVOff + L.Get("microseq.FinalizeVertex").Off("restart_branch_offset")
			if got := int32(binary.LittleEndian.Uint32(vtxMS[brVOff:])); got != -int32(finVOff) {
				t.Errorf("FinalizeVertex restart_branch_offset = %d, want %d", got, -int32(finVOff))
			}
			retVOff := finVOff + fvSize
			if got := binary.LittleEndian.Uint32(vtxMS[retVOff : retVOff+4]); got != MicroRetireHeader {
				t.Errorf("RetireStamp header = %#x, want %#x", got, MicroRetireHeader)
			}

			// 2. Fragment (3D) microsequence
			const rfVA = uint64(0xffffffa6_0008_0000)
			fragMS := BuildFragmentMicroseq(L, FragmentMicroseqArgs{
				RunFragmentVA: rfVA,
				BufferInfoVA:  0xffffffa0_0002_0000,
				SceneVA:       0xffffffa0_0003_0000,
				StatsFragVA:   0xffffffa0_0009_0000,
				WorkQueueVA:   0xffffffa8_000a_0000,
				NotifierVA:    0xffffffa0_000b_0000,
				FwStampVA:     0xffffffa0_000c_0000,
				VMSlot:        1,
				BufferSlot:    0,
				QueueID:       4,
				UUID:          42,
				EventSeq:      1,
				JobCounter:    7,
				NextStamp:     0x02000100,
			})
			sfSize := L.Get("microseq.StartFragment").Size
			ffSize := L.Get("microseq.FinalizeFragment").Size
			if len(fragMS) != sfSize+wSize+ffSize+rSize {
				t.Fatalf("fragMS len = %d, want %d", len(fragMS), sfSize+wSize+ffSize+rSize)
			}
			if got := binary.LittleEndian.Uint32(fragMS[0:4]); got != MicroOpStartFragment {
				t.Errorf("StartFragment header = %#x, want %#x", got, MicroOpStartFragment)
			}
			wantJP1VA := rfVA + uint64(L.Get("fragment.RunFragment").Off("job_params1"))
			if got := binary.LittleEndian.Uint64(fragMS[L.Get("microseq.StartFragment").Off("job_params1"):]); got != wantJP1VA {
				t.Errorf("StartFragment.job_params1 = %#x, want %#x", got, wantJP1VA)
			}
			if got := binary.LittleEndian.Uint32(fragMS[sfSize : sfSize+4]); got != MicroWaitFragment {
				t.Errorf("WaitForIdle(Fragment) header = %#x, want %#x", got, MicroWaitFragment)
			}
			finFOff := sfSize + wSize
			if got := binary.LittleEndian.Uint32(fragMS[finFOff : finFOff+4]); got != MicroOpFinalizeFragment {
				t.Errorf("FinalizeFragment header = %#x, want %#x", got, MicroOpFinalizeFragment)
			}
			brFOff := finFOff + L.Get("microseq.FinalizeFragment").Off("restart_branch_offset")
			if got := int32(binary.LittleEndian.Uint32(fragMS[brFOff:])); got != -int32(finFOff) {
				t.Errorf("FinalizeFragment restart_branch_offset = %d, want %d", got, -int32(finFOff))
			}
			retFOff := finFOff + ffSize
			if got := binary.LittleEndian.Uint32(fragMS[retFOff : retFOff+4]); got != MicroRetireHeader {
				t.Errorf("RetireStamp header = %#x, want %#x", got, MicroRetireHeader)
			}

			// 3. Barrier and InitBuffer
			bar := make([]byte, L.Get("workqueue.Barrier").Size)
			FillBarrier(L, bar, BarrierArgs{
				WaitFwStampVA: 0xffffffa0_0007_0000,
				WaitValue:     0x01000100,
				WaitSlot:      1,
				SelfStamp:     0x02000100,
				UUID:          42,
			})
			if got := binary.LittleEndian.Uint32(bar[0:4]); got != CmdBarrier {
				t.Errorf("Barrier.tag = %d, want %d", got, CmdBarrier)
			}
			if got := binary.LittleEndian.Uint32(bar[L.Get("workqueue.Barrier").Off("wait_value"):]); got != 0x01000100 {
				t.Errorf("Barrier.wait_value = %#x, want 0x01000100", got)
			}

			ib := make([]byte, L.Get("buffer.InitBuffer").Size)
			FillInitBuffer(L, ib, InitBufferArgs{
				VMSlot:       1,
				BufferSlot:   0,
				BlockCount:   TVBInitBlocks,
				BufferInfoVA: 0xffffffa0_0002_0000,
				StampValue:   0x01000100,
			})
			if got := binary.LittleEndian.Uint32(ib[0:4]); got != CmdInitBuffer {
				t.Errorf("InitBuffer.tag = %d, want %d", got, CmdInitBuffer)
			}
			if got := binary.LittleEndian.Uint32(ib[L.Get("buffer.InitBuffer").Off("block_count"):]); got != TVBInitBlocks {
				t.Errorf("InitBuffer.block_count = %d, want %d", got, TVBInitBlocks)
			}
		})
	}
}

func TestRunVertexAndRunFragmentBuilders(t *testing.T) {
	tc, err := ComputeTilingConfig(1280, 720, 1, 1)
	if err != nil {
		t.Fatal(err)
	}
	for _, ver := range []struct {
		name   string
		compat [3]uint32
	}{
		{"12.3", [3]uint32{12, 3, 0}},
		{"13.5", [3]uint32{13, 5, 0}},
	} {
		t.Run(ver.name, func(t *testing.T) {
			L, err := fw.For(int(G13), ver.compat)
			if err != nil {
				t.Fatal(err)
			}

			bctl := make([]byte, L.Get("buffer.BlockControl").Size)
			InitBlockControl(L, bctl, TVBInitBlocks)
			if got := binary.LittleEndian.Uint32(bctl[0:4]); got != TVBInitBlocks {
				t.Errorf("BlockControl.total = %d, want %d", got, TVBInitBlocks)
			}

			binfo := make([]byte, L.Get("buffer.Info").Size)
			FillBufferInfo(L, binfo, BufferInfoArgs{
				PageListVA:  0xffffffa4_0001_0000,
				BlockListVA: 0xffffffa4_0002_0000,
				BlockCtlVA:  0xffffffa8_0003_0000,
				CounterVA:   0xffffffa8_0004_0000,
				InitBlocks:  TVBInitBlocks,
				MaxBlocks:   TVBMaxBlocks,
			})
			if got := int32(binary.LittleEndian.Uint32(binfo[L.Get("buffer.Info").Off("last_id"):])); got != -1 {
				t.Errorf("buffer.Info.last_id = %d, want -1", got)
			}
			if got := binary.LittleEndian.Uint32(binfo[L.Get("buffer.Info").Off("block_size"):]); got != TVBBlockSize {
				t.Errorf("buffer.Info.block_size = %#x, want %#x", got, TVBBlockSize)
			}

			scene := make([]byte, L.Get("buffer.Scene").Size)
			FillScene(L, scene, 0x2_0010_0000, 0xffffffa8_0005_0000)
			if got := binary.LittleEndian.Uint64(scene[L.Get("buffer.Scene").Off("user_buffer"):]); got != 0x2_0010_0000 {
				t.Errorf("buffer.Scene.user_buffer = %#x", got)
			}

			rv := make([]byte, L.Get("vertex.RunVertex").Size)
			FillRunVertex(L, rv, RunVertexArgs{
				VMSlot:         1,
				BufferSlot:     0,
				QueueID:        3,
				UUID:           9,
				JobCounter:     1,
				NotifierVA:     0xffffffa0_0006_0000,
				BufferInfoVA:   0xffffffa0_0002_0000,
				SceneVA:        0xffffffa0_0003_0000,
				UnkBufferBufVA: 0xffffffa0_000d_0000,
				TVBTilemapVA:   0x2_0020_0000,
				TVBHeapMetaVA:  0x2_0030_0000,
				TVBLayerMetaVA: 0x2_0034_0000,
				TPCVA:          0x2_0040_0000,
				TPCSize:        uint64(tc.TPCSize),
				PreemptBuf1VA:  0x2_0050_0000,
				PreemptBuf2VA:  0x2_0051_b400,
				PreemptBuf3VA:  0x2_0051_b500,
				VDMBaseVA:      0x2_0060_0000,
				USCExecBase:    UserShaderBase,
				CoreMask:       [2]uint32{0xff, 0xff},
				Tiling:         tc,
				MicroseqVA:     0xffffffa0_000e_0000,
				MicroseqSize:   0x218,
				FragStampSlot:  2,
				FragStampValue: 0x02000100,
				StampVA:        0xffffffa8_0007_0004,
				FwStampVA:      0xffffffa0_0007_0004,
				NextStamp:      0x01000100,
				EventSlot:      1,
				EventSeq:       0,
				TimestampsVA:   0xffffffa8_000f_0000,
			})
			if got := binary.LittleEndian.Uint32(rv[0:4]); got != CmdRunVertex {
				t.Errorf("RunVertex.tag = %d, want %d", got, CmdRunVertex)
			}
			tpOff := L.Get("vertex.RunVertex").Off("tiling_params")
			if got := binary.LittleEndian.Uint16(rv[tpOff+L.Get("vertex.TilingParameters").Off("x_max"):]); got != 1279 {
				t.Errorf("TilingParameters.x_max = %d, want 1279", got)
			}
			if got := binary.LittleEndian.Uint16(rv[tpOff+L.Get("vertex.TilingParameters").Off("y_max"):]); got != 719 {
				t.Errorf("TilingParameters.y_max = %d, want 719", got)
			}

			rf := make([]byte, L.Get("fragment.RunFragment").Size)
			FillRunFragment(L, rf, RunFragmentArgs{
				VMSlot:         1,
				QueueID:        4,
				UUID:           9,
				JobCounter:     1,
				NotifierVA:     0xffffffa0_000b_0000,
				BufferInfoVA:   0xffffffa0_0002_0000,
				SceneVA:        0xffffffa0_0003_0000,
				UnkBufferBufVA: 0xffffffa0_000d_0000,
				TVBTilemapVA:   0x2_0020_0000,
				TVBHeapMetaVA:  0x2_0030_0000,
				TVBLayerMetaVA: 0x2_0034_0000,
				AuxFBVA:        0x2_0070_0000,
				ScissorBaseVA:  0x2_0080_0000,
				DBiasBaseVA:    0x2_0080_0100,
				USCExecBase:    UserShaderBase,
				BGPipeOff:      0x4000,
				BGRsrcSpec:     0x2,
				EOTPipeOff:     0x8000,
				EOTRsrcSpec:    0x10,
				Tiling:         tc,
				ProcessEmpty:   true,
				MicroseqVA:     0xffffffa0_0010_0000,
				MicroseqSize:   0x268,
				StampVA:        0xffffffa8_0007_0008,
				FwStampVA:      0xffffffa0_0007_0008,
				NextStamp:      0x02000100,
				EventSlot:      2,
				EventSeq:       0,
				TimestampsVA:   0xffffffa8_000f_0010,
			})
			if got := binary.LittleEndian.Uint32(rf[0:4]); got != CmdRunFragment {
				t.Errorf("RunFragment.tag = %d, want %d", got, CmdRunFragment)
			}
			if got := binary.LittleEndian.Uint32(rf[L.Get("fragment.RunFragment").Off("process_empty_tiles"):]); got != 1 {
				t.Errorf("RunFragment.process_empty_tiles = %d, want 1", got)
			}
			jp2Off := L.Get("fragment.RunFragment").Off("job_params2")
			if got := binary.LittleEndian.Uint32(rf[jp2Off+L.Get("fragment.JobParameters2").Off("eot_usc"):]); got != 0x8000 {
				t.Errorf("JobParameters2.eot_usc = %#x, want 0x8000", got)
			}
		})
	}
}

func TestComputeTilingConfig(t *testing.T) {
	cases := []struct {
		w, h                 uint32
		wantTX, wantTY       uint32
		wantMTileX, wantMTY  uint32
	}{
		{64, 64, 2, 2, 4, 4},
		{1280, 720, 40, 23, 12, 8},
		{1728, 1117, 54, 35, 16, 12},
		{3456, 2234, 108, 70, 28, 20},
	}
	for _, tc := range cases {
		cfg, err := ComputeTilingConfig(tc.w, tc.h, 1, 1)
		if err != nil {
			t.Fatalf("%dx%d: %v", tc.w, tc.h, err)
		}
		if cfg.TilesX != tc.wantTX || cfg.TilesY != tc.wantTY {
			t.Errorf("%dx%d tiles = %dx%d, want %dx%d", tc.w, tc.h, cfg.TilesX, cfg.TilesY, tc.wantTX, tc.wantTY)
		}
		if cfg.TilesPerMTileX != tc.wantMTileX || cfg.TilesPerMTileY != tc.wantMTY {
			t.Errorf("%dx%d mtiles = %dx%d, want %dx%d", tc.w, tc.h, cfg.TilesPerMTileX, cfg.TilesPerMTileY, tc.wantMTileX, tc.wantMTY)
		}
		if cfg.TPCSize%PageSize != 0 || cfg.TVBTilemapSize%PageSize != 0 {
			t.Errorf("%dx%d buffers not page-aligned: tpc=%#x tilemap=%#x", tc.w, tc.h, cfg.TPCSize, cfg.TVBTilemapSize)
		}
	}

	if _, err := ComputeTilingConfig(0, 64, 1, 1); err == nil {
		t.Error("expected error for width=0")
	}
	if _, err := ComputeTilingConfig(64, 64, 1, 8); err == nil {
		t.Error("expected error for unsupported MSAA=8")
	}
}

func TestHardware3DDescriptors(t *testing.T) {
	// Scissor
	sc := EncodeScissor(10, 20, 640, 480)
	if got := binary.LittleEndian.Uint32(sc[0:4]); got != (10 | (640 << 16)) {
		t.Errorf("Scissor word0 = %#08x", got)
	}
	if got := binary.LittleEndian.Uint32(sc[4:8]); got != (20 | (480 << 16)) {
		t.Errorf("Scissor word1 = %#08x", got)
	}

	// Depth bias
	db := EncodeDepthBias(1.5, -2.0, 0.25)
	if got := math.Float32frombits(binary.LittleEndian.Uint32(db[0:4])); got != 1.5 {
		t.Errorf("DepthBias constant = %v, want 1.5", got)
	}
	if got := math.Float32frombits(binary.LittleEndian.Uint32(db[4:8])); got != -2.0 {
		t.Errorf("DepthBias slope = %v, want -2.0", got)
	}
	if got := math.Float32frombits(binary.LittleEndian.Uint32(db[8:12])); got != 0.25 {
		t.Errorf("DepthBias clamp = %v, want 0.25", got)
	}

	// PPP State packet: 14 dwords = 56 bytes
	ppp := BuildPPPState(PPPStateConfig{
		Width:         640,
		Height:        480,
		TilesX:        20,
		TilesY:        15,
		ScissorEnable: true,
		DepthClip:     true,
	})
	if len(ppp) != 56 {
		t.Fatalf("PPP state len = %d, want 56", len(ppp))
	}
	if got := binary.LittleEndian.Uint32(ppp[4:8]); got != 0x6 {
		t.Errorf("PPP control = %#x, want 0x6 (scissor+depthclip)", got)
	}

	// VDM stream terminate: 8 bytes
	vdmTerm := BuildVDMStreamTerminate()
	if len(vdmTerm) != 8 || binary.LittleEndian.Uint32(vdmTerm[0:4]) != VDMBlockStreamTerminate<<29 {
		t.Errorf("VDM terminate = %x", vdmTerm)
	}

	// VDM draw stream: 44 bytes
	vdmDraw, err := BuildVDMDraw(0x2_0001_0000, uint32(len(ppp)/4), 0x4000, 3)
	if err != nil {
		t.Fatal(err)
	}
	if len(vdmDraw) != 44 {
		t.Fatalf("VDM draw len = %d, want 44", len(vdmDraw))
	}
	if got := binary.LittleEndian.Uint32(vdmDraw[20:24]); got != 3 {
		t.Errorf("VDM draw vertexCount = %d, want 3", got)
	}

	// PBE linear BGRA8888 descriptor: 24 bytes
	pbe, err := EncodePBEBGRA8888Linear(0x2_0010_0000, 64, 64, 256)
	if err != nil {
		t.Fatal(err)
	}
	if got := binary.LittleEndian.Uint32(pbe[4:8]); got != 0x0010_0000 {
		t.Errorf("PBE addr lo = %#x, want 0x00100000", got)
	}
	if got := binary.LittleEndian.Uint32(pbe[8:12]); got != 0x2 {
		t.Errorf("PBE addr hi = %#x, want 0x2", got)
	}
	if got := binary.LittleEndian.Uint32(pbe[12:16]); got != (63 | (63 << 14)) {
		t.Errorf("PBE dims = %#x", got)
	}
	if got := binary.LittleEndian.Uint32(pbe[16:20]); got != 15 {
		t.Errorf("PBE stride = %d, want 15 (256/16 - 1)", got)
	}
	if _, err := EncodePBEBGRA8888Linear(0x2_0010_0004, 64, 64, 256); err == nil {
		t.Error("expected error for unaligned PBE VA")
	}

	// USC EOT pipeline: 8 (Texture/PBE) + 4 (Shared) + 6 (Shader) + 4 (Registers) + 2 (NoPreshader) = 24 bytes
	eotPipe, err := BuildUSCEOTPipeline(0x4000, 8, 0x2_0080_0200)
	if err != nil {
		t.Fatal(err)
	}
	if len(eotPipe) != 24 {
		t.Fatalf("USC EOT pipeline len = %d, want 24", len(eotPipe))
	}
	if got := binary.LittleEndian.Uint64(eotPipe[0:8]) & 0xff; got != uscTagTexture {
		t.Errorf("USC EOT tag = %#x, want %#x", got, uscTagTexture)
	}

	// Clear color packing
	cc := PackClearColorBGRA(color.RGBA{R: 0xff, G: 0x00, B: 0x80, A: 0xff})
	if got := math.Float32frombits(binary.LittleEndian.Uint32(cc[0:4])); got != 1.0 {
		t.Errorf("ClearColor R = %v, want 1.0", got)
	}
	if got := math.Float32frombits(binary.LittleEndian.Uint32(cc[4:8])); got != 0.0 {
		t.Errorf("ClearColor G = %v, want 0.0", got)
	}
	if got := math.Float32frombits(binary.LittleEndian.Uint32(cc[12:16])); got != 1.0 {
		t.Errorf("ClearColor A = %v, want 1.0", got)
	}
}
