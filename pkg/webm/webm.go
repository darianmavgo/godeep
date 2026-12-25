// Package webm reads WebM and Matroska (MKV) EBML container files into an
// *mp4.File index so the video player can demux and play VP9, H.264, H.265,
// and AAC tracks without duplicating playback code.
package webm

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"math/bits"
	"strings"
	"time"

	"godeep/pkg/mp4"
)

// EBML and Matroska/WebM element IDs.
const (
	idEBML    uint32 = 0x1A45DFA3
	idDocType uint32 = 0x4282

	idSegment     uint32 = 0x18538067
	idSeekHead    uint32 = 0x114D9B74
	idInfo        uint32 = 0x1549A966
	idTracks      uint32 = 0x1654AE6B
	idCluster     uint32 = 0x1F43B675
	idCues        uint32 = 0x1C53BB6B
	idAttachments uint32 = 0x1941A469
	idChapters    uint32 = 0x1043A770
	idTags        uint32 = 0x1254C367
	idVoid        uint32 = 0xEC
	idCRC32       uint32 = 0xBF

	// Info children.
	idTimestampScale uint32 = 0x2AD7B1
	idDuration       uint32 = 0x4489

	// Tracks / TrackEntry children.
	idTrackEntry        uint32 = 0xAE
	idTrackNumber       uint32 = 0xD7
	idTrackType         uint32 = 0x83
	idDefaultDuration   uint32 = 0x23E383
	idCodecID           uint32 = 0x86
	idCodecPrivate      uint32 = 0x63A2
	idCodecDelay        uint32 = 0x56AA
	idVideo             uint32 = 0xE0
	idPixelWidth        uint32 = 0xB0
	idPixelHeight       uint32 = 0xBA
	idAudio             uint32 = 0xE1
	idSamplingFrequency uint32 = 0xB5
	idChannels          uint32 = 0x9F
	idBitDepth          uint32 = 0x6264

	// Cluster children.
	idTimestamp      uint32 = 0xE7
	idSimpleBlock    uint32 = 0xA3
	idBlockGroup     uint32 = 0xA0
	idBlock          uint32 = 0xA1
	idBlockDuration  uint32 = 0x9B
	idReferenceBlock uint32 = 0xFB
	idDiscardPadding uint32 = 0x75A2
)

const (
	trackTypeVideo = 1
	trackTypeAudio = 2

	defaultTimestampScale = 1_000_000 // 1 ms in nanoseconds
	maxMetaSize           = 16 << 20  // 16 MiB cap for Info/Tracks/EBML bodies
	maxSamples            = 10_000_000
)

var (
	errShort   = errors.New("webm: element ends too early")
	errBadVINT = errors.New("webm: invalid EBML variable-size integer")
)

// IsEBML reports whether b starts with the 4-byte EBML header magic
// (0x1A 0x45 0xDF 0xA3) used by WebM and Matroska files.
func IsEBML(b []byte) bool {
	return len(b) >= 4 && b[0] == 0x1A && b[1] == 0x45 && b[2] == 0xDF && b[3] == 0xA3
}

// Open parses a WebM or Matroska (MKV) container from r and returns an
// *mp4.File index whose samples reference byte ranges directly in r.
func Open(r io.ReaderAt, size int64) (*mp4.File, error) {
	if size < 4 {
		return nil, errors.New("webm: not an EBML file")
	}
	br := &bufReader{r: r, size: size}
	magic, err := br.peek(0, 4)
	if err != nil || !IsEBML(magic) {
		return nil, errors.New("webm: not an EBML file")
	}

	var p parser
	p.timestampScale = defaultTimestampScale
	p.byNum = map[uint64]*trackBuilder{}

	at := int64(0)
	sawSegment := false
	for at < size {
		id, dataStart, dataEnd, unknown, err := br.readElementHeader(at, size)
		if err != nil {
			if sawSegment {
				break
			}
			return nil, err
		}
		switch id {
		case idEBML:
			if unknown || dataEnd-dataStart > maxMetaSize {
				return nil, errors.New("webm: EBML header too large")
			}
			body, err := br.readBytes(dataStart, dataEnd-dataStart)
			if err != nil {
				return nil, err
			}
			if err := parseEBMLHeader(body); err != nil {
				return nil, err
			}
			at = dataEnd
		case idSegment:
			sawSegment = true
			if err := p.parseSegment(br, dataStart, dataEnd); err != nil {
				return nil, err
			}
			return p.finish(), nil
		default:
			if unknown {
				if sawSegment {
					return p.finish(), nil
				}
				return nil, errors.New("webm: unexpected unknown-size top-level element")
			}
			at = dataEnd
		}
	}
	if !sawSegment {
		return nil, errors.New("webm: no Segment element")
	}
	return p.finish(), nil
}

