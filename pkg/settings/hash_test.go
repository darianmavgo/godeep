package settings

import (
	"bytes"
	"context"
	"fmt"
	"testing"

	"github.com/ncruces/go-sqlite3"

	"godeep/fs/memfs"
)

func TestKeyHashIsFNV1a(t *testing.T) {
	// FNV-1a 64 reference values.
	for key, want := range map[string]uint64{"": 0xcbf29ce484222325, "a": 0xaf63dc4c8601ec8c, "foobar": 0x85944171f73967e8} {
		if got := uint64(KeyHash(key)); got != want {
			t.Errorf("KeyHash(%q) = %#x, want %#x", key, got, want)
		}
	}
}

func TestHashPutGetTotals(t *testing.T) {
	ctx := context.Background()
	h := Open(memfs.New("GODEEPDATA")).Hash()
	if _, ok, err := h.Get(ctx, "https://a/"); ok || err != nil {
		t.Fatalf("empty store: ok %v err %v", ok, err)
	}
	tot, err := h.Put(ctx, "https://a/", []byte("hello"), map[string]string{"etag": "x"})
	if err != nil {
		t.Fatal(err)
	}
	size1 := int64(len("https://a/") + len(`{"etag":"x"}`) + 5)
	if tot != (HashTotal{1, size1}) {
		t.Errorf("total %+v", tot)
	}
	e, ok, err := h.Get(ctx, "https://a/")
	if !ok || err != nil || string(e.Value) != "hello" || string(e.Meta) != `{"etag":"x"}` {
		t.Fatalf("get: %+v %v %v", e, ok, err)
	}
	// Replacing counts the difference, not a second entry.
	if tot, _ = h.Put(ctx, "https://a/", []byte("hi"), nil); tot != (HashTotal{1, int64(len("https://a/") + 2 + 2)}) {
		t.Errorf("after replace %+v", tot)
	}
	if ok, err := h.SetMeta(ctx, "https://a/", map[string]string{"etag": "longer"}); !ok || err != nil {
		t.Fatalf("SetMeta: %v %v", ok, err)
	}
	if tot, _ = h.Total(ctx); tot.Bytes != int64(len("https://a/")+len(`{"etag":"longer"}`)+2) {
		t.Errorf("after SetMeta %+v", tot)
	}
	if e, _, _ := h.Get(ctx, "https://a/"); string(e.Value) != "hi" {
		t.Errorf("SetMeta changed the value: %q", e.Value)
	}
	big := bytes.Repeat([]byte{7}, 1000)
	h.Put(ctx, "https://b/", big, nil)
	if err := h.Delete(ctx, "https://a/"); err != nil {
		t.Fatal(err)
	}
	if tot, _ = h.Total(ctx); tot != (HashTotal{1, int64(len("https://b/") + 2 + 1000)}) {
		t.Errorf("after delete %+v", tot)
	}
	if err := h.Clear(ctx); err != nil {
		t.Fatal(err)
	}
	if tot, _ = h.Total(ctx); tot != (HashTotal{}) {
		t.Errorf("after clear %+v", tot)
	}
}

func TestHashCollisionIsAMiss(t *testing.T) {
	ctx := context.Background()
	s := Open(memfs.New("GODEEPDATA"))
	h := s.Hash()
	h.Put(ctx, "real", []byte("v"), nil)
	// Another key in the same slot, as a collision would leave it.
	if err := s.tx(ctx, true, func(db *sqlite3.Conn) error {
		st, _, err := db.Prepare(`UPDATE hash SET key = 'other' WHERE hash = ?`)
		if err != nil {
			return err
		}
		defer st.Close()
		st.BindInt64(1, KeyHash("real"))
		return st.Exec()
	}); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := h.Get(ctx, "real"); ok {
		t.Error("a colliding entry was returned")
	}
	if err := h.Delete(ctx, "real"); err != nil {
		t.Fatal(err)
	}
	if tot, _ := h.Total(ctx); tot.Entries != 1 {
		t.Errorf("deleting the other key's slot changed the total: %+v", tot)
	}
	if tot, _ := h.Put(ctx, "real", []byte("new"), nil); tot.Entries != 1 {
		t.Errorf("the newer key takes the slot: %+v", tot)
	}
	if e, ok, _ := h.Get(ctx, "real"); !ok || string(e.Value) != "new" {
		t.Error("slot not taken over")
	}
}

