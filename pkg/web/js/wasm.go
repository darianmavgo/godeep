package js

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"math"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
)

type wasmInstance struct {
	rt      wazero.Runtime
	mod     api.Module
	cm      wazero.CompiledModule
	mem     api.Memory
	memName string
}

type wasmState struct {
	validateRT wazero.Runtime
	instances  map[int]*wasmInstance
}

func (r *Runtime) initWasmHost() {
	r.Register("__wasm", r.wasmCall)
}

func (r *Runtime) closeWasm() {
	if r.wasm == nil {
		return
	}
	ctx := context.Background()
	for _, inst := range r.wasm.instances {
		if inst.rt != nil {
			_ = inst.rt.Close(ctx)
		}
	}
	if r.wasm.validateRT != nil {
		_ = r.wasm.validateRT.Close(ctx)
	}
	r.wasm = nil
}

func (r *Runtime) ensureWasm() *wasmState {
	if r.wasm == nil {
		r.wasm = &wasmState{
			validateRT: wazero.NewRuntime(context.Background()),
			instances:  map[int]*wasmInstance{},
		}
	}
	return r.wasm
}

func toInt64(v any) int64 {
	switch x := v.(type) {
	case int64:
		return x
	case int:
		return int64(x)
	case int32:
		return int64(x)
	case uint32:
		return int64(x)
	case float64:
		return int64(x)
	case bool:
		if x {
			return 1
		}
	}
	return 0
}

func encodeWasmVal(t api.ValueType, v any) uint64 {
	switch t {
	case api.ValueTypeI32:
		return api.EncodeI32(int32(toInt64(v)))
	case api.ValueTypeI64:
		return api.EncodeI64(toInt64(v))
	case api.ValueTypeF32:
		return api.EncodeF32(float32(toFloat(v)))
	case api.ValueTypeF64:
		return api.EncodeF64(toFloat(v))
	default:
		return uint64(toInt64(v))
	}
}

func decodeWasmVal(t api.ValueType, raw uint64) any {
	switch t {
	case api.ValueTypeI32:
		return int(api.DecodeI32(raw))
	case api.ValueTypeI64:
		return float64(int64(raw))
	case api.ValueTypeF32:
		f := float64(api.DecodeF32(raw))
		if math.IsNaN(f) {
			return math.NaN()
		}
		return f
	case api.ValueTypeF64:
		return api.DecodeF64(raw)
	default:
		return int(int32(raw))
	}
}

