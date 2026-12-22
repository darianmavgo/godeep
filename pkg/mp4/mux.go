package mp4

import (
	"encoding/binary"
	"errors"
	"io"
	"time"
)

// MuxTrack pairs a parsed Track with the ReaderAt holding its sample bytes.
type MuxTrack struct {
	Track  *Track
	Source io.ReaderAt
}

type muxChunk struct {
	trackIdx int
	first    int
	n        int
	size     int64
	start    int64
}

// Mux combines one or more parsed tracks (such as an H.264 video track and an
// AAC audio track from separate DASH fMP4 streams) into a single standard,
// fast-start (ftyp + moov + mdat) non-fragmented MP4 written to dst.
func Mux(dst io.Writer, inputs ...MuxTrack) (int64, error) {
	var active []MuxTrack
	for _, in := range inputs {
		if in.Track != nil && in.Source != nil && len(in.Track.Samples) > 0 {
			active = append(active, in)
		}
	}
	if len(active) == 0 {
		return 0, errors.New("mp4: mux: no tracks with samples")
	}

	// Interleave tracks in 0.5-second chunks so players read smoothly.
	chunks := buildMuxChunks(active)
	if len(chunks) == 0 {
		return 0, errors.New("mp4: mux: no chunks")
	}
	last := chunks[len(chunks)-1]
	dataSize := last.start + last.size

	ftyp := atom("ftyp", []byte("isom"), be32(0x200), []byte("isomiso2avc1mp41"))

	// mdat header: 8 bytes for <= 4 GB, 16 bytes for > 4 GB.
	mdatHdrLen := int64(8)
	if dataSize+8 > 0xffffffff {
		mdatHdrLen = 16
	}

	// Build moov once with base=0 to measure its exact size (co64 has fixed
	// 8-byte entries so the size does not depend on offset values).
	probeMoov := buildMuxMoov(active, chunks, 0)
	dataBase := int64(len(ftyp)) + int64(len(probeMoov)) + mdatHdrLen
	moov := buildMuxMoov(active, chunks, dataBase)

	var total int64
	writeAll := func(b []byte) error {
		n, err := dst.Write(b)
		total += int64(n)
		return err
	}
	if err := writeAll(ftyp); err != nil {
		return total, err
	}
	if err := writeAll(moov); err != nil {
		return total, err
	}
	if mdatHdrLen == 8 {
		var h [8]byte
		binary.BigEndian.PutUint32(h[0:], uint32(dataSize+8))
		copy(h[4:], "mdat")
		if err := writeAll(h[:]); err != nil {
			return total, err
		}
	} else {
		var h [16]byte
		binary.BigEndian.PutUint32(h[0:], 1)
		copy(h[4:], "mdat")
		binary.BigEndian.PutUint64(h[8:], uint64(dataSize+16))
		if err := writeAll(h[:]); err != nil {
			return total, err
		}
	}

	// Stream sample payloads from each source in chunks.
	buf := make([]byte, 64<<10)
	for _, c := range chunks {
		in := active[c.trackIdx]
		for _, s := range in.Track.Samples[c.first : c.first+c.n] {
			rem := s.Size
			off := s.Offset
			for rem > 0 {
				want := min(rem, len(buf))
				if _, err := in.Source.ReadAt(buf[:want], off); err != nil && err != io.EOF {
					return total, err
				}
				if err := writeAll(buf[:want]); err != nil {
					return total, err
				}
				off += int64(want)
				rem -= want
			}
		}
	}
	return total, nil
}

func buildMuxChunks(inputs []MuxTrack) []muxChunk {
	idx := make([]int, len(inputs))
	var out []muxChunk
	for end := time.Second / 2; ; end += time.Second / 2 {
		anyLeft := false
		for ti, in := range inputs {
			samps := in.Track.Samples
			if idx[ti] >= len(samps) {
				continue
			}
			from := idx[ti]
			for idx[ti] < len(samps) && samps[idx[ti]].Decode < end {
				idx[ti]++
			}
			if idx[ti] > from {
				c := muxChunk{trackIdx: ti, first: from, n: idx[ti] - from}
				for _, s := range samps[from:idx[ti]] {
					c.size += int64(s.Size)
				}
				out = append(out, c)
			}
			if idx[ti] < len(samps) {
				anyLeft = true
			}
		}
		if !anyLeft {
			break
		}
	}
	at := int64(0)
	for i := range out {
		out[i].start = at
		at += out[i].size
	}
	return out
}

func durationToTicks(d time.Duration, scale uint32) int64 {
	if scale == 0 || d <= 0 {
		return 0
	}
	s := int64(scale)
	return int64(d/time.Second)*s + (int64(d%time.Second)*s+int64(time.Second)/2)/int64(time.Second)
}

