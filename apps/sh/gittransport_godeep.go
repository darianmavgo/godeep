//go:build godeep

package sh

import (
	"context"
	"errors"
	"net"

	"github.com/go-git/go-git/v5/plumbing/storer"
)

// On godeep the network and the files are the shell's capabilities only:
// git without them has neither.

func gitHostDial(context.Context, string, string) (net.Conn, error) {
	return nil, errors.New("no network")
}

func gitHostStorer(string) (storer.Storer, error) { return nil, errNoHostFS }
