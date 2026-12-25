package handshake

import (
	"context"
	"crypto/tls"
)

// TLSConn is godeep's: what of a tls.QUICConn is used, so that a client can
// bring another one (quic.Config.TLSClient).
type TLSConn interface {
	Start(ctx context.Context) error
	NextEvent() tls.QUICEvent
	Close() error
	HandleData(level tls.QUICEncryptionLevel, data []byte) error
	SendSessionTicket(opts tls.QUICSessionTicketOptions) error
	StoreSession(session *tls.SessionState) error
	ConnectionState() tls.ConnectionState
	SetTransportParameters(params []byte)
}
