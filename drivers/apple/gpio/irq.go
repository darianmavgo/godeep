package gpio

// Interrupt configuration and status registers (Linux pinctrl-apple-gpio.c).
const (
	// Input interrupt trigger modes (placed in MODE field, bits 3:1).
	MODE_IN_IRQ_HI  = 2 // active high level
	MODE_IN_IRQ_LO  = 3 // active low level
	MODE_IN_IRQ_UP  = 4 // rising edge
	MODE_IN_IRQ_DN  = 5 // falling edge
	MODE_IN_IRQ_ANY = 6 // both edges

	IRQ_GROUP_SHIFT = 16
	IRQ_GROUP_MASK  = 7 << IRQ_GROUP_SHIFT

	// Per-group W1C interrupt status register banks:
	// group g, bank w (pins 32*w..32*w+31) lives at IRQ_STATUS_BASE + g*IRQ_GROUP_STRIDE + 4*w.
	IRQ_STATUS_BASE  = 0x800
	IRQ_GROUP_STRIDE = 0x40
)

func irqStatusReg(group, pin int) (uint64, uint32) {
	return IRQ_STATUS_BASE + uint64(group)*IRQ_GROUP_STRIDE + uint64(4*(pin/32)), 1 << uint(pin&31)
}

// EnableIRQ configures pin as an input generating interrupts in group with mode
// (MODE_IN_IRQ_HI, MODE_IN_IRQ_LO, MODE_IN_IRQ_UP, MODE_IN_IRQ_DN, or MODE_IN_IRQ_ANY).
func (b Block) EnableIRQ(pin, group, mode int) {
	b.AckIRQ(group, pin)
	v := b.R.Read32(reg(pin)) &^ (DATA | MODE | PERIPH | IRQ_GROUP_MASK)
	v |= INPUT_ENABLE | (uint32(mode)<<1)&MODE | (uint32(group)<<IRQ_GROUP_SHIFT)&IRQ_GROUP_MASK
	b.R.Write32(reg(pin), v)
}

// DisableIRQ switches pin back to MODE_IN_IRQ_OFF (preserving pull settings).
func (b Block) DisableIRQ(pin int) {
	v := b.R.Read32(reg(pin)) &^ MODE
	b.R.Write32(reg(pin), v|MODE_IN_IRQ_OFF<<1)
}

// PendingIRQ reports whether pin has a pending interrupt in group.
func (b Block) PendingIRQ(group, pin int) bool {
	off, bit := irqStatusReg(group, pin)
	return b.R.Read32(off)&bit != 0
}

// AckIRQ clears pin's pending interrupt bit via a single-bit W1C write.
func (b Block) AckIRQ(group, pin int) {
	off, bit := irqStatusReg(group, pin)
	b.R.Write32(off, bit)
}

// DrainGroup inspects all pending pins [0, npins) in group, acknowledges each
// via a single-bit W1C write, and calls fn(pin).
func (b Block) DrainGroup(group, npins int, fn func(pin int)) int {
	n := 0
	for bank := 0; bank*32 < npins; bank++ {
		off := IRQ_STATUS_BASE + uint64(group)*IRQ_GROUP_STRIDE + uint64(4*bank)
		st := b.R.Read32(off)
		if st == 0 {
			continue
		}
		for bit := 0; bit < 32 && bank*32+bit < npins; bit++ {
			mask := uint32(1) << uint(bit)
			if st&mask != 0 {
				b.R.Write32(off, mask)
				if fn != nil {
					fn(bank*32 + bit)
				}
				n++
			}
		}
	}
	return n
}
