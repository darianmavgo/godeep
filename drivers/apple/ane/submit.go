package ane

import (
	"context"
	"errors"
	"fmt"
	"time"

	"godeep/drivers/apple/dart"
	"godeep/kernel/dma"
)

const (
	defaultSubmitTimeout = time.Second
	submitPollInterval   = 50 * time.Microsecond
	abortPollInterval    = time.Millisecond
	abortTimeout         = 2 * time.Second
)

// Request describes a single task descriptor submission to one hardware ANE
// task queue (matching Aurora's ane_tm_enqueue / ane_tm_push_tq contract).
type Request struct {
	QID      int
	NID      uint8
	TDCount  uint32
	TDSize   uint32
	BTSPIOVA uint32
	BAR      [TileCount]uint32
	Timeout  time.Duration
}

// Result reports completion metadata for a submitted ANE request.
type Result struct {
	Duration      time.Duration
	LastTMST      uint32
	EventsDrained uint32
}

// Validate checks request bounds before touching any hardware register.
func (r Request) Validate() error {
	switch {
	case r.QID < 0 || r.QID >= tqCount:
		return fmt.Errorf("ane: invalid queue id %d (want 0..%d)", r.QID, tqCount-1)
	case r.TDCount < 1:
		return errors.New("ane: TDCount must be >= 1")
	case r.TDSize < 4 || r.TDSize%4 != 0:
		return fmt.Errorf("ane: TDSize %d must be a positive multiple of 4", r.TDSize)
	case r.BTSPIOVA == 0:
		return errors.New("ane: BTSPIOVA must be non-zero")
	}
	return nil
}

func tqOffset(qid int, reg uint64) uint64 {
	return tqBase + uint64(qid)*tqStride + reg
}

func tmIRQOffset(line int, reg uint64) uint64 {
	return tmBase + tmIRQBase + uint64(line)*tmIRQStride + reg
}

// enqueueWrites builds the exact MMIO sequence for ane_tm_enqueue:
// claim TQ_STATUS, write all 32 BAR1 entries, set TQ_SIZE1/TQ_ADDR1,
// then mark TQ_NID1 valid.
func enqueueWrites(req Request) ([]regWrite, error) {
	if err := req.Validate(); err != nil {
		return nil, err
	}
	q := req.QID
	w := make([]regWrite, 0, 1+TileCount+3)
	w = append(w, regWrite{tqOffset(q, tqStatus), 0x1})
	for bdx := 0; bdx < TileCount; bdx++ {
		w = append(w, regWrite{tqOffset(q, tqBar1Base+uint64(bdx)*4), req.BAR[bdx]})
	}
	sizeWord := ((req.TDSize >> 2) - 1) << 16
	nidWord := (uint32(req.NID) << 8) | tqNIDValid
	w = append(w,
		regWrite{tqOffset(q, tqSize1), sizeWord},
		regWrite{tqOffset(q, tqAddr1), req.BTSPIOVA},
		regWrite{tqOffset(q, tqNID1), nidWord},
	)
	return w, nil
}

// pushWrites builds the exact MMIO sequence for ane_tm_push_tq:
// TM_ADDR, TM_INFO, then TM_PUSH.
func pushWrites(qid int, addr, size, tdCount uint32) []regWrite {
	return []regWrite{
		{tmBase + tmAddr, addr},
		{tmBase + tmInfo, size | tdCount},
		{tmBase + tmPush, tqPriority[qid] | (uint32(qid&7) << 8)},
	}
}

// matchCompletionEvent matches TM_IRQ_INFO against a request's expected tag.
func matchCompletionEvent(info uint32, nid uint8, tdCount uint32) bool {
	if tdCount < 1 {
		return false
	}
	want := eventDoneTag | (uint32(nid) << 16) | (tdCount - 1)
	return info == want
}

