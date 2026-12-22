package v8

import (
	"context"
	"encoding/binary"
	"math"
	"math/big"
	"strings"

	"godeep/pkg/web/v8/ignition"
	"godeep/pkg/web/v8/value"
)

func (iso *Isolate) installTypedArrays() {
	// --- ArrayBuffer ---
	abp := iso.abProto
	abp.Set("slice", value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		if this.Kind != value.KindObject || this.Obj == nil || this.Obj.ArrayBufferData == nil {
			return value.Undefined(), &ignition.JSException{Val: iso.MakeError("TypeError", "ArrayBuffer.prototype.slice called on incompatible receiver")}
		}
		data := this.Obj.ArrayBufferData.Data
		n := len(data)
		start := 0
		end := n
		if len(args) > 0 && args[0].Kind != value.KindUndefined {
			start = clampIdx(int(args[0].ToInt32()), n)
		}
		if len(args) > 1 && args[1].Kind != value.KindUndefined {
			end = clampIdx(int(args[1].ToInt32()), n)
		}
		if end < start {
			end = start
		}
		cp := make([]byte, end-start)
		copy(cp, data[start:end])
		out := value.NewObject(iso.shapes, abp)
		out.ArrayBufferData = &value.JSArrayBuffer{Data: cp}
		return value.FromObject(out), nil
	}))

	abCtor := iso.newNativeCtor("ArrayBuffer", abp, func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		n := 0
		if len(args) > 0 {
			n = int(args[0].ToInt32())
			if n < 0 {
				return value.Undefined(), &ignition.JSException{Val: iso.MakeError("RangeError", "Invalid array buffer length")}
			}
		}
		obj := value.NewObject(iso.shapes, abp)
		if this.Kind == value.KindObject && this.Obj != nil {
			obj = this.Obj
		}
		obj.ArrayBufferData = &value.JSArrayBuffer{Data: make([]byte, n)}
		return value.FromObject(obj), nil
	})
	abCtor.Props.Set("isView", value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		if len(args) > 0 && args[0].Kind == value.KindObject && args[0].Obj != nil {
			return value.FromBool(args[0].Obj.TypedArrayData != nil || args[0].Obj.DataViewData != nil), nil
		}
		return value.FromBool(false), nil
	}))
	iso.global.Set("ArrayBuffer", value.FromFunc(abCtor))

	// --- DataView ---
	dvp := iso.dvProto
	dvSlice := func(this value.Value, args []value.Value, width int) ([]byte, bool, error) {
		if this.Kind != value.KindObject || this.Obj == nil || this.Obj.DataViewData == nil {
			return nil, false, &ignition.JSException{Val: iso.MakeError("TypeError", "DataView method called on incompatible receiver")}
		}
		dv := this.Obj.DataViewData
		off := 0
		if len(args) > 0 {
			off = int(args[0].ToInt32())
		}
		if off < 0 || off+width > dv.ByteLength || dv.ByteOffset+off+width > len(dv.Buffer.Data) {
			return nil, false, &ignition.JSException{Val: iso.MakeError("RangeError", "Offset is outside the bounds of the DataView")}
		}
		le := false
		if len(args) > 1 {
			le = args[1].Truthy()
		}
		return dv.Buffer.Data[dv.ByteOffset+off : dv.ByteOffset+off+width], le, nil
	}
	dvSetSlice := func(this value.Value, args []value.Value, width int) ([]byte, value.Value, bool, error) {
		if this.Kind != value.KindObject || this.Obj == nil || this.Obj.DataViewData == nil {
			return nil, value.Undefined(), false, &ignition.JSException{Val: iso.MakeError("TypeError", "DataView method called on incompatible receiver")}
		}
		dv := this.Obj.DataViewData
		off := 0
		if len(args) > 0 {
			off = int(args[0].ToInt32())
		}
		var val value.Value
		if len(args) > 1 {
			val = args[1]
		}
		le := false
		if len(args) > 2 {
			le = args[2].Truthy()
		}
		if off < 0 || off+width > dv.ByteLength || dv.ByteOffset+off+width > len(dv.Buffer.Data) {
			return nil, value.Undefined(), false, &ignition.JSException{Val: iso.MakeError("RangeError", "Offset is outside the bounds of the DataView")}
		}
		return dv.Buffer.Data[dv.ByteOffset+off : dv.ByteOffset+off+width], val, le, nil
	}

	dvp.Set("getInt8", value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		b, _, err := dvSlice(this, args, 1)
		if err != nil {
			return value.Undefined(), err
		}
		return value.Smi(int32(int8(b[0]))), nil
	}))
	dvp.Set("getUint8", value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		b, _, err := dvSlice(this, args, 1)
		if err != nil {
			return value.Undefined(), err
		}
		return value.Smi(int32(b[0])), nil
	}))
	dvp.Set("getInt16", value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		b, le, err := dvSlice(this, args, 2)
		if err != nil {
			return value.Undefined(), err
		}
		if le {
			return value.Smi(int32(int16(binary.LittleEndian.Uint16(b)))), nil
		}
		return value.Smi(int32(int16(binary.BigEndian.Uint16(b)))), nil
	}))
	dvp.Set("getUint16", value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		b, le, err := dvSlice(this, args, 2)
		if err != nil {
			return value.Undefined(), err
		}
		if le {
			return value.Smi(int32(binary.LittleEndian.Uint16(b))), nil
		}
		return value.Smi(int32(binary.BigEndian.Uint16(b))), nil
	}))
	dvp.Set("getInt32", value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		b, le, err := dvSlice(this, args, 4)
		if err != nil {
			return value.Undefined(), err
		}
		if le {
			return value.Smi(int32(binary.LittleEndian.Uint32(b))), nil
		}
		return value.Smi(int32(binary.BigEndian.Uint32(b))), nil
	}))
	dvp.Set("getUint32", value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		b, le, err := dvSlice(this, args, 4)
		if err != nil {
			return value.Undefined(), err
		}
		if le {
			return value.FromInt64(int64(binary.LittleEndian.Uint32(b))), nil
		}
		return value.FromInt64(int64(binary.BigEndian.Uint32(b))), nil
	}))
	dvp.Set("getFloat32", value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		b, le, err := dvSlice(this, args, 4)
		if err != nil {
			return value.Undefined(), err
		}
		if le {
			return value.FromNumber(float64(math.Float32frombits(binary.LittleEndian.Uint32(b)))), nil
		}
		return value.FromNumber(float64(math.Float32frombits(binary.BigEndian.Uint32(b)))), nil
	}))
	dvp.Set("getFloat64", value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		b, le, err := dvSlice(this, args, 8)
		if err != nil {
			return value.Undefined(), err
		}
		if le {
			return value.FromNumber(math.Float64frombits(binary.LittleEndian.Uint64(b))), nil
		}
		return value.FromNumber(math.Float64frombits(binary.BigEndian.Uint64(b))), nil
	}))
	dvp.Set("setInt8", value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		b, v, _, err := dvSetSlice(this, args, 1)
		if err != nil {
			return value.Undefined(), err
		}
		b[0] = byte(int8(v.ToInt32()))
		return value.Undefined(), nil
	}))
	dvp.Set("setUint8", value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		b, v, _, err := dvSetSlice(this, args, 1)
		if err != nil {
			return value.Undefined(), err
		}
		b[0] = byte(v.ToUint32())
		return value.Undefined(), nil
	}))
	dvp.Set("setInt16", value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		b, v, le, err := dvSetSlice(this, args, 2)
		if err != nil {
			return value.Undefined(), err
		}
		u := uint16(int16(v.ToInt32()))
		if le {
			binary.LittleEndian.PutUint16(b, u)
		} else {
			binary.BigEndian.PutUint16(b, u)
		}
		return value.Undefined(), nil
	}))
	dvp.Set("setUint16", value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		b, v, le, err := dvSetSlice(this, args, 2)
		if err != nil {
			return value.Undefined(), err
		}
		u := uint16(v.ToUint32())
		if le {
			binary.LittleEndian.PutUint16(b, u)
		} else {
			binary.BigEndian.PutUint16(b, u)
		}
		return value.Undefined(), nil
	}))
	dvp.Set("setInt32", value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		b, v, le, err := dvSetSlice(this, args, 4)
		if err != nil {
			return value.Undefined(), err
		}
		u := uint32(v.ToInt32())
		if le {
			binary.LittleEndian.PutUint32(b, u)
		} else {
			binary.BigEndian.PutUint32(b, u)
		}
		return value.Undefined(), nil
	}))
	dvp.Set("setUint32", value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		b, v, le, err := dvSetSlice(this, args, 4)
		if err != nil {
			return value.Undefined(), err
		}
		u := v.ToUint32()
		if le {
			binary.LittleEndian.PutUint32(b, u)
		} else {
			binary.BigEndian.PutUint32(b, u)
		}
		return value.Undefined(), nil
	}))
	dvp.Set("setFloat32", value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		b, v, le, err := dvSetSlice(this, args, 4)
		if err != nil {
			return value.Undefined(), err
		}
		u := math.Float32bits(float32(v.ToNumber()))
		if le {
			binary.LittleEndian.PutUint32(b, u)
		} else {
			binary.BigEndian.PutUint32(b, u)
		}
		return value.Undefined(), nil
	}))
	dvp.Set("setFloat64", value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		b, v, le, err := dvSetSlice(this, args, 8)
		if err != nil {
			return value.Undefined(), err
		}
		u := math.Float64bits(v.ToNumber())
		if le {
			binary.LittleEndian.PutUint64(b, u)
		} else {
			binary.BigEndian.PutUint64(b, u)
		}
		return value.Undefined(), nil
	}))

	dvp.Set("getFloat16", value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		b, le, err := dvSlice(this, args, 2)
		if err != nil {
			return value.Undefined(), err
		}
		var u uint16
		if le {
			u = binary.LittleEndian.Uint16(b)
		} else {
			u = binary.BigEndian.Uint16(b)
		}
		return value.FromNumber(float64(value.Float16ToFloat32(u))), nil
	}))
	dvp.Set("setFloat16", value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		b, v, le, err := dvSetSlice(this, args, 2)
		if err != nil {
			return value.Undefined(), err
		}
		u := value.Float32ToFloat16(float32(v.ToNumber()))
		if le {
			binary.LittleEndian.PutUint16(b, u)
		} else {
			binary.BigEndian.PutUint16(b, u)
		}
		return value.Undefined(), nil
	}))
	dvp.Set("getBigInt64", value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		b, le, err := dvSlice(this, args, 8)
		if err != nil {
			return value.Undefined(), err
		}
		var u uint64
		if le {
			u = binary.LittleEndian.Uint64(b)
		} else {
			u = binary.BigEndian.Uint64(b)
		}
		return value.FromBigInt(big.NewInt(int64(u))), nil
	}))
	dvp.Set("getBigUint64", value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		b, le, err := dvSlice(this, args, 8)
		if err != nil {
			return value.Undefined(), err
		}
		var u uint64
		if le {
			u = binary.LittleEndian.Uint64(b)
		} else {
			u = binary.BigEndian.Uint64(b)
		}
		return value.FromBigInt(new(big.Int).SetUint64(u)), nil
	}))
	dvp.Set("setBigInt64", value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		b, v, le, err := dvSetSlice(this, args, 8)
		if err != nil {
			return value.Undefined(), err
		}
		bi, berr := iso.toBigInt(v)
		if berr != nil {
			return value.Undefined(), berr
		}
		mask := new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), 64), big.NewInt(1))
		u := new(big.Int).And(bi, mask).Uint64()
		if le {
			binary.LittleEndian.PutUint64(b, u)
		} else {
			binary.BigEndian.PutUint64(b, u)
		}
		return value.Undefined(), nil
	}))
	dvp.Set("setBigUint64", value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		b, v, le, err := dvSetSlice(this, args, 8)
		if err != nil {
			return value.Undefined(), err
		}
		bi, berr := iso.toBigInt(v)
		if berr != nil {
			return value.Undefined(), berr
		}
		mask := new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), 64), big.NewInt(1))
		u := new(big.Int).And(bi, mask).Uint64()
		if le {
			binary.LittleEndian.PutUint64(b, u)
		} else {
			binary.BigEndian.PutUint64(b, u)
		}
		return value.Undefined(), nil
	}))

	dvCtor := iso.newNativeCtor("DataView", dvp, func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		if len(args) == 0 || args[0].Kind != value.KindObject || args[0].Obj == nil || args[0].Obj.ArrayBufferData == nil {
			return value.Undefined(), &ignition.JSException{Val: iso.MakeError("TypeError", "First argument to DataView constructor must be an ArrayBuffer")}
		}
		abObj := args[0].Obj
		ab := abObj.ArrayBufferData
		off := 0
		if len(args) > 1 && args[1].Kind != value.KindUndefined {
			off = int(args[1].ToInt32())
		}
		byteLen := len(ab.Data) - off
		if len(args) > 2 && args[2].Kind != value.KindUndefined {
			byteLen = int(args[2].ToInt32())
		}
		if off < 0 || byteLen < 0 || off+byteLen > len(ab.Data) {
			return value.Undefined(), &ignition.JSException{Val: iso.MakeError("RangeError", "Start offset or byte length out of bounds")}
		}
		obj := value.NewObject(iso.shapes, dvp)
		if this.Kind == value.KindObject && this.Obj != nil {
			obj = this.Obj
		}
		obj.DataViewData = &value.JSDataView{
			Buffer:     ab,
			BufferObj:  abObj,
			ByteOffset: off,
			ByteLength: byteLen,
		}
		return value.FromObject(obj), nil
	})
	iso.global.Set("DataView", value.FromFunc(dvCtor))

	// --- Shared %TypedArray%.prototype ---
	tap := iso.taProto
	tap.Set("set", value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		if this.Kind != value.KindObject || this.Obj == nil || this.Obj.TypedArrayData == nil || len(args) == 0 {
			return value.Undefined(), nil
		}
		dst := this.Obj.TypedArrayData
		off := 0
		if len(args) > 1 {
			off = int(args[1].ToInt32())
		}
		src := args[0]
		if src.Kind == value.KindArray && src.Arr != nil {
			for i, el := range src.Arr.Elements {
				dst.SetElement(off+i, el)
			}
		} else if src.Kind == value.KindObject && src.Obj != nil && src.Obj.TypedArrayData != nil {
			sta := src.Obj.TypedArrayData
			for i := 0; i < sta.Length; i++ {
				dst.SetElement(off+i, sta.GetElement(i))
			}
		}
		return value.Undefined(), nil
	}))

	tap.Set("subarray", value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		if this.Kind != value.KindObject || this.Obj == nil || this.Obj.TypedArrayData == nil {
			return value.Undefined(), nil
		}
		ta := this.Obj.TypedArrayData
		begin := 0
		end := ta.Length
		if len(args) > 0 && args[0].Kind != value.KindUndefined {
			begin = clampIdx(int(args[0].ToInt32()), ta.Length)
		}
		if len(args) > 1 && args[1].Kind != value.KindUndefined {
			end = clampIdx(int(args[1].ToInt32()), ta.Length)
		}
		if end < begin {
			end = begin
		}
		proto := iso.taProtos[ta.Kind]
		if proto == nil {
			proto = tap
		}
		out := value.NewObject(iso.shapes, proto)
		out.TypedArrayData = &value.JSTypedArray{
			Kind:            ta.Kind,
			Buffer:          ta.Buffer,
			BufferObj:       ta.BufferObj,
			ByteOffset:      ta.ByteOffset + begin*ta.BytesPerElement,
			Length:          end - begin,
			BytesPerElement: ta.BytesPerElement,
		}
		return value.FromObject(out), nil
	}))

	tap.Set("slice", value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		if this.Kind != value.KindObject || this.Obj == nil || this.Obj.TypedArrayData == nil {
			return value.Undefined(), nil
		}
		ta := this.Obj.TypedArrayData
		begin := 0
		end := ta.Length
		if len(args) > 0 && args[0].Kind != value.KindUndefined {
			begin = clampIdx(int(args[0].ToInt32()), ta.Length)
		}
		if len(args) > 1 && args[1].Kind != value.KindUndefined {
			end = clampIdx(int(args[1].ToInt32()), ta.Length)
		}
		if end < begin {
			end = begin
		}
		newLen := end - begin
		newBytes := make([]byte, newLen*ta.BytesPerElement)
		copy(newBytes, ta.Buffer.Data[ta.ByteOffset+begin*ta.BytesPerElement:ta.ByteOffset+end*ta.BytesPerElement])
		newAB := &value.JSArrayBuffer{Data: newBytes}
		newABObj := value.NewObject(iso.shapes, abp)
		newABObj.ArrayBufferData = newAB
		proto := iso.taProtos[ta.Kind]
		if proto == nil {
			proto = tap
		}
		out := value.NewObject(iso.shapes, proto)
		out.TypedArrayData = &value.JSTypedArray{
			Kind:            ta.Kind,
			Buffer:          newAB,
			BufferObj:       newABObj,
			ByteOffset:      0,
			Length:          newLen,
			BytesPerElement: ta.BytesPerElement,
		}
		return value.FromObject(out), nil
	}))

	tap.Set("fill", value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		if this.Kind != value.KindObject || this.Obj == nil || this.Obj.TypedArrayData == nil {
			return this, nil
		}
		ta := this.Obj.TypedArrayData
		val := value.Smi(0)
		if len(args) > 0 {
			val = args[0]
		}
		start := 0
		end := ta.Length
		if len(args) > 1 && args[1].Kind != value.KindUndefined {
			start = clampIdx(int(args[1].ToInt32()), ta.Length)
		}
		if len(args) > 2 && args[2].Kind != value.KindUndefined {
			end = clampIdx(int(args[2].ToInt32()), ta.Length)
		}
		for i := start; i < end; i++ {
			ta.SetElement(i, val)
		}
		return this, nil
	}))

	tap.Set("forEach", value.FromNative(func(ctx context.Context, this value.Value, args []value.Value) (value.Value, error) {
		if this.Kind != value.KindObject || this.Obj == nil || this.Obj.TypedArrayData == nil || len(args) == 0 {
			return value.Undefined(), nil
		}
		ta := this.Obj.TypedArrayData
		thisArg := value.Undefined()
		if len(args) > 1 {
			thisArg = args[1]
		}
		for i := 0; i < ta.Length; i++ {
			if _, err := iso.Call(ctx, args[0], thisArg, []value.Value{ta.GetElement(i), value.Smi(int32(i)), this}); err != nil {
				return value.Undefined(), err
			}
		}
		return value.Undefined(), nil
	}))

	tap.Set("join", value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		if this.Kind != value.KindObject || this.Obj == nil || this.Obj.TypedArrayData == nil {
			return value.FromString(""), nil
		}
		ta := this.Obj.TypedArrayData
		sep := ","
		if len(args) > 0 && args[0].Kind != value.KindUndefined {
			sep = args[0].ToString()
		}
		parts := make([]string, ta.Length)
		for i := 0; i < ta.Length; i++ {
			parts[i] = ta.GetElement(i).ToString()
		}
		return value.FromString(strings.Join(parts, sep)), nil
	}))

	tap.Set("toString", value.FromNative(func(_ context.Context, this value.Value, _ []value.Value) (value.Value, error) {
		if this.Kind != value.KindObject || this.Obj == nil || this.Obj.TypedArrayData == nil {
			return value.FromString(""), nil
		}
		ta := this.Obj.TypedArrayData
		parts := make([]string, ta.Length)
		for i := 0; i < ta.Length; i++ {
			parts[i] = ta.GetElement(i).ToString()
		}
		return value.FromString(strings.Join(parts, ",")), nil
	}))

	specs := []struct {
		name string
		bpe  int
	}{
		{"Int8Array", 1},
		{"Uint8Array", 1},
		{"Uint8ClampedArray", 1},
		{"Int16Array", 2},
		{"Uint16Array", 2},
		{"Int32Array", 4},
		{"Uint32Array", 4},
		{"Float16Array", 2},
		{"Float32Array", 4},
		{"Float64Array", 8},
		{"BigInt64Array", 8},
		{"BigUint64Array", 8},
	}

	taCtorProps := value.NewObject(iso.shapes, iso.funcProto)
	taCtorProps.Set("prototype", value.FromObject(tap))
	taCtorProps.Set("name", value.FromString("TypedArray"))

	for _, sp := range specs {
		kind := sp.name
		bpe := sp.bpe
		proto := value.NewObject(iso.shapes, tap)
		proto.Set("BYTES_PER_ELEMENT", value.Smi(int32(bpe)))
		iso.taProtos[kind] = proto

		ctor := iso.newNativeCtor(kind, proto, func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
			var ab *value.JSArrayBuffer
			var abObj *value.Object
			byteOffset := 0
			length := 0
			if len(args) == 0 || args[0].Kind == value.KindUndefined {
				ab = &value.JSArrayBuffer{Data: make([]byte, 0)}
				abObj = value.NewObject(iso.shapes, abp)
				abObj.ArrayBufferData = ab
			} else if args[0].Kind == value.KindObject && args[0].Obj != nil && args[0].Obj.ArrayBufferData != nil {
				abObj = args[0].Obj
				ab = abObj.ArrayBufferData
				if len(args) > 1 && args[1].Kind != value.KindUndefined {
					byteOffset = int(args[1].ToInt32())
				}
				if len(args) > 2 && args[2].Kind != value.KindUndefined {
					length = int(args[2].ToInt32())
				} else {
					length = (len(ab.Data) - byteOffset) / bpe
				}
				if byteOffset < 0 || length < 0 || byteOffset+length*bpe > len(ab.Data) {
					return value.Undefined(), &ignition.JSException{Val: iso.MakeError("RangeError", "Invalid typed array length")}
				}
			} else if args[0].Kind == value.KindArray && args[0].Arr != nil {
				length = len(args[0].Arr.Elements)
				ab = &value.JSArrayBuffer{Data: make([]byte, length*bpe)}
				abObj = value.NewObject(iso.shapes, abp)
				abObj.ArrayBufferData = ab
				ta := &value.JSTypedArray{Kind: kind, Buffer: ab, BufferObj: abObj, ByteOffset: 0, Length: length, BytesPerElement: bpe}
				for i, el := range args[0].Arr.Elements {
					ta.SetElement(i, el)
				}
				obj := value.NewObject(iso.shapes, proto)
				if this.Kind == value.KindObject && this.Obj != nil {
					obj = this.Obj
				}
				obj.TypedArrayData = ta
				return value.FromObject(obj), nil
			} else if args[0].Kind == value.KindObject && args[0].Obj != nil && args[0].Obj.TypedArrayData != nil {
				src := args[0].Obj.TypedArrayData
				length = src.Length
				ab = &value.JSArrayBuffer{Data: make([]byte, length*bpe)}
				abObj = value.NewObject(iso.shapes, abp)
				abObj.ArrayBufferData = ab
				ta := &value.JSTypedArray{Kind: kind, Buffer: ab, BufferObj: abObj, ByteOffset: 0, Length: length, BytesPerElement: bpe}
				for i := 0; i < length; i++ {
					ta.SetElement(i, src.GetElement(i))
				}
				obj := value.NewObject(iso.shapes, proto)
				if this.Kind == value.KindObject && this.Obj != nil {
					obj = this.Obj
				}
				obj.TypedArrayData = ta
				return value.FromObject(obj), nil
			} else {
				length = int(args[0].ToInt32())
				if length < 0 {
					return value.Undefined(), &ignition.JSException{Val: iso.MakeError("RangeError", "Invalid typed array length")}
				}
				ab = &value.JSArrayBuffer{Data: make([]byte, length*bpe)}
				abObj = value.NewObject(iso.shapes, abp)
				abObj.ArrayBufferData = ab
			}
			obj := value.NewObject(iso.shapes, proto)
			if this.Kind == value.KindObject && this.Obj != nil {
				obj = this.Obj
			}
			obj.TypedArrayData = &value.JSTypedArray{
				Kind:            kind,
				Buffer:          ab,
				BufferObj:       abObj,
				ByteOffset:      byteOffset,
				Length:          length,
				BytesPerElement: bpe,
			}
			return value.FromObject(obj), nil
		})
		ctor.Props.Proto = taCtorProps
		ctor.Props.Set("BYTES_PER_ELEMENT", value.Smi(int32(bpe)))
		ctor.Props.Set("from", value.FromNative(func(ctx context.Context, _ value.Value, args []value.Value) (value.Value, error) {
			if len(args) == 0 {
				return iso.Construct(ctx, value.FromFunc(ctor), nil, value.FromFunc(ctor))
			}
			return iso.Construct(ctx, value.FromFunc(ctor), []value.Value{args[0]}, value.FromFunc(ctor))
		}))
		ctor.Props.Set("of", value.FromNative(func(ctx context.Context, _ value.Value, args []value.Value) (value.Value, error) {
			arr := value.FromArray(value.NewArray(args, iso.arrProto))
			return iso.Construct(ctx, value.FromFunc(ctor), []value.Value{arr}, value.FromFunc(ctor))
		}))
		iso.global.Set(kind, value.FromFunc(ctor))
	}
}
