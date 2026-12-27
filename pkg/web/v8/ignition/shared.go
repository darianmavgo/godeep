package ignition

import (
	"slices"
	"sync"

	"godeep/pkg/web/v8/value"
)

// Shared is a script whose code many isolates run, also at once. It is parsed
// once, and each of its functions is compiled when one of them calls it first.
//
// What compiling makes is only read afterwards. What running changes (type
// feedback, optimized code, template objects, the realm) is in the copy that
// Copy makes for each isolate.
type Shared struct {
	mu sync.Mutex // for the syntax trees, and what is compiled from them
	ba *BytecodeArray
}

// Share takes ba, which CompileScript has made and nothing has run.
func Share(ba *BytecodeArray) *Shared { return &Shared{ba: ba} }

// Copy is the script for one more isolate.
func (s *Shared) Copy() *BytecodeArray {
	s.mu.Lock()
	defer s.mu.Unlock()
	src := *s.ba.src
	return s.copy(s.ba, &src)
}

// SharedModule is a module whose code many isolates run, as Shared.
type SharedModule struct {
	s    Shared // of Body; Init is made of the same syntax trees
	code *ModuleCode
}

// ShareModule takes code, which CompileModule has made and nothing has run.
func ShareModule(code *ModuleCode) *SharedModule {
	return &SharedModule{s: Shared{ba: code.Body}, code: code}
}

// Copy is the module for one more isolate.
func (m *SharedModule) Copy() *ModuleCode {
	m.s.mu.Lock()
	defer m.s.mu.Unlock()
	src := *m.code.Body.src
	c := *m.code
	c.Init, c.Body = m.s.copy(c.Init, &src), m.s.copy(c.Body, &src)
	return &c
}

// copy is t for the isolate that src belongs to. s is locked.
func (s *Shared) copy(t *BytecodeArray, src *Source) *BytecodeArray {
	ba := *t
	ba.src, ba.start, ba.fn = src, int32(t.Start()), nil
	if t.fn != nil {
		ba.shared, ba.first = s, t
	} else {
		ba.Compiled = s.compiled(t, src)
	}
	return &ba
}

func (s *Shared) compiled(t *BytecodeArray, src *Source) *Compiled {
	c := *t.Compiled
	c.SubFuncs = slices.Clone(c.SubFuncs)
	for i, f := range c.SubFuncs {
		c.SubFuncs[i] = s.copy(f, src)
	}
	c.Templates = slices.Clone(c.Templates)
	for i, x := range c.Templates {
		c.Templates[i] = &Template{Cooked: x.Cooked, Raw: x.Raw}
	}
	c.Blocks = slices.Clone(c.Blocks)
	return &c
}

// prepare compiles the function that ba is a copy of, if nobody has yet.
func (s *Shared) prepare(ba *BytecodeArray) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ba.first.Prepare()
	ba.Compiled = s.compiled(ba.first, ba.src)
	ba.shared, ba.first = nil, nil
}

func (s *Shared) forget(ba *BytecodeArray) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ba.first.Forget()
}

// Internal reports whether the function is of a script of the host.
func (b *BytecodeArray) Internal() bool { return b.src != nil && b.src.Internal }

// InternalFn reports whether f is a function of a script of the host.
func InternalFn(f *value.Function) bool {
	b, ok := f.Bytecode.(*BytecodeArray)
	return ok && b.Internal()
}
