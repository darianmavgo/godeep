package agx

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"image/color"
	"sync"
	"sync/atomic"
	"time"

	"godeep/drivers/apple/agx/fw"
)

// AGX hardware pipe indices (matching Channels.Pipes[priority][kind]).
const (
	PipeVertex   = 0
	PipeFragment = 1
	PipeCompute  = 2

	// WorkQueue CommandType discriminants (Asahi: fw/workqueue.rs).
	CmdRunVertex   uint32 = 0
	CmdRunFragment uint32 = 1
	CmdRunBlitter  uint32 = 2
	CmdRunCompute  uint32 = 3
	CmdBarrier     uint32 = 4
	CmdInitBuffer  uint32 = 6

	// Microsequence opcodes (Asahi: fw/microseq.rs).
	MicroOpWaitForIdle     uint32 = 0x01
	MicroOpRetireStamp     uint32 = 0x18
	MicroOpStartCompute    uint32 = 0x29
	MicroOpFinalizeCompute uint32 = 0x2a

	MicroPipeCompute   uint32 = 1 << 15
	MicroWaitCompute   uint32 = MicroOpWaitForIdle | (MicroPipeCompute << 8)
	MicroRetireHeader  uint32 = MicroOpRetireStamp | 0x40000000

	// Compute workqueue parameters (Asahi: queue/mod.rs, workqueue.rs).
	workQueueSize     = 0x500
	workQueuePriority = 2 // default normal priority
	gpuBufSize        = 0x2c18

	// Default job completion timeout.
	JobTimeout = 5 * time.Second
)

// Shader describes a precompiled AGX compute shader binary ready to be
// uploaded into a user GPU VM's shader heap.
type Shader struct {
	Name            string
	Code            []byte    // AGX G13 USC machine code
	ThreadsPerGroup [3]uint32 // default local threadgroup dimensions
	Registers       uint32    // USC 16-bit register count (rounded to groups of 8)
	UniformHalfs    uint32    // number of 16-bit uniform half-registers (0..64)
}

// Precompiled AGX G13 compute shader kernels encoded directly in the G13 USC
// instruction set (cdm.go).
var (
	// ShaderNop is a minimal valid AGX G13 compute shader (`stop` + trap footer).
	ShaderNop = Shader{
		Name:            "nop",
		Code:            buildShaderNop(),
		ThreadsPerGroup: [3]uint32{1, 1, 1},
		Registers:       8,
		UniformHalfs:    0,
	}
	// ShaderFill32 fills dst[tid] = value for tid in [0, global.X).
	// Uniform layout (12 bytes = 6 half-regs): [0:8] dstVA, [8:12] value.
	ShaderFill32 = Shader{
		Name:            "fill32",
		Code:            buildShaderFill32(),
		ThreadsPerGroup: [3]uint32{64, 1, 1},
		Registers:       8,
		UniformHalfs:    6,
	}
	// ShaderSeq32 writes dst[tid] = baseVal + tid for tid in [0, global.X).
	// Uniform layout (12 bytes = 6 half-regs): [0:8] dstVA, [8:12] baseVal.
	ShaderSeq32 = Shader{
		Name:            "seq32",
		Code:            buildShaderSeq32(),
		ThreadsPerGroup: [3]uint32{64, 1, 1},
		Registers:       8,
		UniformHalfs:    6,
	}
)

// ComputeJob describes a single GPU compute dispatch (Stage 3–4).
type ComputeJob struct {
	VM       *VM
	Shader   Shader
	Grid     [3]uint32 // number of threadgroups (x, y, z); total threads = Grid[i]*Group[i] unless Global is set
	Global   [3]uint32 // optional explicit total thread count (overrides Grid*Group when Global[0] > 0)
	Group    [3]uint32 // threads per group (defaults to Shader.ThreadsPerGroup)
	Uniforms []byte    // packed kernel arguments (4-byte padded)
}