// bufReader provides small buffered reads over an io.ReaderAt so scanning
// cluster and block headers avoids per-element syscalls while never loading
// media payloads into memory.
type bufReader struct {
	r        io.ReaderAt
	size     int64
	buf      [64 * 1024]byte
	bufStart int64
	bufEnd   int64
}

func (br *bufReader) peek(at int64, n int) ([]byte, error) {
	if at < 0 || at >= br.size {
		return nil, io.EOF
	}
	want := min(int64(n), br.size-at)
	if at >= br.bufStart && at+want <= br.bufEnd {
		off := at - br.bufStart
		return br.buf[off : off+want], nil
	}
	toRead := min(int64(len(br.buf)), br.size-at)
	if want > toRead {
		// Caller asked for more than the internal buffer; allocate exact slice.
		out := make([]byte, want)
		got, err := br.r.ReadAt(out, at)
		if int64(got) < want {
			if err == nil {
				err = io.ErrUnexpectedEOF
			}
			return nil, err
		}
		return out, nil
	}
	got, err := br.r.ReadAt(br.buf[:toRead], at)
	if int64(got) < want {
		if err == nil {
			err = io.ErrUnexpectedEOF
		}
		return nil, err
	}
	br.bufStart = at
	br.bufEnd = at + int64(got)
	return br.buf[:want], nil
}

func (br *bufReader) readBytes(at, n int64) ([]byte, error) {
	if n < 0 || at < 0 || at+n > br.size {
		return nil, errShort
	}
	if n == 0 {
		return nil, nil
	}
	if at >= br.bufStart && at+n <= br.bufEnd {
		off := at - br.bufStart
		out := make([]byte, n)
		copy(out, br.buf[off:off+n])
		return out, nil
	}
	out := make([]byte, n)
	got, err := br.r.ReadAt(out, at)
	if int64(got) < n {
		if err == nil {
			err = io.ErrUnexpectedEOF
		}
		return nil, err
	}
	return out, nil
}

func (br *bufReader) readElementHeader(at, end int64) (id uint32, dataStart, dataEnd int64, unknown bool, err error) {
	if at >= end {
		return 0, 0, 0, false, io.EOF
	}
	head, err := br.peek(at, int(min(12, end-at)))
	if err != nil {
		return 0, 0, 0, false, err
	}
	id, idLen, err := readID(head)
	if err != nil {
		return 0, 0, 0, false, err
	}
	sz, szLen, unknown, err := readVINT(head[idLen:])
	if err != nil {
		return 0, 0, 0, false, err
	}
	dataStart = at + int64(idLen+szLen)
	if dataStart > end {
		return 0, 0, 0, false, errShort
	}
	if unknown {
		return id, dataStart, end, true, nil
	}
	if sz > uint64(end-dataStart) {
		if id == idSegment || id == idCluster { // a file that is cut off has what came before
			return id, dataStart, end, false, nil
		}
		return 0, 0, 0, false, errShort
	}
	return id, dataStart, dataStart + int64(sz), false, nil
}

