package http3

import (
	"context"
	"errors"
	"io"
	"math/rand/v2"
	"net/http"
	"sync"
	"time"

	"github.com/quic-go/qpack"

	"github.com/quic-go/quic-go"
	"github.com/quic-go/quic-go/http3/table"
	"github.com/quic-go/quic-go/quicvarint"
)

// This file is godeep's.

// Style is what a client does beyond what it has to. The zero Style is
// upstream's behaviour.
type Style struct {
	// TableRoom is how many bytes QPACK's dynamic table has at most, on either
	// side, and TableStreams how many streams may wait for its entries.
	TableRoom, TableStreams uint64
	// Reserved adds a setting and a frame that mean nothing (RFC 9114, 7.2.8
	// and 7.2.4.1), so that servers stay used to unknown ones.
	Reserved bool
	// Priorities tells the server of a request's priority before the request,
	// too (PRIORITY_UPDATE, RFC 9218, 7.2).
	Priorities bool
}

const (
	settingTableRoom    = 0x1
	settingTableStreams = 0x7

	framePriorityOfRequest = 0xf0700

	errCodeEncoderStream ErrCode = 0x201
	errCodeDecoderStream ErrCode = 0x202
)

// reserved is one of the numbers that mean nothing.
func reserved() uint64 { return 0x1f*uint64(rand.Uint32()) + 0x21 }

// settings adds those of the style, and frames what follows them.
func (s Style) settings(f *settingsFrame) (frames []byte) {
	other := map[uint64]uint64{}
	for k, v := range f.Other {
		other[k] = v
	}
	if s.TableRoom > 0 {
		other[settingTableRoom], other[settingTableStreams] = s.TableRoom, s.TableStreams
	}
	if s.Reserved {
		other[reserved()] = uint64(rand.Uint32())
		n := rand.IntN(4)
		frames = quicvarint.Append(quicvarint.Append(nil, reserved()), uint64(n))
		for range n {
			frames = append(frames, byte(rand.Uint32()))
		}
	}
	f.Other = other
	return frames
}

// side is a stream beside the requests: what goes there doesn't hold up a
// request for long, whatever the server lets through.
type side struct {
	str   *quic.SendStream
	first []byte // before anything else

	mx      sync.Mutex
	waiting []byte
	busy    bool
	done    chan struct{} // closed when nothing waits
}

// send has what take gives written by a goroutine, and gives it a moment: usually it is in
// the next packet then.
// take is called in the order in which it is sent.
func (s *side) send(take func() []byte) {
	s.mx.Lock()
	b := take()
	if len(b) == 0 {
		s.mx.Unlock()
		return
	}
	s.waiting = append(append(s.waiting, s.first...), b...)
	s.first = nil
	if !s.busy {
		s.busy, s.done = true, make(chan struct{})
		go s.write()
	}
	done := s.done
	s.mx.Unlock()
	t := time.NewTimer(5 * time.Millisecond)
	defer t.Stop()
	select {
	case <-done:
	case <-t.C:
	}
}

func (s *side) write() {
	for {
		s.mx.Lock()
		b := s.waiting
		s.waiting = nil
		if len(b) == 0 {
			s.busy = false
			close(s.done)
			s.mx.Unlock()
			return
		}
		s.mx.Unlock()
		if _, err := s.str.Write(b); err != nil {
			s.mx.Lock()
			close(s.done) // busy stays: the connection is at its end
			s.mx.Unlock()
			return
		}
	}
}

func (s *side) left() int {
	s.mx.Lock()
	defer s.mx.Unlock()
	return len(s.waiting)
}

// styled is a connection with a Style.
type styled struct {
	Style
	conn  *quic.Conn
	mu    sync.Mutex // of known
	enc   *table.Encoder
	dec   *table.Decoder
	begun chan struct{}     // closed when the streams are open
	known map[uint64]uint64 // settings that hold

	control, encoder, decoder *side
}

func newStyled(s Style, conn *quic.Conn) *styled {
	if s == (Style{}) {
		return nil
	}
	t := &styled{Style: s, conn: conn, begun: make(chan struct{})}
	if s.TableRoom > 0 {
		t.enc, t.dec = table.NewEncoder(s.TableRoom), table.NewDecoder(s.TableRoom, s.TableStreams)
	}
	return t
}

