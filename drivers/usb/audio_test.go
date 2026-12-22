package usb

import (
	"encoding/hex"
	"testing"
)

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

// The configuration descriptor of a Jabra Evolve2 30 SE (0b0e:0e36), as it
// sent it: 48 kHz stereo out is 192 bytes a frame on a 196-byte endpoint,
// and the microphone is 48 kHz mono.
const evolve2 = "090211010401008032" +
	"0904000000010100000a2401000169000201020c24020a01020002030000060c24020402040301040000040924060504010300040924030601010005040c24020101010002030000050a240602080103000005092406070a010300060d24040802010702030000000509240303020404020509040100000102000009040101010102000007240106010100" +
	"1424020101021004401f00803e0044ac0080bb000905820d6200010000072501010101000904020000010200000904020101010200000724010101010017240201020210" +
	"05401f00803e00007d0044ac0080bb000905020dc4000100000725010101010009040300010300000009211101000122860107058103400001"

func TestJabraEvolve2(t *testing.T) {
	b, err := hex.DecodeString(evolve2)
	if err != nil || len(b) != 0x111 {
		t.Fatal(len(b), err)
	}
	c, err := ParseConfig(b)
	if err != nil {
		t.Fatal(err)
	}
	p, ok := FindPlayback(c)
	if !ok || p.Iface != 2 || p.Alt != 1 || p.EP.Address != 0x02 || p.Rate != 48000 || p.Channels != 2 || p.PacketBytes() != 192 {
		t.Errorf("playback %v %+v, %d bytes", ok, p, p.PacketBytes())
	}
	m, ok := FindCapture(c)
	if !ok || m.Iface != 1 || m.Alt != 1 || m.EP.Address != 0x82 || m.Rate != 48000 || m.Channels != 1 || m.PacketBytes() != 96 {
		t.Errorf("microphone %v %+v, %d bytes", ok, m, m.PacketBytes())
	}
}
