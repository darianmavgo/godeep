package isp

import "godeep/kernel/fdt"

// Preset is one sensor-presets child (apple,config-index, sizes, crop).
// CropW and CropH are what Asahi passes as the crop command's x2 and y2.
type Preset struct {
	Index                      uint32
	InW, InH, OutW, OutH       uint32
	CropX, CropY, CropW, CropH uint32
}

// parsePresets reads the sensor-presets node. A missing node is empty,
// which capture reports when someone asks for a frame.
func parsePresets(n *fdt.Node) []Preset {
	var sensor *fdt.Node
	for _, c := range n.Children {
		if c.Name == "sensor-presets" || c.Name == "sensor-presets@0" {
			sensor = c
			break
		}
	}
	if sensor == nil {
		return nil
	}
	var out []Preset
	for _, c := range sensor.Children {
		idx := c.U32s("apple,config-index")
		in := c.U32s("apple,input-size")
		ou := c.U32s("apple,output-size")
		crop := c.U32s("apple,crop")
		if len(idx) != 1 || len(in) != 2 || len(ou) != 2 || len(crop) != 4 {
			continue
		}
		if ou[0] == 0 || ou[1] == 0 {
			continue
		}
		out = append(out, Preset{
			Index: idx[0], InW: in[0], InH: in[1], OutW: ou[0], OutH: ou[1],
			CropX: crop[0], CropY: crop[1], CropW: crop[2], CropH: crop[3],
		})
	}
	return out
}

// pickPreview prefers the 1920x1080 FaceTime mode, then the largest preset.
func pickPreview(ps []Preset) (Preset, bool) {
	var best Preset
	ok := false
	for _, p := range ps {
		if p.OutW == 1920 && p.OutH == 1080 {
			return p, true
		}
		if !ok || p.OutW*p.OutH > best.OutW*best.OutH {
			best, ok = p, true
		}
	}
	return best, ok
}

// Chip constants are Asahi's apple_isp_hw_t6000 (M1 Pro). The command
// processor is told these addresses; they are not in the device tree.
type Chip struct {
	Name                            string
	PMU                             uint64
	DSIDCount                       int
	DSIDBase                        [4]uint64
	DSIDRange                       [4]uint32
	ClockScratch, ClockBase         uint64
	ClockBit, ClockSize             uint8
	BandwidthScratch, BandwidthBase uint64
	BandwidthBit, BandwidthSize     uint8
	MetaSize                        int
}

func chipFor(compats []string) (Chip, bool) {
	for _, c := range compats {
		if c == Compatible {
			return chipT6000, true
		}
	}
	return Chip{}, false
}

// chipT6000 is drivers/media/platform/apple/isp isp-drv.c apple_isp_hw_t6000.
var chipT6000 = Chip{
	Name:             "t6000",
	PMU:              0x28e584000,
	DSIDCount:        1,
	DSIDBase:         [4]uint64{0x200014000, 0x200054000, 0x200094000, 0x2000d4000},
	DSIDRange:        [4]uint32{0x1000, 0x1000, 0x1000, 0x1000},
	ClockScratch:     0x28e3d0868,
	ClockBase:        0,
	ClockBit:         0,
	ClockSize:        8,
	BandwidthScratch: 0x28e3d0980,
	BandwidthBase:    0,
	BandwidthBit:     0,
	BandwidthSize:    8,
	MetaSize:         0x4640,
}
