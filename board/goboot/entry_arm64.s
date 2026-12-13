//go:build godeep && arm64 && goboot

#include "textflag.h"

// GoBoot's entry. pkg/goboot/image puts a branch at image offset 0x800 (where
// iBoot and chainloaders enter) to the Image at 0x4000, whose code0 branches
// here, with x0 = boot_args (struct boot_args, pkg/goboot/bootargs), the MMU
// off, at EL2.
//
//   1. check that GoBoot's region [RAM_START, RAM_END) lies inside the RAM
//      boot_args hands over and above top_of_kernel_data;
//   2. copy boot_args to BOOTARGS_COPY, record the load address;
//   3. relocate the Image to its link address (as board/applem1);
//   4. stay at EL2: HCR_EL2 = E2H | TGE | RW | API | APK (m1n1
//      exception.c), FP/SIMD untrapped, timers open;
//   5. early vectors, identity map of GoBoot's region, MMU on;
//   6. start the Go runtime.
//
// One letter per step in the boot log (BOOTLOG_CUR, kernel/pstore format):
//   E entry  C region checked  A boot_args copied  R running at the link
//   address  H at EL2  V VHE  X vectors  M MMU on  G Go runtime next
//   ! region refused (parked: hold the power button)

#define DRAM_BASE     0x10000000000
#define RAM_START     0x10280000000	// mem.go
#define RAM_END       0x102b4000000	// RAM_START + RAM_SIZE + DMA_SIZE
#define BOOTARGS_COPY 0x102b0000000	// DMA_BASE
#define LOADINFO      0x102b0001000
#define BOOTARGS_SIZE 1152		// bootargs.MaxSize
#define EARLY_VECTORS 0x800

#define BOOTLOG_PREV  0x102b3ffe000
#define BOOTLOG_CUR   0x102b3fff000
#define BOOTLOG_MAGIC 0x474c544f4f424447	// "GDBOOTLG" (kernel/pstore.BootLogMagic64)
#define RELOCATED     0x52454c4f
#define BOOTMARK(c) MOVD $c, R22; BL bootlog_mark(SB)

// Link address of the Image (TEXT_START - 0x1000, cmd/godev goboot target).
#define IMAGE_BASE    0x102800ff000

#define NORMAL_BLOCK  0x705		// AF | inner shareable | MAIR idx 1 | block

// boot_args fields (pkg/goboot/bootargs)
#define BA_PHYS_BASE  16
#define BA_MEM_SIZE   24
#define BA_TOP_KDATA  32

DATA ·cpuinitLink+0(SB)/8, $runtime∕godeep·CPUInit(SB)
GLOBL ·cpuinitLink(SB), RODATA, $8

TEXT runtime∕godeep·CPUInit(SB),NOSPLIT|NOFRAME,$0
start:
	MSR	$0xf, DAIFSet
	ADR	start, R1		// where cpuinit is running
	MOVD	R0, R19			// boot_args

	MOVD	$RELOCATED, R2
	CMP	R2, R23
	BEQ	relocated

	// The region check needs boot_args, and the boot log lives in the
	// region: check first, log after.
	CBZ	R19, refuse
	MOVD	BA_PHYS_BASE(R19), R2
	MOVD	BA_MEM_SIZE(R19), R3
	ADD	R2, R3, R3		// end of RAM handed over
	MOVD	BA_TOP_KDATA(R19), R4
	MOVD	$RAM_START, R5
	MOVD	$RAM_END, R6
	CMP	R4, R5			// RAM_START >= top_of_kernel_data
	BLO	refuse
	CMP	R2, R5			// RAM_START >= phys_base
	BLO	refuse
	CMP	R3, R6			// RAM_END <= phys_base + mem_size
	BHI	refuse

	BL	bootlog_init(SB)
	BOOTMARK('E')
	BOOTMARK('C')

	// boot_args to BOOTARGS_COPY (8 bytes at a time; MMU off, so plain
	// stores reach memory).
	MOVD	R19, R3
	MOVD	$BOOTARGS_COPY, R4
	MOVD	$BOOTARGS_SIZE, R5
bacopy:
	MOVD	(R3), R6
	MOVD	R6, (R4)
	ADD	$8, R3, R3
	ADD	$8, R4, R4
	SUB	$8, R5, R5
	CBNZ	R5, bacopy
	BOOTMARK('A')

	// Relocation (board/applem1 entry_arm64.s): copy the Image (size from
	// its header, bss included) to IMAGE_BASE and restart there.
	ADR	start, R1
	MOVD	·cpuinitLink(SB), R2
	SUB	R2, R1, R3		// delta = runtime - link
	MOVD	$IMAGE_BASE, R4
	ADD	R3, R4, R5		// where the loader put the Image
	MOVD	$LOADINFO, R7
	MOVD	R19, (R7)		// boot_args address
	MOVD	R5, 8(R7)		// Image load address: payloads are found from here
	CMP	R1, R2
	BEQ	relocated
	MOVD	16(R5), R6		// image_size
	CMP	R4, R5
	BLO	copy_down
copy_up:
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
	B	(R2)

refuse:
	// GoBoot's region isn't free RAM by boot_args: park rather than
	// overwrite what iBoot or the previous stage left there. Logged to the
	// boot log only if its page is in RAM we were given.
	CBZ	R19, park
	MOVD	BA_PHYS_BASE(R19), R2
	MOVD	BA_MEM_SIZE(R19), R3
	ADD	R2, R3, R3
	MOVD	$RAM_END, R6
	CMP	R3, R6
	BHI	park
	BL	bootlog_init(SB)
	BOOTMARK('!')
