package iomfb

import (
	"encoding/binary"
	"strings"
)

// Method is a call into the firmware: its tag and its input and output
// sizes for firmware 13.5 (Asahi iomfb_v13_3.c and iomfb_template.c).
type Method struct {
	Tag     string
	Name    string
	In, Out int
}

// The calls godeep makes, firmware 13.5.
var (
	LateInitSignal         = Method{"A000", "late_init_signal", 4, 4}
	SetupVideoLimits       = Method{"A029", "setup_video_limits", 0, 0}
	PMUServiceMatched      = Method{"A131", "pmu_service_matched", 0, 4}
	BacklightServiceMatchd = Method{"A132", "backlight_service_matched", 0, 4}
	SetCreateDFB           = Method{"A373", "set_create_dfb", 0, 0}
	ViSetTemperatureHint   = Method{"A374", "vi_set_temperature_hint", 0, 4}
	StartSignal            = Method{"A401", "start_signal", 0, 4}
	SwapStart              = Method{"A407", "swap_start", swapStartReqSize, swapStartRespSize}
	SwapSubmit             = Method{"A408", "swap_submit", SwapSubmitReqSize, swapSubmitRespSize}
	SetDisplayDevice       = Method{"A410", "set_display_device", 4, 4}
	IsMainDisplay          = Method{"A411", "is_main_display", 0, 4}
	SetDigitalOutMode      = Method{"A412", "set_digital_out_mode", 8, 4}
	GetColorRemapMode      = Method{"A426", "get_color_remap_mode", 8, 8}
	SetParameter           = Method{"A441", "set_parameter_dcp", 40, 4}
	CreateDefaultFB        = Method{"A445", "create_default_fb", 0, 4}
	VideoPowerSavings      = Method{"A449", "enable_disable_video_power_savings", 4, 4}
	FirstClientOpen        = Method{"A456", "first_client_open", 0, 0}
	SetDisplayRefreshProps = Method{"A463", "set_display_refresh_properties", 0, 4}
	FlushSupportsPower     = Method{"A466", "flush_supports_power", 4, 0}
	SetPowerState          = Method{"A472", "set_power_state", 12, 8}
)

// Callback numbers (the firmware's "Dnnn" tags) godeep answers, firmware
// 13.5. Names follow Asahi's table.
var CallbackNames = map[int]string{
	0: "did_boot_signal", 1: "did_power_on_signal", 2: "will_power_off_signal",
	3: "rt_bandwidth_setup", 6: "set_frame_sync_props",
	100: "match_pmu_service", 101: "get_display_default_stride", 102: "set_number_property",
	103: "trigger_user_cal_loader", 104: "set_boolean_property", 107: "remove_property",
	108: "create_provider_service", 109: "create_product_service", 110: "create_pmu_service",
	111: "create_iomfb_service", 112: "create_backlight_service", 113: "create_nvram_service",
	114: "get_tiling_state", 115: "set_tiling_state", 120: "boot_1", 121: "is_dark_boot",
	122: "is_waking_from_hibernate", 124: "read_edt_data", 126: "prop_start", 127: "prop_chunk",
	128: "prop_end", 129: "allocate_bandwidth", 201: "map_piodma", 202: "unmap_piodma",
	206: "match_pmu_service_2", 207: "match_backlight_service", 208: "update_backlight_factor_prop",
	209: "get_time", 300: "pr_publish", 401: "get_uint_prop", 404: "sr_set_uint_prop",
	406: "set_fx_prop", 408: "get_frequency", 411: "map_reg", 413: "sr_set_property_dict",
	414: "sr_set_property_int", 415: "sr_set_property_bool", 451: "allocate_buffer",
	452: "map_physical", 454: "release_mem_desc", 552: "set_property_dict_0",
	561: "set_property_dict", 563: "set_property_int", 565: "set_property_bool",
	567: "set_property_str", 574: "power_up_dart", 576: "hotplug_gated", 577: "powerstate_notify",
	582: "create_default_fb_surface", 584: "clear_default_surface", 588: "resize_default_fb_surface",
	589: "swap_complete", 591: "swap_complete_intent_gated", 592: "abort_swap_ap_gated",
	593: "enable_backlight_message_ap_gated", 594: "set_system_console_mode",
	596: "is_dfb_allocated", 597: "preserve_contents", 598: "find_swap_function_gated",
}

var le = binary.LittleEndian