// ComputeResult reports timing and stamp info from a completed compute job.
type ComputeResult struct {
	Stamp    uint32
	StartTS  uint64
	EndTS    uint64
	Duration time.Duration
}

// RenderJob describes a 2D/3D vertex+fragment render pass into a color target (Stage 5).
type RenderJob struct {
	VM          *VM
	Width       uint32
	Height      uint32
	ColorVA     uint64
	ColorStride uint32
	ClearColor  color.RGBA
	VertexCount uint32
}

// ComputeQueue holds the persistent firmware workqueue, notifier, and context
// objects for submitting compute commands (Asahi: queue/mod.rs, workqueue.rs).
type ComputeQueue struct {
	mu           sync.Mutex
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
	tsObj        *Object // reusable Shared job.JobTimestamps
	rcObj        *Object // reusable GPURO compute.RunCompute
	msObj        *Object // reusable Private microsequence buffer
	tsSize       int
	rcSize       int
	cpuWptrOff   int
}

// InitNotifierList initializes event.NotifierList with a self-linked list_head
// (Asahi: queue/mod.rs:463-466).
func InitNotifierList(L fw.Layouts, dst []byte, selfVA uint64) {
	w := L.Writer("event.NotifierList", dst)
	lhOff := L.Get("event.NotifierList").Off("list_head")
	w.At("list_head", "event.LinkedListHead", L).Ptr("next", selfVA+uint64(lhOff))
}

// InitNotifier initializes event.Notifier for queueID (Asahi: queue/mod.rs:474-480).
func InitNotifier(L fw.Layouts, dst []byte, thresholdVA uint64, queueID uint32) {
	w := L.Writer("event.Notifier", dst)
	w.Ptr("threshold", thresholdVA)
	w.Set("generation", int64(queueID))
	w.Set("cur_count", 0)
	w.Set("unk_10", 0x50)
	w.At("state", "event.NotifierState", L).Fill("unk_buf", 0xff)
}

// InitGpuContextData initializes workqueue.GpuContextData with Asahi's defaults
// (Asahi: fw/workqueue.rs:62-78).
func InitGpuContextData(L fw.Layouts, dst []byte) {
	w := L.Writer("workqueue.GpuContextData", dst)
	w.Set("unk_0", 0xff)
	w.Set("unk_1", 0xff)
	w.Set("unk_4", 0)
	w.Set("unk_5", 1)
	w.Set("unk_1e", 0xff)
	w.Set("unk_1f", 0)
	w.Set("unk_23", 2)
}

// InitQueueInfo initializes workqueue.QueueInfo for a compute work queue
// (Asahi: workqueue.rs:654-715).
func InitQueueInfo(L fw.Layouts, dst []byte, stateVA, ringVA, notifierListVA, gpuBufVA, gpuContextVA uint64, queueID, priority uint32) {
	// Default priorities from Asahi fw/workqueue.rs:114-119.
	type prioSpec struct {
		p0, p1 uint32
		p2     uint64
		p3, p4 uint32
		p5     uint32
	}
	prios := [4]prioSpec{
		{0, 0, 0xffff_ffff_ffff_0000, 1, 0, 1},
		{1, 1, 0xffff_ffff_0000_0000, 0, 0, 0},
		{2, 2, 0xffff_0000_0000_0000, 0, 0, 2},
		{3, 3, 0x0000_0000_0000_0000, 0, 0, 3},
	}
	p := prios[priority&3]
	// Disable compute preemption matching Asahi workqueue.rs:656-660.
	p.p0 = 0
	p.p5 = 1

	w := L.Writer("workqueue.QueueInfo", dst)
	w.Ptr("state", stateVA)
	w.Ptr("ring", ringVA)
	w.Ptr("notifier_list", notifierListVA)
	w.Ptr("gpu_buf", gpuBufVA)
	w.Set("event_id", -1)
	pw := w.At("priority", "workqueue.Priority", L)
	pw.Set("0", int64(p.p0))
	pw.Set("1", int64(p.p1))
	pw.Set("2", int64(p.p2))
	pw.Set("3", int64(p.p3))
	pw.Set("4", int64(p.p4))
	pw.Set("5", int64(p.p5))
	w.Set("unk_4c", -1)
	w.Set("uuid", int64(queueID))
	w.Set("unk_54", -1)
	w.Ptr("gpu_context", gpuContextVA)
}