park:
	WFE
	B	park

relocated:
	BOOTMARK('R')
	MRS	CurrentEL, R20
	LSR	$2, R20, R20
	AND	$3, R20, R20
	MOVD	$0, R21
	CMP	$2, R20
	BNE	el_done			// not at EL2 (not a real boot): run as we are
	BOOTMARK('H')

	// Stay at EL2, host of the EL2&0 regime (m1n1 exception.c: API, APK,
	// E2H, RW, TGE). Apple cores have E2H RES1; reading it back checks.
	MOVD	$((1<<41)|(1<<40)|(1<<34)|(1<<31)|(1<<27)), R0
	WORD	$0xd51c1100		// msr hcr_el2, x0
	ISB	$15
	MOVD	$0, R0
	WORD	$0xd51c2100		// msr vttbr_el2, x0: no stage-2 table yet
	WORD	$0xd53c1100		// mrs x0, hcr_el2
	TBZ	$34, R0, no_vhe
	MOVD	$1, R21
	BOOTMARK('V')
no_vhe:
	// With E2H=1, CPACR_EL1 is CPTR_EL2 (FPEN at 21:20) and CNTKCTL_EL1 is
	// CNTHCTL_EL2: the runtime's EL1 names reach them.
	MOVD	$(3<<20), R0
	MSR	R0, CPACR_EL1
	WORD	$0xd53ce100		// mrs x0, cnthctl_el2
	ORR	$0xc03, R0, R0		// counters and timers open to EL0/EL1 (both layouts)
	WORD	$0xd51ce100		// msr cnthctl_el2, x0
	MOVD	$0, R0
	WORD	$0xd51ce060		// msr cntvoff_el2, x0
	WORD	$0xd51c1160		// msr hstr_el2, x0
	ISB	$15
el_done:
	MOVD	$LOADINFO, R1
	MOVD	R20, 16(R1)
	MOVD	R21, 24(R1)

	// SCTLR (EL2 through the E2H alias): MMU and caches off, RES1 bits.
	MOVD	$0x30d00800, R0
	MSR	R0, SCTLR_EL1
	ISB	$15

	// Early vectors at RamStart+EARLY_VECTORS: "ldr x18, #8; br x18;
	// .quad earlyFault" x16 (early_arm64.s).
	MOVD	$RAM_START, R10
	ADD	$EARLY_VECTORS, R10, R10
	MOVD	$·earlyFault(SB), R11
	MOVD	R10, R12
	MOVD	$16, R13
	MOVW	$0x58000052, R14
	MOVW	$0xd61f0240, R15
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

	// Early identity map: GoBoot's region in 1 GB Normal blocks (it is
	// 832 MB inside one GB). Hwinit0 builds the real tables.
	MOVD	$RAM_START, R6
	ADD	$0x1000, R6, R8		// L0
	ADD	$0x2000, R6, R9		// L1
	MOVD	R8, R10
	MOVD	$1024, R11
zero:
	MOVD	ZR, (R10)
	ADD	$8, R10, R10
	SUB	$1, R11, R11
	CBNZ	R11, zero
	LSR	$39, R6, R10
	ORR	$3, R9, R11
	MOVD	R11, (R8)(R10<<3)
	LSR	$30, R6, R10
	LSL	$30, R10, R14
	MOVD	$NORMAL_BLOCK, R13
	ORR	R13, R14, R14
	AND	$511, R10, R15
	MOVD	R14, (R9)(R15<<3)

	MOVD	$0x44ff00, R0		// MAIR (kernel/pgtable.MAIR)
	MSR	R0, MAIR_EL1
	MRS	ID_AA64MMFR0_EL1, R0
	AND	$7, R0, R0
	LSL	$32, R0, R0
	MOVD	$0x803510, R1		// kernel/pgtable.TCR: EPD1, 4K, T0SZ 16
	ORR	R1, R0, R0
	MSR	R0, TCR_EL1
	MSR	R8, TTBR0_EL1
	DSB	$15
	TLBI	VMALLE1
	DSB	$15
	ISB	$15
	MRS	SCTLR_EL1, R0
	BIC	$(1<<19), R0, R0
	ORR	$(1<<12), R0, R0
	ORR	$(1<<2), R0, R0
	ORR	$(1<<0), R0, R0
	MSR	R0, SCTLR_EL1
	ISB	$15
	BOOTMARK('M')

	MOVD	$RAM_START, R1
	MOVD	R1, RSP
	MOVD	runtime∕godeep·RamSize(SB), R1
	MOVD	runtime∕godeep·RamStackOffset(SB), R2
	ADD	R1, RSP
	SUB	R2, RSP
	BOOTMARK('G')
	B	_rt0_godeep_start(SB)

// bootlog_init: board/applem1's, at GoBoot's addresses. Uses R22-R26, LR.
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
	MOVD	ZR, (R25)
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

// bootlog_mark appends the byte in R22. Uses R22, R24-R26.
TEXT bootlog_mark(SB),NOSPLIT|NOFRAME,$0
	MOVD	$BOOTLOG_CUR, R24
	MOVWU	8(R24), R25
	AND	$0x7ff, R25, R26
	ADD	$16, R26, R26
	ADD	R24, R26, R26
	MOVB	R22, (R26)
	ADD	$1, R25, R25
	MOVW	R25, 8(R24)
	DSB	$15
	WORD	$0xd50b7e38		// dc civac, x24
	WORD	$0xd50b7e3a		// dc civac, x26
	DSB	$15
	RET
