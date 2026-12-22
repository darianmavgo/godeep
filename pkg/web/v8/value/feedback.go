package value

// Tier identifies which execution tier currently owns a JS function.
type Tier uint8

const (
	TierIgnition   Tier = iota // Tier 0: Accumulator bytecode interpreter
	TierSparkplug              // Tier 1: Fast non-optimizing baseline compiler
	TierMaglev                 // Tier 2: Mid-tier SSA optimizing compiler
	TierTurboshaft             // Tier 3: Top-tier CFG-SSA optimizing compiler
)

func (t Tier) String() string {
	switch t {
	case TierIgnition:
		return "Ignition"
	case TierSparkplug:
		return "Sparkplug"
	case TierMaglev:
		return "Maglev"
	case TierTurboshaft:
		return "Turboshaft"
	default:
		return "Unknown"
	}
}

// BinaryOpHint is V8's BinaryOperationFeedback lattice.
type BinaryOpHint uint8

const (
	BinaryNone        BinaryOpHint = 0
	BinarySignedSmall BinaryOpHint = 1 // Both operands and result fit in Smi (int32)
	BinaryNumber      BinaryOpHint = 2 // Numeric (Smi or Float64)
	BinaryString      BinaryOpHint = 3 // String concatenation
	BinaryAny         BinaryOpHint = 4 // Polymorphic / generic
)

// RecordBinary updates the feedback lattice for a binary operation.
func (h *BinaryOpHint) Record(a, b, res Value) {
	var obs BinaryOpHint
	switch {
	case a.Kind == KindSmi && b.Kind == KindSmi && res.Kind == KindSmi:
		obs = BinarySignedSmall
	case a.IsNumeric() && b.IsNumeric() && res.IsNumeric():
		obs = BinaryNumber
	case a.Kind == KindString || b.Kind == KindString:
		obs = BinaryString
	default:
		obs = BinaryAny
	}
	if *h == BinaryNone {
		*h = obs
		return
	}
	if *h == obs {
		return
	}
	if (*h == BinarySignedSmall && obs == BinaryNumber) || (*h == BinaryNumber && obs == BinarySignedSmall) {
		*h = BinaryNumber
		return
	}
	*h = BinaryAny
}

// CompareOpHint is V8's CompareOperationFeedback lattice.
type CompareOpHint uint8

const (
	CompareNone        CompareOpHint = 0
	CompareSignedSmall CompareOpHint = 1
	CompareNumber      CompareOpHint = 2
	CompareString      CompareOpHint = 3
	CompareAny         CompareOpHint = 4
)

// Record updates the feedback lattice for a comparison operation.
func (h *CompareOpHint) Record(a, b Value) {
	var obs CompareOpHint
	switch {
	case a.Kind == KindSmi && b.Kind == KindSmi:
		obs = CompareSignedSmall
	case a.IsNumeric() && b.IsNumeric():
		obs = CompareNumber
	case a.Kind == KindString && b.Kind == KindString:
		obs = CompareString
	default:
		obs = CompareAny
	}
	if *h == CompareNone {
		*h = obs
		return
	}
	if *h == obs {
		return
	}
	if (*h == CompareSignedSmall && obs == CompareNumber) || (*h == CompareNumber && obs == CompareSignedSmall) {
		*h = CompareNumber
		return
	}
	*h = CompareAny
}

// ICState is V8's Inline Cache state lattice.
type ICState uint8

const (
	ICUninitialized ICState = iota
	ICMonomorphic
	ICPolymorphic
	ICMegamorphic
)

// PropertyICEntry caches a ShapeID -> property slot mapping (and optional
// target ShapeID for transitioning stores).
type PropertyICEntry struct {
	ShapeID       uint32
	Slot          int
	TargetShapeID uint32 // non-zero if store transitions ShapeID -> TargetShapeID
}

// PropertyIC is a per-bytecode-site Inline Cache for named property access.
type PropertyIC struct {
	State   ICState
	Entries [4]PropertyICEntry
	Count   int
}

// RecordLoad records an observed (shapeID, slot) at a GetNamedProperty site.
func (ic *PropertyIC) RecordLoad(shapeID uint32, slot int) {
	if ic.State == ICMegamorphic {
		return
	}
	for i := 0; i < ic.Count; i++ {
		if ic.Entries[i].ShapeID == shapeID {
			return
		}
	}
	if ic.Count < len(ic.Entries) {
		ic.Entries[ic.Count] = PropertyICEntry{ShapeID: shapeID, Slot: slot}
		ic.Count++
		if ic.Count == 1 {
			ic.State = ICMonomorphic
		} else {
			ic.State = ICPolymorphic
		}
		return
	}
	ic.State = ICMegamorphic
}