// U32 is a 4-byte little-endian input.
func U32(v uint32) []byte { return le.AppendUint32(nil, v) }

// ColorRemapReq is get_color_remap_mode's input: {mode, mode_null, pad[3]}.
func ColorRemapReq(mode uint32) []byte { return append(U32(mode), 0, 0, 0, 0) }

// ParamAdaptiveSync is set_parameter_dcp's variable refresh rate setting.
const ParamAdaptiveSync = 14

// ParameterReq is set_parameter_dcp's input, all values zero: {u32 param,
// u32 value[8], u32 count}.
func ParameterReq(param, count uint32) []byte {
	b := make([]byte, 40)
	le.PutUint32(b, param)
	le.PutUint32(b[36:], count)
	return b
}

// PowerStateReq is set_power_state's input: {u64 unklong, u8 unkbool,
// u8 unkint_null, pad[2]}; Linux passes 1 to power on, 0 to power off.
func PowerStateReq(on bool) []byte {
	b := make([]byte, 12)
	if on {
		le.PutUint64(b, 1)
	}
	return b
}

// DigitalOutModeReq is set_digital_out_mode's input.
func DigitalOutModeReq(colorID, timingID uint32) []byte {
	return le.AppendUint32(U32(colorID), timingID)
}

// Swap start: {u32 swap_id; iouserclient{u64, u32, u8, u8, pad[2]};
// u8 swap_id_null; u8 client_null; pad[2]} in, {u32 swap_id;
// iouserclient; u32 ret} out.
const (
	swapStartReqSize  = 4 + 16 + 4
	swapStartRespSize = 4 + 16 + 4
)

// SwapStartReq is a swap_start input asking the firmware for a swap id.
func SwapStartReq() []byte { return make([]byte, swapStartReqSize) }

// SwapStartID reads the swap id from swap_start's output.
func SwapStartID(out []byte) (id, ret uint32) {
	return le.Uint32(out), le.Uint32(out[20:])
}

// cstr reads a NUL-terminated string from a fixed-size field.
func cstr(b []byte) string {
	if i := strings.IndexByte(string(b), 0); i >= 0 {
		return string(b[:i])
	}
	return string(b)
}

// fourcc reads a 4-byte object name stored reversed ("FMOI" -> "IOMF").
func fourcc(b []byte) string { return string([]byte{b[3], b[2], b[1], b[0]}) }

// MapRegReq is the map_reg callback's input (13.x): {char obj[4]; u32
// index; u32 flags; u8 unk_u64_null, addr_null, length_null, pad}.
type MapRegReq struct {
	Obj          string
	Index, Flags uint32
}

func ParseMapReg(in []byte) (MapRegReq, bool) {
	if len(in) < 12 {
		return MapRegReq{}, false
	}
	return MapRegReq{fourcc(in), le.Uint32(in[4:]), le.Uint32(in[8:])}, true
}

// PutMapReg writes map_reg's output (13.x): {u64 dva; u64 addr; u64
// length; u32 ret}.
func PutMapReg(out []byte, dva, addr, length uint64, ret uint32) {
	if len(out) < 28 {
		return
	}
	le.PutUint64(out, dva)
	le.PutUint64(out[8:], addr)
	le.PutUint64(out[16:], length)
	le.PutUint32(out[24:], ret)
}

// AllocBufferReq is allocate_buffer's input: {u32 unk0; u64 size; u32
// unk2; u8 paddr_null, dva_null, dva_size_null, pad}.
func AllocBufferSize(in []byte) (uint64, bool) {
	if len(in) < 12 {
		return 0, false
	}
	return le.Uint64(in[4:]), true
}

// PutAllocBuffer writes allocate_buffer's output: {u64 paddr; u64 dva;
// u64 dva_size; u32 mem_desc_id}. Linux leaves paddr 0.
func PutAllocBuffer(out []byte, dva, size uint64, id uint32) {
	if len(out) < 28 {
		return
	}
	le.PutUint64(out[8:], dva)
	le.PutUint64(out[16:], size)
	le.PutUint32(out[24:], id)
}

// MapPhysicalReq is map_physical's input: {u64 paddr; u64 size; u32
// flags; u8 dva_null, dva_size_null, pad[2]}.
func ParseMapPhysical(in []byte) (paddr, size uint64, ok bool) {
	if len(in) < 16 {
		return 0, 0, false
	}
	return le.Uint64(in), le.Uint64(in[8:]), true
}