// abortCleanupWrites clears both descriptor valid bits before releasing
// TQ_STATUS and restoring queue priority.
func abortCleanupWrites(qid int, nid1, nid2 uint32) []regWrite {
	return []regWrite{
		{tqOffset(qid, tqNID1), nid1 &^ tqNIDValid},
		{tqOffset(qid, tqNID2), nid2 &^ tqNIDValid},
		{tqOffset(qid, tqStatus), 0},
		{tqOffset(qid, tqPrty), tqPriority[qid]},
	}
}

// AllocDMA allocates a 16 KB-aligned buffer translated into ANE's DART IOVA space.
func (e *Engine) AllocDMA(size int) (*dma.Buffer, error) {
	if e.alloc == nil {
		return nil, errors.New("ane: no DART DMA allocator")
	}
	if size <= 0 {
		return nil, errors.New("ane: buffer size must be positive")
	}
	return e.alloc.Alloc(size, dart.PageSize)
}

// Wedged reports whether the engine was wedged by a DART fault or failed abort.
func (e *Engine) Wedged() (bool, string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.wedged, e.wedgeReason
}

func (e *Engine) dartFault() string {
	if e.dartRegs == nil {
		return ""
	}
	return dart.Fault(e.dartRegs)
}

func (e *Engine) wedgeLocked(reason string) {
	if !e.wedged {
		e.wedged = true
		e.wedgeReason = reason
	}
}

// collectEvents drains pending completion events from both TM IRQ lines.
// Callers must check e.dartFault() immediately before calling.
func (e *Engine) collectEvents(req *Request, finished *uint32) (done bool, drained uint32, lastTMST uint32, err error) {
	for line := 0; line < tmIRQLines; line++ {
		count := e.regs.Read32(tmIRQOffset(line, tmIRQEvtC))
		if count > maxEvents {
			return false, drained, lastTMST, fmt.Errorf("ane: bogus event count %#x on line %d", count, line)
		}
		for n := uint32(0); n < count; n++ {
			info := e.regs.Read32(tmIRQOffset(line, tmIRQInfo))
			_ = e.regs.Read32(tmIRQOffset(line, tmIRQUnk1))
			lastTMST = e.regs.Read32(tmIRQOffset(line, tmIRQTMST))
			_ = e.regs.Read32(tmIRQOffset(line, tmIRQUnk2))
			drained++
			if req != nil && matchCompletionEvent(info, req.NID, req.TDCount) {
				*finished |= 1 << line
			}
		}
	}
	ack := e.regs.Read32(tmBase + tmIRQAck)
	e.regs.Write32(tmBase+tmIRQAck, ack|2)
	if *finished == 0x3 && e.regs.Read32(tmBase+tmStatus)&tmIdle != 0 {
		return true, drained, lastTMST, nil
	}
	return false, drained, lastTMST, nil
}

// abortQueue attempts a clean hardware abort on qid while checking DART first
// before every engine MMIO access.
func (e *Engine) abortQueue(ctx context.Context, qid int) error {
	e.aborts++
	if f := e.dartFault(); f != "" {
		return fmt.Errorf("DART fault before abort: %s", f)
	}
	e.regs.Write32(tmBase+tmAbort, tmAbortStart|uint32(qid&tmAbortQueueMask))

	deadline := time.Now().Add(abortTimeout)
	for {
		if f := e.dartFault(); f != "" {
			return fmt.Errorf("DART fault during abort accept: %s", f)
		}
		if e.regs.Read32(tmBase+tmAbort)&tmAbortStart == 0 {
			break
		}
		if time.Now().After(deadline) {
			return errors.New("abort command not accepted")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(abortPollInterval):
		}
	}

	for {
		if f := e.dartFault(); f != "" {
			return fmt.Errorf("DART fault during abort idle wait: %s", f)
		}
		hw := e.regs.Read32(tqOffset(qid, tqHWStatus))
		pend := e.regs.Read32(tqOffset(qid, tqPending)) & tqPendingMask
		if hw&tqHWStatusIdle != 0 && pend == 0 {
			break
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("queue %d did not drain after abort (hw=%#x pending=%#x)", qid, hw, pend)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(abortPollInterval):
		}
	}

	nid1 := e.regs.Read32(tqOffset(qid, tqNID1))
	nid2 := e.regs.Read32(tqOffset(qid, tqNID2))
	for _, w := range abortCleanupWrites(qid, nid1, nid2) {
		e.regs.Write32(w.off, w.val)
	}
	return nil
}

