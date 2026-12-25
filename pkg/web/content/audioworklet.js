// The global object of an AudioWorklet, which audioworklet.go runs beside the
// page. Evaluated there as (host, tools) => handler; host is the function of
// Go, tools are those of prelude/42_worker.js. The texts are Chromium's.
(function (host, tools) {
  "use strict";
  const { g, define, native, illegal, arrive, unpack, DOMException } = tools;
  const rate = host("rate");
  const WorkletGlobalScope = illegal("WorkletGlobalScope"), Scope = illegal("AudioWorkletGlobalScope", WorkletGlobalScope);
  define(g, "WorkletGlobalScope", WorkletGlobalScope);
  define(g, "AudioWorkletGlobalScope", Scope);
  Object.setPrototypeOf(g, Scope.prototype);

  let now = null; // the frame that is computed
  const frame = () => now ?? host("frame");
  let shared = null;
  const readers = { currentFrame: frame, currentTime: () => frame() / rate, port: () => shared, sampleRate: () => rate, renderQuantumSize: () => 128 };
  for (const [k, get] of Object.entries(readers)) {
    Object.defineProperty(get, "name", { value: "get " + k, configurable: true });
    Object.defineProperty(g, k, { get: native(get, "get " + k), set: undefined, enumerable: true, configurable: true });
  }

  // ---- AudioWorkletProcessor ------------------------------------------------
  let next = null; // the port of the processor that is made
  const ports = new WeakMap();
  class AudioWorkletProcessor {
    constructor() {
      if (!next) throw new TypeError("Failed to construct 'AudioWorkletProcessor': Illegal invocation of AudioWorkletProcessor constructor.");
      ports.set(this, next);
      next = null;
    }
    get port() {
      if (!ports.has(this)) throw new TypeError("Illegal invocation");
      return ports.get(this);
    }
  }
  Object.defineProperty(AudioWorkletProcessor.prototype, "port", { enumerable: true });
  Object.defineProperty(AudioWorkletProcessor.prototype, Symbol.toStringTag, { value: "AudioWorkletProcessor", configurable: true });
  native(AudioWorkletProcessor, "AudioWorkletProcessor");
  define(g, "AudioWorkletProcessor", AudioWorkletProcessor);

  // ---- registerProcessor ----------------------------------------------------
  const kinds = new Map(); // {C, params: names}
  const what = "Failed to execute 'registerProcessor' on 'AudioWorkletGlobalScope': ";
  const short = (v) => { const s = Number(v.toPrecision(6)); return Math.abs(s) >= 1e6 ? s.toExponential().replace(/e\+(\d)$/, "e+0$1") : String(s); };
  const descriptors = (name, list) => {
    if (list === undefined || list === null) return [];
    const it = typeof list === "object" || typeof list === "function" ? list[Symbol.iterator] : undefined;
    if (typeof it !== "function") throw new TypeError(what + (typeof list === "object" || typeof list === "function" ? "The object must have a callable @@iterator property." : "The provided value cannot be converted to a sequence."));
    const out = [], seen = new Set();
    for (const d of { [Symbol.iterator]: () => it.call(list) }) {
      if (d !== undefined && d !== null && typeof d !== "object" && typeof d !== "function") throw new TypeError(what + "The provided value is not of type 'AudioParamDescriptor'.");
      const bad = (k, why) => new TypeError(`${what}Failed to read the '${k}' property from 'AudioParamDescriptor': ${why}`);
      const number = (k, first) => {
        const v = d?.[k];
        if (v === undefined) return first;
        const f = Math.fround(Number(v));
        if (!Number.isFinite(f)) throw bad(k, "The provided float value is non-finite.");
        return f;
      };
      const o = { how: d?.automationRate };
      if (o.how === undefined) o.how = "a-rate";
      else if ((o.how = String(o.how)) !== "a-rate" && o.how !== "k-rate") throw bad("automationRate", `The provided value '${o.how}' is not a valid enum value of type AutomationRate.`);
      const most = Math.fround(3.4028235e38);
      o.first = number("defaultValue", 0);
      o.high = number("maxValue", most);
      o.low = number("minValue", -most);
      if ((o.name = d?.name) === undefined) throw bad("name", "Required member is undefined.");
      o.name = String(o.name);
      out.push(o);
    }
    for (const o of out) {
      if (seen.has(o.name)) throw new DOMException(`${what}Found a duplicate name "${o.name}" in parameterDescriptors() from the AudioWorkletProcessor definition of "${name}".`, "NotSupportedError");
      seen.add(o.name);
      if (o.first < o.low || o.first > o.high) throw new DOMException(`${what}The default value, ${short(o.first)}, in "${o.name}" parameterDescriptors() from the AudioWorkletProcessor is out of the range [${short(o.low)}, ${short(o.high)}].`, "InvalidStateError");
    }
    return out;
  };
  const isConstructor = (f) => { try { Reflect.construct(Object, [], f); return true; } catch (_) { return false; } };
  const registerProcessor = { registerProcessor(name, processorCtor) {
    if (arguments.length < 2) throw new TypeError(`${what}2 arguments required, but only ${arguments.length} present.`);
    name = String(name);
    if (typeof processorCtor !== "function") throw new TypeError(what + "parameter 2 is not of type 'Function'.");
    if (!name) throw new DOMException(what + "The processor name cannot be empty.", "NotSupportedError");
    if (kinds.has(name)) throw new DOMException(`${what}An AudioWorkletProcessor with name:"${name}" is already registered.`, "NotSupportedError");
    if (!isConstructor(processorCtor)) throw new TypeError(`${what}The provided class definition of "${name}" AudioWorkletProcessor is not a constructor.`);
    const proto = processorCtor.prototype;
    if (proto === null || typeof proto !== "object" && typeof proto !== "function") throw new TypeError(what + "constructor prototype is not an object");
    const params = descriptors(name, processorCtor.parameterDescriptors);
    kinds.set(name, { C: processorCtor, params: params.map((o) => o.name) });
    host("registered", name, JSON.stringify(params));
  } }.registerProcessor;
  Object.defineProperty(g, "registerProcessor", { value: native(registerProcessor, "registerProcessor"), writable: true, enumerable: true, configurable: true });

  // ---- What audioworklet.go tells ---------------------------------------------
  const running = new Map(); // by node: {p, params, inputs, outputs, values}
  const freeze = (counts) => Object.freeze(Array.from(counts, (n) => Object.freeze(Array.from({ length: n }, () => new Float32Array(128)))));
  // fits reports whether the arrays of the last time can be used again.
  const fits = (had, counts) => had && had.length === counts.length && had.every((bus, i) => bus.length === counts[i] && bus.every((c) => c.length === 128));
  return (say, id, ...args) => {
    switch (say) {
      case "add": // [number, address]: import() tells of the end
        import(args[0]).then(() => host("added", id), (e) => {
          if (e instanceof SyntaxError) host("added", id, e.message);
          else { host("added", id); tools.report(e); }
        });
        return undefined;
      case "port": shared = arrive(id); return undefined;
      case "create": { // [node, name, port, options] => what went wrong
        const [name, port, options] = args, kind = kinds.get(name);
        next = arrive(port);
        let p;
        try { p = new kind.C(unpack(options)); } finally { next = null; }
        if (!ports.has(p)) return `${name}: Constructor did not return an AudioWorkletProcessor.`;
        running.set(id, { p, name, params: kind.params });
        return undefined;
      }
      case "process": { // [node, frame, channels in, channels out, lengths of the parameters, all samples] => [more, outputs...] or what went wrong
        const r = running.get(id);
        if (!r) return undefined;
        const [at, ins, outs, lengths, data] = args, all = new Float32Array(data);
        let from = 0;
        const fill = (a) => { a.set(all.subarray(from, from + a.length)); from += a.length; };
        if (!fits(r.inputs, ins)) r.inputs = freeze(ins);
        for (const bus of r.inputs) bus.forEach(fill);
        if (!fits(r.outputs, outs)) r.outputs = freeze(outs);
        else for (const bus of r.outputs) for (const c of bus) c.fill(0);
        if (!r.values || r.params.some((k, i) => r.values[k].length !== lengths[i])) {
          const v = {};
          r.params.forEach((k, i) => { Object.defineProperty(v, k, { value: new Float32Array(lengths[i]), writable: true, enumerable: true, configurable: true }); });
          r.values = Object.freeze(v);
        }
        for (const k of r.params) fill(r.values[k]);
        now = at;
        try {
          const f = r.p.process;
          if (typeof f !== "function") { running.delete(id); return `TypeError: ${r.name} process() method is not callable.`; }
          return [f.call(r.p, r.inputs, r.outputs, r.values) === true, ...r.outputs.flat()];
        } catch (e) { running.delete(id); throw e; } finally { now = null; }
      }
      case "over": running.delete(id); return undefined;
    }
    return undefined;
  };
})