// PutMapPhysical writes map_physical's output: {u64 dva; u64 dva_size;
// u32 mem_desc_id}.
func PutMapPhysical(out []byte, dva, size uint64, id uint32) {
	if len(out) < 20 {
		return
	}
	le.PutUint64(out, dva)
	le.PutUint64(out[8:], size)
	le.PutUint32(out[16:], id)
}

// ParseMapPIODMA reads map_piodma's input: {u64 buffer (a mem_desc id);
// u8 unk, buf_null, vaddr_null, dva_null}.
func ParseMapPIODMA(in []byte) (uint64, bool) {
	if len(in) < 8 {
		return 0, false
	}
	return le.Uint64(in), true
}

// PutMapPIODMA writes {u64 vaddr; u64 dva; u32 ret}.
func PutMapPIODMA(out []byte, dva uint64, ret uint32) {
	if len(out) < 20 {
		return
	}
	le.PutUint64(out[8:], dva)
	le.PutUint32(out[16:], ret)
}

// PropReq is the {char obj[4]; char key[0x40]; u64 value; u8 value_null}
// input of get_uint_prop and sr_set_property_int.
type PropReq struct {
	Obj, Key  string
	Value     uint64
	ValueNull bool
}

func ParseProp(in []byte) (PropReq, bool) {
	if len(in) < 4+0x40+8+1 {
		return PropReq{}, false
	}
	return PropReq{fourcc(in), cstr(in[4 : 4+0x40]), le.Uint64(in[0x44:]), in[0x4c] != 0}, true
}

// PutUintProp writes get_uint_prop's output: {u64 value; u8 ret; pad[3]}.
func PutUintProp(out []byte, v uint64, ok bool) {
	if len(out) < 9 {
		return
	}
	le.PutUint64(out, v)
	if ok {
		out[8] = 1
	}
}

// RTBandwidth writes rt_bandwidth_setup's output: {u64 unk1; u64
// reg_scratch; u64 reg_doorbell; u32 unk2; u32 doorbell_bit; u32 pad[7]}.
// The t6000 has a scratch register and no doorbell.
func PutRTBandwidth(out []byte, scratch uint64) {
	if len(out) < 24 {
		return
	}
	le.PutUint64(out[8:], scratch)
}

// PutAllocBandwidth echoes allocate_bandwidth's first two inputs with ret 1:
// in {u64 unk1, unk2, unk3; u8, u8; pad[8]}, out {u64 unk1, unk2; u32 ret}.
func PutAllocBandwidth(out, in []byte) {
	if len(out) < 20 || len(in) < 16 {
		return
	}
	copy(out[:16], in[:16])
	le.PutUint32(out[16:], 1)
}

// PutTilingState answers get_tiling_state: {u32 value = 0; u32 ret = 1}.
func PutTilingState(out []byte) {
	if len(out) >= 8 {
		le.PutUint32(out[4:], 1)
	}
}

// PutReadEDT answers read_edt_data: in {key[0x40]; u32 count; u32
// value[8]}, out {u32 value[8]; u8 ret}: value[0] echoed, ret 0.
func PutReadEDT(out, in []byte) {
	if len(out) >= 4 && len(in) >= 0x48 {
		copy(out[:4], in[0x44:0x48])
	}
}

// PropChunk reads prop_chunk's input: {char data[0x1000]; u32 offset; u32
// length}.
func PropChunk(in []byte) (data []byte, offset int, ok bool) {
	if len(in) < 0x1008 {
		return nil, 0, false
	}
	off, n := le.Uint32(in[0x1000:]), le.Uint32(in[0x1004:])
	if n > 0x1000 {
		return nil, 0, false
	}
	return in[:n], int(off), true
}

// SwapComplete reads swap_complete's swap id (dc_swap_complete_resp).
func SwapComplete(in []byte) (uint32, bool) {
	if len(in) < 4 {
		return 0, false
	}
	return le.Uint32(in), true
}

// Property reads pr_publish's {u32 id; u32 value}.
func Property(in []byte) (id, value uint32, ok bool) {
	if len(in) < 8 {
		return 0, 0, false
	}
	return le.Uint32(in), le.Uint32(in[4:]), true
}

// PropNits is pr_publish's brightness property on 13.x (divide by
// Brightness_Scale).
const PropNits = 15
