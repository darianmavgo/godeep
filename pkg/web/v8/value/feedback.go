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
	case a.Kind() == KindSmi && b.Kind() == KindSmi && res.Kind() == KindSmi:
		obs = BinarySignedSmall
	case a.IsNumeric() && b.IsNumeric() && res.IsNumeric():
		obs = BinaryNumber
	case a.Kind() == KindString || b.Kind() == KindString:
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
	case a.Kind() == KindSmi && b.Kind() == KindSmi:
		obs = CompareSignedSmall
	case a.IsNumeric() && b.IsNumeric():
		obs = CompareNumber
	case a.Kind() == KindString && b.Kind() == KindString:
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

// PropertyICEntry caches a ShapeID -> property slot mapping.
type PropertyICEntry struct {
	ShapeID uint32
	Slot    int32
}

// PropertyIC is a per-bytecode-site Inline Cache for named property access.
type PropertyIC struct {
	State   ICState
	Count   uint8
	Misses  uint8 // how often optimized code met a shape it was not compiled for
	Entries [4]PropertyICEntry

	// Chain caches a property found on the prototype chain, or, for a store,
	// the transition that adds it. See ChainIC. It is nil until there is one.
	Chain *ChainIC
	Cell  *Cell // for a global: the script-level binding
}

// ChainIC says that an object with shape Recv and prototypes Protos with
// shapes Shapes has the property in Slot of the last prototype (a load), or
// nowhere, so that a store moves it to shape Next.
type ChainIC struct {
	Recv   uint32
	Kind   Kind
	N      uint8
	Misses uint8 // how often the cache was refilled
	Slot   int32
	Next   *Shape
	Protos [3]*Object
	Shapes [3]uint32
}

var noChain ChainIC

// Known returns what is known about a property on the prototype chain. It is
// not to be changed.
func (ic *PropertyIC) Known() *ChainIC {
	if ic.Chain == nil {
		return &noChain
	}
	return ic.Chain
}

// Learn sets Chain.
func (ic *PropertyIC) Learn(c ChainIC) {
	if ic.Chain == nil {
		ic.Chain = new(ChainIC)
	}
	*ic.Chain = c
}

// Match reports whether the prototype chain starting at p is as recorded.
func (c *ChainIC) Match(p *Object) bool {
	for i := uint8(0); i < c.N; i++ {
		if p != c.Protos[i] || p.Shape.ID != c.Shapes[i] {
			return false
		}
		p = p.Proto
	}
	return c.Next == nil || p == nil
}

// RecordLoad records an observed (shapeID, slot) at a GetNamedProperty site.
func (ic *PropertyIC) RecordLoad(shapeID uint32, slot int) {
	if ic.State == ICMegamorphic {
		return
	}
	for i := range ic.Entries[:ic.Count] {
		if ic.Entries[i].ShapeID == shapeID {
			return
		}
	}
	if int(ic.Count) < len(ic.Entries) {
		ic.Entries[ic.Count] = PropertyICEntry{ShapeID: shapeID, Slot: int32(slot)}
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

// Miss notes that code compiled for the shapes in ic was thrown away, as it met
// v. That happens twice at most: from then on the site is megamorphic, and gets
// code that can take anything.
func (ic *PropertyIC) Miss(v Value) {
	if ic.Misses++; ic.Misses > 1 || ic.Count > 1 || v.Kind() != KindObject {
		ic.State = ICMegamorphic
	}
}

// Lookup returns the cached slot for shapeID, or -1 on IC miss.
func (ic *PropertyIC) Lookup(shapeID uint32) int {
	for i := range ic.Entries[:ic.Count] {
		if ic.Entries[i].ShapeID == shapeID {
			return int(ic.Entries[i].Slot)
		}
	}
	return -1
}

// SameCode reports whether f and g are closures of one function.
func (f *Function) SameCode(g *Function) bool {
	return f == g || f != nil && g != nil && f.Bytecode != nil && f.Bytecode == g.Bytecode && f.Realm == g.Realm
}

// CallIC records call-site feedback for monomorphic inlining in Maglev/Turboshaft.
// The Target of one that is monomorphic is any closure of the function.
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
	if !fn.SameCode(ic.Target) {
		ic.State = ICMegamorphic
		ic.Target = nil
	}
}

// FeedbackVector stores runtime profiling data for one JS Function.
type FeedbackVector struct {
	InvocationCount int
	LoopTicks       int
	// Of a constructor: how many properties its objects had when it returned,
	// at most 8, and where functions of the shape ProtoShape have their prototype.
	Properties   int32
	ProtoShape   uint32
	ProtoSlot    int
	DeoptCount   int
	DeoptReason  string // of the last one
	NoLoopGuards bool   // a check before a loop failed: do without those
	ShapeMisses  int    // deopts because of an object's shape, which are not in DeoptCount
	BinaryOps    []BinaryOpHint
	CompareOps   []CompareOpHint
	PropertyICs  []PropertyIC
	CallICs      []CallIC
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
