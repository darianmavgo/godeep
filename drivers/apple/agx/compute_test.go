package agx

import (
	"encoding/binary"
	"testing"

	"godeep/drivers/apple/agx/fw"
)

func TestToGroups(t *testing.T) {
	cases := []struct {
		val, group, bits, want uint32
	}{
		{0, 64, 3, 1},       // 0 clamps to 1
		{1, 64, 3, 1},       // round up to 1 group
		{64, 64, 3, 1},      // exact 1 group
		{65, 64, 3, 2},      // 2 groups
		{512, 64, 3, 0},     // 8 == 1<<3 encodes as 0 ("all")
		{65536, 256, 8, 0},  // 256 == 1<<8 encodes as 0
		{8, 8, 5, 1},        // 8 regs -> 1
		{16, 8, 5, 2},       // 16 regs -> 2
		{256, 8, 5, 0},      // 32 == 1<<5 -> 0
		{6, 1, 6, 6},        // 6 half-regs
		{64, 1, 6, 0},       // 64 half-regs -> 0
	}
	for _, tc := range cases {
		if got := toGroups(tc.val, tc.group, tc.bits); got != tc.want {
			t.Errorf("toGroups(%d, %d, %d) = %d, want %d", tc.val, tc.group, tc.bits, got, tc.want)
		}
	}
}