// Submit enqueues and executes a single ANE task descriptor request using
// DART-latch-first polling. If a DART fault lands or a timed-out queue fails
// to abort cleanly, the engine is marked wedged until reboot.
func (e *Engine) Submit(ctx context.Context, req Request) (Result, error) {
	eq, err := enqueueWrites(req)
	if err != nil {
		return Result{}, err
	}
	timeout := req.Timeout
	if timeout <= 0 {
		timeout = defaultSubmitTimeout
	}

	e.mu.Lock()
	defer e.mu.Unlock()
	if e.regs == nil {
		return Result{}, errors.New("ane: no MMIO window")
	}
	if e.wedged {
		return Result{}, fmt.Errorf("ane: engine wedged: %s", e.wedgeReason)
	}
	if f := e.dartFault(); f != "" {
		e.wedgeLocked("DART fault: " + f)
		return Result{}, errors.New("ane: " + e.wedgeReason)
	}

	t0 := time.Now()
	var finished uint32
	var totalDrained uint32
	var lastTMST uint32

	_, d, tmst, err := e.collectEvents(nil, &finished)
	totalDrained += d
	if tmst != 0 {
		lastTMST = tmst
	}
	if err != nil {
		e.wedgeLocked(err.Error())
		return Result{Duration: time.Since(t0), EventsDrained: totalDrained, LastTMST: lastTMST}, err
	}

	for _, w := range eq {
		e.regs.Write32(w.off, w.val)
	}
	addr := e.regs.Read32(tqOffset(req.QID, tqAddr1))
	size := e.regs.Read32(tqOffset(req.QID, tqSize1))
	for _, w := range pushWrites(req.QID, addr, size, req.TDCount) {
		e.regs.Write32(w.off, w.val)
	}
	e.submitted++

	deadline := time.Now().Add(timeout)
	for {
		// Always check DART fault latch BEFORE touching engine MMIO.
		if f := e.dartFault(); f != "" {
			e.wedgeLocked("DART fault during execution: " + f)
			return Result{Duration: time.Since(t0), EventsDrained: totalDrained, LastTMST: lastTMST},
				errors.New("ane: " + e.wedgeReason)
		}
		done, d, tmst, err := e.collectEvents(&req, &finished)
		totalDrained += d
		if tmst != 0 {
			lastTMST = tmst
		}
		if err != nil {
			e.wedgeLocked(err.Error())
			return Result{Duration: time.Since(t0), EventsDrained: totalDrained, LastTMST: lastTMST}, err
		}
		if done {
			e.completed++
			e.lastTMST = lastTMST
			return Result{
				Duration:      time.Since(t0),
				LastTMST:      lastTMST,
				EventsDrained: totalDrained,
			}, nil
		}
		if time.Now().After(deadline) {
			if aerr := e.abortQueue(ctx, req.QID); aerr != nil {
				e.wedgeLocked(fmt.Sprintf("timeout and abort failed: %v", aerr))
				return Result{Duration: time.Since(t0), EventsDrained: totalDrained, LastTMST: lastTMST},
					fmt.Errorf("ane: request timed out (%v); %s", timeout, e.wedgeReason)
			}
			return Result{Duration: time.Since(t0), EventsDrained: totalDrained, LastTMST: lastTMST},
				fmt.Errorf("ane: request timed out after %v (queue %d aborted cleanly)", timeout, req.QID)
		}
		select {
		case <-ctx.Done():
			if aerr := e.abortQueue(context.Background(), req.QID); aerr != nil {
				e.wedgeLocked(fmt.Sprintf("cancelled and abort failed: %v", aerr))
			}
			return Result{Duration: time.Since(t0), EventsDrained: totalDrained, LastTMST: lastTMST}, ctx.Err()
		case <-time.After(submitPollInterval):
		}
	}
}
