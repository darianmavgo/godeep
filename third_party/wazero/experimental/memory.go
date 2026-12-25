package experimental

import (
	"context"

	"github.com/tetratelabs/wazero/api"
	"github.com/tetratelabs/wazero/internal/expctxkeys"
)

// MemoryAllocator is a memory allocation hook,
// invoked to create a LinearMemory.
type MemoryAllocator interface {
	// Allocate should create a new LinearMemory with the given specification:
	// cap is the suggested initial capacity for the backing []byte,
	// and max the maximum length that will ever be requested.
	//
	// Notes:
	//   - To back a shared memory, the address of the backing []byte cannot
	//     change. This is checked at runtime. Implementations should document
	//     if the returned LinearMemory meets this requirement.
	Allocate(cap, max uint64) LinearMemory
}

// MemoryAllocatorFunc is a convenience for defining inlining a MemoryAllocator.
type MemoryAllocatorFunc func(cap, max uint64) LinearMemory

// Allocate implements MemoryAllocator.Allocate.
func (f MemoryAllocatorFunc) Allocate(cap, max uint64) LinearMemory {
	return f(cap, max)
}

// WithSharedMemory has a module that is started with the context, and defines a
// shared memory, use mem instead. mem may belong to a module of another runtime:
// the two then have one memory, as threads do.
func WithSharedMemory(ctx context.Context, mem api.Memory) context.Context {
	return context.WithValue(ctx, expctxkeys.SharedMemoryKey{}, mem)
}

// Waits are the threads that wait at addresses of a shared memory, for an
// embedder that has other threads than those of WebAssembly wait there too. ctx is
// that of the call.
type Waits interface {
	// Wait waits at offset if same reports that the value there is still the
	// expected one, for timeout nanoseconds or, if that is negative, for good. It
	// returns 0 when it was woken, 1 for another value and 2 when the time is up.
	Wait(ctx context.Context, offset uint32, timeout int64, same func() bool) uint64
	// Notify wakes up to count of them.
	Notify(ctx context.Context, offset, count uint32) uint32
}

// SharedMemory is what a shared api.Memory has besides.
type SharedMemory interface {
	api.Memory
	// SetWaits is to be called before any module uses the memory.
	SetWaits(Waits)
	// Waits returns what SetWaits was given.
	Waits() Waits
	// AtomicSwap replaces the size (1, 2, 4 or 8) bytes at offset, which is
	// aligned, with new if they are old, and returns what they were. It is atomic
	// to the modules that use the memory.
	AtomicSwap(offset, size uint32, old, new uint64) uint64
}

// LinearMemory is an expandable []byte that backs a Wasm linear memory.
type LinearMemory interface {
	// Reallocates the linear memory to size bytes in length.
	//
	// Notes:
	//   - To back a shared memory, Reallocate can't change the address of the
	//     backing []byte (only its length/capacity may change).
	//   - Reallocate may return nil if fails to grow the LinearMemory. This
	//     condition may or may not be handled gracefully by the Wasm module.
	Reallocate(size uint64) []byte
	// Free the backing memory buffer.
	Free()
}

// WithMemoryAllocator registers the given MemoryAllocator into the given
// context.Context. The context must be passed when initializing a module.
func WithMemoryAllocator(ctx context.Context, allocator MemoryAllocator) context.Context {
	if allocator != nil {
		return context.WithValue(ctx, expctxkeys.MemoryAllocatorKey{}, allocator)
	}
	return ctx
}