func TestBuildUSCPipelineAndCDM(t *testing.T) {
	// Without uniforms: 4 (Shared) + 6 (Shader) + 4 (Registers) + 2 (NoPreshader) = 16 bytes.
	uscNop, err := BuildUSCPipeline(0x4000, 8, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(uscNop) != 16 {
		t.Fatalf("uscNop len = %d, want 16", len(uscNop))
	}
	if got := binary.LittleEndian.Uint32(uscNop[0:4]); got != 0x0000904d {
		t.Errorf("USC Shared = %#08x, want 0x0000904d", got)
	}
	if got := binary.LittleEndian.Uint16(uscNop[4:6]); got != 0x0c0d {
		t.Errorf("USC Shader header = %#04x, want 0x0c0d", got)
	}
	if got := binary.LittleEndian.Uint32(uscNop[6:10]); got != 0x4000 {
		t.Errorf("USC Shader code = %#08x, want 0x4000", got)
	}
	if got := binary.LittleEndian.Uint32(uscNop[10:14]); got != 0x0000018d {
		t.Errorf("USC Registers = %#08x, want 0x0000018d", got)
	}
	if got := binary.LittleEndian.Uint16(uscNop[14:16]); got != 0x0088 {
		t.Errorf("USC NoPreshader = %#04x, want 0x0088", got)
	}

	// With uniforms: 8 + 16 = 24 bytes.
	const uniVA = uint64(0x2_0001_0000)
	uscUni, err := BuildUSCPipeline(0x8000, 8, uniVA, 6)
	if err != nil {
		t.Fatal(err)
	}
	if len(uscUni) != 24 {
		t.Fatalf("uscUni len = %d, want 24", len(uscUni))
	}
	wantUni := uint64(0x1d) | (6 << 20) | ((uniVA >> 2) << 26)
	if got := binary.LittleEndian.Uint64(uscUni[0:8]); got != wantUni {
		t.Errorf("USC Uniform = %#016x, want %#016x", got, wantUni)
	}

	// Direct CDM control stream: 4 + 4 + 12 + 12 + 4 + 8 = 44 bytes.
	cdm, err := BuildCDMDirect(0x8000, 6, [3]uint32{256, 1, 1}, [3]uint32{64, 1, 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(cdm) != 44 {
		t.Fatalf("cdm len = %d, want 44", len(cdm))
	}
	if got := binary.LittleEndian.Uint32(cdm[0:4]); got != 0x00001012 {
		t.Errorf("CDM Launch Word 0 = %#08x, want 0x00001012", got)
	}
	if got := binary.LittleEndian.Uint32(cdm[4:8]); got != 0x8000 {
		t.Errorf("CDM Launch Word 1 = %#08x, want 0x8000", got)
	}
	if got := binary.LittleEndian.Uint32(cdm[8:12]); got != 256 {
		t.Errorf("CDM Global.X = %d, want 256", got)
	}
	if got := binary.LittleEndian.Uint32(cdm[20:24]); got != 64 {
		t.Errorf("CDM Local.X = %d, want 64", got)
	}
	if got := binary.LittleEndian.Uint32(cdm[32:36]); got != 0x600fffff {
		t.Errorf("CDM Barrier = %#08x, want 0x600fffff", got)
	}
	if got := binary.LittleEndian.Uint32(cdm[36:40]); got != 0x40000000 {
		t.Errorf("CDM Terminate word 0 = %#08x, want 0x40000000", got)
	}
}

func TestAGXISAEncodings(t *testing.T) {
	// Verify every instruction bit-for-bit against Mesa's agx_pack.c.
	if got := binary.LittleEndian.Uint32(EncodeGetSR32(0, agxSRThreadPosInGridX)); got != 0x04100172 {
		t.Errorf("get_sr r0, sr80 = %#08x, want 0x04100172", got)
	}
	if got := binary.LittleEndian.Uint64(EncodeIAdd32UniformImm(2, 4, 0)); got != 0x000000000584050e {
		t.Errorf("iadd r1, u2, 0 = %#016x, want 0x000000000584050e", got)
	}
	if got := binary.LittleEndian.Uint64(EncodeIAdd32UniformReg(2, 4, 0)); got != 0x000000640584050e {
		t.Errorf("iadd r1, u2, r0 = %#016x, want 0x000000640584050e", got)
	}
	if got := binary.LittleEndian.Uint64(EncodeDeviceStore32(2, 0, 0, 0)); got != 0x0012f0000c000945 {
		t.Errorf("device_store r1, u0_u1, r0 = %#016x, want 0x0012f0000c000945", got)
	}
	if got := binary.LittleEndian.Uint16(EncodeWait(0)); got != 0x0038 {
		t.Errorf("wait 0 = %#04x, want 0x0038", got)
	}
	if got := binary.LittleEndian.Uint16(EncodeStop()); got != 0x0088 {
		t.Errorf("stop = %#04x, want 0x0088", got)
	}
	// ShaderNop: stop (2) + 8*trap (16) = 18 bytes.
	if len(ShaderNop.Code) != 18 {
		t.Errorf("ShaderNop len = %d, want 18", len(ShaderNop.Code))
	}
	// ShaderFill32 & ShaderSeq32: get_sr(4) + iadd(8) + device_store(8) + wait(2) + stop(2) + 8*trap(16) = 40 bytes.
	if len(ShaderFill32.Code) != 40 || len(ShaderSeq32.Code) != 40 {
		t.Errorf("shader lens fill=%d seq=%d, want 40", len(ShaderFill32.Code), len(ShaderSeq32.Code))
	}
}

func TestComputeFirmwareBuilders(t *testing.T) {
	// Exercise every firmware builder on BOTH G13 12.3 and G13 13.5 layouts.
	// fw.Writer panics on any unknown field name or type mismatch.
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

			nl := make([]byte, L.Get("event.NotifierList").Size)
			InitNotifierList(L, nl, 0xffffffa800010000)
			// list_head.next must self-link to list_head.
			nextOff := L.Get("event.NotifierList").Off("list_head") + L.Get("event.LinkedListHead").Off("next")
			if got := binary.LittleEndian.Uint64(nl[nextOff:]); got != 0xffffffa800010000 {
				t.Errorf("NotifierList self-link = %#x", got)
			}

			notif := make([]byte, L.Get("event.Notifier").Size)
			InitNotifier(L, notif, 0xffffffa800020000, 2)
			if got := binary.LittleEndian.Uint32(notif[L.Get("event.Notifier").Off("unk_10"):]); got != 0x50 {
				t.Errorf("Notifier.unk_10 = %#x, want 0x50", got)
			}

			gctx := make([]byte, L.Get("workqueue.GpuContextData").Size)
			InitGpuContextData(L, gctx)
			if gctx[0] != 0xff || gctx[5] != 1 || gctx[0x23] != 2 {
				t.Errorf("GpuContextData defaults wrong: %x %x %x", gctx[0], gctx[5], gctx[0x23])
			}

			qi := make([]byte, L.Get("workqueue.QueueInfo").Size)
			InitQueueInfo(L, qi, 0xffffffa800030000, 0xffffffa800040000, 0xffffffa800010000, 0xffffffa000050000, 0xffffffa800060000, 2, 2)
			if got := int32(binary.LittleEndian.Uint32(qi[L.Get("workqueue.QueueInfo").Off("event_id"):])); got != -1 {
				t.Errorf("QueueInfo.event_id = %d, want -1", got)
			}

			ms := BuildComputeMicroseq(L, ComputeMicroseqArgs{
				RunComputeVA: 0xffffffa600010000,
				StatsCompVA:  0xffffffa000020000,
				WorkQueueVA:  0xffffffa800070000,
				NotifierVA:   0xffffffa000080000,
				FwStampVA:    0xffffffa000090000,
				VMSlot:       1,
				QueueID:      2,
				EventSeq:     0,
				JobCounter:   0,
				NextStamp:    0x00000100,
			})
			startSize := L.Get("microseq.StartCompute").Size
			waitSize := L.Get("microseq.WaitForIdle").Size
			finSize := L.Get("microseq.FinalizeCompute").Size
			retSize := L.Get("microseq.RetireStamp").Size
			if len(ms) != startSize+waitSize+finSize+retSize {
				t.Fatalf("microseq len = %d, want %d", len(ms), startSize+waitSize+finSize+retSize)
			}
			if got := binary.LittleEndian.Uint32(ms[0:4]); got != MicroOpStartCompute {
				t.Errorf("StartCompute header = %#x", got)
			}
			if got := binary.LittleEndian.Uint32(ms[startSize : startSize+4]); got != MicroWaitCompute {
				t.Errorf("WaitForIdle header = %#x, want %#x", got, MicroWaitCompute)
			}
			finOff := startSize + waitSize
			if got := binary.LittleEndian.Uint32(ms[finOff : finOff+4]); got != MicroOpFinalizeCompute {
				t.Errorf("FinalizeCompute header = %#x", got)
			}
			brOff := finOff + L.Get("microseq.FinalizeCompute").Off("restart_branch_offset")
			if got := int32(binary.LittleEndian.Uint32(ms[brOff:])); got != -int32(finOff) {
				t.Errorf("restart_branch_offset = %d, want %d", got, -int32(finOff))
			}
			retOff := finOff + finSize
			if got := binary.LittleEndian.Uint32(ms[retOff : retOff+4]); got != MicroRetireHeader {
				t.Errorf("RetireStamp header = %#x, want %#x", got, MicroRetireHeader)
			}

			rc := make([]byte, L.Get("compute.RunCompute").Size)
			FillRunCompute(L, rc, RunComputeArgs{
				VMSlot:       1,
				QueueID:      2,
				JobCounter:   0,
				NotifierVA:   0xffffffa000080000,
				PreemptBufVA: 0x2_0010_0000,
				Preempt1Size: 0x3bd00,
				CDMBaseVA:    0x2_0001_0000,
				CDMEndVA:     0x2_0001_002c,
				USCExecBase:  UserShaderBase,
				MicroseqVA:   0xffffffa0000a0000,
				MicroseqSize: uint32(len(ms)),
				StampVA:      0xffffffa800090000,
				FwStampVA:    0xffffffa000090000,
				NextStamp:    0x00000100,
				EventSlot:    0,
				EventSeq:     0,
				TimestampsVA: 0xffffffa8000b0000,
			})
			if got := binary.LittleEndian.Uint32(rc[0:4]); got != CmdRunCompute {
				t.Errorf("RunCompute.tag = %d, want %d", got, CmdRunCompute)
			}

			pm := make([]byte, PipeMsgSize)
			FillRunWorkQueueMsg(L, pm, PipeCompute, 0xffffffa800070000, 1, 0, true)
			if got := binary.LittleEndian.Uint32(pm[0:4]); got != PipeCompute {
				t.Errorf("RunWorkQueueMsg.pipe_type = %d, want %d", got, PipeCompute)
			}
			if pm[L.Get("channels.RunWorkQueueMsg").Off("is_new")] != 1 {
				t.Errorf("RunWorkQueueMsg.is_new = 0, want 1")
			}
		})
	}
}

