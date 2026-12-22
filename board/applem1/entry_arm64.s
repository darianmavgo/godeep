//go:build godeep && arm64 && applem1

#include "textflag.h"

// Boot entry for Apple M1 Pro (m1n1 or U-Boot), same structure as board/virt.
//
// Replaces the generic arm64 cpuinit (arch/arm64) to:
//   1. keep the device tree the boot loader passes in x0 (Linux Image boot,
//      m1n1, U-Boot booti), copying it out of the way of the Go heap;
//   2. enter at EL2 (m1n1 / EL2 boot) and drop to EL1, which
//      the generic version can't do (it only handles EL1 and EL3);
//      or, with godeep.el2 among the boot arguments, stay at EL2 as a VHE
//      host (HCR_EL2.E2H=1, TGE=1), the way macOS (XNU) and Asahi Linux run.
//      With E2H=1 and TGE=1 the CPU redirects the kernel's *_EL1 register
//      accesses (SCTLR, TCR, TTBR0, MAIR, VBAR, ESR, ELR, SPSR, FAR,
//      CPACR, CNTKCTL) to the *_EL2 registers and its CNTV_*/CNTP_*_EL0
//      timer accesses to CNTHV_*/CNTHP_*_EL2, so everything above this file
//      runs unchanged. TPIDR_EL1 and Apple's IMPDEF registers are not
//      redirected and work from EL2 as they are.

// FDT copy area: the first 2MB of the DMA region (see mem.go).
#define FDT_COPY 0x10200000000		// DMA_BASE (mem.go)
#define FDT_MAX  0x200000
#define WDT_BASE 0x2922b0000		// mem.go wdtBase
#define DMA_SIZE 0x20000000		// mem.go
#define EARLY_VECTORS 0x800		// early.go earlyVectors

// Boot log (mem.go BOOTLOG_*, bootlog.go): the previous boot's half and
// this boot's, in RAM that a warm reset keeps. One letter per step here:
//   E entry  R running at the link address  H entered at EL2  V VHE
//   2 staying at EL2 as a VHE host (godeep.el2)
//   L SCTLR reset (at EL1, or at EL2 after 2)  F device tree copied
//   X early vectors  M MMU on  G Go runtime next
#define BOOTLOG_PREV 0x1021ff00000
#define BOOTLOG_CUR  0x1021ff01000
#define BOOTLOG_MAGIC 0x474c544f4f424447	// "GDBOOTLG" (kernel/pstore.BootLogMagic64)
#define RELOCATED 0x52454c4f			// in R23 when cpuinit restarts after relocation
#define BOOTMARK(c) MOVD $c, R22; BL bootlog_mark(SB)

// Link address of the Image (TEXT_START in the Makefile - 0x1000: the ELF
// header page that the Image header replaces). Must match the Makefile
// (BOARD=applem1) and mem.go.
#define IMAGE_BASE 0x101000ff000		// TEXT_START - 0x1000

// early identity map (see no_fdt below)
#define NORMAL_BLOCK  0x705			// AF | inner shareable | MAIR idx 1 | block

// cpuinit's absolute link address. Go assembles `MOVD $sym(SB)` as
// PC-relative (ADRP+ADD), which yields the *running* address; a data word
// holding the address keeps the link-time value wherever the image runs.
DATA ·cpuinitLink+0(SB)/8, $runtime∕godeep·CPUInit(SB)
GLOBL ·cpuinitLink(SB), RODATA, $8

DATA ·bootFDT+0(SB)/8, $0
GLOBL ·bootFDT(SB), NOPTR, $8
DATA ·bootEL+0(SB)/8, $0
GLOBL ·bootEL(SB), NOPTR, $8
// bootVHE: 1 when the kernel stays at EL2 as a VHE host (godeep.el2).
// The other cores read it with their MMU off (smp.go cleans it).
DATA ·bootVHE+0(SB)/8, $0
GLOBL ·bootVHE(SB), NOPTR, $8