// ComputeMicroseqArgs holds the GPU VAs and IDs for BuildComputeMicroseq.
type ComputeMicroseqArgs struct {
	RunComputeVA  uint64
	StatsCompVA   uint64
	WorkQueueVA   uint64
	NotifierVA    uint64
	FwStampVA     uint64
	VMSlot        uint32
	QueueID       uint32
	EventSeq      uint64
	JobCounter    uint64
	NextStamp     uint32
}

// BuildComputeMicroseq encodes the 4-op firmware microsequence for a compute
// job: StartCompute → WaitForIdle(Compute) → FinalizeCompute → RetireStamp
// (Asahi: queue/compute.rs:120-230).
func BuildComputeMicroseq(L fw.Layouts, a ComputeMicroseqArgs) []byte {
	rcLay := L.Get("compute.RunCompute")
	startLay := L.Get("microseq.StartCompute")
	waitLay := L.Get("microseq.WaitForIdle")
	finLay := L.Get("microseq.FinalizeCompute")
	retLay := L.Get("microseq.RetireStamp")

	startOff := 0
	waitOff := startOff + startLay.Size
	finOff := waitOff + waitLay.Size
	retOff := finOff + finLay.Size
	buf := make([]byte, retOff+retLay.Size)

	unkPointeeVA := a.RunComputeVA + uint64(rcLay.Off("unk_pointee"))
	jp1VA := a.RunComputeVA + uint64(rcLay.Off("job_params1"))
	jp2VA := a.RunComputeVA + uint64(rcLay.Off("job_params2"))
	var unkFlagVA uint64
	if fl, ok := rcLay.Field("unk_flag"); ok {
		unkFlagVA = a.RunComputeVA + uint64(fl.Off)
	}
	var notifierBufVA uint64
	if stFl, ok := L.Get("event.Notifier").Field("state"); ok {
		if ubFl, ok := L.Get("event.NotifierState").Field("unk_buf"); ok {
			notifierBufVA = a.NotifierVA + uint64(stFl.Off) + uint64(ubFl.Off)
		}
	}

	// 1. StartCompute
	sw := L.Writer("microseq.StartCompute", buf[startOff:])
	sw.Set("header", int64(MicroOpStartCompute))
	sw.Ptr("unk_pointer", unkPointeeVA)
	sw.Ptr("job_params1", jp1VA)
	sw.Ptr("stats", a.StatsCompVA)
	sw.Ptr("work_queue", a.WorkQueueVA)
	sw.Set("vm_slot", int64(a.VMSlot))
	sw.Set("unk_28", 1)
	sw.Set("event_generation", int64(a.QueueID))
	sw.Set("event_seq", int64(a.EventSeq))
	sw.Ptr("job_params2", jp2VA)
	sw.Set("uuid", 0)
	if unkFlagVA != 0 {
		sw.Ptr("unk_flag", unkFlagVA)
	}
	sw.Set("counter", int64(a.JobCounter))
	if notifierBufVA != 0 {
		sw.Ptr("notifier_buf", notifierBufVA)
	}

	// 2. WaitForIdle(Compute)
	ww := L.Writer("microseq.WaitForIdle", buf[waitOff:])
	ww.Set("header", int64(MicroWaitCompute))

	// 3. FinalizeCompute
	fwW := L.Writer("microseq.FinalizeCompute", buf[finOff:])
	fwW.Set("header", int64(MicroOpFinalizeCompute))
	fwW.Ptr("stats", a.StatsCompVA)
	fwW.Ptr("work_queue", a.WorkQueueVA)
	fwW.Set("vm_slot", int64(a.VMSlot))
	fwW.Ptr("job_params2", jp2VA)
	fwW.Set("uuid", 0)
	fwW.Ptr("fw_stamp", a.FwStampVA)
	fwW.Set("stamp_value", int64(a.NextStamp))
	fwW.Set("restart_branch_offset", int64(startOff-finOff))
	fwW.Set("has_attachments", 0)
	if unkFlagVA != 0 {
		fwW.Ptr("unk_flag", unkFlagVA)
	}

	// 4. RetireStamp
	rw := L.Writer("microseq.RetireStamp", buf[retOff:])
	rw.Set("header", int64(MicroRetireHeader))

	return buf
}

