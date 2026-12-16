package usb

import "strings"

// USB audio class (USB Device Class Definition for Audio, 1.0). A Jabra
// headset is one of these: an audio-streaming interface whose alternate
// setting has an isochronous OUT endpoint and a PCM format.
const (
	ClassAudio           = 0x01
	SubclassAudioControl = 0x01
	SubclassAudioStream  = 0x02
	VendorJabra          = 0x0b0e
)

// Playback is one PCM output a USB audio device offers.
type Playback struct {
	Iface, Alt           byte
	EP                   Endpoint
	Channels, Bits, Rate int
}

// PacketBytes is the PCM one 1 ms full-speed frame carries at Rate. The
// endpoint's max packet isn't it: devices leave room for one more sample
// (196 for 192 on a Jabra Evolve2 30 SE), and filling that plays too fast.
// 0: the format doesn't fit the endpoint.
func (p Playback) PacketBytes() int {
	n := p.Channels * p.Bits / 8 * p.Rate / 1000
	if n < 1 || p.EP.MaxPacket > 0 && n > p.EP.MaxPacket {
		return 0
	}
	return n
}

// FindPlayback picks the PCM playback alternate a headset should use.
// 48 kHz 16-bit stereo wins, which is what a Jabra music endpoint offers.
func FindPlayback(c Config) (Playback, bool) { return findPCM(c, Endpoint.IsIsochOut) }

// FindCapture picks the PCM alternate of a headset's microphone.
func FindCapture(c Config) (Playback, bool) { return findPCM(c, Endpoint.IsIsochIn) }

func findPCM(c Config, dir func(Endpoint) bool) (Playback, bool) {
	var best Playback
	ok := false
	for _, it := range c.Interfaces {
		if it.Class != ClassAudio || it.Subclass != SubclassAudioStream || it.Alt == 0 {
			continue
		}
		var ep *Endpoint
		for i := range it.Endpoints {
			if dir(it.Endpoints[i]) {
				ep = &it.Endpoints[i]
				break
			}
		}
		if ep == nil {
			continue
		}
		ch, bits, rate := pcmFormat(it.Extra)
		if ch == 0 || bits == 0 || rate == 0 {
			continue
		}
		p := Playback{Iface: it.Number, Alt: it.Alt, EP: *ep, Channels: ch, Bits: bits, Rate: rate}
		if !ok || playbackScore(p) > playbackScore(best) {
			best, ok = p, true
		}
	}
	return best, ok
}

func playbackScore(p Playback) int {
	s := p.Rate / 1000
	if p.Rate == 48000 {
		s += 100
	}
	if p.Bits == 16 {
		s += 20
	}
	if p.Channels == 2 {
		s += 10
	}
	return s
}

// pcmFormat reads a UAC1 format-type-I descriptor (class-specific
// interface, subtype 2, format type 1).
func pcmFormat(extra [][]byte) (channels, bits, rate int) {
	for _, d := range extra {
		if len(d) < 8 || d[1] != DescCSInterface || d[2] != 2 || d[3] != 1 {
			continue
		}
		channels, bits = int(d[4]), int(d[6])
		n := int(d[7])
		if n == 0 || 8+3*n > len(d) {
			continue
		}
		// Prefer 48 kHz when the descriptor lists several rates.
		rate = int(d[8]) | int(d[9])<<8 | int(d[10])<<16
		for i := 1; i < n; i++ {
			o := 8 + 3*i
			r := int(d[o]) | int(d[o+1])<<8 | int(d[o+2])<<16
			if r == 48000 || (rate != 48000 && r > rate) {
				rate = r
			}
		}
		return channels, bits, rate
	}
	return 0, 0, 0
}

// IsIsochOut reports an isochronous OUT endpoint (headset playback).
func (e Endpoint) IsIsochOut() bool { return e.Address&0x80 == 0 && e.Attr&3 == 1 }

// IsIsochIn reports an isochronous IN endpoint (headset microphone).
func (e Endpoint) IsIsochIn() bool { return e.Address&0x80 != 0 && e.Attr&3 == 1 }

// ParseString decodes a USB string descriptor (UTF-16LE).
func ParseString(desc []byte) (string, error) {
	if len(desc) < 2 || desc[1] != DescString {
		return "", errNotString
	}
	n := int(desc[0])
	if n > len(desc) {
		n = len(desc)
	}
	var b strings.Builder
	for i := 2; i+1 < n; i += 2 {
		b.WriteRune(rune(desc[i]) | rune(desc[i+1])<<8)
	}
	return strings.TrimSpace(b.String()), nil
}

var errNotString = errString("usb: not a string descriptor")

type errString string

func (e errString) Error() string { return string(e) }

// HeadsetName is the label the audio menu shows. A Jabra product string
// is kept as the device sent it. An empty string from a Jabra device
// (vendor 0x0b0e) is still "Jabra headset".
func HeadsetName(vendor uint16, product string) string {
	product = strings.TrimSpace(product)
	if product != "" {
		return product
	}
	if vendor == VendorJabra {
		return "Jabra headset"
	}
	return "USB headset"
}