// The boot argument that opts out of EL2 VHE host mode and drops to EL1.
DATA el2Key<>+0(SB)/8, $"godeep.e"
DATA el2Key<>+8(SB)/2, $"l1"
GLOBL el2Key<>(SB), RODATA, $16
#define EL2_KEY_LEN 10

// HCR_EL2 of a VHE host: E2H (34), RW (31), TGE (27); no traps, no stage 2.
#define HCR_VHE_HOST 0x488000000

TEXT runtime∕godeep·CPUInit(SB),NOSPLIT|NOFRAME,$0
start:
	ADR	start, R1		// where cpuinit is running (PC-relative)
	MOVD	R0, R19			// device tree from the boot loader (or 0)

	// Reset the Mac if the watchdog's driver (drivers/apple/wdt) isn't there
	// to take over in 60 s: an unattended test boot that hangs before it
	// would need a person. Other boots turn this off in board.go.
	MOVD	$WDT_BASE, R2
	MOVW	ZR, 0x1c(R2)		// CTRL: off
	MOVW	ZR, 0x10(R2)		// CUR_TIME
	MOVD	$(60*24000000), R3
	MOVW	R3, 0x14(R2)		// BITE_TIME
	MOVD	$4, R3
	MOVW	R3, 0x1c(R2)		// CTRL: reset when it bites

	// The boot log, before anything else can go wrong (only once: the
	// restart after relocation has R23 = RELOCATED).
	MOVD	$RELOCATED, R2
	CMP	R2, R23
	BEQ	logged
	BL	bootlog_init(SB)
	BOOTMARK('E')
logged:

	// Self-relocation. Boot loaders don't all honour the Image's
	// text_offset: m1n1 puts the kernel at any 2 MB-aligned address in
	// its heap. godeep code is linked at a fixed address, so if we're
	// running elsewhere, copy the whole image (size from its header) to
	// IMAGE_BASE and continue there. Until then, only PC-relative code.
	MOVD	·cpuinitLink(SB), R2	// where it was linked
	CMP	R1, R2
	BEQ	relocated
	SUB	R2, R1, R3		// delta = runtime - link
	MOVD	$IMAGE_BASE, R4		// destination (link address of the image)
	ADD	R3, R4, R5		// source (where the loader put it)
	MOVD	16(R5), R6		// header image_size (includes bss)
	CMP	R4, R5
	BLO	copy_down		// source below destination: copy backwards
copy_up:				// forward copy (destination below source)
	CBZ	R6, copied_image
	MOVD	(R5), R7
	MOVD	R7, (R4)
	ADD	$8, R5, R5
	ADD	$8, R4, R4
	SUB	$8, R6, R6
	B	copy_up
copy_down:
	ADD	R6, R5, R5
	ADD	R6, R4, R4
copy_down_loop:
	CBZ	R6, copied_image
	SUB	$8, R5, R5
	SUB	$8, R4, R4
	MOVD	(R5), R7
	MOVD	R7, (R4)
	SUB	$8, R6, R6
	B	copy_down_loop
copied_image:
	DSB	$15
	WORD	$0xd508751f		// ic iallu
	DSB	$15
	ISB	$15
	MOVD	R19, R0
	MOVD	$RELOCATED, R23
	B	(R2)			// restart at cpuinit's link address