// RunComputeArgs holds all addresses and metadata for FillRunCompute.
type RunComputeArgs struct {
	VMSlot          uint32
	QueueID         uint32
	JobCounter      uint64
	NotifierVA      uint64
	PreemptBufVA    uint64
	Preempt1Size    uint64
	CDMBaseVA       uint64
	CDMEndVA        uint64
	USCExecBase     uint64
	MicroseqVA      uint64
	MicroseqSize    uint32
	StampVA         uint64
	FwStampVA       uint64
	NextStamp       uint32
	EventSlot       uint32
	EventSeq        uint32
	TimestampsVA    uint64
}

// FillRunCompute populates a compute.RunCompute firmware command buffer
// (Asahi: queue/compute.rs:239-355).
func FillRunCompute(L fw.Layouts, dst []byte, a RunComputeArgs) {
	w := L.Writer("compute.RunCompute", dst)
	w.Set("tag", int64(CmdRunCompute))
	w.Set("counter", int64(a.JobCounter))
	w.Set("vm_slot", int64(a.VMSlot))
	w.Ptr("notifier", a.NotifierVA)

	p2 := a.PreemptBufVA + a.Preempt1Size
	jp1 := w.At("job_params1", "compute.JobParameters1", L)
	jp1.Ptr("preempt_buf1", a.PreemptBufVA)
	jp1.Set("cdm_ctrl_stream_base", int64(a.CDMBaseVA))
	jp1.Ptr("preempt_buf2", p2)
	jp1.Ptr("preempt_buf3", p2+8)
	jp1.Ptr("preempt_buf4", p2+16)
	jp1.Ptr("preempt_buf5", p2+24)
	jp1.Set("usc_exec_base_cp", int64(a.USCExecBase))
	jp1.Set("unk_38", 0x8c60)
	jp1.Set("unk_58", 1)

	w.Ptr("microsequence", a.MicroseqVA)
	w.Set("microsequence_size", int64(a.MicroseqSize))

	jp2 := w.At("job_params2", "compute.JobParameters2", L)
	jp2.Ptr("preempt_buf1", a.PreemptBufVA)
	jp2.Set("cdm_ctrl_stream_end", int64(a.CDMEndVA))

	ep := w.At("encoder_params", "job.EncoderParams", L)
	ep.Set("unk_mask", 0xffffffff)
	ep.Set("sampler_max", 1)

	meta := w.At("meta", "job.JobMeta", L)
	meta.Ptr("stamp", a.StampVA)
	meta.Ptr("fw_stamp", a.FwStampVA)
	meta.Set("stamp_value", int64(a.NextStamp))
	meta.Set("stamp_slot", int64(a.EventSlot))
	meta.Set("flush_stamps", 1)
	meta.Set("uuid", 0)
	meta.Set("event_seq", int64(a.EventSeq))

	ts := w.At("timestamp_pointers", "job.TimestampPointers", L)
	ts.Ptr("start_addr", a.TimestampsVA)
	ts.Ptr("end_addr", a.TimestampsVA+8)

	w.Set("client_sequence", int64(uint8(a.QueueID)))
}