func (r *Runtime) wasmCall(a []any) (any, error) {
	if len(a) == 0 {
		return nil, errors.New("__wasm: missing op")
	}
	op := toStr(a[0])
	ws := r.ensureWasm()
	ctx := context.Background()

	switch op {
	case "validate":
		if len(a) < 2 {
			return false, nil
		}
		raw, err := base64.StdEncoding.DecodeString(toStr(a[1]))
		if err != nil || len(raw) < 8 {
			return false, nil
		}
		cm, err := ws.validateRT.CompileModule(ctx, raw)
		if err != nil {
			return false, nil
		}
		_ = cm.Close(ctx)
		return true, nil

	case "instantiate":
		if len(a) < 3 {
			return nil, errors.New("__wasm: instantiate missing id or bytes")
		}
		id := toInt(a[1])
		raw, err := base64.StdEncoding.DecodeString(toStr(a[2]))
		if err != nil {
			return nil, fmt.Errorf("wasm decode: %w", err)
		}
		instRT := wazero.NewRuntime(ctx)
		cm, err := instRT.CompileModule(ctx, raw)
		if err != nil {
			_ = instRT.Close(ctx)
			return nil, fmt.Errorf("wasm compile: %w", err)
		}

		// Register host modules for every imported function, forwarding calls to JS importObject.
		byMod := map[string][]api.FunctionDefinition{}
		for _, fd := range cm.ImportedFunctions() {
			modName, _, ok := fd.Import()
			if !ok {
				continue
			}
			byMod[modName] = append(byMod[modName], fd)
		}
		instHolder := &wasmInstance{rt: instRT, cm: cm}
		for modName, fds := range byMod {
			hb := instRT.NewHostModuleBuilder(modName)
			for _, fd := range fds {
				mName, fName, _ := fd.Import()
				pTypes := fd.ParamTypes()
				rTypes := fd.ResultTypes()
				goFn := api.GoModuleFunc(func(fctx context.Context, m api.Module, stack []uint64) {
					// Sync linear memory to JS before invoking import callback.
					if instHolder.mem != nil {
						if bytes, ok := instHolder.mem.Read(0, instHolder.mem.Size()); ok {
							_, _ = r.Call("__wasmMemSyncFromGo", id, base64.StdEncoding.EncodeToString(bytes))
						}
					}
					callArgs := make([]any, 0, 3+len(pTypes))
					callArgs = append(callArgs, id, mName, fName)
					for i, pt := range pTypes {
						callArgs = append(callArgs, decodeWasmVal(pt, stack[i]))
					}
					ret, _ := r.Call("__wasmImportCall", callArgs...)
					// Sync any memory writes performed by JS import callback back to Wasm.
					if instHolder.mem != nil {
						if b64Val, err := r.Call("__wasmMemSyncToGo", id); err == nil {
							if b64Str, ok := b64Val.(string); ok && b64Str != "" {
								if data, derr := base64.StdEncoding.DecodeString(b64Str); derr == nil {
									if uint32(len(data)) <= instHolder.mem.Size() {
										instHolder.mem.Write(0, data)
									}
								}
							}
						}
					}
					if len(rTypes) > 0 {
						stack[0] = encodeWasmVal(rTypes[0], ret)
					}
				})
				hb.NewFunctionBuilder().WithGoModuleFunction(goFn, pTypes, rTypes).Export(fName)
			}
			if _, err := hb.Instantiate(ctx); err != nil {
				_ = instRT.Close(ctx)
				return nil, fmt.Errorf("wasm host module %q: %w", modName, err)
			}
		}

		mod, err := instRT.InstantiateModule(ctx, cm, wazero.NewModuleConfig().WithName(fmt.Sprintf("js_wasm_%d", id)))
		if err != nil {
			_ = instRT.Close(ctx)
			return nil, fmt.Errorf("wasm instantiate: %w", err)
		}
		instHolder.mod = mod
		for name := range cm.ExportedMemories() {
			if m := mod.ExportedMemory(name); m != nil {
				instHolder.mem = m
				instHolder.memName = name
				break
			}
		}
		ws.instances[id] = instHolder

		var fnNames []any
		for name := range cm.ExportedFunctions() {
			fnNames = append(fnNames, name)
		}
		memSize := 0
		if instHolder.mem != nil {
			memSize = int(instHolder.mem.Size())
		}
		return []any{id, fnNames, instHolder.memName, memSize}, nil

	case "call":
		if len(a) < 3 {
			return nil, errors.New("__wasm: call missing args")
		}
		id := toInt(a[1])
		name := toStr(a[2])
		inst := ws.instances[id]
		if inst == nil || inst.mod == nil {
			return nil, fmt.Errorf("wasm: unknown instance %d", id)
		}
		fn := inst.mod.ExportedFunction(name)
		if fn == nil {
			return nil, fmt.Errorf("wasm: unknown export %q", name)
		}
		pTypes := fn.Definition().ParamTypes()
		rTypes := fn.Definition().ResultTypes()
		params := make([]uint64, len(pTypes))
		for i, pt := range pTypes {
			if 3+i < len(a) {
				params[i] = encodeWasmVal(pt, a[3+i])
			}
		}
		res, err := fn.Call(ctx, params...)
		if err != nil {
			return nil, err
		}
		if len(res) == 0 || len(rTypes) == 0 {
			return nil, nil
		}
		return decodeWasmVal(rTypes[0], res[0]), nil

	case "memRead":
		if len(a) < 2 {
			return "", nil
		}
		inst := ws.instances[toInt(a[1])]
		if inst == nil || inst.mem == nil {
			return "", nil
		}
		data, ok := inst.mem.Read(0, inst.mem.Size())
		if !ok {
			return "", nil
		}
		return base64.StdEncoding.EncodeToString(data), nil

	case "memWrite":
		if len(a) < 3 {
			return false, nil
		}
		inst := ws.instances[toInt(a[1])]
		if inst == nil || inst.mem == nil {
			return false, nil
		}
		data, err := base64.StdEncoding.DecodeString(toStr(a[2]))
		if err != nil {
			return false, nil
		}
		if uint32(len(data)) > inst.mem.Size() {
			data = data[:inst.mem.Size()]
		}
		return inst.mem.Write(0, data), nil

	case "memGrow":
		if len(a) < 3 {
			return -1, nil
		}
		inst := ws.instances[toInt(a[1])]
		if inst == nil || inst.mem == nil {
			return -1, nil
		}
		delta := uint32(toInt(a[2]))
		prev, ok := inst.mem.Grow(delta)
		if !ok {
			return -1, nil
		}
		return int(prev), nil
	}
	return nil, fmt.Errorf("__wasm: unknown op %q", op)
}