// readID decodes a 1..4 byte EBML element ID, preserving its VINT marker bit.
func readID(b []byte) (uint32, int, error) {
	if len(b) == 0 {
		return 0, 0, errShort
	}
	first := b[0]
	if first == 0 {
		return 0, 0, errBadVINT
	}
	n := bits.LeadingZeros8(first) + 1
	if n > 4 {
		return 0, 0, errBadVINT
	}
	if len(b) < n {
		return 0, 0, errShort
	}
	id := uint32(first)
	for i := 1; i < n; i++ {
		id = id<<8 | uint32(b[i])
	}
	return id, n, nil
}

// readVINT decodes a 1..8 byte EBML variable-size integer, stripping the
// leading marker bit. unknown is true when all value bits are 1.
func readVINT(b []byte) (val uint64, n int, unknown bool, err error) {
	if len(b) == 0 {
		return 0, 0, false, errShort
	}
	first := b[0]
	if first == 0 {
		return 0, 0, false, errBadVINT
	}
	lz := bits.LeadingZeros8(first)
	n = lz + 1
	if len(b) < n {
		return 0, 0, false, errShort
	}
	mask := byte((1 << (7 - lz)) - 1)
	val = uint64(first & mask)
	for i := 1; i < n; i++ {
		val = val<<8 | uint64(b[i])
	}
	allOnes := (uint64(1) << (7 * uint(n))) - 1
	return val, n, val == allOnes, nil
}

// readSignedVINT decodes a signed EBML VINT used for EBML lacing size deltas.
func readSignedVINT(b []byte) (int64, int, error) {
	u, n, _, err := readVINT(b)
	if err != nil {
		return 0, 0, err
	}
	bias := (uint64(1) << (7*uint(n) - 1)) - 1
	return int64(u) - int64(bias), n, nil
}

func readUint(b []byte) (uint64, error) {
	if len(b) > 8 {
		return 0, errors.New("webm: integer exceeds 8 bytes")
	}
	var v uint64
	for _, c := range b {
		v = v<<8 | uint64(c)
	}
	return v, nil
}

func readFloat(b []byte) (float64, error) {
	switch len(b) {
	case 0:
		return 0, nil
	case 4:
		return float64(math.Float32frombits(binary.BigEndian.Uint32(b))), nil
	case 8:
		return math.Float64frombits(binary.BigEndian.Uint64(b)), nil
	default:
		return 0, fmt.Errorf("webm: invalid float size %d", len(b))
	}
}

func readString(b []byte) string {
	return strings.TrimRight(string(b), "\x00")
}

// eachChild iterates over EBML child elements in an in-memory buffer.
func eachChild(b []byte, fn func(id uint32, body []byte) error) error {
	for len(b) > 0 {
		id, idLen, err := readID(b)
		if err != nil {
			return err
		}
		sz, szLen, unknown, err := readVINT(b[idLen:])
		if err != nil {
			return err
		}
		b = b[idLen+szLen:]
		var body []byte
		if unknown {
			body, b = b, nil
		} else {
			if sz > uint64(len(b)) {
				return errShort
			}
			body, b = b[:sz], b[sz:]
		}
		if err := fn(id, body); err != nil {
			return err
		}
	}
	return nil
}

func parseEBMLHeader(b []byte) error {
	var docType string
	err := eachChild(b, func(id uint32, body []byte) error {
		if id == idDocType {
			docType = readString(body)
		}
		return nil
	})
	if err != nil {
		return err
	}
	if docType != "" && docType != "webm" && docType != "matroska" {
		return fmt.Errorf("webm: unsupported EBML DocType %q", docType)
	}
	return nil
}

type rawSample struct {
	offset        int64
	size          int
	ticks         int64
	blockDurTicks uint64
	discard       time.Duration // from its end, once decoded
	laceIndex     int
	laceCount     int
	key           bool
	crypt         *mp4.Crypt
}

type trackBuilder struct {
	num             uint64
	track           mp4.Track
	defaultDuration uint64 // nanoseconds
	byteRate        int    // of sound as numbers, whose size says how long it is
	samples         []rawSample
	sealed          []byte // the key's id, if the frames are encrypted
}