// begin opens the streams beside the control stream, which is open.
func (t *styled) begin(control *quic.SendStream, more []byte) error {
	t.control = &side{str: control}
	if t.dec != nil {
		// The decoder's comes first, and neither is seen before it has something.
		dec, err := t.conn.OpenUniStream()
		if err != nil {
			return err
		}
		enc, err := t.conn.OpenUniStream()
		if err != nil {
			return err
		}
		t.decoder = &side{str: dec, first: []byte{streamTypeQPACKDecoderStream}}
		t.encoder = &side{str: enc, first: []byte{streamTypeQPACKEncoderStream}}
	}
	close(t.begun)
	t.control.send(func() []byte { return more })
	return nil
}

// ready waits for begin. It is only false for a connection that ended.
func (t *styled) ready() bool {
	select {
	case <-t.begun:
		return true
	case <-t.conn.Context().Done():
		return false
	}
}

// allow is for the server's settings, first those of an earlier connection if
// they are known. The table for early requests is only right if they stay.
func (t *styled) allow(s map[uint64]uint64) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if k := t.known; k != nil {
		if room := k[settingTableRoom]; room != 0 && room != s[settingTableRoom] || k[settingTableStreams] > s[settingTableStreams] {
			return errSettingsChanged
		}
	}
	t.known = s
	if t.enc != nil && s[settingTableRoom] > 0 {
		t.enc.Allow(s[settingTableRoom], s[settingTableStreams])
	}
	return nil
}

// priority tells of a request's priority what its header says.
func (t *styled) priority(id quic.StreamID, h http.Header) {
	v := h.Get("Priority")
	if !t.Priorities || v == "" || !t.ready() {
		return
	}
	b := quicvarint.Append(nil, framePriorityOfRequest)
	b = quicvarint.Append(b, uint64(quicvarint.Len(uint64(id))+len(v)))
	b = append(quicvarint.Append(b, uint64(id)), v...)
	t.control.send(func() []byte { return b })
}

// encode gives a request's headers, after the entries that they name are on
// their way.
func (t *styled) encode(id quic.StreamID, fs []qpack.HeaderField) []byte {
	waiting := 1 << 20 // no entries
	ok := t.ready()
	if ok {
		waiting = t.encoder.left()
	}
	b := t.enc.Encode(int64(id), fs, waiting)
	if ok {
		t.encoder.send(t.enc.Instructions)
	}
	return b
}

// decode gives what Decoder.Decode of the qpack package does. Headers that
// can't be read are the end of the connection: the table may be wrong.
func (t *styled) decode(id quic.StreamID, block []byte, limit int, gone <-chan struct{}) qpack.DecodeFunc {
	fs, err := t.dec.Decode(int64(id), block, limit, gone)
	if err != nil && !errors.Is(err, table.ErrStopped) {
		t.conn.CloseWithError(quic.ApplicationErrorCode(ErrCodeQPACKDecompressionFailed), err.Error())
	}
	t.answer()
	return func() (qpack.HeaderField, error) {
		if err != nil {
			return qpack.HeaderField{}, err
		}
		if len(fs) == 0 {
			return qpack.HeaderField{}, io.EOF
		}
		f := fs[0]
		fs = fs[1:]
		return f, nil
	}
}

func (t *styled) answer() {
	if t.ready() {
		t.decoder.send(t.dec.Answers)
	}
}

// cancelled says that nobody reads the rest of a stream.
func (t *styled) cancelled(id quic.StreamID) {
	if t.dec != nil {
		t.dec.Cancel(int64(id))
		t.answer()
	}
}

// listen reads one of the server's two streams for QPACK until the end.
func (t *styled) listen(str *quic.ReceiveStream, take func([]byte) ([]byte, error), code ErrCode) {
	var left []byte
	b := make([]byte, 4096)
	for {
		n, err := str.Read(b)
		var wrong error
		if left, wrong = take(append(left, b[:n]...)); wrong != nil {
			t.conn.CloseWithError(quic.ApplicationErrorCode(code), wrong.Error())
			return
		}
		if err != nil {
			t.conn.CloseWithError(quic.ApplicationErrorCode(ErrCodeClosedCriticalStream), "")
			return
		}
	}
}

// watch has the connection told when a stream's answer isn't read to the end.
// The channel is closed then, too.
func (t *styled) watch(s *stateTrackingStream) <-chan struct{} {
	ctx, cancel := context.WithCancel(t.conn.Context())
	s.onReceiveEnd = func(err error) {
		cancel()
		if err != io.EOF && t.conn.Context().Err() == nil {
			go t.cancelled(s.StreamID())
		}
	}
	return ctx.Done()
}
