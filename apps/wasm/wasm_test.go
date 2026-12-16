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
	if err := st.PutWasmApp(ctx, settings.WasmApp{Name: Orbit, Usage: OrbitUsage, Wasm: helloWASM}); err != nil {
		t.Fatal(err)
	}
	if err := Seed(ctx, st); err != nil {
		t.Fatal(err)
	}
	orb, ok, err := st.WasmApp(ctx, Orbit)
	if err != nil || !ok || !bytes.Equal(orb.Wasm, orbitWASM) {
		t.Fatal("seed left a stale built-in orbit module")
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

func TestOrbitFrames(t *testing.T) {
	// The host compiler draws this scene. The interpreter is what
	// GOOS=godeep runs (TestSeedAndRunHello); 320×180 of it does not
	// finish a frame inside a unit test.
	var frames []Frame
	err := Play(context.Background(), orbitWASM, Config{Name: Orbit}, func(f Frame) error {
		frames = append(frames, f)
		if len(frames) == 2 {
			return Stop()
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(frames) < 2 || frames[0].W != 320 || frames[0].H != 180 || len(frames[0].RGBA) != 320*180*4 {
		t.Fatalf("frames: %d (%dx%d)", len(frames), frames[0].W, frames[0].H)
	}
	if bytesEqual(frames[0].RGBA, frames[1].RGBA) {
		t.Fatal("the second frame matches the first")
	}
	var lit int
	for i := 0; i < len(frames[0].RGBA); i += 4 {
		if frames[0].RGBA[i] > 40 || frames[0].RGBA[i+1] > 40 || frames[0].RGBA[i+2] > 40 {
			lit++
		}
	}
	if lit < 1000 {
		t.Fatalf("only %d lit pixels", lit)
	}
}

func bytesEqual(a, b []byte) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
