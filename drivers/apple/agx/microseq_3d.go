package agx

import "godeep/drivers/apple/agx/fw"

// Stage 5 3D / Tiler microsequence opcodes and pipe wait masks
// (Asahi: drivers/gpu/drm/asahi/fw/microseq.rs, MIT).
const (
	MicroOpWaitForIdle2     uint32 = 0x02
	MicroOpTimestamp        uint32 = 0x19
	MicroOpStartFragment    uint32 = 0x22 // Start3D
	MicroOpFinalizeFragment uint32 = 0x23 // Finalize3D
	MicroOpStartVertex      uint32 = 0x24 // StartTA
	MicroOpFinalizeVertex   uint32 = 0x25 // FinalizeTA

	MicroPipeVertex   uint32 = 1 << 9  // 0x0200
	MicroPipeFragment uint32 = 1 << 10 // 0x0400

	MicroWaitVertex   uint32 = MicroOpWaitForIdle | (MicroPipeVertex << 8)
	MicroWaitFragment uint32 = MicroOpWaitForIdle | (MicroPipeFragment << 8)

	MicroTimestampStart uint32 = MicroOpTimestamp
	MicroTimestampEnd   uint32 = MicroOpTimestamp | (1 << 31)
)

// VertexMicroseqArgs holds the GPU VAs and IDs for BuildVertexMicroseq.
type VertexMicroseqArgs struct {
	RunVertexVA  uint64
	BufferInfoVA uint64
	SceneVA      uint64
	StatsVtxVA   uint64
	WorkQueueVA  uint64
	NotifierVA   uint64
	FwStampVA    uint64
	VMSlot       uint32
	BufferSlot   uint32
	QueueID      uint32
	UUID         uint32
	EventSeq     uint64
	JobCounter   uint64
	NextStamp    uint32
}

// BuildVertexMicroseq encodes the 4-op firmware microsequence for a tiler/vertex
// (TA) job: StartVertex → WaitForIdle(Vertex) → FinalizeVertex → RetireStamp
// (Asahi: queue/render.rs).
func BuildVertexMicroseq(L fw.Layouts, a VertexMicroseqArgs) []byte {
	rvLay := L.Get("vertex.RunVertex")
	startLay := L.Get("microseq.StartVertex")
	waitLay := L.Get("microseq.WaitForIdle")
	finLay := L.Get("microseq.FinalizeVertex")
	retLay := L.Get("microseq.RetireStamp")

	startOff := 0
	waitOff := startOff + startLay.Size
	finOff := waitOff + waitLay.Size
	retOff := finOff + finLay.Size
	buf := make([]byte, retOff+retLay.Size)

	tilingVA := a.RunVertexVA + uint64(rvLay.Off("tiling_params"))
	jp1VA := a.RunVertexVA + uint64(rvLay.Off("job_params1"))
	unkPointeeVA := a.RunVertexVA + uint64(rvLay.Off("unk_pointee"))
	var unkJobBufVA uint64
	if fl, ok := rvLay.Field("unk_buf_0"); ok {
		unkJobBufVA = a.RunVertexVA + uint64(fl.Off)
	}
	var notifierBufVA uint64
	if stFl, ok := L.Get("event.Notifier").Field("state"); ok {
		if ubFl, ok := L.Get("event.NotifierState").Field("unk_buf"); ok {
			notifierBufVA = a.NotifierVA + uint64(stFl.Off) + uint64(ubFl.Off)
		}
	}

	// 1. StartVertex (StartTA)
	sw := L.Writer("microseq.StartVertex", buf[startOff:])
	sw.Set("header", int64(MicroOpStartVertex))
	sw.Ptr("tiling_params", tilingVA)
	sw.Ptr("job_params1", jp1VA)
	sw.Ptr("buffer", a.BufferInfoVA)
	sw.Ptr("scene", a.SceneVA)
	sw.Ptr("stats", a.StatsVtxVA)
	sw.Ptr("work_queue", a.WorkQueueVA)
	sw.Set("vm_slot", int64(a.VMSlot))
	sw.Set("unk_38", 1)
	sw.Set("event_generation", int64(a.QueueID))
	sw.Set("buffer_slot", int64(a.BufferSlot))
	sw.Set("event_seq", int64(a.EventSeq))
	sw.Ptr("unk_pointer", unkPointeeVA)
	if unkJobBufVA != 0 {
		sw.Ptr("unk_job_buf", unkJobBufVA)
	}
	sw.Set("uuid", int64(a.UUID))
	sw.Set("counter", int64(a.JobCounter))
	if notifierBufVA != 0 {
		sw.Ptr("notifier_buf", notifierBufVA)
	}

	// 2. WaitForIdle(Vertex)
	ww := L.Writer("microseq.WaitForIdle", buf[waitOff:])
	ww.Set("header", int64(MicroWaitVertex))

	// 3. FinalizeVertex (FinalizeTA)
	fwW := L.Writer("microseq.FinalizeVertex", buf[finOff:])
	fwW.Set("header", int64(MicroOpFinalizeVertex))
	fwW.Ptr("scene", a.SceneVA)
	fwW.Ptr("buffer", a.BufferInfoVA)
	fwW.Ptr("stats", a.StatsVtxVA)
	fwW.Ptr("work_queue", a.WorkQueueVA)
	fwW.Set("vm_slot", int64(a.VMSlot))
	fwW.Ptr("unk_pointer", unkPointeeVA)
	fwW.Set("uuid", int64(a.UUID))
	fwW.Ptr("fw_stamp", a.FwStampVA)
	fwW.Set("stamp_value", int64(a.NextStamp))
	fwW.Set("restart_branch_offset", int64(startOff-finOff))
	fwW.Set("has_attachments", 0)

	// 4. RetireStamp
	rw := L.Writer("microseq.RetireStamp", buf[retOff:])
	rw.Set("header", int64(MicroRetireHeader))

	return buf
}