func TestParseEventMsgAndStampReached(t *testing.T) {
	// Flag event with bits 0 and 65 set.
	raw := make([]byte, EventMsgSize)
	binary.LittleEndian.PutUint32(raw[0:], EventTagFlag)
	binary.LittleEndian.PutUint32(raw[4:], 1<<0)
	binary.LittleEndian.PutUint32(raw[12:], 1<<1) // slot 64+1 = 65
	ev := ParseEventMsg(raw)
	if ev.Tag != EventTagFlag || ev.Firing[0] != 1 || ev.Firing[2] != 2 {
		t.Fatalf("ParseEventMsg Flag = %+v", ev)
	}

	// ChannelError event.
	clear(raw)
	binary.LittleEndian.PutUint32(raw[0:], EventTagChannelError)
	binary.LittleEndian.PutUint32(raw[4:], 1) // DMKill
	binary.LittleEndian.PutUint32(raw[8:], PipeCompute)
	binary.LittleEndian.PutUint32(raw[12:], 3)
	binary.LittleEndian.PutUint32(raw[16:], 0x03000200)
	ev = ParseEventMsg(raw)
	if ev.Tag != EventTagChannelError || ev.ErrorType != 1 || ev.PipeType != PipeCompute || ev.EventSlot != 3 || ev.EventValue != 0x03000200 {
		t.Fatalf("ParseEventMsg ChannelError = %+v", ev)
	}

	// Stamp comparison & wraparound.
	if stampReached(0x01000000, 0x01000100) {
		t.Error("0x01000000 should not have reached 0x01000100")
	}
	if !stampReached(0x01000100, 0x01000100) {
		t.Error("0x01000100 should have reached 0x01000100")
	}
	if !stampReached(0x01000200, 0x01000100) {
		t.Error("0x01000200 should have passed 0x01000100")
	}
	if !stampReached(0x00000100, 0xffffff00) {
		t.Error("wraparound failed: 0x00000100 should be after 0xffffff00")
	}
}