// Lookup returns the cached slot for shapeID, or -1 on IC miss.
func (ic *PropertyIC) Lookup(shapeID uint32) int {
	for i := 0; i < ic.Count; i++ {
		if ic.Entries[i].ShapeID == shapeID {
			return ic.Entries[i].Slot
		}
	}
	return -1
}

// CallIC records call-site feedback for monomorphic inlining in Maglev/Turboshaft.
type CallIC struct {
	State  ICState
	Target *Function
	Calls  int
}

// Record records a call to callee fn.
func (ic *CallIC) Record(fn *Function) {
	ic.Calls++
	if ic.State == ICMegamorphic || fn == nil {
		return
	}
	if ic.State == ICUninitialized {
		ic.State = ICMonomorphic
		ic.Target = fn
		return
	}
	if ic.Target != fn {
		ic.State = ICMegamorphic
		ic.Target = nil
	}
}

// FeedbackVector stores runtime profiling data for one JS Function.
type FeedbackVector struct {
	InvocationCount int
	LoopTicks       int
	DeoptCount      int
	BinaryOps       []BinaryOpHint
	CompareOps      []CompareOpHint
	PropertyICs     []PropertyIC
	CallICs         []CallIC
}

// NewFeedbackVector allocates a FeedbackVector with the requested slot counts.
func NewFeedbackVector(numBinary, numCompare, numProp, numCall int) *FeedbackVector {
	return &FeedbackVector{
		BinaryOps:   make([]BinaryOpHint, numBinary),
		CompareOps:  make([]CompareOpHint, numCompare),
		PropertyICs: make([]PropertyIC, numProp),
		CallICs:     make([]CallIC, numCall),
	}
}

// Env is a lexical closure environment frame.
type Env struct {
	Parent  *Env
	Slots   map[string]Value
	WithObj *Object // non-nil for `with (obj)` environment frames
}

// NewEnv creates a child lexical environment.
func NewEnv(parent *Env) *Env {
	return &Env{Parent: parent, Slots: make(map[string]Value)}
}

// Get resolves name up the lexical scope chain.
func (e *Env) Get(name string) (Value, bool) {
	for cur := e; cur != nil; cur = cur.Parent {
		if v, ok := cur.Slots[name]; ok {
			return v, true
		}
	}
	return Undefined(), false
}

// Set updates an existing binding up the scope chain, or defines it in the
// nearest scope if not found.
func (e *Env) Set(name string, v Value) {
	for cur := e; cur != nil; cur = cur.Parent {
		if _, ok := cur.Slots[name]; ok {
			cur.Slots[name] = v
			return
		}
	}
	e.Slots[name] = v
}

// Define creates or overwrites a binding in the current lexical frame only.
func (e *Env) Define(name string, v Value) {
	e.Slots[name] = v
}

// Has reports whether name exists anywhere in the lexical scope chain.
func (e *Env) Has(name string) bool {
	for cur := e; cur != nil; cur = cur.Parent {
		if _, ok := cur.Slots[name]; ok {
			return true
		}
	}
	return false
}

// HasWith reports whether any frame in the scope chain is a `with (obj)` frame.
func (e *Env) HasWith() bool {
	for cur := e; cur != nil; cur = cur.Parent {
		if cur.WithObj != nil {
			return true
		}
	}
	return false
}

// Function represents a compiled JavaScript closure or built-in constructor
// with multi-tier code slots, prototype, own properties, and class metadata.
type Function struct {
	Name        string
	Params      []string
	Source      string
	Bytecode    any // *ignition.BytecodeArray
	Sparkplug   any // *sparkplug.Code
	Maglev      any // *maglev.Code
	Turboshaft  any // *turboshaft.Code
	Feedback    *FeedbackVector
	ClosureEnv  *Env
	Proto       *Object    // Function's `.prototype` object (for `new` / `instanceof`)
	Props       *Object    // Function's own properties & [[Prototype]] (static methods, etc.)
	Native      NativeFunc // non-nil for native constructors/functions with .prototype
	SuperCtor   Value      // superclass constructor for `class Sub extends Super`
	HomeProto   *Object    // prototype object owning this method (for `super.method`)
	IsArrow     bool
	IsAsync     bool
	IsGenerator bool
	LexicalThis Value
	CurrentTier Tier
	DeoptReason string
}