relocated:
	BOOTMARK('R')
	MOVD	$0, R21			// E2H seen at EL2 (bootE2H)
	MOVD	$0, R23			// staying at EL2 as a VHE host (bootVHE)
	MRS	CurrentEL, R20
	LSR	$2, R20, R20
	AND	$3, R20, R20		// entry exception level
	CMP	$2, R20
	BNE	at_el1
	BOOTMARK('H')
	BL	el2_arg(SB)		// R23 = 1 if godeep.el1 opt-out is present
	EOR	$1, R23, R23		// default: stay at EL2 VHE (R23 = 1) unless godeep.el1

	// EL2 -> EL1 (docs/mac/TargetMyMac.md §3.2). No stage-2 translation, no
	// traps, EL1 owns the timers and the GIC CPU interface.
	// E2H is kept as the loader left it: Apple cores fix it at 1 anyway, and
	// keeping it lets E2H=1 hosts take the same path.
	WORD	$0xd53c1101		// mrs x1, hcr_el2
	AND	$(1<<34), R1, R1	// E2H
	MOVD	$(1<<31), R0		// HCR_EL2.RW: EL1 is AArch64 (TGE, VM, traps 0)
	ORR	R1, R0, R0
	WORD	$0xd51c1100		// msr hcr_el2, x0
	ISB	$15
	MOVD	$0, R0
	WORD	$0xd51c2100		// msr vttbr_el2, x0: no stage-2 table
	// Apple cores force HCR_EL2.E2H = 1 (VHE), which changes the layout
	// of CPTR_EL2 and CNTHCTL_EL2: read E2H back and use the right one.
	WORD	$0xd53c1100		// mrs x0, hcr_el2
	TBNZ	$34, R0, vhe
	MOVD	$0, R23			// no VHE: godeep.el2 can't keep the kernel at EL2
	MOVD	$0x33ff, R0		// CPTR_EL2 (E2H=0): RES1 bits, TFP=0: no FP/SIMD traps
	B	cptr
vhe:
	MOVD	$1, R21
	BOOTMARK('V')
	CBNZ	R23, el2host
	// Apple: let EL1's timers raise their FIQ (VM_TMR_FIQ_ENA_EL2, V and P;
	// irq.go), and turn EL2's own timers off, whose FIQs EL1 couldn't clear.
	MOVD	$3, R0
	WORD	$0xd51df160		// msr s3_5_c15_c1_3, x0
	MOVD	$0, R0
	WORD	$0xd51ce220		// msr cnthp_ctl_el2, x0
	WORD	$0xd51ce320		// msr cnthv_ctl_el2, x0
	MOVD	$(3<<20), R0		// CPTR_EL2 (E2H=1, CPACR layout): FPEN=0b11
cptr:
	WORD	$0xd51c1140		// msr cptr_el2, x0
	WORD	$0xd53ce100		// mrs x0, cnthctl_el2
	ORR	$0xc03, R0, R0		// EL1 timer/counter access: bits 0-1 (E2H=0) and 10-11 (E2H=1)
	WORD	$0xd51ce100		// msr cnthctl_el2, x0
	MOVD	$0, R0
	WORD	$0xd51ce060		// msr cntvoff_el2, x0
	WORD	$0xd51c1160		// msr hstr_el2, x0
	// (no ICC_SRE_EL2: Apple cores have no GIC CPU interface; AIC2 is MMIO)
	ISB	$15
	MOVD	$0x3c5, R0		// SPSR: EL1h, DAIF masked
	WORD	$0xd51c4000		// msr spsr_el2, x0
	MOVD	$·el1entry(SB), R0
	WORD	$0xd51c4020		// msr elr_el2, x0
	ISB	$15
	ERET

	// godeep.el2: stay at EL2 as a VHE host (E2H=1, TGE=1), like XNU and
	// Asahi Linux. The kernel's *_EL1 register names now reach EL2's, and
	// its CNTV timer is EL2's virtual timer (CNTHV), whose FIQ Apple wires
	// to the core with no enable bit. The guest (EL1) timers are turned off
	// and kept from raising FIQs (VM_TMR_FIQ_ENA_EL2 = 0), as Linux's
	// irq-apple-aic.c aic_init_cpu does when it runs at EL2.
