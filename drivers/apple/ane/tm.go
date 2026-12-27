package ane

import (
	"errors"
	"fmt"
)

// Task-manager registers of the t6000 Apple Neural Engine.
//
// Offsets and the enable sequence are the ones Linux Aurora programs in
// drivers/accel/ane/ane_tm.c (Eileen Yoon, GPL-2.0-only OR MIT). They are
// bytes from the start of the device-tree "engine" window. On this M1 Pro
// that window is 0x24000 bytes at 0x285c04000. The task manager is the
// block at +0x20000; the eight queues start at +0x21000.
//
// The previous driver stored an invented descriptor queue at offset 0 and
// then reported the device ready. Offset 0 is not the task manager.

const (
	// engineWindow is the t6000 "engine" reg size. Every access below
	// has to land inside it. A shorter mapping is refused.
	engineWindow = 0x24000

	tmBase = 0x20000
	tqBase = 0x21000

	// Task-manager submission, event drain, and abort registers.
	tmAddr = 0x0
	tmInfo = 0x4
	tmPush = 0x8

	tmIRQBase   = 0x14
	tmIRQStride = 0x14
	tmIRQEvtC   = 0x00
	tmIRQInfo   = 0x04
	tmIRQUnk1   = 0x08
	tmIRQTMST   = 0x0c
	tmIRQUnk2   = 0x10
	tmIRQLines  = 2

	tmTQEn     = 0x0c
	tqEnEnable = 0x1000

	tmCommitted = 0x44
	tmStatus    = 0x54
	tmError1    = 0x58
	tmError2    = 0x5c
	tmError3    = 0x60
	tmIRQEn1    = 0x68
	tmIRQAck    = 0x6c
	tmIRQEn2    = 0x70

	// Per-queue abort register (t600x): write queue number | tmAbortStart,
	// wait for tmAbortStart to clear, then wait for TQ_HW_STATUS idle and
	// TQ_PENDING zero before clearing descriptor valid bits.
	tmAbort          = 0xf4
	tmAbortQueueMask = 0x7
	tmAbortStart     = 1 << 4

	irqEn1 = 0x0400_0000
	irqEn2 = 0x6

	// eventDoneTag is the high byte of TM_IRQ_INFO for a completed request.
	// Lower fields: bits 23:16 = nid, bits 15:0 = td_count - 1.
	eventDoneTag = 0x0500_0000
	// maxEvents bounds event drain reads per poll so a bad MMIO read never loops forever.
	maxEvents = 0x1000

	tqCount        = 8
	tqStride       = 0x148
	tqStatus       = 0x000
	tqHWStatus     = 0x004
	tqHWStatusIdle = 1 << 0
	tqPending      = 0x00c
	tqPendingMask  = 0xffff
	tqPrty         = 0x010
	tqVacant       = 0x014
	tqInfo         = 0x01c

	// Descriptor slot 1 and slot 2 registers (per queue, stride 0x148).
	TileCount  = 32
	tqBar1Base = 0x020
	tqNID1     = 0x0a0
	tqSize2    = 0x0a4
	tqAddr2    = 0x0a8
	tqBar2Base = 0x0ac
	tqNID2     = 0x12c
	tqSize1    = 0x130
	tqAddr1    = 0x134
	tqNIDValid = 1 << 0

	// tmIdle is TM_STATUS bit 0. Aurora treats it as the idle flag
	// after recovery. It is logged, not required, on the first enable.
	tmIdle = 0x1

	// tmIsFine is Aurora's TM_IS_FINE: on t6000 each 4-bit nibble of
	// TM_ERROR1..3 reads 0x2 when healthy (8 + 8 + 4 = 20 nibbles).
	tmIsFine  = 0x2222_2222
	tmIsFine3 = 0x2222
)

// tqPriority is Aurora's TQ_PRTY_TABLE, one word per queue.
var tqPriority = [tqCount]uint32{0x1, 0x2, 0x3, 0x4, 0x5, 0x6, 0x1e, 0x1f}

// regWrite is one 32-bit store in the engine window.
type regWrite struct {
	off uint64
	val uint32
}

// regRead is one 32-bit load in the engine window.
type regRead struct {
	name string
	off  uint64
}

// enableWrites is ane_tm_enable. tqEn is the word just read from TM_TQ_EN,
// which is the first engine access after the power domains read ACTIVE.
// The first store writes that word back with bit 12 set. Then each queue's
// priority, then the two IRQ enables. Nothing else is stored.
func enableWrites(tqEn uint32) []regWrite {
	w := make([]regWrite, 0, 1+tqCount+2)
	w = append(w, regWrite{tmBase + tmTQEn, tqEn | tqEnEnable})
	for qid := uint64(0); qid < tqCount; qid++ {
		w = append(w, regWrite{tqBase + qid*tqStride + tqPrty, tqPriority[qid]})
	}
	w = append(w,
		regWrite{tmBase + tmIRQEn1, irqEn1},
		regWrite{tmBase + tmIRQEn2, irqEn2},
	)
	return w
}

// postEnableReads are the loads after the enable stores: the TQ_EN
// readback, then TM_STATUS and the three error latches. The error
// registers are only read. Writing them is the recovery path's clear.
func postEnableReads() []regRead {
	return []regRead{
		{"TM_TQ_EN", tmBase + tmTQEn},
		{"TM_STATUS", tmBase + tmStatus},
		{"TM_ERROR1", tmBase + tmError1},
		{"TM_ERROR2", tmBase + tmError2},
		{"TM_ERROR3", tmBase + tmError3},
	}
}

// errorLatchesFine reports whether TM_ERROR1..3 are all zero or match t6000's
// TM_IS_FINE healthy nibble pattern (0x22222222 / 0x22222222 / 0x2222).
func errorLatchesFine(err1, err2, err3 uint32) bool {
	return (err1 == 0 && err2 == 0 && err3 == 0) ||
		(err1 == tmIsFine && err2 == tmIsFine && err3 == tmIsFine3)
}

// checkTaskManager validates live TM_TQ_EN, TM_STATUS, TM_ERROR1..3 readbacks
// and DART fault status. It fails if dispatch enable (bit 12) did not stick,
// any error latch is unhealthy, or DART is missing/faulted.
func checkTaskManager(tqEn, status, err1, err2, err3 uint32, dartAttached bool, dartFault string) (string, error) {
	idle := ""
	if status&tmIdle != 0 {
		idle = " (idle)"
	}
	errTag := ""
	if err1 == tmIsFine && err2 == tmIsFine && err3 == tmIsFine3 {
		errTag = " (TM_IS_FINE)"
	}
	dartState := "none"
	switch {
	case dartFault != "":
		dartState = "fault: " + dartFault
	case dartAttached:
		dartState = "attached"
	}
	note := fmt.Sprintf("TM_TQ_EN=%#x, TM_STATUS=%#x%s, TM_ERROR=%#x/%#x/%#x%s, DART=%s (task manager + submission ready)",
		tqEn, status, idle, err1, err2, err3, errTag, dartState)
	if tqEn&tqEnEnable == 0 {
		return note, errors.New("ane: TM_TQ_EN bit 12 (dispatch enable) is clear")
	}
	if !errorLatchesFine(err1, err2, err3) {
		return note, errors.New("ane: task manager error latch unhealthy")
	}
	if !dartAttached {
		return note, errors.New("ane: DART not attached")
	}
	if dartFault != "" {
		return note, errors.New("ane: DART fault: " + dartFault)
	}
	return note, nil
}
