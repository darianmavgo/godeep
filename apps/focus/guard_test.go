package focus

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"

	"godeep/net/hostnet"
)

func TestGuardBlocksBeforeDial(t *testing.T) {
	end := time.Now().Add(time.Hour)
	g := Wrap(hostnet.Net{}, func(context.Context) (Policy, error) {
		return Policy{Active: true, Block: []string{"example.com"}, End: end}, nil
	}).(*Guard)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	_, err := g.LookupHost(ctx, "www.example.com")
	if !errors.Is(err, ErrBlocked) {
		t.Fatalf("lookup: %v", err)
	}
	_, err = g.Dial(ctx, "tcp", "example.com:80")
	if !errors.Is(err, ErrBlocked) {
		t.Fatalf("dial: %v", err)
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	c, err := g.Dial(ctx, "tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	c.Close()
}
