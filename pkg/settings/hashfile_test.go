package settings_test

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"godeep/fs/hostdir"
	"godeep/pkg/settings"
)

func hashStore(t *testing.T) *settings.Store {
	v, err := hostdir.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { v.Close() })
	return settings.Open(v)
}

func hashFile(t *testing.T, s *settings.Store, high int64) *settings.HashFile {
	f := s.Hash().File(func(context.Context) int64 { return high })
	f.OnError = func(err error) { t.Error(err) }
	go f.Read(t.Context())
	go f.Write(t.Context())
	return f
}

func TestHashFile(t *testing.T) {
	s := hashStore(t)
	ctx := t.Context()
	f := hashFile(t, s, 1<<20)
	if _, ok := f.Get(ctx, "a"); ok {
		t.Fatal("something is there before the database is")
	}
	f.Put("a", []byte("one"), json.RawMessage(`{"n":1}`))
	if e, ok := f.Get(ctx, "a"); !ok || string(e.Value) != "one" || string(e.Meta) != `{"n":1}` {
		t.Fatalf("before it is written: %q %s %v", e.Value, e.Meta, ok)
	}
	f.SetMeta("a", json.RawMessage(`{"n":2}`))
	f.Put("empty", nil, json.RawMessage(`{}`))
	f.Put("big", make([]byte, 1<<18), json.RawMessage(`{}`)) // over an eighth
	f.Close()
	<-f.Done()

	f = hashFile(t, s, 1<<20)
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			if e, ok := f.Get(ctx, "a"); !ok || string(e.Value) != "one" || string(e.Meta) != `{"n":2}` {
				t.Errorf("in the next run: %q %s %v", e.Value, e.Meta, ok)
			}
		})
	}
	wg.Wait()
	if e, ok := f.Get(ctx, "empty"); !ok || len(e.Value) != 0 {
		t.Errorf("empty: %q %v", e.Value, ok)
	}
	for _, k := range []string{"big", "none"} {
		if _, ok := f.Get(ctx, k); ok {
			t.Errorf("%s is there", k)
		}
	}
	// It holds its connection now, and that is in nobody's way.
	at := time.Now()
	if _, err := s.Hash().Put(ctx, "other", []byte("x"), nil); err != nil || time.Since(at) > 5*time.Second {
		t.Errorf("another writer: %v after %v", err, time.Since(at))
	}
	f.Close()
	<-f.Done()
	if _, ok := f.Get(ctx, "a"); ok {
		t.Error("a closed file answers")
	}
	if tot, err := s.Hash().Total(ctx); err != nil || tot.Entries != 3 {
		t.Errorf("%+v %v", tot, err)
	}
}

func TestHashFileEvicts(t *testing.T) {
	s := hashStore(t)
	f := hashFile(t, s, 10_000)
	for i := range 30 {
		f.Put(fmt.Sprint("k", i), make([]byte, 1000), json.RawMessage(`{}`))
	}
	f.Close()
	<-f.Done()
	if tot, err := s.Hash().Total(context.Background()); err != nil || tot.Bytes > 10_000 || tot.Entries < 8 {
		t.Errorf("%+v %v", tot, err)
	}
	f = hashFile(t, s, 10_000)
	defer func() { f.Close(); <-f.Done() }()
	if _, ok := f.Get(t.Context(), "k29"); !ok {
		t.Error("the newest is gone")
	}
	if _, ok := f.Get(t.Context(), "k0"); ok {
		t.Error("the oldest is there")
	}
}

// The end of its process ends both at once, whatever is left to write.
func TestHashFileEnds(t *testing.T) {
	s := hashStore(t)
	synctest.Test(t, func(t *testing.T) {
		f := s.Hash().File(func(context.Context) int64 { return 1 << 20 })
		ctx, cancel := context.WithCancel(t.Context())
		go f.Read(ctx)
		go f.Write(ctx)
		f.Put("a", []byte("x"), json.RawMessage(`{}`))
		cancel()
		<-f.Done()
		if _, ok := f.Get(ctx, "b"); ok {
			t.Error("it still answers")
		}
	})
}
