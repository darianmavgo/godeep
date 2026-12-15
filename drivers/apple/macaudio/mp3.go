package macaudio

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"time"

	"github.com/hajimehoshi/go-mp3"
)

// Open reads a 48 kHz stereo WAV or MP3. The card scales and splits it.
// A seekable MP3 reports its length; a plain reader plays without one.
func Open(r io.Reader) (Stream, error) {
	if s, ok := r.(io.ReadSeeker); ok {
		var mag [12]byte
		n, err := io.ReadFull(s, mag[:])
		if err != nil && n < 4 {
			return Stream{}, fmt.Errorf("macaudio: %w", err)
		}
		if _, err := s.Seek(0, io.SeekStart); err != nil {
			return Stream{}, err
		}
		if bytes.HasPrefix(mag[:n], []byte("RIFF")) {
			return openWAV(s)
		}
		return openMP3(s)
	}
	br := bufio.NewReader(r)
	mag, err := br.Peek(12)
	if err != nil && len(mag) < 4 {
		return Stream{}, fmt.Errorf("macaudio: %w", err)
	}
	if bytes.HasPrefix(mag, []byte("RIFF")) {
		return openWAV(br)
	}
	return openMP3(br)
}

func openMP3(r io.Reader) (Stream, error) {
	dec, err := mp3.NewDecoder(r)
	if err != nil {
		return Stream{}, err
	}
	if dec.SampleRate() != SampleRate {
		return Stream{}, fmt.Errorf("macaudio: MP3 is %d Hz; speakers play %d Hz", dec.SampleRate(), SampleRate)
	}
	frames := -1
	if n := dec.Length(); n > 0 {
		frames = int(n / 4)
	}
	var buf [4]byte
	var pending []byte
	return Stream{
		Frames: frames,
		Next: func() (float64, float64, bool) {
			for len(pending) < 4 {
				n, err := dec.Read(buf[:])
				if n > 0 {
					pending = append(pending, buf[:n]...)
				}
				if len(pending) >= 4 {
					break
				}
				if n == 0 || err != nil {
					return 0, 0, false
				}
			}
			left := float64(int16(binary.LittleEndian.Uint16(pending[0:2]))) / 32768
			right := float64(int16(binary.LittleEndian.Uint16(pending[2:4]))) / 32768
			pending = pending[4:]
			return left, right, true
		},
	}, nil
}

// Duration is Frames at SampleRate, or 0 when the length is unknown.
func (s Stream) Duration() time.Duration {
	if s.Frames <= 0 {
		return 0
	}
	return time.Duration(s.Frames) * time.Second / SampleRate
}