type parser struct {
	timestampScale uint64
	infoDuration   float64
	hasDuration    bool
	strict         bool // what the frames are packed in and nobody here knows is an error
	tracks         []*trackBuilder
	byNum          map[uint64]*trackBuilder
	totalSamples   int
}

func isSegmentLevelID(id uint32) bool {
	switch id {
	case idEBML, idSegment, idSeekHead, idInfo, idTracks, idCluster,
		idCues, idAttachments, idChapters, idTags:
		return true
	}
	return false
}

func (p *parser) parseSegment(br *bufReader, start, end int64) error {
	at := start
	for at < end {
		id, dataStart, dataEnd, unknown, err := br.readElementHeader(at, end)
		if err != nil {
			if errors.Is(err, io.EOF) || p.totalSamples > 0 { // what follows is damaged or cut off
				break
			}
			return err
		}
		switch id {
		case idInfo:
			if unknown || dataEnd-dataStart > maxMetaSize {
				return errors.New("webm: Info element too large")
			}
			body, err := br.readBytes(dataStart, dataEnd-dataStart)
			if err != nil {
				return err
			}
			if err := p.parseInfo(body); err != nil {
				return err
			}
			at = dataEnd
		case idTracks:
			if unknown || dataEnd-dataStart > maxMetaSize {
				return errors.New("webm: Tracks element too large")
			}
			body, err := br.readBytes(dataStart, dataEnd-dataStart)
			if err != nil {
				return err
			}
			if err := p.parseTracks(body); err != nil {
				return err
			}
			at = dataEnd
		case idCluster:
			nextAt, err := p.parseCluster(br, dataStart, dataEnd, unknown)
			if err != nil { // damaged: the next one may be whole
				if p.totalSamples == 0 {
					return err
				}
				if unknown {
					return nil
				}
				nextAt = dataEnd
			}
			at = nextAt
		case idEBML, idSegment:
			// A chained segment starts here; stop at the end of the first segment.
			return nil
		default:
			if unknown {
				return nil
			}
			at = dataEnd
		}
	}
	return nil
}

func (p *parser) parseInfo(b []byte) error {
	return eachChild(b, func(id uint32, body []byte) error {
		switch id {
		case idTimestampScale:
			v, err := readUint(body)
			if err != nil {
				return err
			}
			if v > 0 {
				p.timestampScale = v
			}
		case idDuration:
			v, err := readFloat(body)
			if err != nil {
				return err
			}
			if v > 0 && !math.IsNaN(v) && !math.IsInf(v, 0) {
				p.infoDuration = v
				p.hasDuration = true
			}
		}
		return nil
	})
}

func (p *parser) parseTracks(b []byte) error {
	return eachChild(b, func(id uint32, body []byte) error {
		if id != idTrackEntry {
			return nil
		}
		return p.parseTrackEntry(body)
	})
}

