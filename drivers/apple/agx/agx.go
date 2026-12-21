package agx

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"godeep/drivers/apple/agx/fw"
	"godeep/drivers/apple/asc"
	"godeep/drivers/apple/pmgr"
	"godeep/kernel/dev"
	"godeep/kernel/mmio"
	"godeep/kernel/rtkit"
)

// rtkitBootTimeout bounds the firmware's RTKit handshake.
const rtkitBootTimeout = 5 * time.Second

// compareBlob compares a structure we built with m1n1's calibration blob
// of it (what a known-good driver built), if there is one. Fields named in
// skip are left out: drm/asahi compares before it fills them, so the blob
// has zeroes there.
func compareBlob(name string, o *Object, lay fw.Layout, r Region, win func(uint64) mmio.Shared, skip ...string) string {
	size := lay.Size
	if r.Size == 0 {
		return name + ": no calibration blob to compare"
	}
	m := win(r.Base)
	ours := o.Bytes()[:size]
	if r.Size != uint64(size) {
		return fmt.Sprintf("%s: %#x bytes, calibration blob %#x: different layout?", name, size, r.Size)
	}
	n := uint64(size) &^ 3
	blob := make([]uint32, n/4)
	for off := uint64(0); off < n; off += 4 {
		blob[off/4] = m.Read32(off)
	}
	cmp := append([]byte(nil), ours[:n]...)
	var skipped []string
	for _, f := range skip {
		if fl, ok := lay.Field(f); ok {
			clear(cmp[min(uint64(fl.Off), n):min(uint64(fl.Off+fl.Size), n)])
			skipped = append(skipped, f)
		}
	}
	diffs := blobDiffs(cmp, blob, lay)
	if len(diffs) == 0 {
		msg := fmt.Sprintf("%s: matches the calibration blob (%#x bytes compared", name, n)
		if len(skipped) > 0 {
			msg += ", " + strings.Join(skipped, ", ") + " left out"
		}
		return msg + ")"
	}
	return fmt.Sprintf("%s: differs from the calibration blob in %s", name, strings.Join(diffs, "; "))
}

// blobDiffs names the words where ours and the blob differ (at most 8,
// then a count): offset, the field there, godeep's value and the blob's.
func blobDiffs(ours []byte, blob []uint32, lay fw.Layout) []string {
	var out []string
	more := 0
	for i, b := range blob {
		off := 4 * i
		v := binary.LittleEndian.Uint32(ours[off:])
		if v == b {
			continue
		}
		if len(out) == 8 {
			more++
			continue
		}
		field := "?"
		for _, f := range lay.Fields {
			if off >= f.Off && off < f.Off+f.Size {
				field = f.Name
				if off != f.Off {
					field += fmt.Sprintf("+%#x", off-f.Off)
				}
				break
			}
		}
		out = append(out, fmt.Sprintf("%#x %s: godeep %#x, blob %#x", off, field, v, b))
	}
	if more > 0 {
		out = append(out, fmt.Sprintf("and %d more words", more))
	}
	return out
}

// Driver returns the GPU driver without a board TLBI hook.
func Driver(win func(base uint64) mmio.Shared) dev.Driver {
	return DriverWithTLBI(win, nil)
}

// DriverWithTLBI returns the GPU driver wired with the board's outer-shareable
// ARM64 TLBI broadcast hook for UAT user context invalidation.
//
// Stage 1 brings the GPU up to the point where the firmware and the
// kernel share the UAT: power, identity, coprocessor CPU, handoff, the
// kernel's page tables in slot 0. Stage 2 builds InitData and the
// channels, boots RTKit and initializes the firmware. Stage 3–4 submit
// compute work queues and run precompiled AGX G13 shaders (docs/mac/AGX.md).
func DriverWithTLBI(win func(base uint64) mmio.Shared, flush TLBFlushFunc) dev.Driver {
	return dev.Driver{Compatible: Compatible, Run: func(ctx context.Context, d *dev.Device) error {
		switch c := d.Config.(type) {
		case Config:
			return run(ctx, d, win, flush, c, T6000)
		case error:
			return c
		}
		return errors.New("agx: no configuration from the board")
	}}
}

