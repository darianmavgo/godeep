package kboot

// FirmwareVersion is a macOS / iBoot firmware release (m1n1 src/firmware.c).
type FirmwareVersion struct {
	Name  string
	Num   []uint32
	IBoot string
}

// Known reports whether v matched a known release in the firmware table.
func (v FirmwareVersion) Known() bool { return len(v.Num) >= 3 && v.Num[0] > 0 }

// AtLeast reports whether v is >= major.minor.
func (v FirmwareVersion) AtLeast(major, minor uint32) bool {
	if len(v.Num) < 2 {
		return false
	}
	return v.Num[0] > major || (v.Num[0] == major && v.Num[1] >= minor)
}

var (
	fwV12_3 = FirmwareVersion{Name: "12.3", Num: []uint32{12, 3, 0}, IBoot: "iBoot-7459.101.2"}
	fwV13_5 = FirmwareVersion{Name: "13.5", Num: []uint32{13, 5, 0}, IBoot: "iBoot-8422.141.2"}
	fwV14_7 = FirmwareVersion{Name: "14.7", Num: []uint32{14, 7, 0}, IBoot: "iBoot-10151.140.19.700.2"}
)

var fwVersions = []FirmwareVersion{
	fwV12_3,
	{Name: "12.3.1", Num: []uint32{12, 3, 1}, IBoot: "iBoot-7459.101.3"},
	{Name: "12.4", Num: []uint32{12, 4, 0}, IBoot: "iBoot-7459.121.3"},
	{Name: "12.5", Num: []uint32{12, 5, 0}, IBoot: "iBoot-7459.141.1"},
	{Name: "12.6.8", Num: []uint32{12, 6, 8}, IBoot: "iBoot-7459.141.1.700.1"},
	{Name: "12.7.1", Num: []uint32{12, 7, 1}, IBoot: "iBoot-7459.141.1.701.1"},
	{Name: "13.0", Num: []uint32{13, 0, 0}, IBoot: "iBoot-8419.41.10"},
	{Name: "13.1", Num: []uint32{13, 1, 0}, IBoot: "iBoot-8419.60.44"},
	{Name: "13.2", Num: []uint32{13, 2, 0}, IBoot: "iBoot-8419.80.7"},
	{Name: "13.3", Num: []uint32{13, 3, 0}, IBoot: "iBoot-8422.100.650"},
	{Name: "13.4", Num: []uint32{13, 4, 0}, IBoot: "iBoot-8422.121.1"},
	{Name: "13.4.1", Num: []uint32{13, 4, 1}, IBoot: "iBoot-8422.121.3.1.1"},
	{Name: "13.5 beta4", Num: []uint32{13, 4, 98, 4}, IBoot: "iBoot-8422.140.50.0.2"},
	{Name: "13.5 beta5", Num: []uint32{13, 4, 98, 5}, IBoot: "iBoot-8422.141.1"},
	fwV13_5,
	{Name: "13.6.1", Num: []uint32{13, 6, 1}, IBoot: "iBoot-8422.141.2.700.1"},
	{Name: "14.0", Num: []uint32{14, 0, 0}, IBoot: "iBoot-10151.1.1"},
	{Name: "14.1", Num: []uint32{14, 1, 0}, IBoot: "iBoot-10151.41.12"},
	{Name: "14.2", Num: []uint32{14, 2, 0}, IBoot: "iBoot-10151.61.4"},
	{Name: "14.3", Num: []uint32{14, 3, 0}, IBoot: "iBoot-10151.81.1"},
	{Name: "14.4", Num: []uint32{14, 4, 0}, IBoot: "iBoot-10151.101.3"},
	{Name: "14.5", Num: []uint32{14, 5, 0}, IBoot: "iBoot-10151.121.1"},
	{Name: "14.6", Num: []uint32{14, 6, 0}, IBoot: "iBoot-10151.140.19"},
	fwV14_7,
	{Name: "15.0", Num: []uint32{15, 0, 0}, IBoot: "iBoot-11881.1.1"},
	{Name: "15.1", Num: []uint32{15, 1, 0}, IBoot: "iBoot-11881.41.5"},
	{Name: "15.2", Num: []uint32{15, 2, 0}, IBoot: "iBoot-11881.61.3"},
	{Name: "15.3", Num: []uint32{15, 3, 0}, IBoot: "iBoot-11881.81.4"},
	{Name: "15.4", Num: []uint32{15, 4, 0}, IBoot: "iBoot-11881.101.1"},
	{Name: "15.5", Num: []uint32{15, 5, 0}, IBoot: "iBoot-11881.121.1"},
	{Name: "15.6", Num: []uint32{15, 6, 0}, IBoot: "iBoot-11881.140.96"},
	{Name: "26.0", Num: []uint32{26, 0, 0}, IBoot: "iBoot-13822.1.2"},
	{Name: "26.1", Num: []uint32{26, 1, 0}, IBoot: "iBoot-13822.41.1"},
	{Name: "26.2", Num: []uint32{26, 2, 0}, IBoot: "iBoot-13822.61.10"},
	{Name: "26.3", Num: []uint32{26, 3, 0}, IBoot: "iBoot-13822.81.10"},
	{Name: "26.4", Num: []uint32{26, 4, 0}, IBoot: "mBoot-18000.101.7"},
	{Name: "26.5", Num: []uint32{26, 5, 0}, IBoot: "mBoot-18000.120.36"},
	{Name: "26.5.2", Num: []uint32{26, 5, 2}, IBoot: "mBoot-18000.121.3"},
	{Name: "26.6", Num: []uint32{26, 6, 0}, IBoot: "mBoot-18000.161.9"},
	{Name: "26.6.2", Num: []uint32{26, 6, 2}, IBoot: "mBoot-18000.161.10"},
	{Name: "26.7", Num: []uint32{26, 7, 0}, IBoot: "mBoot-18000.161.10.701.1"},
	{Name: "26.7.1", Num: []uint32{26, 7, 1}, IBoot: "mBoot-18000.161.10.702.1"},
}

// LookupFirmware maps an iBoot/mBoot version string from the ADT to its
// macOS release info. Unknown strings return Name: iboot, Num: {0}.
func LookupFirmware(iboot string) FirmwareVersion {
	for _, fw := range fwVersions {
		if fw.IBoot == iboot {
			return fw
		}
	}
	return FirmwareVersion{Name: iboot, Num: []uint32{0}, IBoot: iboot}
}

// DCPCompat returns the firmware-compat version m1n1's dt_set_dcp_firmware uses.
func (v FirmwareVersion) DCPCompat() FirmwareVersion {
	switch v.Name {
	case "12.3.1", "12.4":
		return fwV12_3
	case "13.5 beta4", "13.5", "13.6.1":
		return fwV13_5
	case "14.7":
		return fwV14_7
	default:
		return v
	}
}

// ISPCompat returns the firmware-compat version m1n1's dt_set_isp_fwdata uses.
func (v FirmwareVersion) ISPCompat() FirmwareVersion {
	switch v.Name {
	case "13.6.1":
		return fwV13_5
	default:
		return v
	}
}

// GPUCompat returns the firmware-compat version m1n1's dt_set_gpu uses.
func (v FirmwareVersion) GPUCompat() FirmwareVersion {
	switch v.Name {
	case "12.3.1":
		return fwV12_3
	case "13.5 beta4", "13.6.1":
		return fwV13_5
	default:
		return v
	}
}