// FillRunWorkQueueMsg encodes a channels.RunWorkQueueMsg for a Pipe channel
// (Asahi: workqueue.rs:523-530).
func FillRunWorkQueueMsg(L fw.Layouts, dst []byte, pipeType uint32, workQueueVA uint64, wptr, eventSlot uint32, isNew bool) {
	w := L.Writer("channels.RunWorkQueueMsg", dst)
	w.Set("pipe_type", int64(pipeType))
	w.Ptr("work_queue", workQueueVA)
	w.Set("wptr", int64(wptr))
	w.Set("event_slot", int64(eventSlot))
	if isNew {
		w.Set("is_new", 1)
	}
}

var nextQueueID atomic.Uint32

func init() {
	// Queue/client IDs start at 2 in Asahi (0 and 1 are reserved for the system).
	nextQueueID.Store(1)
}

func (g *GPU) getComputeQueue() (*ComputeQueue, error) {
	g.mu.Lock()
	if g.compQ != nil {
		q := g.compQ
		g.mu.Unlock()
		return q, nil
	}
	k, L, evMgr := g.kalloc, g.layouts, g.eventsMgr
	g.mu.Unlock()
	if k == nil || L == nil || evMgr == nil {
		return nil, errors.New("agx: GPU firmware not initialized")
	}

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
	InitQueueInfo(L, qinfo.Bytes(), rstate.VA, ring.VA, nl.VA, gbuf.VA, gctx.VA, qid, workQueuePriority)

	tsSize := L.Get("job.JobTimestamps").Size
	tsObj, err := k.Alloc(Shared, tsSize)
	if err != nil {
		evMgr.Release(slot)
		return nil, err
	}
	rcSize := L.Get("compute.RunCompute").Size
	rcObj, err := k.Alloc(GPURO, rcSize)
	if err != nil {
		evMgr.Release(slot)
		return nil, err
	}
	msObj, err := k.Alloc(Private, PageSize)
	if err != nil {
		evMgr.Release(slot)
		return nil, err
	}

	q := &ComputeQueue{
		id:           qid,
		priority:     workQueuePriority,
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
		tsObj:        tsObj,
		rcObj:        rcObj,
		msObj:        msObj,
		tsSize:       tsSize,
		rcSize:       rcSize,
		cpuWptrOff:   L.Get("workqueue.RingState").Off("cpu_wptr"),
	}

	g.mu.Lock()
	if g.compQ == nil {
		g.compQ = q
	} else {
		evMgr.Release(slot)
		q = g.compQ
	}
	g.mu.Unlock()
	return q, nil
}

// incPendingSubmissions wakes the GPU firmware and holds an active submission
// reference in Globals.pending_submissions (Asahi: gpu.rs start_op / end_op).
func (g *GPU) startOp(ctx context.Context) (func(), error) {
	g.mu.Lock()
	init, off := g.init, g.pendingSubOff
	g.mu.Unlock()
	if init == nil || init.Globals == nil {
		return nil, errors.New("agx: InitData not ready")
	}
	cur := init.Globals.Buf.Load32(off)
	init.Globals.Buf.Store32(off, cur+1)
	if err := g.ringDoorbell(ctx, MsgTxDoorbell|DoorbellKickFW); err != nil {
		init.Globals.Buf.Store32(off, cur)
		return nil, err
	}
	return func() {
		v := init.Globals.Buf.Load32(off)
		if v > 0 {
			init.Globals.Buf.Store32(off, v-1)
		}
	}, nil
}