// GPU is the published service (lsdev gpu0).
type GPU struct {
	mu        sync.Mutex
	id        ID
	cfg       Config
	stage     string
	kernTTB   uint64 // TTB1: iBoot's table, firmware mapped
	lowerTTB  uint64 // TTB0: ours
	faults    int
	lastFault string

	log                              fwLog
	doorbells, events, stats, ktrace int
	unknownMsgs                      int
	computeJobs, renderJobs          int
	lastCompute, lastRender          string
	calib                            []string // InitData vs m1n1's calibration blobs
	hw                               HwConfig
	layouts                          fw.Layouts
	init                             *InitData
	pendingSubOff                    int // byte offset of Globals.pending_submissions
	kalloc                           *KernelAlloc
	vms                              *VMManager
	ch                               *Channels
	eventsMgr                        *EventManager
	compQ                            *ComputeQueue
	renderQ                          *RenderQueue
	dbSend                           func(context.Context, uint64) error
	dbMu                             sync.Mutex
	readyOnce                        sync.Once
	readyCh                          chan struct{}
	readyErr                         error
}

// WaitReady blocks until the GPU firmware's power loop is running (or fails /
// ctx expires).
func (g *GPU) WaitReady(ctx context.Context) error {
	if g.readyCh == nil {
		return errors.New("agx: driver not started")
	}
	select {
	case <-g.readyCh:
		g.mu.Lock()
		err := g.readyErr
		g.mu.Unlock()
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (g *GPU) signalReady(err error) {
	g.readyOnce.Do(func() {
		g.mu.Lock()
		g.readyErr = err
		g.mu.Unlock()
		close(g.readyCh)
	})
}

func (g *GPU) ringDoorbell(ctx context.Context, msg uint64) error {
	g.dbMu.Lock()
	defer g.dbMu.Unlock()
	if g.dbSend == nil {
		return errors.New("agx: doorbell endpoint not ready")
	}
	return g.dbSend(ctx, msg)
}

// NewVM creates an isolated user GPU VM context in UAT slots 1..63.
func (g *GPU) NewVM(ctx context.Context) (*VM, error) {
	g.mu.Lock()
	vms := g.vms
	g.mu.Unlock()
	if vms == nil {
		return nil, errors.New("agx: VM manager not ready")
	}
	return vms.NewVM(ctx)
}

// KernelAllocBytes returns the total DMA bytes bump-allocated in the AGX
// kernel VM (TTB1), used by diagnostics to track per-submission DMA growth.
func (g *GPU) KernelAllocBytes() int {
	g.mu.Lock()
	k := g.kalloc
	g.mu.Unlock()
	if k == nil {
		return 0
	}
	return k.TotalUsed()
}

// Devices reports the GPU for lsdev.
func (g *GPU) Devices() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	f := g.cfg.Firmware
	out := []string{
		g.id.String(),
		fmt.Sprintf("firmware %d.%d.%d (compat %d.%d.%d); %s", f[0], f[1], f[2], g.cfg.Compat[0], g.cfg.Compat[1], g.cfg.Compat[2], g.stage),
		fmt.Sprintf("UAT: kernel TTB1 %#x, TTB0 %#x; %d MMU faults", g.kernTTB, g.lowerTTB, g.faults),
	}
	if g.lastFault != "" {
		out = append(out, "last fault: "+g.lastFault)
	}
	if g.kalloc != nil {
		out = append(out, fmt.Sprintf("kernel GPU memory: %s; doorbells %d, events %d, stats %d, ktrace %d, unknown %d",
			g.kalloc.Used(), g.doorbells, g.events, g.stats, g.ktrace, g.unknownMsgs))
	}
	if g.computeJobs > 0 || g.lastCompute != "" {
		out = append(out, fmt.Sprintf("compute jobs: %d (%s)", g.computeJobs, g.lastCompute))
	}
	if g.renderJobs > 0 || g.lastRender != "" {
		out = append(out, fmt.Sprintf("render jobs: %d (%s)", g.renderJobs, g.lastRender))
	}
	out = append(out, g.calib...)
	g.log.mu.Lock()
	out = append(out, fmt.Sprintf("firmware log: %d lines (%d malformed)", g.log.total, g.log.dropped))
	if n := len(g.log.lines); n > 0 {
		out = append(out, "  last: "+g.log.lines[n-1])
	}
	g.log.mu.Unlock()
	return out
}

// Log returns the firmware's recent log lines.
func (g *GPU) Log() []string {
	g.log.mu.Lock()
	defer g.log.mu.Unlock()
	return append([]string(nil), g.log.lines...)
}

// ID is the GPU's identity.
func (g *GPU) ID() ID { g.mu.Lock(); defer g.mu.Unlock(); return g.id }

func (g *GPU) setStage(s string) { g.mu.Lock(); g.stage = s; g.mu.Unlock() }

func run(ctx context.Context, d *dev.Device, win func(uint64) mmio.Shared, flush TLBFlushFunc, c Config, hw HwConfig) error {
	if d.DMA == nil {
		return errors.New("agx: the board has no DMA region")
	}
	for _, p := range c.Power {
		if _, err := pmgr.On(ctx, win(p.Addr)); err != nil {
			return fmt.Errorf("agx: power domain %s: %w", p.Name, err)
		}
	}
	sgx := win(c.SGX)
	id, err := ReadID(sgx)
	if err != nil {
		return err
	}
	if err := hw.Check(id); err != nil {
		return err
	}
	if !SupportedFirmware(c.Compat) {
		return fmt.Errorf("agx: %s: firmware compat %d.%d.%d has no known layout (12.3 or 13.5)",
			id, c.Compat[0], c.Compat[1], c.Compat[2])
	}
	g := &GPU{id: id, cfg: c, hw: hw, stage: "starting", readyCh: make(chan struct{})}

	// As drm/asahi's probe: start the coprocessor so the firmware can
	// answer the handoff, then set up the UAT.
	asc.StartCPU(win(c.ASC))
	h := NewHandoff(win(c.Handoff.Base))
	if err := h.Init(ctx); err != nil {
		return fmt.Errorf("%s: %w", id, err)
	}
	d.Logf("UAT handoff answered")
	phys := win(0)
	pages := &DMAPages{A: d.DMA}
	lower, err := NewPageTable(phys, pages, hw.OAS, UserBase, UserTop)
	if err != nil {
		return err
	}
	kern, err := BorrowPageTable(phys, pages, c.PageTables.Base, hw.OAS, KernBase, KernTop)
	if err != nil {
		return err
	}
	ttbs := NewTTBs(win(c.TTBs.Base))
	if err := ttbs.SetKernel(ctx, h, lower.TTB(), kern.TTB()); err != nil {
		return err
	}
	g.kernTTB, g.lowerTTB = kern.TTB(), lower.TTB()
	g.vms = NewVMManager(phys, pages, d.DMA, h, ttbs, kern.TTB(), hw.OAS)
	g.vms.SetFlush(flush)
	g.stage = "UAT handed off"
	d.Logf("UAT handed off, TTB1 %#x TTB0 %#x", kern.TTB(), lower.TTB())
	d.Ready(g)

	// Stage 2: the firmware's memory, channels and InitData.
	L, err := fw.For(int(hw.Gen), c.Compat)
	if err != nil {
		return err
	}
	k := NewKernelAlloc(kern, d.DMA)
	g.mu.Lock()
	g.kalloc = k
	g.mu.Unlock()
	ch, err := NewChannels(k, c.Compat)
	if err != nil {
		return fmt.Errorf("agx: channels: %w", err)
	}
	init, err := BuildInitData(k, lower, L, hw, id, c.Pwr, c.Compat, c.TTBs.Base, ch)
	if err != nil {
		return fmt.Errorf("agx: InitData: %w", err)
	}
	calib := []string{
		compareBlob("HwDataA", init.HwA, L.Get("initdata.HwDataA"), c.CalA, win),
		// Asahi fills io_mappings after its comparison (gpu.rs iomap).
		compareBlob("HwDataB", init.HwB, L.Get("initdata.HwDataB"), c.CalB, win, "io_mappings"),
		compareBlob("Globals", init.Globals, L.Get("initdata.Globals"), c.CalGlobals, win),
	}
	g.mu.Lock()
	g.calib = calib
	g.mu.Unlock()
	g.setStage("InitData built; booting RTKit")
	d.Logf("InitData at %#x; booting RTKit", init.Root.VA)
	for _, line := range calib {
		d.Logf("%s", line)
	}

	// RTKit, as for the SSD: the mailbox and RTKit outlive ctx so the
	// firmware can be put to sleep on halt.
	mctx, stopMbox := context.WithCancel(context.WithoutCancel(ctx))
	defer stopMbox()
	mb := asc.New(win(c.Mailbox))
	if c.Trace {
		mb.SetTrace(func(l string) { d.Logf("mbox %s", l) })
	}
	line := asc.RecvLine(d.Bridge, c.MailboxIRQs, "agx mailbox")
	d.Proc.Go(func(context.Context) { mb.Run(mctx, line) })
	rk := rtkit.New("agx", mb, d.DMA, RTKitIOMMU{k})
	rk.SetSyslog(func(l string) { d.Logf("syslog: %s", l) })
	d.Proc.Go(func(context.Context) {
		if err := rk.Run(mctx); err != nil && mctx.Err() == nil {
			d.Proc.Fail(fmt.Errorf("rtkit: %w (%s)", err, mb.Diag()))
		}
	})

	// Queue Initialize before booting, as drm/asahi does.
	op := make([]byte, DeviceControlMsgSize)
	binary.LittleEndian.PutUint32(op, initializeOp(c.Compat))
	if _, err := ch.DeviceControl.Put(ctx, op); err != nil {
		return err
	}
	bctx, cancel := context.WithTimeout(ctx, rtkitBootTimeout)
	err = rk.Boot(bctx)
	cancel()
	if err != nil {
		return fmt.Errorf("agx: %s: %w (mailbox %s)", id, err, mb.Diag())
	}
	d.Logf("RTKit up")
	defer func() {
		sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		rk.Shutdown(sctx)
		cancel()
	}()
	fwRecv, fwSend, err := rk.Endpoint(ctx, EPFirmware)
	if err != nil {
		return err
	}
	_, dbSend, err := rk.Endpoint(ctx, EPDoorbell)
	if err != nil {
		return err
	}
	evMgr, err := NewEventManager(k)
	if err != nil {
		return err
	}
	pendingSubOff := L.Get("initdata.Globals").Off("pending_submissions")
	g.mu.Lock()
	g.layouts = L
	g.init = init
	g.pendingSubOff = pendingSubOff
	g.ch = ch
	g.eventsMgr = evMgr
	g.dbSend = dbSend
	g.mu.Unlock()
	g.log.emit = func(s string) { d.Logf("fw: %s", s) }
	d.Proc.Go(func(ctx context.Context) { firmwareLoop(ctx, fwRecv, ch, sgx, g, d.Logf) })
	if err := fwSend(ctx, MsgInit|init.Root.VA&initDataMask); err != nil {
		return err
	}
	if err := g.ringDoorbell(ctx, MsgTxDoorbell|DoorbellDevCtrl); err != nil {
		return err
	}
	if err := g.ringDoorbell(ctx, MsgTxDoorbell|DoorbellKickFW); err != nil {
		return err
	}
	// Nothing comes back on the mailbox until work is submitted (Linux's
	// trace: the first firmware message ~11 s after MSG_INIT). What shows
	// the firmware running is its power loop rewriting HwDataA, and a
	// crash shows as FwStatus halted / halt_count.
	g.setStage(fmt.Sprintf("MSG_INIT sent (InitData at %#x); waiting for the firmware's power loop", init.Root.VA))
	live := newLiveness(init, L)
	sent := time.Now()
	alive := false

	// Report MMU faults (the firmware has the kernel VM; nothing of ours
	// is mapped yet, so any fault here is the firmware's).
	// The register holds a fault until it's cleared: count changes only.
	t := time.NewTicker(time.Second)
	defer t.Stop()
	var last uint64
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
			st := live.sample()
			switch {
			case st.halted && !live.reportedHalt:
				live.reportedHalt = true
				d.Logf("firmware halted (halt_count %d) %v after MSG_INIT", st.haltCount, time.Since(sent).Round(time.Millisecond))
				g.setStage(fmt.Sprintf("firmware HALTED (halt_count %d); InitData at %#x", st.haltCount, init.Root.VA))
				g.signalReady(fmt.Errorf("agx: firmware halted (halt_count %d)", st.haltCount))
			case st.running && !alive:
				alive = true
				d.Logf("firmware initialized: power loop running %v after MSG_INIT (%s)", time.Since(sent).Round(time.Millisecond), st)
				g.setStage(fmt.Sprintf("firmware initialized, running (InitData at %#x): %s", init.Root.VA, st))
				g.signalReady(nil)
			case alive:
				g.setStage(fmt.Sprintf("firmware initialized, running (InitData at %#x): %s", init.Root.VA, st))
			case time.Since(sent) > 5*time.Second && !live.reportedSilent:
				live.reportedSilent = true
				d.Logf("firmware silent 5 s after MSG_INIT: HwDataA unchanged (%s)", st)
				g.setStage(fmt.Sprintf("MSG_INIT sent, firmware silent: HwDataA unchanged (%s)", st))
			}
			info := sgx.Read64(FAULT_INFO)
			if info == last {
				continue
			}
			last = info
			if f, ok := DecodeFault(info); ok {
				g.mu.Lock()
				g.faults++
				g.lastFault = f.String()
				g.mu.Unlock()
			}
		}
	}
}