el2host:
	BOOTMARK('2')
	MOVD	$HCR_VHE_HOST, R0
	WORD	$0xd51c1100		// msr hcr_el2, x0
	ISB	$15
	MOVD	$0, R0
	WORD	$0xd51c2100		// msr vttbr_el2, x0: no stage-2 table
	WORD	$0xd51df160		// msr s3_5_c15_c1_3, x0: VM_TMR_FIQ_ENA_EL2 = 0 (guest timers)
	WORD	$0xd51de320		// msr cntv_ctl_el02, x0: guest virtual timer off
	WORD	$0xd51de220		// msr cntp_ctl_el02, x0: guest physical timer off
	WORD	$0xd51ce220		// msr cnthp_ctl_el2, x0: ours now (CNTP_*_EL0), off until armed
	WORD	$0xd51ce320		// msr cnthv_ctl_el2, x0: ours now (CNTV_*_EL0), off until armed
	WORD	$0xd51c1160		// msr hstr_el2, x0
	WORD	$0xd51ce060		// msr cntvoff_el2, x0 (not applied with TGE=1)
	MOVD	$(3<<20), R0		// CPTR_EL2 (E2H=1, CPACR layout): FPEN=0b11
	WORD	$0xd51c1140		// msr cptr_el2, x0
	WORD	$0xd53ce100		// mrs x0, cnthctl_el2
	ORR	$0xc03, R0, R0		// counter/timer access (E2H=1 layout; only EL0's bits matter with TGE=1)
	WORD	$0xd51ce100		// msr cnthctl_el2, x0
	// vGIC maintenance interrupt off, if the core has a GIC CPU interface
	// (ID_AA64PFR0_EL1.GIC; ICH_HCR_EL2 is UNDEFINED without one)
	MRS	ID_AA64PFR0_EL1, R0
	UBFX	$24, R0, $4, R0
	CBZ	R0, el2host_done
	MOVD	$0, R0
	WORD	$0xd51ccb00		// msr ich_hcr_el2, x0
el2host_done:
	ISB	$15
	B	·el1entry(SB)

at_el1:
	B	·el1entry(SB)

// el1entry is the kernel's entry at the level it runs at: EL1, or EL2 as a
// VHE host with godeep.el2 (bootVHE), where the *_EL1 names below reach
// the *_EL2 registers.
TEXT ·el1entry(SB),NOSPLIT|NOFRAME,$0
	MOVD	$·bootEL(SB), R1
	MOVD	R20, (R1)
	MOVD	$·bootE2H(SB), R1
	MOVD	R21, (R1)
	MOVD	$·bootVHE(SB), R1
	MOVD	R23, (R1)

	// Copy a valid device tree (magic 0xd00dfeed, big endian) to FDT_COPY.
	CBZ	R19, no_fdt
	MOVWU	(R19), R1
	MOVW	$0xedfe0dd0, R2
	CMPW	R2, R1
	BNE	no_fdt
	MOVWU	4(R19), R1		// totalsize (big endian)
	REVW	R1, R1
	MOVD	$FDT_MAX, R2
	CMP	R2, R1
	BHI	no_fdt
	ADD	$7, R1, R1
	BIC	$7, R1, R1
	MOVD	R19, R3
	MOVD	$FDT_COPY, R4
copy:
	CBZ	R1, copied
	MOVD	(R3), R5
	MOVD	R5, (R4)
	ADD	$8, R3, R3
	ADD	$8, R4, R4
	SUB	$8, R1, R1
	B	copy
copied:
	MOVD	$FDT_COPY, R1
	MOVD	$·bootFDT(SB), R2
	MOVD	R1, (R2)
	BOOTMARK('F')
no_fdt:
	// SCTLR_EL1 to a known state: MMU, caches and alignment checks off,
	// little-endian, RES1 bits set (the firmware's value is unknown).
	MOVD	$0x30d00800, R0
	MSR	R0, SCTLR_EL1
	ISB	$15
	BOOTMARK('L')

	// Early exception vectors (early.go), until arch/arm64's CPU.Init installs
	// its own: 16 entries of "ldr x18, #8; br x18; .quad earlyFault" at
	// RamStart+EARLY_VECTORS (2 KB aligned).
	MOVD	runtime∕godeep·RamStart(SB), R10
	ADD	$EARLY_VECTORS, R10, R10
	MOVD	$·earlyFault(SB), R11
	MOVD	R10, R12
	MOVD	$16, R13
	MOVW	$0x58000052, R14	// ldr x18, #8
	MOVW	$0xd61f0240, R15	// br x18
