package value

// JSSet is the state of a Set.
type JSSet JSMap

// SetData returns the elements of a Set, or nil if o is not one.
func (o *Object) SetData() *JSMap {
	s, _ := o.Data.(*JSSet)
	return (*JSMap)(s)
}

// MapData returns the state of a Map, or nil if o is not one.
func (o *Object) MapData() *JSMap { p, _ := o.Data.(*JSMap); return p }

// WeakMapData returns the state of a WeakMap, or nil if o is not one.
func (o *Object) WeakMapData() *JSWeakMap { p, _ := o.Data.(*JSWeakMap); return p }

// WeakSetData returns the state of a WeakSet, or nil if o is not one.
func (o *Object) WeakSetData() *JSWeakSet { p, _ := o.Data.(*JSWeakSet); return p }

// ProxyData returns the state of a Proxy, or nil if o is not one.
func (o *Object) ProxyData() *JSProxy { p, _ := o.Data.(*JSProxy); return p }

// RegExpData returns the state of a RegExp, or nil if o is not one.
func (o *Object) RegExpData() *JSRegExp { p, _ := o.Data.(*JSRegExp); return p }

// PromiseData returns the state of a Promise, or nil if o is not one.
func (o *Object) PromiseData() *JSPromise { p, _ := o.Data.(*JSPromise); return p }

// ArrayBufferData returns the state of a ArrayBuffer, or nil if o is not one.
func (o *Object) ArrayBufferData() *JSArrayBuffer { p, _ := o.Data.(*JSArrayBuffer); return p }

// TypedArrayData returns the state of a typed array, or nil if o is not one.
func (o *Object) TypedArrayData() *JSTypedArray { p, _ := o.Data.(*JSTypedArray); return p }

// DataViewData returns the state of a DataView, or nil if o is not one.
func (o *Object) DataViewData() *JSDataView { p, _ := o.Data.(*JSDataView); return p }

// DateData returns the state of a Date, or nil if o is not one.
func (o *Object) DateData() *JSDate { p, _ := o.Data.(*JSDate); return p }

// Boxed returns the state of a Number, String, Boolean, Symbol or BigInt object, or nil if o is not one.
func (o *Object) Boxed() *Value { p, _ := o.Data.(*Value); return p }