// SubmitCompute uploads the shader, USC pipeline, CDM control stream, and
// uniforms into job.VM, builds the real Asahi RunCompute + Microsequence
// firmware structures, submits to the compute workqueue, rings the firmware
// doorbell, and waits for the completion stamp (Stages 3–4).
func (g *GPU) SubmitCompute(ctx context.Context, job ComputeJob) (ComputeResult, error) {
	if job.VM == nil {
		return ComputeResult{}, errors.New("agx: compute job requires a VM")
	}
	if len(job.Shader.Code) == 0 {
		return ComputeResult{}, errors.New("agx: compute shader has no code")
	}
	g.mu.Lock()
	ch, k, L, init, evMgr, hw := g.ch, g.kalloc, g.layouts, g.init, g.eventsMgr, g.hw
	g.mu.Unlock()
	if ch == nil || k == nil || L == nil || init == nil || evMgr == nil {
		return ComputeResult{}, errors.New("agx: GPU firmware not initialized")
	}
	q, err := g.getComputeQueue()
	if err != nil {
		return ComputeResult{}, err
	}

	// Compute local & global thread counts.
	local := job.Group
	if local[0] == 0 {
		local = job.Shader.ThreadsPerGroup
	}
	if local[0] == 0 {
		local = [3]uint32{1, 1, 1}
	}
	if local[1] == 0 {
		local[1] = 1
	}
	if local[2] == 0 {
		local[2] = 1
	}
	global := job.Global
	if global[0] == 0 {
		grid := job.Grid
		if grid[0] == 0 {
			grid = [3]uint32{1, 1, 1}
		}
		if grid[1] == 0 {
			grid[1] = 1
		}
		if grid[2] == 0 {
			grid[2] = 1
		}
		global = [3]uint32{grid[0] * local[0], grid[1] * local[1], grid[2] * local[2]}
	} else {
		if global[1] == 0 {
			global[1] = 1
		}
		if global[2] == 0 {
			global[2] = 1
		}
	}

	// Serialize submissions on the shared ComputeQueue before touching
	// reusable VM scratch buffers or persistent kernel command objects so
	// repeated frames allocate zero new DMA pages.
	q.mu.Lock()
	defer q.mu.Unlock()

	// Upload (or reuse cached) shader binary in user VM's 4 GiB USC heap.
	codeObj, err := job.VM.UploadShader(job.Shader.Code)
	if err != nil {
		return ComputeResult{}, fmt.Errorf("agx: shader alloc: %w", err)
	}

	var uniVA uint64
	uniHalfs := job.Shader.UniformHalfs
	if len(job.Uniforms) > 0 {
		uniObj, err := job.VM.ScratchUni(len(job.Uniforms))
		if err != nil {
			return ComputeResult{}, fmt.Errorf("agx: uniforms alloc: %w", err)
		}
		copy(uniObj.Bytes(), job.Uniforms)
		uniVA = uniObj.VA
		if uniHalfs == 0 {
			uniHalfs = uint32((len(job.Uniforms) + 1) / 2)
		}
	}

	// Build & upload USC pipeline in the shader heap (page-aligned => 64-byte aligned).
	codeOff := uint32(codeObj.VA - job.VM.ShaderBase())
	uscWords, err := BuildUSCPipeline(codeOff, job.Shader.Registers, uniVA, uniHalfs)
	if err != nil {
		return ComputeResult{}, err
	}
	uscObj, err := job.VM.ScratchUSC(len(uscWords))
	if err != nil {
		return ComputeResult{}, fmt.Errorf("agx: USC pipeline alloc: %w", err)
	}
	copy(uscObj.Bytes(), uscWords)

	// Build & upload CDM direct-dispatch control stream.
	pipeOff := uint32(uscObj.VA - job.VM.ShaderBase())
	cdmBytes, err := BuildCDMDirect(pipeOff, uniHalfs, global, local)
	if err != nil {
		return ComputeResult{}, err
	}
	cdmObj, err := job.VM.ScratchCDM(len(cdmBytes))
	if err != nil {
		return ComputeResult{}, fmt.Errorf("agx: CDM stream alloc: %w", err)
	}
	copy(cdmObj.Bytes(), cdmBytes)

	// Ensure compute preemption buffer exists in user VM (Asahi: compute.rs:80-89).
	preempt1Size := hw.ComputePreempt1Size
	if preempt1Size == 0 {
		preempt1Size = 0x3bd00
	}
	preemptObj, err := job.VM.PreemptBuf(preempt1Size + 32)
	if err != nil {
		return ComputeResult{}, fmt.Errorf("agx: preempt buf alloc: %w", err)
	}

	tsObj := q.tsObj
	rcObj := q.rcObj
	clear(tsObj.Bytes()[:q.tsSize])
	clear(rcObj.Bytes()[:q.rcSize])

	nextStamp := q.curStamp + StampStep
	eventSeq := q.eventSeq
	jobCount := q.jobCounter
	q.eventSeq++
	q.jobCounter++

	msBytes := BuildComputeMicroseq(L, ComputeMicroseqArgs{
		RunComputeVA: rcObj.VA,
		StatsCompVA:  init.StatsComp.VA,
		WorkQueueVA:  q.queueInfo.VA,
		NotifierVA:   q.notifier.VA,
		FwStampVA:    evMgr.FwStampVA(q.eventSlot),
		VMSlot:       uint32(job.VM.Slot()),
		QueueID:      q.id,
		EventSeq:     eventSeq,
		JobCounter:   jobCount,
		NextStamp:    nextStamp,
	})
	msObj := q.msObj
	if len(msBytes) > len(msObj.Bytes()) {
		msObj, err = k.Alloc(Private, len(msBytes))
		if err != nil {
			return ComputeResult{}, err
		}
		q.msObj = msObj
	}
	copy(msObj.Bytes(), msBytes)

	FillRunCompute(L, rcObj.Bytes(), RunComputeArgs{
		VMSlot:       uint32(job.VM.Slot()),
		QueueID:      q.id,
		JobCounter:   jobCount,
		NotifierVA:   q.notifier.VA,
		PreemptBufVA: preemptObj.VA,
		Preempt1Size: uint64(preempt1Size),
		CDMBaseVA:    cdmObj.VA,
		CDMEndVA:     cdmObj.VA + uint64(len(cdmBytes)),
		USCExecBase:  job.VM.ShaderBase(),
		MicroseqVA:   msObj.VA,
		MicroseqSize: uint32(len(msBytes)),
		StampVA:      evMgr.StampVA(q.eventSlot),
		FwStampVA:    evMgr.FwStampVA(q.eventSlot),
		NextStamp:    nextStamp,
		EventSlot:    q.eventSlot,
		EventSeq:     uint32(eventSeq),
		TimestampsVA: tsObj.VA,
	})

	jctx, cancel := context.WithTimeout(ctx, JobTimeout)
	defer cancel()

	endOp, err := g.startOp(jctx)
	if err != nil {
		return ComputeResult{}, err
	}
	defer endOp()

	// Write command VA into workqueue ring and advance wptr.
	binary.LittleEndian.PutUint64(q.ring.Bytes()[int(q.wptr)*8:], rcObj.VA)
	nextWptr := (q.wptr + 1) % q.size

	// Increase notifier threshold right before kicking hardware (Asahi: queue/mod.rs:330-332).
	curThresh := binary.LittleEndian.Uint64(q.threshold.Bytes()[0:8])
	binary.LittleEndian.PutUint64(q.threshold.Bytes()[0:8], curThresh+1)

	// Publish cpu_wptr (release store).
	q.ringState.Buf.Store32(q.cpuWptrOff, nextWptr)
	q.wptr = nextWptr

	// Send RunWorkQueueMsg on PipeCompute[priority] and ring pipe doorbell.
	pipeMsg := make([]byte, PipeMsgSize)
	FillRunWorkQueueMsg(L, pipeMsg, PipeCompute, q.queueInfo.VA, q.wptr, q.eventSlot, q.isNew)
	if _, err := ch.Pipes[q.priority][PipeCompute].Put(jctx, pipeMsg); err != nil {
		return ComputeResult{}, err
	}
	q.isNew = false
	q.curStamp = nextStamp

	start := time.Now()
	doorbell := MsgTxDoorbell | uint64(PipeCompute) | (uint64(q.priority) << 2)
	if err := g.ringDoorbell(jctx, doorbell); err != nil {
		return ComputeResult{}, err
	}

	if err := evMgr.Wait(jctx, q.eventSlot, nextStamp); err != nil {
		return ComputeResult{}, err
	}
	dur := time.Since(start)
	res := ComputeResult{
		Stamp:    nextStamp,
		StartTS:  binary.LittleEndian.Uint64(tsObj.Bytes()[0:8]),
		EndTS:    binary.LittleEndian.Uint64(tsObj.Bytes()[8:16]),
		Duration: dur,
	}

	g.mu.Lock()
	g.computeJobs++
	g.lastCompute = fmt.Sprintf("last %s in %v (stamp %#x)", job.Shader.Name, dur.Round(time.Microsecond), nextStamp)
	g.mu.Unlock()
	return res, nil
}