func (p *parser) parseTrackEntry(b []byte) error {
	var (
		num        uint64
		trackType  uint64
		defaultDur uint64
		delay      time.Duration
		codecID    string
		codecPriv  []byte
		width      int
		height     int
		rate       int
		channels   int
		depth      int
		sealed     []byte
	)
	err := eachChild(b, func(id uint32, body []byte) error {
		switch id {
		case idTrackNumber:
			v, err := readUint(body)
			if err != nil {
				return err
			}
			num = v
		case idTrackType:
			v, err := readUint(body)
			if err != nil {
				return err
			}
			trackType = v
		case idDefaultDuration:
			v, err := readUint(body)
			if err != nil {
				return err
			}
			defaultDur = v
		case idCodecDelay:
			v, err := readUint(body)
			if err != nil {
				return err
			}
			delay = time.Duration(min(v, uint64(time.Hour)))
		case idContentEncodings:
			key, err := keyOf(body)
			if err != nil && p.strict {
				return err
			}
			if sealed = key; sealed == nil && err == nil {
				sealed = []byte{}
			}
		case idCodecID:
			codecID = readString(body)
		case idCodecPrivate:
			codecPriv = append([]byte(nil), body...)
		case idVideo:
			return eachChild(body, func(vid uint32, vbody []byte) error {
				switch vid {
				case idPixelWidth:
					v, err := readUint(vbody)
					if err != nil {
						return err
					}
					width = int(v)
				case idPixelHeight:
					v, err := readUint(vbody)
					if err != nil {
						return err
					}
					height = int(v)
				}
				return nil
			})
		case idAudio:
			return eachChild(body, func(aid uint32, abody []byte) error {
				switch aid {
				case idSamplingFrequency:
					v, err := readFloat(abody)
					if err != nil {
						return err
					}
					rate = int(math.Round(v))
				case idChannels:
					v, err := readUint(abody)
					if err != nil {
						return err
					}
					channels = int(v)
				case idBitDepth:
					v, err := readUint(abody)
					if err != nil {
						return err
					}
					depth = int(min(v, 1<<10))
				}
				return nil
			})
		}
		return nil
	})
	if err != nil {
		return err
	}
	if num == 0 {
		return nil
	}

	if trackType == trackTypeAudio && defaultDur > uint64(time.Minute) {
		defaultDur = 0 // not of a frame of sound
	}
	tb := p.ensureTrack(num)
	// In whole units of the timestamps, which say when the next one begins.
	if tb.defaultDuration = defaultDur; p.timestampScale > 0 && defaultDur > p.timestampScale {
		tb.defaultDuration -= defaultDur % p.timestampScale
	}
	switch trackType {
	case trackTypeVideo:
		tb.track.Kind = "vide"
		tb.track.Width = width
		tb.track.Height = height
	case trackTypeAudio:
		tb.track.Kind = "soun"
		if rate == 0 {
			rate = 8000 // Matroska spec default SamplingFrequency
		}
		if channels == 0 {
			channels = 1 // Matroska spec default Channels
		}
		tb.track.Rate = rate
		tb.track.Channels = channels
	}
	tb.track.Codec = mapCodecID(codecID)
	tb.track.Delay = delay
	tb.sealed, tb.track.Sealed, tb.track.KeyID = sealed, sealed != nil, sealed
	tb.track.Config = codecPriv
	if tb.track.Codec == "pcm" {
		tb.track.Config = waveFormat(codecID, rate, channels, depth)
		tb.byteRate = int(binary.LittleEndian.Uint32(tb.track.Config[8:]))
	}
	return nil
}

func (p *parser) ensureTrack(num uint64) *trackBuilder {
	if tb, ok := p.byNum[num]; ok {
		return tb
	}
	tb := &trackBuilder{num: num}
	p.byNum[num] = tb
	p.tracks = append(p.tracks, tb)
	return tb
}

// waveFormat describes numbers as a WAV file's "fmt " chunk does.
func waveFormat(codecID string, rate, channels, depth int) []byte {
	kind := uint16(1)
	if codecID == "A_PCM/FLOAT/IEEE" {
		kind = 3
	}
	le := binary.LittleEndian
	b := le.AppendUint16(nil, kind)
	b = le.AppendUint16(b, uint16(min(channels, 1<<16-1)))
	b = le.AppendUint32(b, uint32(rate))
	b = le.AppendUint32(b, uint32(rate*channels*depth/8))
	b = le.AppendUint16(b, uint16(channels*depth/8))
	return le.AppendUint16(b, uint16(depth))
}

