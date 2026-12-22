package settings

import (
	"bytes"
	"context"
	"testing"

	"godeep/fs/memfs"
)

func TestWasmAppRoundTrip(t *testing.T) {
	ctx := context.Background()
	s := Open(memfs.New("GODEEPDATA"))
	mod := append([]byte("\x00asm"), 1, 0, 0, 0)

	if _, ok, err := s.WasmApp(ctx, "hello"); err != nil || ok {
		t.Fatalf("empty: ok=%v err=%v", ok, err)
	}
	if err := s.PutWasmApp(ctx, WasmApp{Name: "hello", Usage: "hello [TEXT]", Wasm: mod}); err != nil {
		t.Fatal(err)
	}
	got, ok, err := s.WasmApp(ctx, "hello")
	if err != nil || !ok {
		t.Fatalf("get: ok=%v err=%v", ok, err)
	}
	if got.Name != "hello" || got.Usage != "hello [TEXT]" || !bytes.Equal(got.Wasm, mod) || got.Size != int64(len(mod)) || got.Updated.IsZero() {
		t.Fatalf("got %+v", got)
	}
	list, err := s.WasmApps(ctx)
	if err != nil || len(list) != 1 || list[0].Name != "hello" || list[0].Size != int64(len(mod)) || len(list[0].Wasm) != 0 {
		t.Fatalf("list: %+v %v", list, err)
	}
	res, err := s.Query(ctx, "SELECT name, size, usage FROM wasm_apps", false)
	if err != nil || len(res.Rows) != 1 || res.Rows[0][0] != "hello" || res.Rows[0][2] != "hello [TEXT]" {
		t.Fatalf("view: %+v %v", res, err)
	}
	if err := s.PutWasmApp(ctx, WasmApp{Name: "../x", Wasm: mod}); err == nil {
		t.Fatal("a path was stored as a wasm app name")
	}
	if err := s.PutWasmApp(ctx, WasmApp{Name: "nope", Wasm: []byte("nope")}); err == nil {
		t.Fatal("a non-module was stored")
	}
	if err := s.DeleteWasmApp(ctx, "hello"); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := s.WasmApp(ctx, "hello"); err != nil || ok {
		t.Fatalf("after delete: ok=%v err=%v", ok, err)
	}
}