// FragmentMicroseqArgs holds the GPU VAs and IDs for BuildFragmentMicroseq.
type FragmentMicroseqArgs struct {
	RunFragmentVA uint64
	BufferInfoVA  uint64
	SceneVA       uint64
	StatsFragVA   uint64
	WorkQueueVA   uint64
	NotifierVA    uint64
	FwStampVA     uint64
	VMSlot        uint32
	BufferSlot    uint32
	QueueID       uint32
	UUID          uint32
	EventSeq      uint64
	JobCounter    uint64
	NextStamp     uint32
}

// BuildFragmentMicroseq encodes the 4-op firmware microsequence for a fragment
// (3D) job: StartFragment → WaitForIdle(Fragment) → FinalizeFragment → RetireStamp
// (Asahi: queue/render.rs).
func BuildFragmentMicroseq(L fw.Layouts, a FragmentMicroseqArgs) []byte {
	rfLay := L.Get("fragment.RunFragment")
	startLay := L.Get("microseq.StartFragment")
	waitLay := L.Get("microseq.WaitForIdle")
	finLay := L.Get("microseq.FinalizeFragment")
	retLay := L.Get("microseq.RetireStamp")

	startOff := 0
	waitOff := startOff + startLay.Size
	finOff := waitOff + waitLay.Size
	retOff := finOff + finLay.Size
	buf := make([]byte, retOff+retLay.Size)

	jp1VA := a.RunFragmentVA + uint64(rfLay.Off("job_params1"))
	jp2VA := a.RunFragmentVA + uint64(rfLay.Off("job_params2"))
	busyVA := a.RunFragmentVA + uint64(rfLay.Off("busy_flag"))
	overflowVA := a.RunFragmentVA + uint64(rfLay.Off("tvb_overflow_count"))
	unkPointeeVA := a.RunFragmentVA + uint64(rfLay.Off("unk_pointee"))
	unk758VA := a.RunFragmentVA + uint64(rfLay.Off("unk_758_flag"))
	var unkJobBufVA uint64
	if fl, ok := rfLay.Field("unk_buf_0"); ok {
		unkJobBufVA = a.RunFragmentVA + uint64(fl.Off)
	}
	var notifierBufVA uint64
	if stFl, ok := L.Get("event.Notifier").Field("state"); ok {
		if ubFl, ok := L.Get("event.NotifierState").Field("unk_buf"); ok {
			notifierBufVA = a.NotifierVA + uint64(stFl.Off) + uint64(ubFl.Off)
		}
	}

	// 1. StartFragment (Start3D)
	sw := L.Writer("microseq.StartFragment", buf[startOff:])
	sw.Set("header", int64(MicroOpStartFragment))
	sw.Ptr("job_params2", jp2VA)
	sw.Ptr("job_params1", jp1VA)
	sw.Ptr("scene", a.SceneVA)
	sw.Ptr("stats", a.StatsFragVA)
	sw.Ptr("busy_flag", busyVA)
	sw.Ptr("tvb_overflow_count", overflowVA)
	sw.Ptr("unk_pointer", unkPointeeVA)
	sw.Ptr("work_queue", a.WorkQueueVA)
	sw.Ptr("work_item", a.RunFragmentVA)
	sw.Set("vm_slot", int64(a.VMSlot))
	sw.Set("unk_50", 1)
	sw.Set("event_generation", int64(a.QueueID))
	sw.Set("buffer_slot", int64(a.BufferSlot))
	sw.Set("sync_grow", 0)
	sw.Set("event_seq", int64(a.EventSeq))
	sw.Ptr("unk_758_flag", unk758VA)
	if unkJobBufVA != 0 {
		sw.Ptr("unk_job_buf", unkJobBufVA)
	}
	sw.Set("uuid", int64(a.UUID))
	sw.Set("counter", int64(a.JobCounter))
	if notifierBufVA != 0 {
		sw.Ptr("notifier_buf", notifierBufVA)
	}

	// 2. WaitForIdle(Fragment)
	ww := L.Writer("microseq.WaitForIdle", buf[waitOff:])
	ww.Set("header", int64(MicroWaitFragment))

	// 3. FinalizeFragment (Finalize3D)
	fwW := L.Writer("microseq.FinalizeFragment", buf[finOff:])
	fwW.Set("header", int64(MicroOpFinalizeFragment))
	fwW.Set("uuid", int64(a.UUID))
	fwW.Ptr("fw_stamp", a.FwStampVA)
	fwW.Set("stamp_value", int64(a.NextStamp))
	fwW.Ptr("scene", a.SceneVA)
	fwW.Ptr("buffer", a.BufferInfoVA)
	fwW.Ptr("stats", a.StatsFragVA)
	fwW.Ptr("unk_pointer", unkPointeeVA)
	fwW.Ptr("busy_flag", busyVA)
	fwW.Ptr("work_queue", a.WorkQueueVA)
	fwW.Ptr("work_item", a.RunFragmentVA)
	fwW.Set("vm_slot", int64(a.VMSlot))
	fwW.Ptr("unk_758_flag", unk758VA)
	fwW.Set("restart_branch_offset", int64(startOff-finOff))
	fwW.Set("has_attachments", 0)

	// 4. RetireStamp
	rw := L.Writer("microseq.RetireStamp", buf[retOff:])
	rw.Set("header", int64(MicroRetireHeader))

	return buf
}