func mapCodecID(codecID string) string {
	switch codecID {
	case "V_VP9":
		return "vp09"
	case "V_VP8":
		return "vp08"
	case "V_MPEG4/ISO/AVC":
		return "avc1"
	case "V_MPEGH/ISO/HEVC":
		return "hvc1"
	case "V_AV1":
		return "av01"
	case "A_AAC":
		return "mp4a"
	case "A_OPUS":
		return "Opus"
	case "A_VORBIS":
		return "vorb"
	case "A_PCM/INT/LIT", "A_PCM/FLOAT/IEEE":
		return "pcm"
	case "A_FLAC":
		return "fLaC"
	case "A_MPEG/L3":
		return "mp3"
	}
	if strings.HasPrefix(codecID, "A_AAC/") {
		return "mp4a"
	}
	return codecID
}

func (p *parser) parseCluster(br *bufReader, start, end int64, unknown bool) (int64, error) {
	var clusterTS uint64
	at := start
	for at < end {
		if unknown {
			head, err := br.peek(at, 4)
			if err != nil {
				return at, nil
			}
			nextID, _, err := readID(head)
			if err != nil {
				return at, nil
			}
			if isSegmentLevelID(nextID) {
				return at, nil
			}
		}
		id, dataStart, dataEnd, elemUnknown, err := br.readElementHeader(at, end)
		if err != nil {
			if unknown || errors.Is(err, io.EOF) {
				return at, nil
			}
			return 0, err
		}
		switch id {
		case idTimestamp:
			if elemUnknown || dataEnd-dataStart > 8 {
				return 0, errors.New("webm: invalid Cluster Timestamp")
			}
			b, err := br.readBytes(dataStart, dataEnd-dataStart)
			if err != nil {
				return 0, err
			}
			clusterTS, err = readUint(b)
			if err != nil {
				return 0, err
			}
		case idSimpleBlock:
			if elemUnknown {
				return 0, errors.New("webm: unknown-size SimpleBlock")
			}
			if _, _, err := p.parseBlock(br, dataStart, dataEnd, clusterTS, true); err != nil {
				return 0, err
			}
		case idBlockGroup:
			if elemUnknown {
				return 0, errors.New("webm: unknown-size BlockGroup")
			}
			if err := p.parseBlockGroup(br, dataStart, dataEnd, clusterTS); err != nil {
				return 0, err
			}
		default:
			if elemUnknown {
				return end, nil
			}
		}
		at = dataEnd
	}
	return end, nil
}

func (p *parser) parseBlockGroup(br *bufReader, start, end int64, clusterTS uint64) error {
	var (
		tb          *trackBuilder
		firstSample int
		sampleCount int
		hasRef      bool
		blockDur    uint64
		discard     time.Duration
	)
	at := start
	for at < end {
		id, dataStart, dataEnd, elemUnknown, err := br.readElementHeader(at, end)
		if err != nil {
			return err
		}
		switch id {
		case idBlock:
			if elemUnknown {
				return errors.New("webm: unknown-size Block")
			}
			var n int
			tb, n, err = p.parseBlock(br, dataStart, dataEnd, clusterTS, false)
			if err != nil {
				return err
			}
			firstSample = len(tb.samples) - n
			sampleCount = n
		case idBlockDuration:
			if elemUnknown || dataEnd-dataStart > 8 {
				return errors.New("webm: invalid BlockDuration")
			}
			b, err := br.readBytes(dataStart, dataEnd-dataStart)
			if err != nil {
				return err
			}
			blockDur, err = readUint(b)
			if err != nil {
				return err
			}
		case idDiscardPadding: // nanoseconds, with a sign
			if elemUnknown || dataEnd-dataStart > 8 {
				return errors.New("webm: invalid DiscardPadding")
			}
			b, err := br.readBytes(dataStart, dataEnd-dataStart)
			if err != nil {
				return err
			}
			var n int64
			for i, v := range b {
				if i == 0 {
					n = int64(int8(v))
				} else {
					n = n<<8 | int64(v)
				}
			}
			discard = max(0, time.Duration(n))
		case idReferenceBlock:
			hasRef = true
		default:
			if elemUnknown {
				return nil
			}
		}
		at = dataEnd
	}
	if tb != nil && sampleCount > 0 {
		key := !hasRef
		for i := 0; i < sampleCount; i++ {
			s := &tb.samples[firstSample+i]
			s.key = key
			s.blockDurTicks = blockDur
			if i == sampleCount-1 {
				s.discard = discard
			}
		}
	}
	return nil
}

