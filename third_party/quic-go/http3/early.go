package http3

import (
	"context"
	"errors"

	"github.com/quic-go/quic-go"
)

// This file is godeep's: requests that go together with the handshake.

type earlyKey struct{}

// Early has a request sent before the handshake has ended, if its connection
// has the keys for that. Who listens can send such a request again, so it must
// be one that changes nothing.
func Early(ctx context.Context) context.Context { return context.WithValue(ctx, earlyKey{}, true) }

func isEarly(ctx context.Context) bool { return ctx.Value(earlyKey{}) != nil }

// EarlyClientConn is NewClientConn for a connection whose handshake may go on.
// before are the settings that the server had when it gave the session, nil if
// they aren't known: they hold until it says them again.
func (t *Transport) EarlyClientConn(conn *quic.Conn, before *Settings) *ClientConn {
	c := t.NewClientConn(conn)
	if s := c.rawConn.styled; s != nil && before != nil {
		_ = s.allow(before.Other)
	}
	return c
}

// NextClientConn takes the connection of c over after the server has refused
// early data. What c had sent is lost, and c sends nothing more.
func (t *Transport) NextClientConn(ctx context.Context, c *ClientConn) (*ClientConn, error) {
	c.rawConn.retired.Store(true)
	conn, err := c.conn.NextConnection(ctx)
	if err != nil {
		return nil, err
	}
	return t.NewClientConn(conn), nil
}

var errSettingsChanged = errors.New("the settings are not those that early data was sent with")
