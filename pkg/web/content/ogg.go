package content

import (
	"bytes"
	"encoding/binary"
	"errors"
	"time"

	"godeep/pkg/mp4"
)

// openOgg lists the packets of the first Vorbis or Opus stream of an Ogg
// file.
func openOgg(b []byte) (*mp4.Track, []mediaSample, error) {
	var (
		track   *mp4.Track
		serial  uint32
		packet  []byte
		headers [][]byte
		setup   vorbisSetup
		out     []mediaSample
		pos     int64 // samples at the end of the last packet
		last    int   // its block
		skip    int64 // samples before the beginning
		first   = true
	)
	when := func(n int64) time.Duration {
		n = max(0, n-skip)
		rate := int64(track.Rate)
		return time.Duration(n/rate)*time.Second + time.Duration(n%rate*int64(time.Second)/rate)
	}
	for len(b) >= 27 {
		if string(b[:4]) != "OggS" {
			i := bytes.Index(b[1:], []byte("OggS"))
			if i < 0 {
				break
			}
			b, packet = b[1+i:], nil
			continue
		}
		flags, granule, from, lacing := b[5], int64(binary.LittleEndian.Uint64(b[6:])), binary.LittleEndian.Uint32(b[14:]), int(b[26])
		if len(b) < 27+lacing {
			break
		}
		sizes, body := b[27:27+lacing], b[27+lacing:]
		b = body
		for _, n := range sizes {
			b = b[min(int(n), len(b)):]
		}
		if track != nil && from != serial {
			continue // another stream
		}
		if flags&1 == 0 {
			packet = nil
		}
		// A packet that began on a page which isn't here is left out.
		lost := flags&1 != 0 && packet == nil
		page := len(out)
		for _, n := range sizes {
			if int(n) > len(body) {
				break // cut short
			}
			packet = append(packet, body[:n]...)
			body = body[n:]
			if n == 255 {
				continue
			}
			p := packet
			packet = nil
			if lost {
				lost = false
				continue
			}
			switch {
			case track == nil:
				switch {
				case bytes.HasPrefix(p, []byte("OpusHead")) && len(p) >= 19:
					track = &mp4.Track{Kind: "soun", Codec: "Opus", Rate: soundRate, Channels: int(p[9]), Config: p}
					skip = int64(binary.LittleEndian.Uint16(p[10:]))
				case bytes.HasPrefix(p, []byte("\x01vorbis")):
					track = &mp4.Track{Kind: "soun", Codec: "vorb"}
				default:
					continue
				}
				serial = from
				headers = append(headers, p)
				continue
			case track.Codec == "Opus" && len(headers) < 2:
				headers = append(headers, p) // its tags
				continue
			case track.Codec == "vorb" && len(headers) < 3:
				if headers = append(headers, p); len(headers) == 3 {
					var err error
					if setup, err = readVorbisSetup(headers[0], headers[2]); err != nil {
						return nil, nil, err
					}
					track.Rate, track.Channels = setup.rate, setup.channels
					track.Config = vorbisConfig([3][]byte(headers))
				}
				continue
			}
			var n int64
			if track.Codec == "Opus" {
				n = opusLength(p)
			} else if size := setup.block(p); size > 0 {
				if last > 0 {
					n = int64(last+size) / 4
				}
				last = size
			}
			if n == 0 && len(out) > 0 {
				continue
			}
			out = append(out, mediaSample{track: track, decode: when(pos), show: when(pos), end: when(pos + n), key: true, data: p})
			pos += n
		}
		if len(sizes) > 0 && sizes[len(sizes)-1] < 255 {
			packet = nil
		} else if packet == nil {
			packet = []byte{} // it goes on, from nothing yet
		}
		if len(out) > page && granule >= 0 && granule < 1<<40 {
			end := flags&4 != 0
			if first && !end && granule > pos {
				skip += granule - pos // it was cut from something longer
			}
			if first = false; end && granule < pos {
				out[len(out)-1].end = max(out[len(out)-1].decode, when(granule))
			}
			pos = max(pos, granule)
		}
	}
	if len(out) == 0 {
		return nil, nil, errors.New("this Ogg file has no Vorbis or Opus sound")
	}
	return track, out, nil
}

// opusLength is how many samples at 48 kHz are in a packet.
func opusLength(p []byte) int64 {
	if len(p) == 0 {
		return 0
	}
	var frame int64
	switch c := p[0] >> 3; {
	case c < 12:
		frame = []int64{480, 960, 1920, 2880}[c&3]
	case c < 16:
		frame = []int64{480, 960}[c&1]
	default:
		frame = 120 << (c & 3)
	}
	switch p[0] & 3 {
	case 0:
		return frame
	case 1, 2:
		return 2 * frame
	}
	if len(p) < 2 {
		return 0
	}
	return min(frame*int64(p[1]&63), 5760)
}
