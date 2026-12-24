package main

import (
	"context"
	"net"
	"time"

	"godeep/apps/gomium"
	"godeep/pkg/settings"
)

// away are names of public sites. That is another way than to this computer:
// the browser has connections of their own for local addresses.
var away = names{"site.example", "other.example"}

// deskEnv is what GoDeep's desktop gives its browser (webTermEnv in apps/sh): a
// clock and a dialer. This dialer leads all names to this computer, as if it
// were a public server.
func deskEnv(st *settings.Store) gomium.WebTermEnv {
	return gomium.WebTermEnv{Store: st, Now: time.Now, Dial: func(ctx context.Context, network, addr string) (net.Conn, error) {
		_, port, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, err
		}
		c, err := (&net.Dialer{}).DialContext(ctx, network, net.JoinHostPort("127.0.0.1", port))
		if err != nil {
			return nil, err
		}
		return afar{c}, nil
	}}
}

type afar struct{ net.Conn }

func (afar) RemoteAddr() net.Addr { return &net.TCPAddr{IP: net.IPv4(203, 0, 113, 7), Port: 443} } // of nobody: RFC 5737
