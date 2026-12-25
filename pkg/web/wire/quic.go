package wire

import (
	"context"
	"crypto/rand"
	stdtls "crypto/tls"
	"encoding/binary"
	"errors"
	"fmt"
	mrand "math/rand/v2"
	"slices"

	"github.com/quic-go/quic-go"
	"github.com/quic-go/quic-go/quicvarint"

	"godeep/pkg/web/tls"
)

// OverQUIC makes the TLS side of connections to a server, for quic.Config's
// TLSClient: nil if it is Go's own. where is the server's address, for sessions.
func (s Settings) OverQUIC(where string) func(*stdtls.QUICConfig) quic.TLSConn {
	if s.quicHello == nil {
		return nil
	}
	return func(conf *stdtls.QUICConfig) quic.TLSConn {
		c := conf.TLSConfig.Clone()
		if c.MinVersion == stdtls.VersionTLS13 {
			c.MinVersion = 0 // said below
		}
		like, err := tls.Like(c)
		if err != nil {
			return &quicTLS{failed: err}
		}
		like.MinVersion, like.Hello = tls.VersionTLS13, s.quicHello
		if s.Sessions != nil && c.VerifyPeerCertificate == nil && !c.InsecureSkipVerify {
			like.ClientSessionCache = s.Sessions.For("quic " + where)
		}
		return &quicTLS{early: s.early, q: tls.QUICClient(&tls.QUICConfig{TLSConfig: like, EnableSessionEvents: true})}
	}
}

// quicTLS is pkg/web/tls for quic-go, which knows crypto/tls.
type quicTLS struct {
	q      *tls.QUICConn
	failed error
	early  bool // requests may go with the hello

	// The session of the last event, and what quic-go has of it.
	session *tls.SessionState
	shown   *stdtls.SessionState
}

// alerted has a TLS alert as crypto/tls would.
func alerted(err error) error {
	if a, ok := errors.AsType[tls.AlertError](err); ok {
		return fmt.Errorf("%w%.0w", err, stdtls.AlertError(a))
	}
	return err
}

func (c *quicTLS) Start(ctx context.Context) error {
	if c.failed != nil {
		return c.failed
	}
	return alerted(c.q.Start(ctx))
}

func (c *quicTLS) Close() error {
	if c.failed != nil {
		return nil
	}
	return alerted(c.q.Close())
}

func (c *quicTLS) HandleData(level stdtls.QUICEncryptionLevel, data []byte) error {
	if c.failed != nil {
		return c.failed
	}
	return alerted(c.q.HandleData(tls.QUICEncryptionLevel(level), data))
}

// NextEvent shows quic-go of a session what it adds to it: the server's
// transport parameters, which early data needs before the server says them.
func (c *quicTLS) NextEvent() stdtls.QUICEvent {
	for c.failed == nil {
		if c.session != nil && c.shown != nil { // quic-go may have refused early data
			c.session.EarlyData = c.session.EarlyData && c.shown.EarlyData
			c.session, c.shown = nil, nil
		}
		e := c.q.NextEvent()
		if e.Kind == tls.QUICResumeSession || e.Kind == tls.QUICStoreSession {
			c.session, c.shown = e.SessionState, &stdtls.SessionState{Extra: e.SessionState.Extra, EarlyData: e.SessionState.EarlyData && c.early}
			kind := stdtls.QUICResumeSession
			if e.Kind == tls.QUICStoreSession {
				kind = stdtls.QUICStoreSession
			}
			return stdtls.QUICEvent{Kind: kind, SessionState: c.shown}
		}
		kind, ok := quicEvents[e.Kind]
		if !ok {
			continue // as quic-go does with what it doesn't know
		}
		return stdtls.QUICEvent{Kind: kind, Level: stdtls.QUICEncryptionLevel(e.Level), Data: e.Data, Suite: e.Suite, Err: alerted(e.Err)}
	}
	return stdtls.QUICEvent{Kind: stdtls.QUICNoEvent}
}

var quicEvents = map[tls.QUICEventKind]stdtls.QUICEventKind{
	tls.QUICNoEvent: stdtls.QUICNoEvent, tls.QUICSetReadSecret: stdtls.QUICSetReadSecret, tls.QUICSetWriteSecret: stdtls.QUICSetWriteSecret,
	tls.QUICWriteData: stdtls.QUICWriteData, tls.QUICTransportParameters: stdtls.QUICTransportParameters,
	tls.QUICTransportParametersRequired: stdtls.QUICTransportParametersRequired, tls.QUICRejectedEarlyData: stdtls.QUICRejectedEarlyData,
	tls.QUICHandshakeDone: stdtls.QUICHandshakeDone, tls.QUICErrorEvent: stdtls.QUICErrorEvent,
}

func (c *quicTLS) SendSessionTicket(stdtls.QUICSessionTicketOptions) error {
	return errors.New("wire: a client sends no session tickets")
}

func (c *quicTLS) StoreSession(s *stdtls.SessionState) error {
	if c.failed != nil || c.session == nil || s != c.shown {
		return errors.New("wire: not the session that was shown")
	}
	c.session.Extra, c.session.EarlyData = s.Extra, s.EarlyData
	return alerted(c.q.StoreSession(c.session))
}

func (c *quicTLS) ConnectionState() stdtls.ConnectionState {
	if c.failed != nil {
		return stdtls.ConnectionState{}
	}
	return c.q.Standard()
}

func (c *quicTLS) SetTransportParameters(p []byte) {
	if c.failed == nil {
		c.q.SetTransportParameters(parameters(p))
	}
}

// parameters are quic-go's transport parameters in the way of quiche
// (SerializeTransportParameters): without those of which Chromium says nothing,
// with the versions that there are and a random one, in another order each time.
func parameters(in []byte) []byte {
	const (
		maxAckDelay             = 0x0b // quic-go's 26 ms are 25 and a timer's step; 25 is the default
		disableActiveMigration  = 0x0c
		versionInformation      = 0x11 // RFC 9368
		maxDatagramFrameSize    = 0x20
		version1                = 1
		quicheDatagramFrameSize = 65536 // as any that fits into a packet is taken
	)
	param := func(id uint64, body []byte) []byte {
		return append(quicvarint.Append(quicvarint.Append(nil, id), uint64(len(body))), body...)
	}
	var all [][]byte
	for rest := in; len(rest) > 0; {
		id, n, err := quicvarint.Parse(rest)
		if err != nil {
			return in
		}
		size, m, err := quicvarint.Parse(rest[n:])
		if err != nil || size > uint64(len(rest)-n-m) {
			return in
		}
		body := rest[n+m : n+m+int(size)]
		rest = rest[n+m+int(size):]
		switch {
		case id%31 == 27 || id == maxAckDelay || id == disableActiveMigration:
			continue
		case id == maxDatagramFrameSize:
			body = quicvarint.Append(nil, quicheDatagramFrameSize)
		}
		all = append(all, param(id, body))
	}
	versions := []uint32{version1, mrand.Uint32()&0xf0f0f0f0 | 0x0a0a0a0a}
	if mrand.N(2) == 0 {
		slices.Reverse(versions)
	}
	info := binary.BigEndian.AppendUint32(nil, version1)
	for _, v := range versions {
		info = binary.BigEndian.AppendUint32(info, v)
	}
	junk := make([]byte, mrand.N(16))
	_, _ = rand.Read(junk)
	all = append(all, param(versionInformation, info), param(mrand.Uint64N(1<<62-31)/31*31+27, junk))
	mrand.Shuffle(len(all), func(i, j int) { all[i], all[j] = all[j], all[i] })
	return slices.Concat(all...)
}