vec:
	MOVW	R14, (R12)
	MOVW	R15, 4(R12)
	MOVD	R11, 8(R12)
	ADD	$0x80, R12, R12
	SUB	$1, R13, R13
	CBNZ	R13, vec
	DSB	$15
	WORD	$0xd508751f		// ic iallu
	DSB	$15
	ISB	$15
	MSR	R10, VBAR_EL1
	ISB	$15
	BOOTMARK('X')

	// Early identity map, so Go code (the page-table builder in Hwinit0)
	// runs on Normal memory: with the MMU off everything is Device memory
	// and Go's vector loads/stores take alignment faults. RAM and the DMA
	// region above it (where the device tree was copied) are mapped with
	// 32 MB Normal blocks. Same TCR as the final tables (47-bit VA, 16 KB
	// granule: kernel/pgtable Granule16K), so RAM above 1 TB works.
	// Hwinit0 adds the framebuffer (early.go mapEarly).
	MOVD	runtime∕godeep·RamStart(SB), R6
	MOVD	runtime∕godeep·RamSize(SB), R7
	ADD	R6, R7, R7		// ramEnd
	MOVD	$DMA_SIZE, R12
	ADD	R12, R7, R7		// + the DMA region
	ADD	$0x4000, R6, R8		// boot L1 table (early.go)
	ADD	$0x8000, R6, R9		// boot L2 table (early.go bootL2)
	MOVD	R8, R10
	MOVD	$4096, R11		// both: 2048 entries each
zero:
	MOVD	ZR, (R10)
	ADD	$8, R10, R10
	SUB	$1, R11, R11
	CBNZ	R11, zero

	LSR	$36, R6, R10		// L1 index of RAM: 64 GB each, all DRAM is in one
	ORR	$3, R9, R11		// table descriptor
	MOVD	R11, (R8)(R10<<3)

	LSR	$25, R6, R10		// first 32 MB of RAM
	SUB	$1, R7, R12
	LSR	$25, R12, R12		// last 32 MB of RAM
	MOVD	$NORMAL_BLOCK, R13
blocks:
	LSL	$25, R10, R14
	ORR	R13, R14, R14
	AND	$2047, R10, R15
	MOVD	R14, (R9)(R15<<3)
	ADD	$1, R10, R10
	CMP	R12, R10
	BLS	blocks

	MOVD	$0x44ff00, R0		// MAIR: Device-nGnRnE, Normal WB, Normal NC (kernel/pgtable.MAIR)
	MSR	R0, MAIR_EL1
	MRS	ID_AA64MMFR0_EL1, R0
	AND	$7, R0, R0
	LSL	$32, R0, R0		// IPS = PARange
	MOVD	$0x80b511, R1		// EPD1, TG0 16K, SH0 inner, WB, T0SZ 17 (kernel/pgtable Granule16K.TCR)
	ORR	R1, R0, R0
	MSR	R0, TCR_EL1
	MSR	R8, TTBR0_EL1
	DSB	$15
	TLBI	VMALLE1
	DSB	$15
	ISB	$15
	MRS	SCTLR_EL1, R0
	BIC	$(1<<19), R0, R0	// WXN off
	ORR	$(1<<12), R0, R0	// I-cache
	ORR	$(1<<2), R0, R0		// D-cache
	ORR	$(1<<0), R0, R0		// MMU on
	MSR	R0, SCTLR_EL1
	ISB	$15
	BOOTMARK('M')

	// stack at the top of RAM, then start the Go runtime
	MOVD	runtime∕godeep·RamStart(SB), R1
	MOVD	R1, RSP
	MOVD	runtime∕godeep·RamSize(SB), R1
	MOVD	runtime∕godeep·RamStackOffset(SB), R2
	ADD	R1, RSP
	SUB	R2, RSP
	BOOTMARK('G')
	B	_rt0_godeep_start(SB)

