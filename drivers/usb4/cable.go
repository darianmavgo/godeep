package usb4

import "fmt"

// Apple's vendor-specific router capability (TB_VSE_CAP_APPLE) and its
// cable-information dword, which tells the host router what the Type-C
// port controller found; writing it brings the link up (Linux's
// drivers/thunderbolt/apple.c).
const (
	VSEApple          = 0x00
	AppleCableInfoOff = 0x01 // dword offset inside the capability

	CablePresent       = 1 << 0
	CableReversed      = 1 << 1
	CableActive        = 1 << 2
	CableBidirLSRX     = 1 << 3
	Cable20Gbps        = 1 << 4
	CableLegacyAdapter = 1 << 9
	CableTBT23         = 1 << 10
)

// Thunderbolt alternate-mode VDO fields (include/linux/usb/typec_tbt.h).
const (
	tbtModeBit         = 1 << 0
	tbtCableLinkTrain  = 1 << 23
	tbtCableActive     = 1 << 25
	tbtCableOptical    = 1 << 21
	tbtCableSpeed10_20 = 3 // TBT_CABLE_10_AND_20GBPS
)

func tbtCableSpeed(vdo uint32) uint32 { return vdo >> 16 & 7 }
func tbtAdapter(vdo uint32) bool      { return vdo>>16&1 != 0 }

// Enter_USB data object fields (include/linux/usb/pd.h).
const (
	eudoCableTypePassive = 0
	eudoSpeedUSB4Gen3    = 3
)

func eudoCableType(e uint32) uint32  { return e >> 19 & 3 }
func eudoCableSpeed(e uint32) uint32 { return e >> 21 & 7 }

// Mode is what a Type-C port's data path is.
type Mode int

const (
	ModeNone Mode = iota // no data connection, or not one for the host router
	ModeTBT              // Thunderbolt 3 alternate mode
	ModeUSB4
)

func (m Mode) String() string {
	switch m {
	case ModeTBT:
		return "Thunderbolt 3"
	case ModeUSB4:
		return "USB4"
	}
	return "none"
}

// TBTCableInfo is apple_cio_tbt_switch_set for a Thunderbolt 3 cable:
// cableMode and deviceMode as Linux's cd321x builds them.
func TBTCableInfo(cableMode, deviceMode uint32, reversed bool) uint32 {
	v := uint32(CablePresent | CableTBT23)
	if cableMode&tbtCableActive != 0 {
		v |= CableActive
		if cableMode&tbtCableLinkTrain == 0 {
			v |= CableBidirLSRX
		}
	}
	if tbtAdapter(deviceMode) {
		v |= CableLegacyAdapter
	}
	if tbtCableSpeed(cableMode) == tbtCableSpeed10_20 {
		v |= Cable20Gbps
	}
	if reversed {
		v |= CableReversed
	}
	return v
}

// USB4CableInfo is apple_cio_tbt_switch_set for a USB4 cable, from the
// Enter_USB data object.
func USB4CableInfo(eudo uint32, reversed bool) uint32 {
	v := uint32(CablePresent)
	if eudoCableType(eudo) != eudoCableTypePassive {
		v |= CableActive
	}
	if eudoCableSpeed(eudo) >= eudoSpeedUSB4Gen3 {
		v |= Cable20Gbps
	}
	if reversed {
		v |= CableReversed
	}
	return v
}

