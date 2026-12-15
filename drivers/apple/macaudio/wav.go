package macaudio

import (
	"encoding/binary"
	"fmt"
	"io"
)

// Stream is stereo audio at SampleRate, pulled one frame at a time.
// Frames is -1 when the length is not known.
type Stream struct {
	Next   func() (left, right float64, ok bool)
	Frames int
}

func openWAV(r io.Reader) (Stream, error) {
	var hdr [12]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return Stream{}, err
	}
	if string(hdr[0:4]) != "RIFF" || string(hdr[8:12]) != "WAVE" {
		return Stream{}, fmt.Errorf("macaudio: not a WAV file")
	}
	var format uint16
	var channels, bits uint16
	var rate uint32
	var dataRemain int
	sawFmt, sawData := false, false
	for {
		var ch [8]byte
		if _, err := io.ReadFull(r, ch[:]); err != nil {
			if err == io.EOF || err == io.ErrUnexpectedEOF {
				break
			}
			return Stream{}, err
		}
		id := string(ch[0:4])
		size := int(binary.LittleEndian.Uint32(ch[4:8]))
		if size < 0 {
			return Stream{}, fmt.Errorf("macaudio: WAV chunk %s is too large", id)
		}
		switch id {
		case "fmt ":
			if size < 16 {
				return Stream{}, fmt.Errorf("macaudio: WAV fmt chunk is %d bytes", size)
			}
			buf := make([]byte, size)
			if _, err := io.ReadFull(r, buf); err != nil {
				return Stream{}, err
			}
			format = binary.LittleEndian.Uint16(buf[0:2])
			channels = binary.LittleEndian.Uint16(buf[2:4])
			rate = binary.LittleEndian.Uint32(buf[4:8])
			bits = binary.LittleEndian.Uint16(buf[14:16])
			sawFmt = true
		case "data":
			dataRemain = size
			sawData = true
		default:
			if _, err := io.CopyN(io.Discard, r, int64(size)); err != nil {
				return Stream{}, err
			}
		}
		if sawData {
			break
		}
		if size%2 == 1 {
			if _, err := io.CopyN(io.Discard, r, 1); err != nil {
				return Stream{}, err
			}
		}
	}
	if !sawFmt || !sawData {
		return Stream{}, fmt.Errorf("macaudio: WAV is missing fmt or data")
	}
	if format != 1 || channels != 2 || bits != 16 || rate != SampleRate {
		return Stream{}, fmt.Errorf("macaudio: WAV is format %d, %d ch, %d Hz, %d-bit; speakers play PCM 16-bit stereo %d Hz", format, channels, rate, bits, SampleRate)
	}
	frames := dataRemain / 4
	var buf [4]byte
	return Stream{
		Frames: frames,
		Next: func() (float64, float64, bool) {
			if dataRemain < 4 {
				return 0, 0, false
			}
			if _, err := io.ReadFull(r, buf[:]); err != nil {
				return 0, 0, false
			}
			dataRemain -= 4
			left := float64(int16(binary.LittleEndian.Uint16(buf[0:2]))) / 32768
			right := float64(int16(binary.LittleEndian.Uint16(buf[2:4]))) / 32768
			return left, right, true
		},
	}, nil
}