// SelfTest runs two real compute jobs on the GPU:
//  1. ShaderNop (1 thread) to confirm firmware workqueue + CDM + USC + event stamp completion.
//  2. ShaderSeq32 (count threads) writing dst[i] = magic + i and verifying every word on the CPU.
func (g *GPU) SelfTest(ctx context.Context, count int) (string, error) {
	if count <= 0 {
		count = 256
	}
	if err := g.WaitReady(ctx); err != nil {
		return "", fmt.Errorf("agx: firmware not ready: %w", err)
	}
	vm, err := g.NewVM(ctx)
	if err != nil {
		return "", fmt.Errorf("agx: new VM: %w", err)
	}
	defer vm.Close(context.WithoutCancel(ctx))

	// 1. Minimal NOP compute dispatch.
	nopRes, err := g.SubmitCompute(ctx, ComputeJob{
		VM:     vm,
		Shader: ShaderNop,
		Global: [3]uint32{1, 1, 1},
		Group:  [3]uint32{1, 1, 1},
	})
	if err != nil {
		return "", fmt.Errorf("agx: nop compute failed: %w", err)
	}

	// 2. ShaderSeq32: write dst[i] = magic + i across count GPU threads.
	dst, err := vm.Alloc(count*4, ProtGPUSharedRW)
	if err != nil {
		return "", fmt.Errorf("agx: output buffer alloc: %w", err)
	}
	const magic uint32 = 0xCAFE0000
	var uni [12]byte
	binary.LittleEndian.PutUint64(uni[0:8], dst.VA)
	binary.LittleEndian.PutUint32(uni[8:12], magic)

	localX := uint32(64)
	if uint32(count) < localX {
		localX = uint32(count)
	}
	seqRes, err := g.SubmitCompute(ctx, ComputeJob{
		VM:       vm,
		Shader:   ShaderSeq32,
		Global:   [3]uint32{uint32(count), 1, 1},
		Group:    [3]uint32{localX, 1, 1},
		Uniforms: uni[:],
	})
	if err != nil {
		return "", fmt.Errorf("agx: seq32 compute failed: %w", err)
	}

	b := dst.Bytes()
	for i := 0; i < count; i++ {
		got := binary.LittleEndian.Uint32(b[i*4:])
		want := magic + uint32(i)
		if got != want {
			return "", fmt.Errorf("agx: seq32 mismatch at [%d]: got %#x, want %#x (first 4 words: %#x %#x %#x %#x)",
				i, got, want,
				binary.LittleEndian.Uint32(b[0:4]),
				binary.LittleEndian.Uint32(b[4:8]),
				binary.LittleEndian.Uint32(b[8:12]),
				binary.LittleEndian.Uint32(b[12:16]))
		}
	}
	return fmt.Sprintf("PASS: nop %v (stamp %#x), seq32 %d words verified %v (stamp %#x, gpu dt %d ticks)",
		nopRes.Duration.Round(time.Microsecond), nopRes.Stamp,
		count, seqRes.Duration.Round(time.Microsecond), seqRes.Stamp,
		seqRes.EndTS-seqRes.StartTS), nil
}

// SubmitRender is Stage 5 (not yet implemented: requires tiler and buffer manager).
func (g *GPU) SubmitRender(_ context.Context, _ RenderJob) (uint32, error) {
	return 0, errors.New("agx: Stage 5 render submission not implemented (needs tiler and buffer manager)")
}