// CD321x (TI TPS6598x) registers and DATA_STATUS bits, after Linux's
// tipd (tps6598x.h, core.c).
const (
	CD321xStatus        = 0x1a
	CD321xUSB4Status    = 0x24 // mode_status u8, eudo le32, unknown le32
	CD321xIntelVIDStat  = 0x59 // mode_status u8, attention_vdo le32, enter_vdo le16, device_mode le16
	CD321xDataStatus    = 0x5f
	dsDataConnection    = 1 << 0
	dsDPConnection      = 1 << 8
	dsDPPinAssignMask   = 3 << 10
	dsDPPinAssignShift  = 10
	dsDPHPD             = 1 << 14
	dsTBTConnection     = 1 << 16
	dsOpticalCable      = 1 << 18
	dsActiveLinkTrain   = 1 << 20
	dsActiveCable       = 1 << 22 // CD321X_DATA_STATUS_ACTIVE_CABLE
	dsUSB4Connection    = 1 << 23 // CD321X_DATA_STATUS_USB4_CONNECTION
	statusUpsideDown    = 1 << 4  // in CD321xStatus
	USB4StatusLen       = 9
	IntelVIDStatusLen   = 9
	dsTBTCableSpeedMask = 7 << 25
	dsTBTCableGenMask   = 3 << 28
)

// DataMode reads a CD321x DATA_STATUS value the way cd321x_typec_update_mode
// does: USB4 before Thunderbolt, nothing without a data connection.
func DataMode(dataStatus uint32) Mode {
	switch {
	case dataStatus&dsDataConnection == 0:
		return ModeNone
	case dataStatus&dsUSB4Connection != 0:
		return ModeUSB4
	case dataStatus&dsTBTConnection != 0:
		return ModeTBT
	}
	return ModeNone
}

// Reversed reports the plug orientation from the CD321x STATUS register.
func Reversed(status uint32) bool { return status&statusUpsideDown != 0 }

// DPStatus decodes DisplayPort Alt-Mode status bits from CD321x DATA_STATUS.
func DPStatus(dataStatus uint32) (connected bool, hpd bool, pinAssign uint8) {
	if dataStatus&dsDataConnection == 0 || dataStatus&dsDPConnection == 0 {
		return false, false, 0
	}
	return true, dataStatus&dsDPHPD != 0, uint8((dataStatus & dsDPPinAssignMask) >> dsDPPinAssignShift)
}

// TBTModes builds the cable and device mode VDOs from DATA_STATUS and the
// Intel VID status block (register CD321xIntelVIDStat, read in full).
func TBTModes(dataStatus uint32, vid []byte) (cableMode, deviceMode uint32, err error) {
	if len(vid) < IntelVIDStatusLen {
		return 0, 0, fmt.Errorf("usb4: Intel VID status of %d bytes", len(vid))
	}
	cableMode = tbtModeBit | (dataStatus&dsTBTCableSpeedMask>>25)<<16 | (dataStatus&dsTBTCableGenMask>>28)<<19
	if dataStatus&dsOpticalCable != 0 {
		cableMode |= tbtCableOptical
	}
	if dataStatus&dsActiveLinkTrain != 0 {
		cableMode |= tbtCableLinkTrain
	}
	if dataStatus&dsActiveCable != 0 {
		cableMode |= tbtCableActive
	}
	deviceMode = tbtModeBit | uint32(vid[7])<<16 | uint32(vid[8])<<24
	return cableMode, deviceMode, nil
}

// EUDO extracts the Enter_USB data object from the USB4 status block
// (register CD321xUSB4Status, read in full).
func EUDO(usb4 []byte) (uint32, error) {
	if len(usb4) < 5 {
		return 0, fmt.Errorf("usb4: USB4 status of %d bytes", len(usb4))
	}
	return uint32(usb4[1]) | uint32(usb4[2])<<8 | uint32(usb4[3])<<16 | uint32(usb4[4])<<24, nil
}

// CableInfo is what the port driver passes to the host router: the
// Apple cable-information dword, or 0 for no cable.
func CableInfo(status, dataStatus uint32, usb4Status, vidStatus []byte) (uint32, Mode, error) {
	m := DataMode(dataStatus)
	switch m {
	case ModeUSB4:
		e, err := EUDO(usb4Status)
		if err != nil {
			return 0, m, err
		}
		return USB4CableInfo(e, Reversed(status)), m, nil
	case ModeTBT:
		cm, dm, err := TBTModes(dataStatus, vidStatus)
		if err != nil {
			return 0, m, err
		}
		return TBTCableInfo(cm, dm, Reversed(status)), m, nil
	}
	return 0, m, nil
}