func (p *parser) parseBlock(br *bufReader, start, end int64, clusterTS uint64, isSimpleBlock bool) (*trackBuilder, int, error) {
	blockLen := end - start
	if blockLen < 4 {
		return nil, 0, errShort
	}

	// Read header bytes (512 bytes covers almost all blocks; grow for large laces).
	hdrLen := min(blockLen, int64(512))
	hdr, err := br.peek(start, int(hdrLen))
	if err != nil {
		return nil, 0, err
	}

	trackNum, n, _, err := readVINT(hdr)
	if err != nil {
		return nil, 0, err
	}
	pos := n
	if pos+3 > len(hdr) {
		return nil, 0, errShort
	}
	relTS := int16(binary.BigEndian.Uint16(hdr[pos : pos+2]))
	flags := hdr[pos+2]
	pos += 3

	key := isSimpleBlock && (flags&0x80 != 0)
	lacing := (flags >> 1) & 0x03
	ticks := int64(clusterTS) + int64(relTS)
	tb := p.ensureTrack(trackNum)

	if lacing == 0 {
		frameSize := blockLen - int64(pos)
		if frameSize < 0 || frameSize > 64<<20 {
			return nil, 0, fmt.Errorf("webm: invalid frame size %d", frameSize)
		}
		if err := p.addSample(br, tb, rawSample{
			offset:    start + int64(pos),
			size:      int(frameSize),
			ticks:     ticks,
			laceCount: 1,
			key:       key,
		}); err != nil {
			return nil, 0, err
		}
		return tb, 1, nil
	}

	// Laced block: if the header might exceed our initial 512-byte peek, expand it.
	if hdrLen < blockLen {
		// Worst-case lacing header: 1 (count) + 255 * 8 bytes ~ 2048 bytes (or more for Xiph).
		maxHdr := min(blockLen, int64(64*1024))
		if maxHdr > hdrLen {
			hdr, err = br.peek(start, int(maxHdr))
			if err != nil {
				return nil, 0, err
			}
		}
	}
	if pos >= len(hdr) {
		return nil, 0, errShort
	}
	numFrames := int(hdr[pos]) + 1
	pos++

	sizes := make([]int, numFrames)
	switch lacing {
	case 1: // Xiph lacing
		var sum int64
		for i := 0; i < numFrames-1; i++ {
			var sz int
			for {
				if pos >= len(hdr) {
					return nil, 0, errShort
				}
				v := int(hdr[pos])
				pos++
				sz += v
				if v < 255 {
					break
				}
			}
			sizes[i] = sz
			sum += int64(sz)
		}
		last := blockLen - int64(pos) - sum
		if last < 0 {
			return nil, 0, errShort
		}
		sizes[numFrames-1] = int(last)

	case 2: // Fixed-size lacing
		rem := blockLen - int64(pos)
		if rem < 0 || rem%int64(numFrames) != 0 {
			return nil, 0, errors.New("webm: fixed-size lace not divisible by frame count")
		}
		each := int(rem / int64(numFrames))
		for i := range sizes {
			sizes[i] = each
		}

	case 3: // EBML lacing
		var sum int64
		firstSize, fn, _, err := readVINT(hdr[pos:])
		if err != nil {
			return nil, 0, err
		}
		pos += fn
		if firstSize > uint64(blockLen) {
			return nil, 0, errShort
		}
		prev := int64(firstSize)
		sizes[0] = int(prev)
		sum += prev
		for i := 1; i < numFrames-1; i++ {
			delta, dn, err := readSignedVINT(hdr[pos:])
			if err != nil {
				return nil, 0, err
			}
			pos += dn
			cur := prev + delta
			if cur < 0 || cur > blockLen {
				return nil, 0, errShort
			}
			sizes[i] = int(cur)
			prev = cur
			sum += cur
		}
		last := blockLen - int64(pos) - sum
		if last < 0 {
			return nil, 0, errShort
		}
		sizes[numFrames-1] = int(last)
	}

	off := start + int64(pos)
	for i, sz := range sizes {
		if err := p.addSample(br, tb, rawSample{
			offset:    off,
			size:      sz,
			ticks:     ticks,
			laceIndex: i,
			laceCount: numFrames,
			key:       key,
		}); err != nil {
			return nil, 0, err
		}
		off += int64(sz)
	}
	return tb, numFrames, nil
}

