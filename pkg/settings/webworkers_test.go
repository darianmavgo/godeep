package settings

import (
	"context"
	"testing"

	"godeep/fs/memfs"
)

func TestWebWorkers(t *testing.T) {
	ctx, st := context.Background(), Open(memfs.New("GODEEPDATA"))
	a, b := WebWorkerSite{Top: "", Origin: "https://a.test"}, WebWorkerSite{Top: "https://top.test", Origin: "https://a.test"}
	if w, c, err := st.WebWorkers(ctx, a); err != nil || w != nil || c != nil {
		t.Fatal("without a database:", w, c, err)
	}
	if err := st.SaveWebWorkers(ctx, func(tx *WebWorkerTx) {
		tx.Used(a, 2)
		tx.Used(b, 1)
		tx.PutWorker(a, "/x", "one")
		tx.PutWorker(a, "/x", "two")
		tx.PutWorker(b, "/x", "other")
		for i, of := range []WebWorkerSite{a, b, a} {
			id := int64(10 * (i + 1))
			tx.PutCache(of, id, "c")
			tx.PutEntry(id, WebCacheEntry{ID: id + 1, URL: "https://a.test/f", Meta: "{}", Size: 5}, []byte("hello"))
		}
		tx.HideCache(30)
	}); err != nil {
		t.Fatal(err)
	}
	w, c, err := st.WebWorkers(ctx, a)
	if err != nil || len(w) != 1 || w[0].Data != "two" || len(c) != 1 || len(c[0].Entries) != 1 {
		t.Fatal("a has", w, c, err)
	}
	if body, err := st.WebCacheBody(ctx, 11); string(body) != "hello" || err != nil {
		t.Fatalf("body %q, %v", body, err)
	}
	if err := st.SaveWebWorkers(ctx, func(tx *WebWorkerTx) { tx.DropHidden(a) }); err != nil {
		t.Fatal(err)
	}
	all, last, err := st.WebWorkerSites(ctx)
	if err != nil || last != 21 || len(all) != 2 || all[0].WebWorkerSite != b || all[1].Bytes != 5 {
		t.Fatal("sites:", all, last, err)
	}
	if err := st.SaveWebWorkers(ctx, func(tx *WebWorkerTx) { tx.Forget(a) }); err != nil {
		t.Fatal(err)
	}
	if w, c, _ := st.WebWorkers(ctx, a); w != nil || c != nil {
		t.Error("a still has", w, c)
	}
	if w, c, _ := st.WebWorkers(ctx, b); len(w) != 1 || len(c) != 1 {
		t.Error("the same origin in another site's page has", w, c)
	}
}
