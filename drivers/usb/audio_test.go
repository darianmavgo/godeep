package usb

import "testing"

// A UAC1 headset: interface 1 alt 0 is idle, alt 1 is 48 kHz 16-bit stereo
// isochronous OUT, alt 2 is 16 kHz mono. The menu should pick alt 1.
func TestFindPlaybackPrefersJabraMusic(t *testing.T) {
	format := func(ch, bits byte, rate int) []byte {
		return []byte{11, DescCSInterface, 2, 1, ch, bits / 8, bits, 1,
			byte(rate), byte(rate >> 8), byte(rate >> 16)}
	}
	c := Config{Value: 1, Interfaces: []Interface{
		{Number: 0, Alt: 0, Class: ClassAudio, Subclass: SubclassAudioControl},
		{Number: 1, Alt: 0, Class: ClassAudio, Subclass: SubclassAudioStream},
		{Number: 1, Alt: 1, Class: ClassAudio, Subclass: SubclassAudioStream,
			Endpoints: []Endpoint{{Address: 0x01, Attr: 1, MaxPacket: 192, Interval: 4}},
			Extra:     [][]byte{format(2, 16, 48000)}},
		{Number: 1, Alt: 2, Class: ClassAudio, Subclass: SubclassAudioStream,
			Endpoints: []Endpoint{{Address: 0x01, Attr: 1, MaxPacket: 32, Interval: 4}},
			Extra:     [][]byte{format(1, 16, 16000)}},
	}}
	p, ok := FindPlayback(c)
	if !ok {
		t.Fatal("no playback")
	}
	if p.Alt != 1 || p.Rate != 48000 || p.Channels != 2 || p.Bits != 16 || p.PacketBytes() != 192 {
		t.Fatalf("%+v", p)
	}
	if got := HeadsetName(VendorJabra, "Jabra Evolve2 65"); got != "Jabra Evolve2 65" {
		t.Fatal(got)
	}
	if got := HeadsetName(VendorJabra, ""); got != "Jabra headset" {
		t.Fatal(got)
	}
}

func TestParseString(t *testing.T) {
	// "Jabra" in UTF-16LE, length includes the two header bytes.
	raw := []byte{2 + 5*2, DescString, 'J', 0, 'a', 0, 'b', 0, 'r', 0, 'a', 0}
	s, err := ParseString(raw)
	if err != nil || s != "Jabra" {
		t.Fatalf("%q %v", s, err)
	}
}