// el2_arg sets R23 to 1 if the boot loader's device tree (R19) holds the
// word godeep.el2: at a property value's start (4-byte aligned) or after a
// space, and followed by a space or NUL, as in /chosen/bootargs. The MMU
// may be off (Device memory): byte loads only past the header. Uses R0-R7.
TEXT el2_arg(SB),NOSPLIT|NOFRAME,$0
	MOVD	$0, R23
	CBZ	R19, el2_done
	TST	$3, R19
	BNE	el2_done
	MOVWU	(R19), R1
	MOVW	$0xedfe0dd0, R2
	CMPW	R2, R1
	BNE	el2_done
	MOVWU	4(R19), R1		// totalsize (big endian)
	REVW	R1, R1
	MOVD	$FDT_MAX, R2
	CMP	R2, R1
	BHI	el2_done
	CMP	$(EL2_KEY_LEN+2), R1
	BLO	el2_done
	SUB	$(EL2_KEY_LEN+1), R1, R1	// last start: the byte after the key stays inside
	MOVD	$el2Key<>(SB), R2
	MOVD	$4, R3			// first start (0-3 are the magic)
el2_loop:
	CMP	R1, R3
	BHI	el2_done
	ADD	R19, R3, R4
	MOVD	$0, R5
el2_cmp:
	MOVBU	(R4)(R5), R6
	MOVBU	(R2)(R5), R7
	CMPW	R6, R7
	BNE	el2_next
	ADD	$1, R5, R5
	CMP	$EL2_KEY_LEN, R5
	BNE	el2_cmp
	MOVBU	EL2_KEY_LEN(R4), R6	// after: NUL or space
	CBZW	R6, el2_before
	CMPW	$0x20, R6
	BNE	el2_next
el2_before:
	TST	$3, R3			// a property value's start
	BEQ	el2_found
	MOVBU	-1(R4), R6		// or after a space
	CMPW	$0x20, R6
	BNE	el2_next
el2_found:
	MOVD	$1, R23
	RET
el2_next:
	ADD	$1, R3, R3
	B	el2_loop
el2_done:
	RET

// bootlog_init keeps the previous boot's log (if this boot's half holds
// one, it's the previous boot's: copy it to BOOTLOG_PREV) and starts an
// empty one, then writes both halves back to memory: the MMU and caches
// may be on or off here (m1n1's state, or ours), and a reset loses what
// is only in a cache. Position-independent; uses R22-R26 and LR.
TEXT bootlog_init(SB),NOSPLIT|NOFRAME,$0
	MOVD	$BOOTLOG_CUR, R24
	MOVD	$BOOTLOG_PREV, R25
	MOVD	$BOOTLOG_MAGIC, R22
	MOVD	(R24), R26
	CMP	R22, R26
	BNE	noprev
	MOVD	$(0x1000/8), R26
copyprev:
	MOVD	(R24), R22
	MOVD	R22, (R25)
	ADD	$8, R24, R24
	ADD	$8, R25, R25
	SUB	$1, R26, R26
	CBNZ	R26, copyprev
	B	newlog
noprev:
	MOVD	ZR, (R25)		// no previous log
newlog:
	MOVD	$BOOTLOG_CUR, R24
	MOVD	$BOOTLOG_MAGIC, R22
	MOVD	R22, (R24)
	MOVD	ZR, 8(R24)
	DSB	$15
	MOVD	$BOOTLOG_PREV, R24
	MOVD	$(0x2000/64), R26
flush:
	WORD	$0xd50b7e38		// dc civac, x24
	ADD	$64, R24, R24
	SUB	$1, R26, R26
	CBNZ	R26, flush
	DSB	$15
	RET

// bootlog_mark appends the byte in R22 to this boot's log and writes it
// back to memory. Position-independent; uses R22, R24-R26.
TEXT bootlog_mark(SB),NOSPLIT|NOFRAME,$0
	MOVD	$BOOTLOG_CUR, R24
	MOVWU	8(R24), R25
	AND	$0x7ff, R25, R26	// the entry code writes a few bytes: no need to check for the end
	ADD	$16, R26, R26
	ADD	R24, R26, R26
	MOVB	R22, (R26)
	ADD	$1, R25, R25
	MOVW	R25, 8(R24)
	DSB	$15
	WORD	$0xd50b7e38		// dc civac, x24 (the count)
	WORD	$0xd50b7e3a		// dc civac, x26 (the byte)
	DSB	$15
	RET
