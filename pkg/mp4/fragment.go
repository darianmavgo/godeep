package mp4

import (
	"encoding/binary"
	"io"
	"time"
)

// trexDefaults holds default sample parameters from an mvex/trex box.
type trexDefaults struct {
	description uint32
	duration    uint32
	size        uint32
	flags       uint32
}

func parseMvex(b []byte, out map[uint32]trexDefaults) error {
	return each(b, func(kind string, body []byte) error {
		if kind != "trex" {
			return nil
		}
		// FullBox (4) + track_ID (4) + default_sample_description_index (4)
		// + default_sample_duration (4) + default_sample_size (4) + default_sample_flags (4) = 24 bytes
		if len(body) < 24 {
			return errShort
		}
		id := binary.BigEndian.Uint32(body[4:])
		out[id] = trexDefaults{
			description: binary.BigEndian.Uint32(body[8:]),
			duration:    binary.BigEndian.Uint32(body[12:]),
			size:        binary.BigEndian.Uint32(body[16:]),
			flags:       binary.BigEndian.Uint32(body[20:]),
		}
		return nil
	})
}

func (f *File) trackByID(id uint32) *Track {
	for _, t := range f.Tracks {
		if t.trackID == id {
			return t
		}
	}
	return nil
}

// readMoof parses one movie fragment box (moof) located at moofOffset in the file.
func (f *File) readMoof(r io.ReaderAt, b []byte, moofOffset int64, trex map[uint32]trexDefaults) error {
	return each(b, func(kind string, body []byte) error {
		switch kind {
		case "pssh":
			f.FragmentPSSH = appendBox(f.FragmentPSSH, kind, body)
			return nil
		case "traf":
		default:
			return nil
		}
		return f.readTraf(r, body, moofOffset, trex)
	})
}

