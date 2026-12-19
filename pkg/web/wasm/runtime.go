// Package wasm runs WebAssembly modules with wazero, the pure-Go stand-in
// for V8's WebAssembly engine. JavaScript is intentionally not executed;
// see ROADMAP milestone 10.
//
// A page module imports the "canvas" host module:
//
//	fill_rect(x, y, w, h, r, g, b, a)  all i32, color channels 0–255
//	clear(r, g, b, a)                   fill the whole bitmap
//
// It exports draw, either draw() or draw(width, height). The bitmap is the
// canvas element's pixel buffer and is later painted by blink/paint.
package wasm

import (
	"context"
	"fmt"
	"image"
	"image/color"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"

	"godeep/pkg/web/raster"
)

// Run instantiates wasm and calls its draw export, painting into dst.
func Run(ctx context.Context, wasmBytes []byte, dst *image.NRGBA) error {
	if dst == nil {
		return fmt.Errorf("wasm: nil canvas")
	}
	r := wazero.NewRuntime(ctx)
	defer r.Close(ctx)

	_, err := r.NewHostModuleBuilder("canvas").
		NewFunctionBuilder().WithFunc(func(x, y, w, h, red, g, b, a int32) {
		skia.FillRect(dst, float64(x), float64(y), float64(w), float64(h), nrgba(red, g, b, a))
	}).Export("fill_rect").
		NewFunctionBuilder().WithFunc(func(red, g, b, a int32) {
		skia.Fill(dst, dst.Bounds(), nrgba(red, g, b, a))
	}).Export("clear").
		Instantiate(ctx)
	if err != nil {
		return fmt.Errorf("wasm: host: %w", err)
	}

	mod, err := r.InstantiateWithConfig(ctx, wasmBytes, wazero.NewModuleConfig().WithName("page"))
	if err != nil {
		return fmt.Errorf("wasm: instantiate: %w", err)
	}
	defer mod.Close(ctx)

	fn := mod.ExportedFunction("draw")
	if fn == nil {
		return fmt.Errorf("wasm: module does not export draw")
	}
	args := drawArgs(fn, dst)
	if _, err := fn.Call(ctx, args...); err != nil {
		return fmt.Errorf("wasm: draw: %w", err)
	}
	return nil
}

func drawArgs(fn api.Function, dst *image.NRGBA) []uint64 {
	n := len(fn.Definition().ParamTypes())
	if n >= 2 {
		return []uint64{uint64(uint32(dst.Bounds().Dx())), uint64(uint32(dst.Bounds().Dy()))}
	}
	return nil
}

func nrgba(r, g, b, a int32) color.NRGBA {
	return color.NRGBA{R: u8(r), G: u8(g), B: u8(b), A: u8(a)}
}

func u8(v int32) uint8 {
	if v < 0 {
		return 0
	}
	if v > 255 {
		return 255
	}
	return uint8(v)
}
