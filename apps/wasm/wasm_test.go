package wasm

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"godeep/fs/memfs"
	"godeep/pkg/settings"
)

func TestSeedAndRunHello(t *testing.T) {
	ctx := context.Background()
	st := settings.Open(memfs.New("GODEEPDATA"))
	if err := Seed(ctx, st); err != nil {
		t.Fatal(err)
	}
	app, ok, err := st.WasmApp(ctx, Example)
	if err != nil || !ok {
		t.Fatalf("seeded row: ok=%v err=%v", ok, err)
	}
	if len(app.Wasm) < 8 || string(app.Wasm[:4]) != "\x00asm" {
		t.Fatalf("module in the database is %d bytes", len(app.Wasm))
	}
	// A second seed must not replace a row that is already there.
	if err := st.PutWasmApp(ctx, settings.WasmApp{Name: Example, Usage: "custom", Wasm: app.Wasm}); err != nil {
		t.Fatal(err)
	}
	if err := Seed(ctx, st); err != nil {
		t.Fatal(err)
	}
	again, _, err := st.WasmApp(ctx, Example)
	if err != nil || again.Usage != "custom" {
		t.Fatalf("seed overwrote the row: %+v %v", again.Usage, err)
	}

	var out bytes.Buffer
	if err := Run(ctx, app.Wasm, Config{Name: Example, Args: []string{"there"}, Stdout: &out, Interpreter: true}); err != nil {
		t.Fatal(err)
	}
	if got := out.String(); got != "hello from wasm there\n" {
		t.Fatalf("interpreter: %q", got)
	}
	out.Reset()
	if err := Run(ctx, app.Wasm, Config{Name: Example, Stdout: &out}); err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSuffix(out.String(), "\n"); got != "hello from wasm" {
		t.Fatalf("default runtime: %q", got)
	}
	out.Reset()
	if err := Run(ctx, app.Wasm, Config{Name: Example, Stdout: &out, Interpreter: true, MemoryBytes: 65536}); err == nil {
		t.Fatal("a 64KiB memory cap ran the Go module")
	}
}
