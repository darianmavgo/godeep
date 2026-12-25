package v8

import (
	"context"
	"math"
	"sync"
	"time"

	"github.com/tetratelabs/wazero/api"
	"github.com/tetratelabs/wazero/experimental"

	"godeep/pkg/web/v8/value"
	"godeep/pkg/web/v8/wasmbin"
)

// SharedMemory is a shared WebAssembly.Memory, which isolates have in common. Each
// has a module of its own around it.
type SharedMemory struct {
	block  value.Block
	mem    api.Memory
	limits wasmbin.Limits
}

var sharing sync.Mutex // held while a memory gets its SharedMemory

// Shared is a SharedArrayBuffer or a shared WebAssembly.Memory on its way to
// another isolate, which gets the same bytes.
type Shared struct {
	buf      *value.JSArrayBuffer
	mem      *SharedMemory
	isBuffer bool
	growable bool
}

// Share returns what v shares with those it is sent to, or nil if it is neither
// a SharedArrayBuffer nor a shared WebAssembly.Memory.
func (iso *Isolate) Share(v V) *Shared {
	if m := wasmData[*wasmMemory](v); m != nil {
		if m.shared == nil {
			return nil
		}
		return &Shared{mem: m.shared}
	}
	if v.Kind() != value.KindObject {
		return nil
	}
	b := v.Obj().ArrayBufferData()
	if b == nil || !b.Shared {
		return nil
	}
	s := &Shared{buf: b, isBuffer: true, growable: b.Growable}
	if b.Block != nil && iso.wasm != nil {
		s.mem = iso.wasm.blocks[b.Block]
	}
	return s
}

// Receive makes an object of iso for s.
func (iso *Isolate) Receive(ctx Ctx, s *Shared) (V, error) {
	if s.mem == nil {
		o := iso.newObj(iso.sabProto)
		o.Data = s.buf
		return value.FromObject(o), nil
	}
	m, err := iso.wasmStore().newMemory(experimental.WithSharedMemory(ctx, s.mem.mem), s.mem.limits)
	if err != nil {
		return V{}, iso.throw("RangeError", "could not allocate memory")
	}
	if s.isBuffer {
		return value.FromObject(iso.wasmBuffer(m, s.growable)), nil
	}
	return iso.wasmObject("Memory", &m.self, m), nil
}

// memory is the exported memory at at.
func (w *wasmStore) memory(at wasmAt, l wasmbin.Limits) *wasmMemory {
	m := &wasmMemory{wasmAt: at, mem: at.mod.ExportedMemory(at.name), limits: l}
	mem, _ := m.mem.(experimental.SharedMemory)
	if !l.Shared || mem == nil {
		return m
	}
	w.threads = true
	sharing.Lock()
	defer sharing.Unlock()
	if had, _ := mem.Waits().(*SharedMemory); had != nil {
		m.shared = had
	} else {
		s := &SharedMemory{mem: mem, limits: l}
		s.block.Load = func(at, size int) uint64 { return mem.AtomicSwap(uint32(at), uint32(size), 0, 0) }
		s.block.Swap = func(at, size int, old, new uint64) uint64 {
			return mem.AtomicSwap(uint32(at), uint32(size), old, new)
		}
		mem.SetWaits(s)
		m.shared = s
	}
	if w.blocks == nil {
		w.blocks = map[*value.Block]*SharedMemory{}
	}
	w.blocks[&m.shared.block] = m.shared
	return m
}

// waiting is in the context of a call of a module the isolate that made it.
type waiting struct{}

// Wait is memory.atomic.wait32 and wait64. Scripts wait in the same list, with Atomics.wait.
func (s *SharedMemory) Wait(ctx context.Context, at uint32, timeout int64, same func() bool) uint64 {
	iso, _ := ctx.Value(waiting{}).(*Isolate)
	if iso != nil && iso.noBlock {
		iso.wasm.pending = iso.throw("RuntimeError", "Atomics.wait cannot be called in this context")
		panic(errWasmThrow)
	}
	said, err := waitAt(ctx, &s.block, &s.block, int(at), time.Duration(timeout), same)
	switch {
	case err != nil:
		if iso != nil {
			iso.wasm.pending = err
		}
		panic(errWasmThrow)
	case said == "ok":
		return 0
	case said == "not-equal":
		return 1
	}
	return 2
}

// Notify is memory.atomic.notify.
func (s *SharedMemory) Notify(ctx context.Context, at, count uint32) uint32 {
	n := float64(count)
	if count == math.MaxUint32 {
		n = math.Inf(1)
	}
	iso, _ := ctx.Value(waiting{}).(*Isolate)
	s.block.Lock()
	defer s.block.Unlock()
	return uint32(wake(iso, ctx, &s.block, int(at), n))
}