func (p *parser) addSample(br *bufReader, tb *trackBuilder, s rawSample) error {
	if p.totalSamples >= maxSamples {
		return errors.New("webm: too many samples")
	}
	p.totalSamples++
	if tb.sealed != nil {
		head := []byte(nil)
		if s.size > 0 {
			var err error
			if head, err = br.peek(s.offset, min(s.size, 10+4*255)); err != nil {
				return err
			}
		}
		c, n, err := unseal(tb.sealed, head, s.size)
		if err != nil {
			return err
		}
		s.crypt, s.offset, s.size = c, s.offset+int64(n), s.size-n
	}
	tb.samples = append(tb.samples, s)
	return nil
}

func (p *parser) finish() *mp4.File {
	f := &mp4.File{}
	scale := p.timestampScale
	if scale == 0 {
		scale = defaultTimestampScale
	}

	var maxEnd time.Duration
	for _, tb := range p.tracks {
		if tb.track.Kind != "vide" && tb.track.Kind != "soun" {
			continue
		}
		t := tb.track
		t.Samples = make([]mp4.Sample, len(tb.samples))
		for i, rs := range tb.samples {
			var end time.Duration
			t.Samples[i], end = tb.sample(rs, scale)
			if end > maxEnd {
				maxEnd = end
			}
		}
		f.Tracks = append(f.Tracks, &t)
	}

	if p.hasDuration {
		f.Duration = time.Duration(p.infoDuration * float64(scale))
	} else {
		f.Duration = maxEnd
	}
	return f
}

// sample gives a sample its times. Its end is no later than its beginning if
// the file doesn't say how long it is.
func (tb *trackBuilder) sample(rs rawSample, scale uint64) (mp4.Sample, time.Duration) {
	pts := ticksToDuration(rs.ticks, scale)
	if tb.byteRate > 0 {
		length := time.Duration(float64(rs.size) / float64(tb.byteRate) * 1e9)
		pts += length * time.Duration(rs.laceIndex)
		return mp4.Sample{Offset: rs.offset, Size: rs.size, Decode: pts, Show: pts, Key: true, Crypt: rs.crypt}, pts + length
	}
	if rs.laceCount > 1 && rs.laceIndex > 0 {
		var step time.Duration
		if rs.blockDurTicks > 0 {
			step = ticksToDuration(int64(rs.blockDurTicks), scale) / time.Duration(rs.laceCount)
		} else if tb.defaultDuration > 0 {
			step = time.Duration(tb.defaultDuration)
		}
		pts += step * time.Duration(rs.laceIndex)
	}
	end := pts
	if rs.blockDurTicks > 0 {
		end = ticksToDuration(rs.ticks, scale) + ticksToDuration(int64(rs.blockDurTicks), scale)
	} else if tb.defaultDuration > 0 {
		end = pts + time.Duration(tb.defaultDuration)
	}
	return mp4.Sample{
		Offset:  rs.offset,
		Size:    rs.size,
		Decode:  pts,
		Show:    pts,
		Discard: rs.discard,
		Crypt:   rs.crypt,
		Key:     rs.key && (rs.laceIndex == 0 || tb.track.Kind == "soun"),
	}, end
}

func ticksToDuration(ticks int64, scale uint64) time.Duration {
	return time.Duration(ticks) * time.Duration(scale)
}