func setUsed(t *testing.T, s *Store, key string, used int64) {
	t.Helper()
	if err := s.tx(context.Background(), true, func(db *sqlite3.Conn) error {
		return execInts(db, `UPDATE hash SET used = ? WHERE hash = ?`, used, KeyHash(key))
	}); err != nil {
		t.Fatal(err)
	}
}

func TestHashEvictsLeastRecentlyUsedToLowWatermark(t *testing.T) {
	ctx := context.Background()
	s := Open(memfs.New("GODEEPDATA"))
	h := s.Hash()
	val := bytes.Repeat([]byte{1}, 98) // 100 bytes an entry with "kN" and "{}"... roughly
	var size int64
	for i := range 10 {
		k := fmt.Sprintf("k%d", i)
		tot, err := h.Put(ctx, k, val, nil)
		if err != nil {
			t.Fatal(err)
		}
		size = tot.Bytes / int64(i+1)
		setUsed(t, s, k, int64(1000+i)) // k0 is the oldest
	}
	// k0 was used just now: k1 is the oldest.
	setUsed(t, s, "k0", 5000)
	high, low := 8*size+size/2, 6*size // over high: down to low
	n, err := h.Evict(ctx, high, low)
	if err != nil || n != 4 {
		t.Fatalf("evicted %d (%v), want 4", n, err)
	}
	for i, want := range []bool{true, false, false, false, false, true, true, true, true, true} {
		if _, ok, _ := h.Get(ctx, fmt.Sprintf("k%d", i)); ok != want {
			t.Errorf("k%d kept %v, want %v", i, ok, want)
		}
	}
	if tot, _ := h.Total(ctx); tot.Entries != 6 || tot.Bytes != 6*size {
		t.Errorf("total %+v", tot)
	}
	// Under high: nothing goes.
	if n, _ := h.Evict(ctx, high, low); n != 0 {
		t.Errorf("evicted %d under the high watermark", n)
	}
}

// Writes in the same millisecond leave in the order they came, whatever
// their keys hash to.
func TestHashBurstEvictsInWriteOrder(t *testing.T) {
	ctx := context.Background()
	s := Open(memfs.New("GODEEPDATA"))
	h := s.Hash()
	val := bytes.Repeat([]byte{1}, 100)
	var tot HashTotal
	for i := range 40 {
		var err error
		if tot, err = h.Put(ctx, fmt.Sprintf("http://127.0.0.1:%d/blob/%02d", 40000+i%7, i), val, nil); err != nil {
			t.Fatal(err)
		}
	}
	size := tot.Bytes / 40
	if _, err := h.Evict(ctx, 30*size, 20*size); err != nil {
		t.Fatal(err)
	}
	for i := range 40 {
		_, ok, _ := h.Get(ctx, fmt.Sprintf("http://127.0.0.1:%d/blob/%02d", 40000+i%7, i))
		if want := i >= 20; ok != want {
			t.Errorf("blob %d kept %v, want %v", i, ok, want)
		}
	}
}

func TestHashEvictMendsTotal(t *testing.T) {
	ctx := context.Background()
	s := Open(memfs.New("GODEEPDATA"))
	h := s.Hash()
	h.Put(ctx, "a", []byte("12345"), nil)
	s.tx(ctx, true, func(db *sqlite3.Conn) error {
		return execInts(db, `UPDATE hash_total SET entries = 99, bytes = 99999`)
	})
	if _, err := h.Evict(ctx, 1<<30, 1<<29); err != nil {
		t.Fatal(err)
	}
	if tot, _ := h.Total(ctx); tot != (HashTotal{1, int64(1 + 2 + 5)}) {
		t.Errorf("total %+v", tot)
	}
}

func TestHashOnOldDatabase(t *testing.T) {
	ctx := context.Background()
	s := Open(memfs.New("GODEEPDATA"))
	s.schema = 3 // a godeep from before the hash table made this file
	if err := s.Put(ctx, "x", "y", 1); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := s.Hash().Get(ctx, "k"); ok || err != nil {
		t.Errorf("old file: ok %v err %v", ok, err)
	}
}

func TestMaxCacheFile(t *testing.T) {
	if got := Open(memfs.New("GODEEPDATA")).MaxCacheFile(4 << 30); got != 4<<30 {
		t.Errorf("memfs: %d", got)
	}
}
