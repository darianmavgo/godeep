package settings

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"

	"godeep/fs/memfs"
)

func TestCachePutGetDelete(t *testing.T) {
	ctx := context.Background()
	s := Open(memfs.New("GODEEPDATA"))
	c := s.Cache("http")
	if _, ok, err := c.Get(ctx, "https://a/"); ok || err != nil {
		t.Fatalf("empty cache: %v, %v", ok, err)
	}
	body := []byte("<html>\x00binary\xff</html>")
	if err := c.Put(ctx, "https://a/", body, map[string]string{"etag": `"x1"`}); err != nil {
		t.Fatal(err)
	}
	e, ok, err := c.Get(ctx, "https://a/")
	if err != nil || !ok || !bytes.Equal(e.Value, body) {
		t.Fatalf("get: %q %v %v", e.Value, ok, err)
	}
	var m map[string]string
	if err := json.Unmarshal(e.Meta, &m); err != nil || m["etag"] != `"x1"` {
		t.Fatalf("meta %s: %v", e.Meta, err)
	}
	if e.Updated.IsZero() {
		t.Error("no Updated time")
	}
	if _, ok, _ := s.Cache("other").Get(ctx, "https://a/"); ok {
		t.Error("namespaces are separate")
	}
	if err := c.Put(ctx, "empty", nil, nil); err != nil {
		t.Fatal(err)
	}
	if e, ok, _ := c.Get(ctx, "empty"); !ok || len(e.Value) != 0 || string(e.Meta) != "{}" {
		t.Errorf("empty entry: %q %s %v", e.Value, e.Meta, ok)
	}
	if err := c.Delete(ctx, "https://a/"); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := c.Get(ctx, "https://a/"); ok {
		t.Error("deleted entry still there")
	}
	u, err := s.CacheUsage(ctx)
	if err != nil || len(u) != 1 || u[0].NS != "http" || u[0].Entries != 1 || u[0].Bytes != 0 {
		t.Errorf("usage %+v, %v", u, err)
	}
	if err := c.Clear(ctx); err != nil {
		t.Fatal(err)
	}
	if u, _ := s.CacheUsage(ctx); len(u) != 0 {
		t.Errorf("after Clear: %+v", u)
	}
}

func TestCachePruneLRU(t *testing.T) {
	ctx := context.Background()
	s := Open(memfs.New("GODEEPDATA"))
	c := s.Cache("http")
	other := s.Cache("img")
	if err := other.Put(ctx, "keep", make([]byte, 100), nil); err != nil {
		t.Fatal(err)
	}
	for i := range 5 { // k0 oldest … k4 newest, 10 bytes each
		if err := c.Put(ctx, fmt.Sprintf("k%d", i), make([]byte, 10), nil); err != nil {
			t.Fatal(err)
		}
	}
	if _, ok, _ := c.Get(ctx, "k0"); !ok { // k0 is now the most recently used
		t.Fatal("k0 missing")
	}
	n, err := c.Prune(ctx, 25) // room for two
	if err != nil || n != 3 {
		t.Fatalf("pruned %d, %v; want 3", n, err)
	}
	for k, want := range map[string]bool{"k0": true, "k4": true, "k1": false, "k2": false, "k3": false} {
		if _, ok, _ := c.Get(ctx, k); ok != want {
			t.Errorf("%s present = %v, want %v", k, ok, want)
		}
	}
	if _, ok, _ := other.Get(ctx, "keep"); !ok {
		t.Error("Prune reached another namespace")
	}
	if n, err := c.Prune(ctx, 0); err != nil || n != 2 {
		t.Errorf("prune to 0: %d, %v", n, err)
	}
}

func TestCacheConcurrent(t *testing.T) {
	ctx := context.Background()
	s := Open(memfs.New("GODEEPDATA"))
	c := s.Cache("http")
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			k := fmt.Sprintf("k%d", i)
			if err := c.Put(ctx, k, []byte(k), nil); err != nil {
				t.Error(err)
			}
			if e, ok, err := c.Get(ctx, k); err != nil || !ok || string(e.Value) != k {
				t.Errorf("%s: %q %v %v", k, e.Value, ok, err)
			}
		})
	}
	wg.Wait()
	if u, err := s.CacheUsage(ctx); err != nil || len(u) != 1 || u[0].Entries != 8 {
		t.Errorf("usage %+v %v", u, err)
	}
}

func TestDevViews(t *testing.T) {
	ctx := context.Background()
	s := Open(memfs.New("GODEEPDATA"))
	if err := s.Put(ctx, DevBuild, "PD_CPUS", "4"); err != nil {
		t.Fatal(err)
	}
	if err := s.Put(ctx, DevSSH, "id_ed25519", "-----BEGIN SECRET-----"); err != nil {
		t.Fatal(err)
	}
	r, err := s.Query(ctx, `SELECT name, value FROM dev_build`, false)
	if err != nil || len(r.Rows) != 1 || r.Rows[0][0] != "PD_CPUS" || r.Rows[0][1] != "4" {
		t.Errorf("dev_build: %+v %v", r, err)
	}
	r, err = s.Query(ctx, `SELECT * FROM dev_ssh`, false)
	if err != nil || len(r.Rows) != 1 || strings.Join(r.Columns, ",") != "name,updated,target" {
		t.Errorf("dev_ssh shows only names (and when, and for which target), never keys: %+v %v", r, err)
	}
}

func TestCacheKeys(t *testing.T) {
	ctx := context.Background()
	s := Open(memfs.New("GODEEPDATA"))
	c := s.Cache("firmware")
	if k, err := c.Keys(ctx); err != nil || len(k) != 0 {
		t.Fatalf("empty: %v %v", k, err)
	}
	for _, k := range []string{"b/2.bin", "a/1.bin"} {
		if err := c.Put(ctx, k, []byte(k), nil); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Cache("http").Put(ctx, "https://x/", nil, nil); err != nil {
		t.Fatal(err)
	}
	if k, err := c.Keys(ctx); err != nil || strings.Join(k, ",") != "a/1.bin,b/2.bin" {
		t.Fatalf("keys %v %v", k, err)
	}
}
