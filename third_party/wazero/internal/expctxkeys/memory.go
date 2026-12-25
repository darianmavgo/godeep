package expctxkeys

// MemoryAllocatorKey is a context.Context key for the experimental memory allocator.
type MemoryAllocatorKey struct{}

// SharedMemoryKey is a context.Context key for the memory that a module takes in
// place of one of its own.
type SharedMemoryKey struct{}