func buildMuxMoov(inputs []MuxTrack, chunks []muxChunk, dataBase int64) []byte {
	const movieScale = 1000
	var maxMovieDur uint32
	traks := make([][]byte, 0, len(inputs))

	for ti, in := range inputs {
		t := in.Track
		scale := t.timescale
		if scale == 0 {
			if t.Kind == "soun" && t.Rate > 0 {
				scale = uint32(t.Rate)
			} else {
				scale = videoScale
			}
		}
		samps := t.Samples

		// Compute per-sample decode durations and composition time offsets in track timescale.
		var totalTicks int64
		var sttsData, cttsData, sizesData, keysData []byte
		var sttsEntries, sttsCount, sttsDelta uint32
		var cttsEntries, cttsCount uint32
		var cttsOff int32
		hasCTTS := false

		defaultDelta := uint32(scale / 30)
		if t.Kind == "soun" {
			defaultDelta = 1024
		}
		if len(samps) > 1 {
			if d := durationToTicks(samps[1].Decode-samps[0].Decode, scale); d > 0 {
				defaultDelta = uint32(d)
			}
		}

		flushSTTS := func() {
			if sttsCount > 0 {
				sttsData = append(sttsData, be32(sttsCount, sttsDelta)...)
				sttsEntries++
			}
		}
		flushCTTS := func() {
			if cttsCount > 0 {
				cttsData = append(cttsData, be32(cttsCount, uint32(cttsOff))...)
				cttsEntries++
			}
		}

		for i, s := range samps {
			d := defaultDelta
			if i+1 < len(samps) {
				if diff := durationToTicks(samps[i+1].Decode-s.Decode, scale); diff > 0 {
					d = uint32(diff)
				}
			}
			totalTicks += int64(d)
			if d != sttsDelta {
				flushSTTS()
				sttsCount, sttsDelta = 0, d
			}
			sttsCount++

			off := int32(durationToTicks(s.Show-s.Decode, scale))
			if off != 0 {
				hasCTTS = true
			}
			if i == 0 {
				cttsOff = off
				cttsCount = 1
			} else if off == cttsOff {
				cttsCount++
			} else {
				flushCTTS()
				cttsOff = off
				cttsCount = 1
			}

			sizesData = append(sizesData, be32(uint32(s.Size))...)
			if t.Kind == "vide" && s.Key {
				keysData = append(keysData, be32(uint32(i+1))...)
			}
		}
		flushSTTS()
		flushCTTS()

		// Build stsc + co64.
		var runs, offsets []byte
		var nth, before, changes uint32
		for _, c := range chunks {
			if c.trackIdx != ti {
				continue
			}
			nth++
			offsets = binary.BigEndian.AppendUint64(offsets, uint64(dataBase+c.start))
			if uint32(c.n) != before {
				runs = append(runs, be32(nth, uint32(c.n), 1)...)
				changes++
				before = uint32(c.n)
			}
		}

		movieDur := uint32((totalTicks*movieScale + int64(scale) - 1) / int64(scale))
		if movieDur > maxMovieDur {
			maxMovieDur = movieDur
		}

		stsdBox := atom("stsd", t.rawStsd)
		table := [][]byte{
			stsdBox,
			atom("stts", be32(0, sttsEntries), sttsData),
		}
		if hasCTTS {
			// ctts version 1 supports signed composition offsets.
			table = append(table, atom("ctts", be32(1<<24, cttsEntries), cttsData))
		}
		if t.Kind == "vide" && len(keysData) > 0 {
			table = append(table, atom("stss", be32(0, uint32(len(keysData)/4)), keysData))
		}
		table = append(table,
			atom("stsc", be32(0, changes), runs),
			atom("stsz", be32(0, 0, uint32(len(samps))), sizesData),
			atom("co64", be32(0, nth), offsets),
		)

		id := uint32(ti + 1)
		var loud uint16
		var dims []byte
		var hdlrName, hdlrDesc string
		var mediaHdr []byte
		if t.Kind == "soun" {
			loud = 1 << 8
			dims = be32(0, 0)
			hdlrName = "soun"
			hdlrDesc = "SoundHandler"
			mediaHdr = atom("smhd", be32(0, 0))
		} else {
			dims = be32(uint32(t.Width)<<16, uint32(t.Height)<<16)
			hdlrName = "vide"
			hdlrDesc = "VideoHandler"
			mediaHdr = atom("vmhd", be32(1, 0, 0))
		}

		traks = append(traks, atom("trak",
			atom("tkhd", be32(3, 0, 0, id, 0, movieDur, 0, 0), be16(0, 0, loud, 0), identity, dims),
			atom("mdia",
				atom("mdhd", be32(0, 0, 0, scale, uint32(totalTicks)), be16(0x55c4, 0)),
				atom("hdlr", be32(0, 0), []byte(hdlrName), be32(0, 0, 0), []byte(hdlrDesc), []byte{0}),
				atom("minf", mediaHdr,
					atom("dinf", atom("dref", be32(0, 1), atom("url ", be32(1)))),
					atom("stbl", table...)),
			),
		))
	}

	parts := make([][]byte, 0, 1+len(traks))
	parts = append(parts, atom("mvhd",
		be32(0, 0, 0, movieScale, maxMovieDur, 1<<16),
		be16(1<<8, 0),
		be32(0, 0),
		identity,
		make([]byte, 24),
		be32(uint32(len(inputs)+1)),
	))
	parts = append(parts, traks...)
	return atom("moov", parts...)
}
