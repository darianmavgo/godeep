package gooutside

import (
	"context"
	"errors"
	"testing"
	"time"

	"godeep/fs/memfs"
	"godeep/pkg/settings"
)

// A service that starts before its database has the stored identity, config and
// trusted peers once it runs.
func TestShareStoreComesLate(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	st := settings.Open(memfs.New("GODEEPDATA"))
	want, err := StoredIdentity(ctx, st)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Put(ctx, settings.GoShareConfig, "device_name", "kept name"); err != nil {
		t.Fatal(err)
	}
	if err := settings.Of[TrustedPeer](st, settings.GoShareTrusted).Put(ctx, "friend", TrustedPeer{ID: "friend"}); err != nil {
		t.Fatal(err)
	}
	there := false
	s, err := NewShareService(ctx, ShareOptions{ListenPort: -1, DiscoveryPort: -1, DisableTailscale: true,
		OpenStore: func(context.Context) (*settings.Store, error) {
			if !there {
				return nil, errors.New("no disk yet")
			}
			return st, nil
		}})
	if err != nil {
		t.Fatal(err)
	}
	if s.identity().ID == want.ID {
		t.Fatal("the identity is there without a database")
	}
	there = true
	done := make(chan error, 1)
	go func() { done <- s.Run(ctx) }()
	for end := time.Now().Add(5 * time.Second); s.Status(ctx).ListenPort == 0; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("it doesn't listen")
		}
	}
	got := s.Status(ctx)
	s.mu.RLock()
	_, trusts := s.trusted["friend"]
	s.mu.RUnlock()
	if got.ID != want.ID || got.Name != "kept name" || !trusts {
		t.Errorf("%s %q %v, want %s", got.ID, got.Name, trusts, want.ID)
	}
	cancel()
	<-done
}