// BarrierArgs holds the synchronization targets for FillBarrier.
type BarrierArgs struct {
	WaitFwStampVA uint64
	WaitValue     uint32
	WaitSlot      uint32
	SelfStamp     uint32
	UUID          uint32
	External      uint32
	InternalType  uint32
}

// FillBarrier populates a workqueue.Barrier command that stalls a pipe until
// WaitFwStampVA reaches WaitValue (Asahi: workqueue.rs Barrier).
func FillBarrier(L fw.Layouts, dst []byte, a BarrierArgs) {
	w := L.Writer("workqueue.Barrier", dst)
	w.Set("tag", int64(CmdBarrier))
	w.Ptr("wait_stamp", a.WaitFwStampVA)
	w.Set("wait_value", int64(a.WaitValue))
	w.Set("wait_slot", int64(a.WaitSlot))
	w.Set("stamp_self", int64(a.SelfStamp))
	w.Set("uuid", int64(a.UUID))
	w.Set("external_barrier", int64(a.External))
	w.Set("internal_barrier_type", int64(a.InternalType))
}

// InitBufferArgs holds the arguments for FillInitBuffer.
type InitBufferArgs struct {
	VMSlot       uint32
	BufferSlot   uint32
	BlockCount   uint32
	BufferInfoVA uint64
	StampValue   uint32
}

// FillInitBuffer populates a buffer.InitBuffer workqueue command that registers
// a TVB buffer manager pool with the firmware before its first TA/3D pass
// (Asahi: buffer.rs InitBuffer).
func FillInitBuffer(L fw.Layouts, dst []byte, a InitBufferArgs) {
	w := L.Writer("buffer.InitBuffer", dst)
	w.Set("tag", int64(CmdInitBuffer))
	w.Set("vm_slot", int64(a.VMSlot))
	w.Set("buffer_slot", int64(a.BufferSlot))
	w.Set("block_count", int64(a.BlockCount))
	w.Ptr("buffer", a.BufferInfoVA)
	w.Set("stamp_value", int64(a.StampValue))
}
