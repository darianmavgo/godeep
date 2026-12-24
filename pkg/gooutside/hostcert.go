package gooutside

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"sync/atomic"
	"time"

	"godeep/pkg/settings"
)

// HostCert is what a server shows for itself. It begins with a temporary key, so
// that the server never waits for the database, and takes on the device's own
// identity once that can be read.
type HostCert struct {
	now atomic.Pointer[tls.Certificate]
}

// NewHostCert has a temporary key.
func NewHostCert() (*HostCert, error) {
	id, err := GenerateIdentity()
	if err != nil {
		return nil, err
	}
	h := &HostCert{}
	return h, h.use(id)
}

func (h *HostCert) use(id Identity) error {
	cert, err := makeSelfSignedCert(id.Priv, x509.ExtKeyUsageServerAuth)
	if err != nil {
		return err
	}
	h.now.Store(&cert)
	return nil
}

func (h *HostCert) get(*tls.ClientHelloInfo) (*tls.Certificate, error) { return h.now.Load(), nil }

// keepTries is how often Keep tries, 1 s, 2 s, 4 s and so on apart, a minute at
// most: a disk may come up late.
const keepTries = 12

// Keep has h show the identity in the database that open gives. Connections made
// before go on. It returns the last error if that can't be read or made; h keeps
// its temporary key then, and the database is left as it is.
func (h *HostCert) Keep(ctx context.Context, open func(context.Context) (*settings.Store, error), logf func(string, ...any)) error {
	if open == nil {
		return errors.New("gooutside: no database")
	}
	var err error
	for i := range keepTries {
		var id Identity
		if id, err = h.try(ctx, open); err == nil {
			if err = h.use(id); err != nil {
				return err
			}
			logf("gooutside: this server is %s", id.ID)
			return nil
		}
		if i == 0 {
			logf("gooutside: temporary server key for now: %v", err)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(min(time.Second<<i, time.Minute)):
		}
	}
	logf("gooutside: temporary server key until the next start: %v", err)
	return err
}

func (h *HostCert) try(ctx context.Context, open func(context.Context) (*settings.Store, error)) (Identity, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	st, err := open(ctx)
	if err != nil {
		return Identity{}, err
	}
	return StoredIdentity(ctx, st)
}
