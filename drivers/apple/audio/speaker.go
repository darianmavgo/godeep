package audio

// Speaker amplifier program for the TI SN012776 (TAS2764) on this Mac.
//
// The tweeters are not full-range drivers. The hardware high-pass is
// 800 Hz on a tweeter and 2 Hz on a woofer, the analog gain stays at the
// Linux limit of 15, and the digital volume register stays at -20 dB or
// quieter. Init never writes the active power mode. Unmute refuses to
// run until that program has completed.

const (
	CompatSN012776 = "ti,sn012776"

	// Power register after reset is 0x1a (shutdown, both sense blocks
	// powered). Setting the brown-out source bit makes 0x9a. Mute and
	// active keep those same upper bits and only change [2:0].
	PWRShutdown = 0x9a
	PWRMute     = 0x99
	PWRActive   = 0x98

	SafeDVC   = 40 // register value of -20 dB; 0 would be 0 dB
	AmpGain   = 15
	HPFTweeter = 6 // 800 Hz
	HPFWoofer  = 1 // 2 Hz

	tasRegHPF  = 0x04
	tasRegOCE  = 0x06
	tasRegCFG0 = 0x08
	tasRegCFG3 = 0x0c
	tasRegCFG4 = 0x0d
	tasRegCFG5 = 0x0e
	tasRegCFG6 = 0x0f
	tasRegBOP  = 0x1d
)

// sn012776BOP is the Linux byte list for this amplifier, one register
// per byte starting at BOP_CFG0. The device tree's bop blob is not this.
var sn012776BOP = []byte{
	0x01, 0x32, 0x02, 0x22, 0x83, 0x2d, 0x80, 0x02, 0x06,
	0x32, 0x46, 0x30, 0x02, 0x06, 0x38, 0x40, 0x30, 0x02,
	0x06, 0x3e, 0x37, 0x30, 0xff, 0xe6,
}

// Op is one register write. Mask 0 is a full write of Val. Otherwise the
// bits in Mask are replaced with Val, and the other bits are kept.
type Op struct {
	Page byte
	Reg  byte
	Val  byte
	Mask byte
}

// GainReg sets amplifier gain 15 into bits [5:1] of CHNL_0.
func GainReg(prev byte) byte {
	const mask = 0x3e
	return prev&^mask | byte(AmpGain<<1)
}

// HPFReg sets the 3-bit playback high-pass index.
func HPFReg(prev, idx byte) byte {
	return prev&^0x7 | idx&0x7
}

// DVCForDB is the digital volume register for a level in dB (0 is 0 dB,
// negative is quieter). -20 dB is register 40.
func DVCForDB(db int) byte {
	reg := -2 * db
	if reg < 0 {
		reg = 0
	}
	if reg > 200 {
		reg = 200
	}
	return byte(reg)
}

// OCEReg sets the over-current retry bit and keeps every other bit.
func OCEReg(prev byte) byte { return prev | 1<<5 }

// SpeakerProgram is the register list for one amplifier, still in
// software shutdown. slot is its TDM slot. imon and vmon are the current
// and voltage sense slots, or -1 when the device tree omits them.
// tweeter selects the 800 Hz high-pass; a woofer gets 2 Hz.
func SpeakerProgram(slot int, tweeter bool, imon, vmon int) []Op {
	var ops []Op
	if imon >= 0 && imon <= 63 && vmon >= 0 && vmon <= 63 {
		ops = append(ops,
			Op{Reg: tasRegCFG5, Val: 0x40 | byte(vmon)},
			Op{Reg: tasRegCFG6, Val: 0x40 | byte(imon)},
		)
	}
	ops = append(ops, Op{Reg: tasRegPwrCtl, Val: PWRShutdown})
	for i, b := range sn012776BOP {
		ops = append(ops, Op{Reg: tasRegBOP + byte(i), Val: b})
	}
	ops = append(ops, appleQuirks()...)
	s := byte(slot)
	hpf := byte(HPFWoofer)
	if tweeter {
		hpf = HPFTweeter
	}
	ops = append(ops,
		Op{Reg: tasRegCFG0, Val: 0x08},
		Op{Reg: tasRegTDMCfg1, Val: 0x03},
		Op{Reg: tasRegTDMCfg2, Val: 0x1e},
		Op{Reg: tasRegCFG3, Val: s<<4 | s},
		Op{Reg: tasRegCFG4, Val: 0},
		Op{Reg: tasRegHPF, Val: hpf, Mask: 0x07},
		Op{Reg: tasRegPBConfig, Val: byte(AmpGain << 1), Mask: 0x3e},
		Op{Reg: tasRegDVC, Val: SafeDVC},
		Op{Reg: tasRegOCE, Val: 1 << 5, Mask: 1 << 5},
	)
	return ops
}

// appleQuirks is init sequences 0 through 5. Sequence 6 (thermal
// threshold, page 1 register 0x47) is not enabled, and neither is the
// shutdown dance.
func appleQuirks() []Op {
	return []Op{
		{Reg: 0x35, Val: 0xb0},
		{Reg: 0x76, Val: 0},
		{Reg: 0x6b, Val: 0x41},
		{Page: 1, Reg: 0x33, Val: 0x80},
		{Page: 1, Reg: 0x37, Val: 0x3a},
		{Page: 6, Reg: 0x14, Val: 0},
		{Page: 6, Reg: 0x15, Val: 0x13},
		{Page: 6, Reg: 0x16, Val: 0x52},
		{Page: 6, Reg: 0x17, Val: 0},
		{Page: 6, Reg: 0x18, Val: 0xe4},
		{Page: 6, Reg: 0x19, Val: 0x0c},
		{Page: 6, Reg: 0x16, Val: 0xaa},
		{Page: 6, Reg: 0x1b, Val: 0},
		{Page: 6, Reg: 0x1c, Val: 0x12},
		{Page: 6, Reg: 0x1d, Val: 0xa0},
		{Page: 6, Reg: 0x1e, Val: 0xd8},
		{Page: 6, Reg: 0x1f, Val: 0},
		{Page: 0xfd, Reg: 0x0d, Val: 0x0d},
		{Page: 0xfd, Reg: 0x6c, Val: 0x02},
		{Page: 0xfd, Reg: 0x6d, Val: 0x0f},
		{Page: 0xfd, Reg: 0x0d, Val: 0},
	}
}