func (f *File) readTraf(r io.ReaderAt, b []byte, moofOffset int64, trex map[uint32]trexDefaults) error {
	var (
		track       *Track
		baseOffset  = moofOffset
		hasBaseOff  bool
		defDuration uint32
		defSize     uint32
		defFlags    uint32
		hasTfdt     bool
		decodeTime  int64
		truns       [][]byte
		runs        []int // how many samples each has
		seals       sealBoxes
		u32         = binary.BigEndian.Uint32
		u64         = binary.BigEndian.Uint64
	)

	err := each(b, func(kind string, body []byte) error {
		switch kind {
		case "tfhd":
			if len(body) < 8 {
				return errShort
			}
			flags := u32(body[0:]) & 0x00ffffff
			id := u32(body[4:])
			track = f.trackByID(id)
			if def, ok := trex[id]; ok {
				seals.description = int(def.description)
				defDuration, defSize, defFlags = def.duration, def.size, def.flags
			}
			pos := 8
			if flags&0x000001 != 0 { // base-data-offset-present
				if len(body) < pos+8 {
					return errShort
				}
				baseOffset = int64(u64(body[pos:]))
				hasBaseOff = true
				pos += 8
			}
			if flags&0x000002 != 0 { // sample-description-index-present
				if len(body) < pos+4 {
					return errShort
				}
				seals.description = int(u32(body[pos:]))
				pos += 4
			}
			if flags&0x000008 != 0 { // default-sample-duration-present
				if len(body) < pos+4 {
					return errShort
				}
				defDuration = u32(body[pos:])
				pos += 4
			}
			if flags&0x000010 != 0 { // default-sample-size-present
				if len(body) < pos+4 {
					return errShort
				}
				defSize = u32(body[pos:])
				pos += 4
			}
			if flags&0x000020 != 0 { // default-sample-flags-present
				if len(body) < pos+4 {
					return errShort
				}
				defFlags = u32(body[pos:])
				pos += 4
			}
			if !hasBaseOff && flags&0x020000 != 0 { // default-base-is-moof
				baseOffset = moofOffset
			}
		case "tfdt":
			if len(body) < 8 {
				return errShort
			}
			if body[0] == 1 {
				if len(body) < 12 {
					return errShort
				}
				decodeTime = int64(u64(body[4:]))
			} else {
				decodeTime = int64(u32(body[4:]))
			}
			hasTfdt = true
		case "trun":
			truns = append(truns, body)
		default:
			return seals.take(kind, body)
		}
		return nil
	})
	if err != nil || track == nil {
		return err
	}

	if hasTfdt {
		track.decodeEnd = decodeTime
	}

	first := len(track.Samples)
	dataCursor := baseOffset
	for _, body := range truns {
		if len(body) < 8 {
			return errShort
		}
		version := body[0]
		flags := u32(body[0:]) & 0x00ffffff
		count := int(u32(body[4:]))
		if len(track.Samples)+count > maxSamples {
			return errShort
		}
		runs = append(runs, count)
		pos := 8
		if flags&0x000001 != 0 { // data-offset-present
			if len(body) < pos+4 {
				return errShort
			}
			dataCursor = baseOffset + int64(int32(u32(body[pos:])))
			pos += 4
		}
		hasFirstFlags := flags&0x000004 != 0
		var firstFlags uint32
		if hasFirstFlags {
			if len(body) < pos+4 {
				return errShort
			}
			firstFlags = u32(body[pos:])
			pos += 4
		}
		hasDur := flags&0x000100 != 0
		hasSize := flags&0x000200 != 0
		hasFlags := flags&0x000400 != 0
		hasCTS := flags&0x000800 != 0

		entryBytes := 0
		if hasDur {
			entryBytes += 4
		}
		if hasSize {
			entryBytes += 4
		}
		if hasFlags {
			entryBytes += 4
		}
		if hasCTS {
			entryBytes += 4
		}
		if pos+count*entryBytes > len(body) {
			return errShort
		}

		for i := 0; i < count; i++ {
			dur := defDuration
			if hasDur {
				dur = u32(body[pos:])
				pos += 4
			}
			sz := defSize
			if hasSize {
				sz = u32(body[pos:])
				pos += 4
			}
			sf := defFlags
			if i == 0 && hasFirstFlags {
				sf = firstFlags
			}
			if hasFlags {
				sf = u32(body[pos:])
				pos += 4
			}
			var cts int64
			if hasCTS {
				if version == 1 {
					cts = int64(int32(u32(body[pos:])))
				} else {
					cts = int64(u32(body[pos:]))
				}
				pos += 4
			}
			isKey := true
			if track.Kind == "vide" {
				// ISO 14496-12 8.8.3.1: bit 16 (0x00010000) is sample_is_non_sync_sample.
				isKey = (sf & 0x00010000) == 0
			}
			dts := track.decodeEnd
			track.Samples = append(track.Samples, Sample{
				Offset: dataCursor,
				Size:   int(sz),
				Decode: ticks(dts+track.shift, track.timescale),
				Show:   ticks(dts+cts+track.shift, track.timescale),
				Key:    isKey,
			})
			track.decodeEnd += int64(dur)
			dataCursor += int64(sz)
		}
	}
	return track.crypts(r, baseOffset, track.Samples[first:], runs, &seals)
}

func (f *File) finishFragments() {
	if f.Duration > 0 {
		return
	}
	var longest time.Duration
	for _, t := range f.Tracks {
		if t.timescale > 0 && t.decodeEnd > 0 {
			if d := ticks(t.decodeEnd, t.timescale); d > longest {
				longest = d
			}
		}
	}
	f.Duration = longest
}

// End is when the last sample of a fragmented track ends.
func (t *Track) End() time.Duration {
	if t.timescale == 0 {
		return 0
	}
	return ticks(t.decodeEnd+t.shift, t.timescale)
}

// appendBox appends a box with its header.
func appendBox(to []byte, kind string, body []byte) []byte {
	to = binary.BigEndian.AppendUint32(to, uint32(8+len(body)))
	return append(append(to, kind...), body...)
}
