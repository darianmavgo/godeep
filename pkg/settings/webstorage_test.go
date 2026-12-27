package settings

import (
	"fmt"
	"maps"
	"math/rand/v2"
	"testing"
	"time"

	"godeep/fs/hostdir"
	"godeep/fs/memfs"
	"godeep/kernel/vfs"
)

// Two programs with the same database see each other's changes at once, whatever they
// remember of it, and other changes to it don't matter.
func TestWebStorageShared(t *testing.T) {
	dir, err := hostdir.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	for name, vol := range map[string]vfs.Volume{"memfs": memfs.New("GODEEPDATA"), "directory": dir} {
		t.Run(name, func(t *testing.T) {
			ctx, both := t.Context(), []*Store{Open(vol), Open(vol)}
			if v, ok, err := both[0].WebStorageGet(ctx, "https://a.test", "k"); ok || v != "" {
				t.Fatal("without a database:", v, ok, err)
			}
			want := map[string]map[string]string{"https://a.test": {}, "https://b.test": {}}
			rnd := rand.New(rand.NewPCG(1, 2))
			for i := range 150 {
				s, origin, key := both[rnd.IntN(2)], []string{"https://a.test", "https://b.test"}[rnd.IntN(2)], fmt.Sprint("k", rnd.IntN(4))
				var err error
				switch rnd.IntN(8) {
				case 0:
					delete(want[origin], key)
					err = s.WebStorageDelete(ctx, origin, key)
				case 1:
					clear(want[origin])
					err = s.WebStorageClear(ctx, origin)
				case 2:
					err = s.WebBookmarkPut(ctx, "https://c.test/"+key, key)
				default:
					want[origin][key] = fmt.Sprint(rnd.IntN(3))
					err = s.WebStorageSet(ctx, origin, key, want[origin][key])
				}
				if err != nil {
					t.Fatal(i, err)
				}
				for j, s := range both {
					for origin, want := range want {
						got, err := s.WebStorageList(ctx, origin)
						if err != nil || !maps.Equal(got, want) {
							t.Fatalf("step %d, store %d, %s: %v, want %v (%v)", i, j, origin, got, want, err)
						}
						if v, ok, _ := s.WebStorageGet(ctx, origin, key); ok != (want[key] != "") || v != want[key] {
							t.Fatalf("step %d, store %d, %s of %s: %q, want %q", i, j, key, origin, v, want[key])
						}
					}
				}
			}
			each := func(s *Store, n int) time.Duration {
				start := time.Now()
				for range n {
					_, _, _ = s.WebStorageGet(ctx, "https://a.test", "k1")
				}
				return time.Since(start) / time.Duration(n)
			}
			anew := *both[0]
			anew.areas = nil
			t.Log("reading a key takes", each(both[0], 1000), "and from the database", each(&anew, 20))
		})
	}
}
