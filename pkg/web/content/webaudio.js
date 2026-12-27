// Web Audio: what scripts see of it. The graphs are in pkg/webaudio, reached
// through webaudio.go. The checks and their texts are those of Chromium's
// modules/webaudio. Evaluated after webrecord.js as (audio, sound, page) =>
// handler; audio is the host function.
(function (audio, sound, page) {
  "use strict";
  const { err, idl, reader, text, oneOf, want } = sound.tools;
  const { defineHandlers, dispatchTo: dispatch, host, leave, pack } = page;
  const g = globalThis, secret = {};
  // task runs f after what the graphs have told until now.
  const tasks = [], task = (f) => { tasks.push(f); audio("task", null); };
  const MOST = 32, SLOWEST = 3000, FASTEST = 768000;

  // ---- Numbers and errors ---------------------------------------------------
  const short = (v) => (Number.isFinite(v) ? Math.abs(v) > 1e20 ? v.toExponential(6) : ((s) => (s.includes("e") ? s : String(Number(s))))(v.toPrecision(6)) : String(v));
  const outside = (name, v, lo, hi, a = "[", b = "]") => `The ${name} provided (${short(v)}) is outside the range ${a}${short(lo)}, ${short(hi)}${b}.`;
  const below = (name, v, lo) => `The ${name} provided (${short(v)}) is less than ${v === lo ? "or equal to " : ""}the minimum bound (${short(lo)}).`;
  const above = (name, v, hi) => `The ${name} provided (${short(v)}) is greater than ${v === hi ? "or equal to " : ""}the maximum bound (${short(hi)}).`;
  const uint = (v) => Number(v) >>> 0;
  const number = (type, to) => (v, bad) => {
    v = Number(v);
    if (!Number.isFinite(v) || !Number.isFinite(v = to(v))) throw bad(`The provided ${type} value is non-finite.`);
    return v;
  };
  const double = number("double", (v) => v), float = number("float", Math.fround);
  const list = (to) => (v, bad) => {
    if (v === null || typeof v !== "object" && typeof v !== "function") throw bad("The provided value cannot be converted to a sequence.");
    const it = v[Symbol.iterator];
    if (typeof it !== "function") throw bad("The object must have a callable @@iterator property.");
    return Array.from({ [Symbol.iterator]: () => it.call(v) }, (x) => to(x, bad));
  };
  const saysOf = (where) => (why) => new TypeError(`${where}: ${why}`);
  const call = (name, C) => `Failed to execute '${name}' on '${C}'`;
  const setting = (name, C) => `Failed to set the '${name}' property on '${C}'`;
  const building = (C) => `Failed to construct '${C}'`;
  // done throws what the graph refused: "name: text".
  const done = (where, r) => {
    if (typeof r !== "string") return r;
    const [, name, why] = /^(\w+): (.*)$/s.exec(r);
    throw name === "RangeError" ? new RangeError(`${where}: ${why}`) : err(name, `${where}: ${why}`);
  };
  const is = (C, v) => typeof v === "object" && v !== null && v instanceof C;
  const need = (where, i, C, v) => { if (!is(C, v)) throw new TypeError(`${where}: parameter ${i} is not of type '${C.name}'.`); return v; };
  const floats = (where, i, v, T = Float32Array) => {
    if (Object.prototype.toString.call(v) !== `[object ${T.name}]`) throw new TypeError(`${where}: parameter ${i} is not of type '${T.name}'.`);
    return v;
  };

  // found reads what belongs to an object of ours.
  const found = (m) => (o) => { const v = m.get(o); if (!v) throw new TypeError("Illegal invocation"); return v; };

  // ---- AudioBuffer ----------------------------------------------------------
  const buffers = new WeakMap(), bufferOf = found(buffers); // {data, rate, length, h: its copy in the graph, shown}
  class AudioBuffer {
    constructor(options) {
      if (options === secret) { buffers.set(this, arguments[1]); return; }
      const where = building("AudioBuffer");
      want(arguments, 1, where);
      const get = reader(where, options, "AudioBufferOptions");
      const length = get("length", uint, true), channels = get("numberOfChannels", uint) ?? 1, rate = get("sampleRate", float, true);
      buffers.set(this, newBuffer(where, channels, length, rate));
    }
    get length() { return bufferOf(this).length; }
    get duration() { const b = bufferOf(this); return b.length / b.rate; }
    get sampleRate() { return bufferOf(this).rate; }
    get numberOfChannels() { return bufferOf(this).data.length; }
    getChannelData(channelIndex) {
      const where = call("getChannelData", "AudioBuffer"), b = bufferOf(this);
      want(arguments, 1, where);
      const i = uint(channelIndex);
      if (i >= b.data.length) throw err("IndexSizeError", `${where}: channel index (${i}) exceeds number of channels (${b.data.length})`);
      b.shown = true;
      return b.data[i];
    }
    copyFromChannel(destination, channelNumber, bufferOffset = 0) {
      const [to, from] = ends(this, "copyFromChannel", arguments, bufferOffset);
      if (to && from.length) to.set(from.subarray(0, to.length));
    }
    copyToChannel(source, channelNumber, bufferOffset = 0) {
      const [from, to] = ends(this, "copyToChannel", arguments, bufferOffset);
      if (from && to.length) { to.set(from.subarray(0, to.length)); bufferOf(this).h = null; }
    }
  }
  const ends = (buffer, name, args, offset) => {
    const where = call(name, "AudioBuffer"), b = bufferOf(buffer);
    want(args, 2, where);
    const a = floats(where, 1, args[0]), i = Number(args[1]) | 0;
    offset = uint(offset);
    if (!a.length) return [null];
    if (i < 0 || i >= b.data.length) throw err("IndexSizeError", `${where}: ${outside("channelNumber", i, 0, b.data.length - 1)}`);
    return [a, b.data[i].subarray(Math.min(offset, b.data[i].length))];
  };
  idl(AudioBuffer);
  const newBuffer = (where, channels, length, rate) => {
    const no = (why) => err("NotSupportedError", `${where}: ${why}`);
    if (!channels || channels > MOST) throw no(outside("number of channels", channels, 1, MOST));
    if (!(rate >= SLOWEST && rate <= FASTEST)) throw no(outside("sample rate", rate, SLOWEST, FASTEST));
    if (!length) throw no(below("number of frames", length, 0));
    const data = [];
    try { for (let i = 0; i < channels; i++) data.push(new Float32Array(length)); } catch (_) { throw no(`createBuffer(${channels}, ${length}, ${short(rate)}) failed.`); }
    return { data, rate, length, h: null, shown: false };
  };
  const bufferFrom = (data, rate, h = null) => new AudioBuffer(secret, { data, rate, length: data[0].length, h, shown: false });
  // inGraph is the buffer for the graph. Once a script has had its samples they
  // may have changed.
  const inGraph = (buffer) => {
    const b = bufferOf(buffer);
    if (!b.h || b.shown) b.h = audio("buffer", b.rate, b.length, ...b.data);
    return b.h;
  };
  const aBuffer = (v, bad) => { if (v === null || is(AudioBuffer, v)) return v; throw bad("Failed to convert value to 'AudioBuffer'."); };

  // ---- AudioParam -----------------------------------------------------------
  const params_ = new WeakMap(), paramOf = found(params_); // {h, ctx, name, first, low, high, rate, fixed}
  class AudioParam {
    constructor() {
      if (arguments[0] !== secret) throw new TypeError(`${building("AudioParam")}: Illegal constructor`);
      params_.set(this, arguments[1]);
    }
    get value() { return audio("value", paramOf(this).h); }
    set value(v) {
      const p = paramOf(this), where = setting("value", "AudioParam");
      v = float(v, saysOf(where));
      warn(p, "value", v);
      done(where, audio("set", p.h, v, true));
    }
    get automationRate() { return paramOf(this).rate; }
    set automationRate(v) {
      const p = paramOf(this);
      if ((v = String(v)) !== "a-rate" && v !== "k-rate") return;
      if (p.fixed) throw err("InvalidStateError", `${setting("automationRate", "AudioParam")}: ${p.name}.automationRate is fixed and cannot be changed to "${v}"`);
      p.rate = v;
      audio("rate", p.h, v === "k-rate");
    }
    get defaultValue() { return paramOf(this).first; }
    get minValue() { return paramOf(this).low; }
    get maxValue() { return paramOf(this).high; }
    setValueAtTime(value, time) { return change(this, "setValueAtTime", arguments, [float, double], "setValueAtTime value"); }
    linearRampToValueAtTime(value, time) { return change(this, "linearRampToValueAtTime", arguments, [float, double], "linearRampToValueAtTime value"); }
    exponentialRampToValueAtTime(value, time) { return change(this, "exponentialRampToValueAtTime", arguments, [float, double], "exponentialRampToValue value"); }
    setTargetAtTime(target, time, timeConstant) { return change(this, "setTargetAtTime", arguments, [float, double, double], "setTargetAtTime value"); }
    setValueCurveAtTime(values, time, duration) {
      return change(this, "setValueCurveAtTime", arguments, [(v, bad) => {
        const p = paramOf(this), a = list(float)(v, bad), far = a.find((x) => x < p.low || x > p.high);
        if (far !== undefined) warn(p, "setValueCurveAtTime value", far);
        return Float32Array.from(a);
      }, double, double]);
    }
    cancelScheduledValues(startTime) { return change(this, "cancelScheduledValues", arguments, [double]); }
    cancelAndHoldAtTime(startTime) { return change(this, "cancelAndHoldAtTime", arguments, [double]); }
  }
  idl(AudioParam);
  const warn = (p, what, v) => { if (v < p.low || v > p.high) console.warn(`${p.name}.${what} ${short(v)} outside nominal range [${short(p.low)}, ${short(p.high)}]; value will be clamped.`); };
  const change = (param, name, args, types, warns) => {
    const p = paramOf(param), where = call(name, "AudioParam");
    want(args, types.length, where);
    const v = types.map((to, i) => to(args[i], saysOf(where)));
    if (warns) warn(p, warns, v[0]);
    done(where, audio(name, p.h, ...v));
    return param;
  };
  const newParam = (ctx, h, name, { fixed = false, coarse = false } = {}) => {
    const [first, low, high] = audio("range", h);
    return new AudioParam(secret, { h, ctx, name, first, low, high, rate: coarse ? "k-rate" : "a-rate", fixed });
  };

  // ---- AudioNode ------------------------------------------------------------
  // of(node) is {h, ctx, C: its class, inputs, outputs, count, mode, how, rules, ...}.
  // rules says no to a count, a mode or an interpretation, or nothing.
  const nodes = new WeakMap(), of = found(nodes);
  const plainRules = { count: (v) => (v > 0 && v <= MOST ? null : ["NotSupportedError", outside("channel count", v, 1, MOST)]), mode: () => null, how: () => null };
  const stereoRules = (says) => ({ ...plainRules, count: (v) => (v > 0 && v <= 2 ? null : ["NotSupportedError", outside("channelCount", v, 1, 2)]), mode: (v) => (v === "max" ? ["NotSupportedError", says] : null) });
  const modes = ["max", "clamped-max", "explicit"], hows = ["speakers", "discrete"];

  class AudioNode extends EventTarget {
    constructor() {
      if (arguments[0] !== secret) throw new TypeError(`${building(new.target?.name || "AudioNode")}: Illegal constructor`);
      super();
      nodes.set(this, { count: 2, mode: "max", how: "speakers", rules: plainRules, ...arguments[1] });
    }
    get context() { return of(this).ctx; }
    get numberOfInputs() { return of(this).inputs; }
    get numberOfOutputs() { return of(this).outputs; }
    get channelCount() { return of(this).count; }
    set channelCount(v) { mixing(this, "count", uint(v), setting("channelCount", "AudioNode")); }
    get channelCountMode() { return of(this).mode; }
    set channelCountMode(v) { if (modes.includes(v = String(v))) mixing(this, "mode", v, setting("channelCountMode", "AudioNode")); }
    get channelInterpretation() { return of(this).how; }
    set channelInterpretation(v) { if (hows.includes(v = String(v))) mixing(this, "how", v, setting("channelInterpretation", "AudioNode")); }
    connect(destination, output = 0, input = 0) {
      const where = call("connect", "AudioNode"), n = of(this), out = uint(output), no = (name, why) => err(name, `${where}: ${why}`);
      want(arguments, 1, where);
      const param = is(AudioParam, destination);
      if (!param && !is(AudioNode, destination)) throw arguments.length > 2 ? new TypeError(`${where}: parameter 1 is not of type 'AudioNode'.`) : new TypeError(`${where}: Overload resolution failed.`);
      if (stateOf(n.ctx).state === "closed") console.warn("Connecting nodes after the context has been closed is not useful.");
      if (out >= n.outputs) throw no("IndexSizeError", `output index (${out}) exceeds number of outputs (${n.outputs}).`);
      const to = param ? paramOf(destination) : of(destination), at = uint(input);
      if (!param && at >= to.inputs) throw no("IndexSizeError", `input index (${at}) exceeds number of inputs (${to.inputs}).`);
      if (n.ctx !== to.ctx) throw no("InvalidAccessError", `cannot connect to an ${param ? "AudioParam" : "AudioNode"} belonging to a different audio context.`);
      if (n.mute) throw no("InvalidAccessError", `cannot connect a ScriptProcessorNode with 0 output channels to any ${param ? "AudioParam" : "destination node"}.`);
      if (param) { audio("connect param", n.h, to.h, out); return undefined; }
      audio("connect", n.h, to.h, out, at);
      return destination;
    }
    disconnect() {
      const where = call("disconnect", "AudioNode"), n = of(this), no = (name, why) => err(name, `${where}: ${why}`);
      const [destination, output, input] = arguments, args = arguments.length;
      const at = (v, count, what) => { v = uint(v); if (v >= count) throw no("IndexSizeError", outside(what + " index", v, 0, count - 1)); return v; };
      if (!args || args === 1 && destination === undefined) { audio("disconnect", n.h, -1); return; }
      const param = is(AudioParam, destination);
      if (!param && !is(AudioNode, destination)) {
        if (args > 2) throw new TypeError(`${where}: parameter 1 is not of type 'AudioNode'.`);
        if (args > 1) throw new TypeError(`${where}: Overload resolution failed.`);
        audio("disconnect", n.h, at(destination, n.outputs, "output"));
        return;
      }
      const to = param ? paramOf(destination) : of(destination);
      if (n.ctx !== to.ctx) throw no("InvalidAccessError", param && args > 1 ? "cannot disconnect from an AudioParam belonging to a different BaseAudioContext." : `cannot disconnect from an ${param ? "AudioParam" : "AudioNode"} belonging to a different audio context.`);
      const out = args > 1 ? at(output, n.outputs, "output") : -1;
      if (param) {
        if (!audio("disconnect param", n.h, to.h, out)) throw no("InvalidAccessError", out < 0 ? "the given AudioParam is not connected." : `specified destination AudioParam and node output (${out}) are not connected.`);
        return;
      }
      const into = args > 2 ? at(input, to.inputs, "input") : -1;
      if (!audio("disconnect from", n.h, to.h, out, into)) throw no("InvalidAccessError", out < 0 ? "the given destination is not connected." : into < 0 ? `output (${out}) is not connected to the given destination.` : `output (${out}) is not connected to the input (${into}) of the destination.`);
    }
  }
  idl(AudioNode);
  const mixing = (node, what, v, where) => {
    const n = of(node), no = n.rules[what](v, n);
    if (no) throw err(no[0], `${where}: ${no[1]}`);
    n[what] = v;
    audio("mix", n.h, n.count, modes.indexOf(n.mode), n.how === "discrete");
  };

  // make gives a class what an instance of it is: kind and numbers are for the
  // graph, params are the names of its parameters in order.
  const make = (C, ctx, kind, numbers, { inputs = 1, outputs = 1, params = [], late = false, ...more } = {}) => {
    if (stateOf(ctx).state === "closed" && stateOf(ctx).cleared) console.warn(`Construction of ${C.name} is not useful when context is closed.`);
    const h = audio("node", stateOf(ctx).h, kind, ...numbers), n = { h, ctx, C, inputs, outputs, ...more };
    params.forEach(([key, name, how], i) => { n[key] = newParam(ctx, audio("param", h, i), name, how); });
    if (!late && audio("watched", null)) shown(n, C === PannerNode ? params.map(([key]) => n[key]) : params.map(([key]) => key).sort((a, b) => (a.toLowerCase() < b.toLowerCase() ? -1 : 1)).map((key) => n[key]));
    return n;
  };
  // shown tells the developer tools of a new node.
  const forTools = (list) => list.flatMap((p) => { const { h, name, rate } = paramOf(p); return [h, name, rate]; });
  const shown = (n, list) => audio("made", n.h, n.C.name, n.inputs, n.outputs, n.count ?? 2, n.mode ?? "max", n.how ?? "speakers", ...forTools(list));
  const getters = (C, from, ...names) => {
    for (const k of names) Object.defineProperty(C.prototype, k, { get: Object.getOwnPropertyDescriptor({ get [k]() { return from(this)[k]; } }, k).get, enumerable: true, configurable: true });
  };
  const params = (C, ...names) => getters(C, of, ...names);
  const nodeOptions = (where, dict) => mixOf(reader(where, dict, "AudioNodeOptions"));
  const mixOf = (get) => ({ count: get("channelCount", uint), mode: get("channelCountMode", oneOf("ChannelCountMode", ...modes)), how: get("channelInterpretation", oneOf("ChannelInterpretation", ...hows)) });
  const mixed = (node, o, where) => { for (const k of ["count", "mode", "how"]) if (o[k] !== undefined) mixing(node, k, o[k], where); };
  const setAll = (node, o, where) => { for (const k in o) if (o[k] !== undefined) { const p = paramOf(node[k]); warn(p, "value", o[k]); audio("set", p.h, o[k], false); } };
  // begin checks what every constructor of a node gets.
  const begin = (C, args, dict) => {
    const where = building(C);
    want(args, 1, where);
    need(where, 1, BaseAudioContext, args[0]);
    return [args[0], where, reader(where, args[1], dict)];
  };

  class AudioDestinationNode extends AudioNode {
    constructor() {
      if (arguments[0] !== secret) throw new TypeError(`${building("AudioDestinationNode")}: Illegal constructor`);
      const [, ctx, h, channels, live] = arguments;
      const count = (v) => (!v ? ["NotSupportedError", "The channel count cannot be set to 0."] : v > 2 ? ["IndexSizeError", outside("channel count", v, 1, 2)] : null);
      super(secret, { h, ctx, inputs: 1, outputs: 0, count: channels, mode: "explicit", live, rules: live ? { ...plainRules, count } : plainRules });
    }
    get maxChannelCount() { const n = of(this); return n.live ? 2 : n.count; }
  }
  idl(AudioDestinationNode);

  // ---- Sources --------------------------------------------------------------
  class AudioScheduledSourceNode extends AudioNode {
    start(when = 0) { starts(this, "AudioScheduledSourceNode", arguments); }
    stop(when = 0) {
      const where = call("stop", "AudioScheduledSourceNode");
      const t = when === undefined ? 0 : double(when, saysOf(where));
      if (audio("started", of(this).h) && t < 0) throw new RangeError(`${where}: ${below("stop time", t, 0)}`);
      done(where, audio("stop", of(this).h, t));
    }
  }
  idl(AudioScheduledSourceNode);
  defineHandlers(AudioScheduledSourceNode.prototype, ["onended"]);
  const starts = (node, C, args) => {
    const where = call("start", C), n = of(node);
    const [when = 0, offset, length] = Array.from(args, (v) => (v === undefined ? undefined : double(v, saysOf(where))));
    const a = stateOf(n.ctx);
    if (a.starts) a.starts();
    if (audio("started", n.h)) throw err("InvalidStateError", `${where}: cannot call start more than once.`);
    const low = (name, v) => { if (v < 0) throw new RangeError(`${where}: ${below(name, v, 0)}`); };
    low("start time", when);
    if (C === "AudioBufferSourceNode") {
      low("offset", offset);
      low("duration", length);
      if (n.buffer && bufferOf(n.buffer).shown) audio("source buffer", n.h, inGraph(n.buffer));
      done(where, audio("start buffer", n.h, node, when, offset ?? 0, length ?? -1, offset !== undefined || length !== undefined));
    } else done(where, audio("start", n.h, node, when));
  };

  class ConstantSourceNode extends AudioScheduledSourceNode {
    constructor(context, options = undefined) {
      const [ctx, where, get] = begin("ConstantSourceNode", arguments, "ConstantSourceOptions");
      const o = { offset: get("offset", float) };
      super(secret, make(ConstantSourceNode, ctx, "constant", [1], { inputs: 0, params: [["offset", "ConstantSource.offset"]] }));
      setAll(this, o);
    }
  }
  params(ConstantSourceNode, "offset");
  idl(ConstantSourceNode);

  const waveOf = new WeakMap(), oscillators = ["sine", "square", "sawtooth", "triangle", "custom"];
  class PeriodicWave {
    constructor(context, options = undefined) {
      if (context === secret) { waveOf.set(this, options); return; }
      const [ctx, where, get] = begin("PeriodicWave", arguments, "PeriodicWaveOptions");
      const plain = get("disableNormalization", Boolean) ?? false, imag = get("imag", list(float)), real = get("real", list(float));
      waveOf.set(this, newWave(where, ctx, real ?? (imag ? imag.map(() => 0) : [0, 0]), imag ?? (real ? real.map(() => 0) : [0, 1]), plain));
    }
  }
  idl(PeriodicWave);
  const newWave = (where, ctx, real, imag, plain) => {
    const no = (why) => err("IndexSizeError", `${where}: ${why}`);
    if (real.length !== imag.length) throw no(`length of real array (${real.length}) and length of imaginary array (${imag.length}) must match.`);
    if (real.length < 2) throw no(below("length of the real array", real.length, 2));
    return audio("wave", stateOf(ctx).h, Float32Array.from(real), Float32Array.from(imag), plain);
  };

  class OscillatorNode extends AudioScheduledSourceNode {
    constructor(context, options = undefined) {
      const [ctx, where, get] = begin("OscillatorNode", arguments, "OscillatorOptions");
      const mix = nodeOptions(where, options), o = { detune: get("detune", float), frequency: get("frequency", float) };
      const wave = get("periodicWave", (v, bad) => { if (!is(PeriodicWave, v)) throw bad("Failed to convert value to 'PeriodicWave'."); return v; });
      const type = get("type", oneOf("OscillatorType", ...oscillators)) ?? "sine";
      if (type === "custom" && !wave) throw err("InvalidStateError", `${where}: A PeriodicWave must be specified if the type is set to "custom"`);
      super(secret, make(OscillatorNode, ctx, "oscillator", [wave ? 0 : oscillators.indexOf(type)], { inputs: 0, params: [["frequency", "Oscillator.frequency"], ["detune", "Oscillator.detune"]], type: wave ? "custom" : type }));
      if (wave) audio("oscillator wave", of(this).h, waveOf.get(wave));
      mixed(this, mix, where);
      setAll(this, o);
    }
    get type() { return of(this).type; }
    set type(v) {
      if (!oscillators.includes(v = String(v))) return;
      if (v === "custom") {
        if (of(this).type === v) return;
        throw err("InvalidStateError", `${setting("type", "OscillatorNode")}: 'type' cannot be set directly to 'custom'.  Use setPeriodicWave() to create a custom Oscillator type.`);
      }
      of(this).type = v;
      audio("oscillator type", of(this).h, oscillators.indexOf(v));
    }
    setPeriodicWave(periodicWave) {
      const where = call("setPeriodicWave", "OscillatorNode");
      want(arguments, 1, where);
      need(where, 1, PeriodicWave, periodicWave);
      of(this).type = "custom";
      audio("oscillator wave", of(this).h, waveOf.get(periodicWave));
    }
  }
  params(OscillatorNode, "frequency", "detune");
  idl(OscillatorNode);

  class AudioBufferSourceNode extends AudioScheduledSourceNode {
    constructor(context, options = undefined) {
      const [ctx, where, get] = begin("AudioBufferSourceNode", arguments, "AudioBufferSourceOptions");
      const buffer = get("buffer", aBuffer), detune = get("detune", float), loop = get("loop", Boolean), loopEnd = get("loopEnd", double), loopStart = get("loopStart", double), playbackRate = get("playbackRate", float);
      super(secret, make(AudioBufferSourceNode, ctx, "buffer source", [1, 0], {
        inputs: 0, params: [["playbackRate", "AudioBufferSource.playbackRate", { fixed: true, coarse: true }], ["detune", "AudioBufferSource.detune", { fixed: true, coarse: true }]],
        buffer: null, had: false, loop: loop ?? false, loopStart: loopStart ?? 0, loopEnd: loopEnd ?? 0,
      }));
      if (buffer !== undefined) setBuffer(this, buffer, where);
      setAll(this, { detune, playbackRate });
      loops(this);
    }
    get buffer() { return of(this).buffer; }
    set buffer(v) {
      const where = setting("buffer", "AudioBufferSourceNode");
      setBuffer(this, v === undefined ? null : aBuffer(v, saysOf(where)), where);
    }
    get loop() { return of(this).loop; }
    set loop(v) { of(this).loop = !!v; loops(this); }
    get loopStart() { return of(this).loopStart; }
    set loopStart(v) { of(this).loopStart = double(v, saysOf(setting("loopStart", "AudioBufferSourceNode"))); loops(this); }
    get loopEnd() { return of(this).loopEnd; }
    set loopEnd(v) { of(this).loopEnd = double(v, saysOf(setting("loopEnd", "AudioBufferSourceNode"))); loops(this); }
    start(when = 0, grainOffset = undefined, grainDuration = undefined) { starts(this, "AudioBufferSourceNode", arguments); }
  }
  const setBuffer = (node, buffer, where) => {
    const n = of(node);
    if (buffer && n.had) throw err("InvalidStateError", `${where}: Cannot set buffer to non-null after it has been already been set to a non-null buffer`);
    if (buffer) n.had = true;
    n.buffer = buffer;
    audio("source buffer", n.h, buffer ? inGraph(buffer) : null);
  };
  const loops = (node) => { const n = of(node); audio("loop", n.h, n.loop, n.loopStart, n.loopEnd); };
  params(AudioBufferSourceNode, "playbackRate", "detune");
  idl(AudioBufferSourceNode);

  // ---- Effects --------------------------------------------------------------
  // effect is what the constructors of the simple nodes do.
  const effect = (C, args, dict, read, then) => {
    const [ctx, where, get] = begin(C, args, dict);
    return [ctx, where, nodeOptions(where, args[1]), read(get)];
  };
  class GainNode extends AudioNode {
    constructor(context, options = undefined) {
      const [ctx, where, mix, o] = effect("GainNode", arguments, "GainOptions", (get) => ({ gain: get("gain", float) }));
      super(secret, make(GainNode, ctx, "gain", [1], { params: [["gain", "Gain.gain"]] }));
      mixed(this, mix, where);
      setAll(this, o);
    }
  }
  params(GainNode, "gain");
  idl(GainNode);

  class DelayNode extends AudioNode {
    constructor(context, options = undefined) {
      const [ctx, where, mix, o] = effect("DelayNode", arguments, "DelayOptions", (get) => ({ delayTime: get("delayTime", double), most: get("maxDelayTime", double) ?? 1 }));
      if (!(o.most > 0 && o.most < 180)) throw err("NotSupportedError", `${where}: ${outside("max delay time", o.most, 0, 180, "(", ")")}`);
      super(secret, make(DelayNode, ctx, "delay", [o.most, 0], { params: [["delayTime", "Delay.delayTime"]] }));
      mixed(this, mix, where);
      setAll(this, { delayTime: o.delayTime });
    }
  }
  params(DelayNode, "delayTime");
  idl(DelayNode);

  const filters = ["lowpass", "highpass", "bandpass", "lowshelf", "highshelf", "peaking", "notch", "allpass"];
  const response = (node, C, args) => {
    const where = call("getFrequencyResponse", C);
    want(args, 3, where);
    const [f, m, p] = [0, 1, 2].map((i) => floats(where, i + 1, args[i]));
    const len = (name, a) => { if (a.length !== f.length) throw err("InvalidAccessError", `${where}: ${outside(name + " length", a.length, f.length, f.length)}`); };
    len("magResponse", m);
    len("phaseResponse", p);
    if (f.length) { const [a, b] = audio("response", of(node).h, f); m.set(new Float32Array(a)); p.set(new Float32Array(b)); }
  };
  class BiquadFilterNode extends AudioNode {
    constructor(context, options = undefined) {
      const [ctx, where, mix, o] = effect("BiquadFilterNode", arguments, "BiquadFilterOptions", (get) => ({ Q: get("Q", float), detune: get("detune", float), frequency: get("frequency", float), gain: get("gain", float), type: get("type", oneOf("BiquadFilterType", ...filters)) ?? "lowpass" }));
      const { type, Q, detune, frequency, gain } = o;
      super(secret, make(BiquadFilterNode, ctx, "biquad", [filters.indexOf(type), 350, 0, 1, 0], { type, params: [["frequency", "BiquadFilter.frequency"], ["detune", "BiquadFilter.detune"], ["Q", "BiquadFilter.Q"], ["gain", "BiquadFilter.gain"]] }));
      mixed(this, mix, where);
      setAll(this, { Q, detune, frequency, gain });
    }
    get type() { return of(this).type; }
    set type(v) { if (filters.includes(v = String(v))) { of(this).type = v; audio("biquad type", of(this).h, filters.indexOf(v)); } }
    getFrequencyResponse(frequencyHz, magResponse, phaseResponse) { response(this, "BiquadFilterNode", arguments); }
  }
  params(BiquadFilterNode, "frequency", "detune", "Q", "gain");
  idl(BiquadFilterNode);

  class IIRFilterNode extends AudioNode {
    constructor(context, options) {
      const where = building("IIRFilterNode");
      want(arguments, 2, where);
      const [ctx, , mix, o] = effect("IIRFilterNode", arguments, "IIRFilterOptions", (get) => ({ back: get("feedback", list(double), true), on: get("feedforward", list(double), true) }));
      super(secret, make(IIRFilterNode, ctx, "iir", iir(where, o.on, o.back)));
      mixed(this, mix, where);
      if (!audio("stable", of(this).h)) console.warn(`Unstable IIRFilter with feedback coefficients: [${o.back.map(short).join(", ")}]`);
    }
    getFrequencyResponse(frequencyHz, magResponse, phaseResponse) { response(this, "IIRFilterNode", arguments); }
  }
  idl(IIRFilterNode);
  const iir = (where, on, back) => {
    for (const [name, a] of [["feedback", back], ["feedforward", on]]) if (!a.length || a.length > 20) throw err("NotSupportedError", `${where}: ${outside(`number of ${name} coefficients`, a.length, 1, 20)}`);
    if (!back[0]) throw err("InvalidStateError", `${where}: First feedback coefficient cannot be zero.`);
    if (!on.some((v) => v !== 0)) throw err("InvalidStateError", `${where}: At least one feedforward coefficient must be non-zero.`);
    return [Float64Array.from(on), Float64Array.from(back)];
  };

  class WaveShaperNode extends AudioNode {
    constructor(context, options = undefined) {
      const [ctx, where, mix, o] = effect("WaveShaperNode", arguments, "WaveShaperOptions", (get) => ({ curve: get("curve", list(float)), over: get("oversample", oneOf("OverSampleType", "none", "2x", "4x")) }));
      super(secret, make(WaveShaperNode, ctx, "shaper", [], { curve: null, over: "none" }));
      mixed(this, mix, where);
      if (o.curve) shape(this, Float32Array.from(o.curve), where);
      if (o.over) this.oversample = o.over;
    }
    get curve() { const c = of(this).curve; return c && c.slice(); }
    set curve(v) {
      const where = setting("curve", "WaveShaperNode");
      if (v !== null && v !== undefined && !(v instanceof Float32Array)) throw new TypeError(`${where}: Failed to convert value to 'Float32Array'.`);
      shape(this, v ?? null, where);
    }
    get oversample() { return of(this).over; }
    set oversample(v) { const i = ["none", "2x", "4x"].indexOf(v = String(v)); if (i >= 0) { of(this).over = v; audio("oversample", of(this).h, 1 << i); } }
  }
  const shape = (node, c, where) => {
    if (c && c.length === 1) throw err("InvalidAccessError", `${where}: ${below("curve length", 1, 2)}`);
    of(node).curve = c && c.length ? c.slice() : null;
    audio("curve", of(node).h, c || new Float32Array(0));
  };
  idl(WaveShaperNode);

  class StereoPannerNode extends AudioNode {
    constructor(context, options = undefined) {
      const [ctx, where, mix, o] = effect("StereoPannerNode", arguments, "StereoPannerOptions", (get) => ({ pan: get("pan", float) }));
      super(secret, make(StereoPannerNode, ctx, "stereo", [0], { mode: "clamped-max", rules: stereoRules("StereoPanner: 'max' is not allowed"), params: [["pan", "StereoPanner.pan"]] }));
      mixed(this, mix, where);
      setAll(this, o);
    }
  }
  params(StereoPannerNode, "pan");
  idl(StereoPannerNode);

  const fixed = (name, count) => ({
    count: (v) => (v === count ? null : ["InvalidStateError", `${name}: channelCount cannot be changed from ${count}`]),
    mode: (v) => (v === "explicit" ? null : ["InvalidStateError", `${name}: channelCountMode cannot be changed from 'explicit'`]),
    how: (v) => (v === "discrete" || name === "ChannelMerger" ? null : ["InvalidStateError", `${name}: channelInterpretation cannot be changed from 'discrete'`]),
  });
  class ChannelMergerNode extends AudioNode {
    constructor(context, options = undefined) {
      const [ctx, where, mix, n = 6] = effect("ChannelMergerNode", arguments, "ChannelMergerOptions", (get) => get("numberOfInputs", uint));
      if (!n || n > MOST) throw err("IndexSizeError", `${where}: ${outside("number of inputs", n, 1, MOST)}`);
      super(secret, make(ChannelMergerNode, ctx, "merger", [n], { inputs: n, count: 1, mode: "explicit", rules: fixed("ChannelMerger", 1) }));
      mixed(this, mix, where);
    }
  }
  idl(ChannelMergerNode);
  class ChannelSplitterNode extends AudioNode {
    constructor(context, options = undefined) {
      const [ctx, where, mix, n = 6] = effect("ChannelSplitterNode", arguments, "ChannelSplitterOptions", (get) => get("numberOfOutputs", uint));
      if (!n || n > MOST) throw err("IndexSizeError", `${where}: ${outside("number of outputs", n, 1, MOST)}`);
      super(secret, make(ChannelSplitterNode, ctx, "splitter", [n], { outputs: n, count: n, mode: "explicit", how: "discrete", rules: fixed("ChannelSplitter", n) }));
      mixed(this, mix, where);
    }
  }
  idl(ChannelSplitterNode);

  class ConvolverNode extends AudioNode {
    constructor(context, options = undefined) {
      const [ctx, where, mix, o] = effect("ConvolverNode", arguments, "ConvolverOptions", (get) => ({ buffer: get("buffer", aBuffer), plain: get("disableNormalization", Boolean) ?? false }));
      super(secret, make(ConvolverNode, ctx, "convolver", [], { mode: "clamped-max", rules: stereoRules("ConvolverNode: channelCountMode cannot be changed to 'max'"), buffer: null, normalize: !o.plain }));
      mixed(this, mix, where);
      if (o.buffer) respond(this, o.buffer, where);
    }
    get buffer() { return of(this).buffer; }
    set buffer(v) {
      const where = setting("buffer", "ConvolverNode");
      respond(this, v === undefined ? null : aBuffer(v, saysOf(where)), where);
    }
    get normalize() { return of(this).normalize; }
    set normalize(v) { of(this).normalize = !!v; }
  }
  const respond = (node, buffer, where) => {
    const n = of(node), no = (why) => err("NotSupportedError", `${where}: ${why}`), rate = stateOf(n.ctx).rate;
    if (buffer) {
      if (buffer.sampleRate !== rate) throw no(`The buffer sample rate of ${short(buffer.sampleRate)} does not match the context rate of ${short(rate)} Hz.`);
      const c = buffer.numberOfChannels;
      if (c !== 1 && c !== 2 && c !== 4) throw no(`The buffer must have 1, 2, or 4 channels, not ${c}`);
    }
    n.buffer = buffer;
    audio("impulse", n.h, buffer && inGraph(buffer), n.normalize);
  };
  idl(ConvolverNode);

  class DynamicsCompressorNode extends AudioNode {
    constructor(context, options = undefined) {
      const [ctx, where, mix, o] = effect("DynamicsCompressorNode", arguments, "DynamicsCompressorOptions", (get) => ({ attack: get("attack", float), knee: get("knee", float), ratio: get("ratio", float), release: get("release", float), threshold: get("threshold", float) }));
      const how = { fixed: true, coarse: true };
      super(secret, make(DynamicsCompressorNode, ctx, "compressor", [-24, 30, 12, 0.003, 0.25], { mode: "clamped-max", rules: stereoRules("The provided value 'max' is not an allowed value for ChannelCountMode"), params: ["threshold", "knee", "ratio", "attack", "release"].map((k) => [k, "DynamicsCompressor." + k, how]) }));
      mixed(this, mix, where);
      setAll(this, o);
    }
    get reduction() { return audio("reduction", of(this).h); }
  }
  params(DynamicsCompressorNode, "threshold", "knee", "ratio", "attack", "release");
  idl(DynamicsCompressorNode);

  class AnalyserNode extends AudioNode {
    constructor(context, options = undefined) {
      const [ctx, where, mix, o] = effect("AnalyserNode", arguments, "AnalyserOptions", (get) => ({ size: get("fftSize", uint) ?? 2048, high: get("maxDecibels", double) ?? -30, low: get("minDecibels", double) ?? -100, smooth: get("smoothingTimeConstant", double) ?? 0.8 }));
      super(secret, make(AnalyserNode, ctx, "analyser", [], { size: 2048, low: -100, high: -30, smooth: 0.8 }));
      mixed(this, mix, where);
      sizeOf(this, o.size, where);
      if (o.low >= o.high) throw err("IndexSizeError", `${where}: maxDecibels (${short(o.high)}) must be greater than or equal to minDecibels (${short(o.low)}).`);
      Object.assign(of(this), { low: o.low, high: o.high });
      smoothing(this, o.smooth, where);
    }
    get fftSize() { return of(this).size; }
    set fftSize(v) { sizeOf(this, uint(v), setting("fftSize", "AnalyserNode")); }
    get frequencyBinCount() { return of(this).size / 2; }
    get minDecibels() { return of(this).low; }
    set minDecibels(v) {
      const where = setting("minDecibels", "AnalyserNode"), n = of(this);
      v = double(v, saysOf(where));
      if (!(v < n.high)) throw err("IndexSizeError", `${where}: ${above("minDecibels", v, n.high)}`);
      n.low = v;
      analysis(n);
    }
    get maxDecibels() { return of(this).high; }
    set maxDecibels(v) {
      const where = setting("maxDecibels", "AnalyserNode"), n = of(this);
      v = double(v, saysOf(where));
      if (!(v > n.low)) throw err("IndexSizeError", `${where}: ${below("maxDecibels", v, n.low)}`);
      n.high = v;
      analysis(n);
    }
    get smoothingTimeConstant() { return of(this).smooth; }
    set smoothingTimeConstant(v) { const where = setting("smoothingTimeConstant", "AnalyserNode"); smoothing(this, double(v, saysOf(where)), where); }
    getFloatFrequencyData(array) { analysed(this, "getFloatFrequencyData", arguments, Float32Array); }
    getByteFrequencyData(array) { analysed(this, "getByteFrequencyData", arguments, Uint8Array); }
    getFloatTimeDomainData(array) { analysed(this, "getFloatTimeDomainData", arguments, Float32Array); }
    getByteTimeDomainData(array) { analysed(this, "getByteTimeDomainData", arguments, Uint8Array); }
  }
  const analysis = (n) => audio("analyser", n.h, n.size, n.low, n.high, n.smooth);
  const sizeOf = (node, v, where) => {
    if (v < 32 || v > 32768) throw err("IndexSizeError", `${where}: ${outside("FFT size", v, 32, 32768)}`);
    if (v & (v - 1)) throw err("IndexSizeError", `${where}: The value provided (${v}) is not a power of two.`);
    of(node).size = v;
    analysis(of(node));
  };
  const smoothing = (node, v, where) => {
    if (!(v >= 0 && v <= 1)) throw err("IndexSizeError", `${where}: ${outside("smoothing value", v, 0, 1)}`);
    of(node).smooth = v;
    analysis(of(node));
  };
  const analysed = (node, name, args, T) => {
    const where = call(name, "AnalyserNode"), n = of(node);
    want(args, 1, where);
    const a = floats(where, 1, args[0], T), got = new T(audio(name, n.h, Math.min(a.length, name.includes("Time") ? n.size : n.size / 2)));
    a.set(got);
  };
  idl(AnalyserNode);

  const models = ["linear", "inverse", "exponential"], xyz = (name) => ["X", "Y", "Z"].map((k) => name + k);
  class PannerNode extends AudioNode {
    constructor(context, options = undefined) {
      const [ctx, where, mix, o] = effect("PannerNode", arguments, "PannerOptions", (get) => {
        const r = {};
        for (const k of ["coneInnerAngle", "coneOuterAngle", "coneOuterGain"]) r[k] = get(k, double);
        r.distanceModel = get("distanceModel", oneOf("DistanceModelType", ...models));
        r.maxDistance = get("maxDistance", double);
        for (const k of xyz("orientation")) r[k] = get(k, float);
        r.panningModel = get("panningModel", oneOf("PanningModelType", "equalpower", "HRTF"));
        for (const k of xyz("position")) r[k] = get(k, float);
        for (const k of ["refDistance", "rolloffFactor"]) r[k] = get(k, double);
        return r;
      });
      const names = [...xyz("position"), ...xyz("orientation")];
      super(secret, make(PannerNode, ctx, "panner", [], { mode: "clamped-max", rules: stereoRules("Panner: 'max' is not allowed"), params: names.map((k) => [k, "Panner." + k]), panningModel: "equalpower", distanceModel: "inverse", refDistance: 1, maxDistance: 10000, rolloffFactor: 1, coneInnerAngle: 360, coneOuterAngle: 360, coneOuterGain: 0 }));
      mixed(this, mix, where);
      for (const k of ["panningModel", "distanceModel", "refDistance", "maxDistance", "rolloffFactor", "coneInnerAngle", "coneOuterAngle", "coneOuterGain"]) if (o[k] !== undefined) placing(this, k, o[k], where);
      setAll(this, Object.fromEntries(names.map((k) => [k, o[k]])));
    }
    get panningModel() { return of(this).panningModel; }
    set panningModel(v) { if (["equalpower", "HRTF"].includes(v = String(v))) placing(this, "panningModel", v); }
    get distanceModel() { return of(this).distanceModel; }
    set distanceModel(v) { if (models.includes(v = String(v))) placing(this, "distanceModel", v); }
    setPosition(x, y, z) { place(this, "setPosition", "PannerNode", arguments, xyz("position")); }
    setOrientation(x, y, z) { place(this, "setOrientation", "PannerNode", arguments, xyz("orientation")); }
  }
  const place = (o, name, C, args, names, from = of(o)) => {
    const where = call(name, C);
    want(args, names.length, where);
    const v = names.map((_, i) => float(args[i], saysOf(where)));
    names.forEach((k, i) => done(where, audio("set", paramOf(from[k]).h, v[i], true)));
  };
  const placing = (node, k, v, where) => {
    const n = of(node), low = (bad) => { if (bad) throw new RangeError(`${where}: ${below(k, v, 0)}`); };
    if (k === "refDistance" || k === "rolloffFactor") low(v < 0);
    if (k === "maxDistance") low(v <= 0);
    if (k === "coneOuterGain" && !(v >= 0 && v <= 1)) throw err("InvalidStateError", `${where}: ${outside(k, v, 0, 1)}`);
    n[k] = v;
    audio("panner", n.h, n.panningModel === "HRTF", models.indexOf(n.distanceModel), n.refDistance, n.maxDistance, n.rolloffFactor, n.coneInnerAngle, n.coneOuterAngle, n.coneOuterGain);
  };
  for (const k of ["refDistance", "maxDistance", "rolloffFactor", "coneInnerAngle", "coneOuterAngle", "coneOuterGain"]) {
    const where = setting(k, "PannerNode"), d = { get [k]() { return of(this)[k]; }, set [k](v) { placing(this, k, double(v, saysOf(where)), where); } };
    Object.defineProperty(PannerNode.prototype, k, Object.getOwnPropertyDescriptor(d, k));
  }
  params(PannerNode, ...xyz("position"), ...xyz("orientation"));
  idl(PannerNode);

  const listeners = new WeakMap(), listenerOf = found(listeners), hearing = [...xyz("position"), ...xyz("forward"), ...xyz("up")];
  class AudioListener {
    constructor() {
      if (arguments[0] !== secret) throw new TypeError(`${building("AudioListener")}: Illegal constructor`);
      const ctx = arguments[1], h = stateOf(ctx).h;
      listeners.set(this, Object.fromEntries(hearing.map((k, i) => [k, newParam(ctx, audio("listener", h, i), "AudioListener." + k)])));
    }
    setPosition(x, y, z) { place(this, "setPosition", "AudioListener", arguments, hearing.slice(0, 3), listenerOf(this)); }
    setOrientation(x, y, z, xUp, yUp, zUp) { place(this, "setOrientation", "AudioListener", arguments, hearing.slice(3), listenerOf(this)); }
  }
  getters(AudioListener, listenerOf, ...hearing);
  idl(AudioListener);

  // ---- ScriptProcessorNode --------------------------------------------------
  const eventOf = new WeakMap();
  class AudioProcessingEvent extends Event {
    constructor(type, eventInitDict) {
      const where = building("AudioProcessingEvent");
      want(arguments, 2, where);
      const get = reader(where, eventInitDict, "AudioProcessingEventInit"), aSound = (v, bad) => { if (is(AudioBuffer, v)) return v; throw bad("Failed to convert value to 'AudioBuffer'."); };
      const inputBuffer = get("inputBuffer", aSound, true), outputBuffer = get("outputBuffer", aSound, true), playbackTime = get("playbackTime", double, true);
      super(type, eventInitDict);
      eventOf.set(this, { inputBuffer, outputBuffer, playbackTime });
    }
    get playbackTime() { return eventOf.get(this).playbackTime; }
    get inputBuffer() { return eventOf.get(this).inputBuffer; }
    get outputBuffer() { return eventOf.get(this).outputBuffer; }
  }
  idl(AudioProcessingEvent);
  class ScriptProcessorNode extends AudioNode {
    constructor() {
      if (arguments[0] !== secret) throw new TypeError(`${building("ScriptProcessorNode")}: Illegal constructor`);
      const [, ctx, size, ins, outs] = arguments;
      super(secret, make(ScriptProcessorNode, ctx, "script", [size, ins, outs], {
        size, ins, outs, mute: !outs, count: ins, mode: "explicit",
        rules: { ...plainRules, count: (v) => (v === ins ? null : ["NotSupportedError", `channelCount cannot be changed from ${ins} to ${v}`]), mode: (v) => (v === "explicit" ? null : ["NotSupportedError", `channelCountMode cannot be changed from 'explicit' to '${v}'`]) },
      }));
      audio("script node", of(this).h, this);
    }
    get bufferSize() { return of(this).size; }
  }
  idl(ScriptProcessorNode);
  defineHandlers(ScriptProcessorNode.prototype, ["onaudioprocess"]);
  const reuse = (n, key, channels, rate) => {
    const b = n[key] && bufferOf(n[key]);
    if (!channels) return null;
    if (!b || b.data.some((a) => a.length !== n.size)) n[key] = new AudioBuffer({ numberOfChannels: channels, length: n.size, sampleRate: rate });
    return n[key];
  };
  const process = (node, time, ...heard) => {
    const n = of(node), { rate } = stateOf(n.ctx), had = n.output;
    const input = reuse(n, "input", n.ins, rate), output = reuse(n, "output", n.outs, rate);
    heard.forEach((b, i) => bufferOf(input).data[i].set(new Float32Array(b)));
    if (output && output === had) for (const a of bufferOf(output).data) a.fill(0);
    const e = new Event("audioprocess");
    Object.setPrototypeOf(e, AudioProcessingEvent.prototype);
    eventOf.set(e, { inputBuffer: input, outputBuffer: output, playbackTime: time });
    dispatch(node, e);
    return output ? bufferOf(output).data : [];
  };

  // ---- Contexts -------------------------------------------------------------
  const contexts = new WeakMap(), stateOf = (c) => { const s = contexts.get(c); if (!s) throw new TypeError("Illegal invocation"); return s; };
  class BaseAudioContext extends EventTarget {
    constructor() {
      if (arguments[0] !== secret) throw new TypeError(`${building(new.target?.name || "BaseAudioContext")}: Illegal constructor`);
      super();
      const [, rate, channels, live] = arguments, h = audio("context", rate, channels, live);
      const s = { h, rate, state: "suspended", live, processors: new Map(), ready: false };
      contexts.set(this, s);
      s.destination = new AudioDestinationNode(secret, this, audio("destination", h), channels, live);
      s.listener = new AudioListener(secret, this);
      s.worklet = new AudioWorklet(secret, this);
      audio("context is", h, this);
      if (audio("watched", null)) audio("made", h, of(s.destination).h, "AudioDestinationNode", 1, 0, channels, "explicit", "speakers", ...forTools(hearing.map((k) => listenerOf(s.listener)[k])));
    }
    get destination() { return stateOf(this).destination; }
    get sampleRate() { return stateOf(this).rate; }
    get currentTime() { return audio("time", stateOf(this).h); }
    get listener() { return stateOf(this).listener; }
    get state() { return stateOf(this).state; }
    get renderQuantumSize() { stateOf(this); return 128; }
    get audioWorklet() { return stateOf(this).worklet; }
    createAnalyser() { return created(this, "createAnalyser", AnalyserNode); }
    createBiquadFilter() { return created(this, "createBiquadFilter", BiquadFilterNode); }
    createBuffer(numberOfChannels, numberOfFrames, sampleRate) {
      const where = call("createBuffer", "BaseAudioContext");
      stateOf(this);
      want(arguments, 3, where);
      const channels = uint(numberOfChannels), length = uint(numberOfFrames), rate = float(sampleRate, saysOf(where));
      return new AudioBuffer(secret, newBuffer(where, channels, length, rate));
    }
    createBufferSource() { return created(this, "createBufferSource", AudioBufferSourceNode); }
    createChannelMerger(numberOfInputs = undefined) { return created(this, "createChannelMerger", ChannelMergerNode, numberOfInputs === undefined ? {} : { numberOfInputs }); }
    createChannelSplitter(numberOfOutputs = undefined) { return created(this, "createChannelSplitter", ChannelSplitterNode, numberOfOutputs === undefined ? {} : { numberOfOutputs }); }
    createConstantSource() { return created(this, "createConstantSource", ConstantSourceNode); }
    createConvolver() { return created(this, "createConvolver", ConvolverNode); }
    createDelay(maxDelayTime = undefined) {
      if (maxDelayTime !== undefined) maxDelayTime = double(maxDelayTime, saysOf(call("createDelay", "BaseAudioContext")));
      return created(this, "createDelay", DelayNode, { maxDelayTime });
    }
    createDynamicsCompressor() { return created(this, "createDynamicsCompressor", DynamicsCompressorNode); }
    createGain() { return created(this, "createGain", GainNode); }
    createIIRFilter(feedForward, feedBack) {
      const where = call("createIIRFilter", "BaseAudioContext");
      want(arguments, 2, where);
      const feedforward = list(double)(feedForward, saysOf(where)), feedback = list(double)(feedBack, saysOf(where));
      return created(this, "createIIRFilter", IIRFilterNode, { feedforward, feedback });
    }
    createOscillator() { return created(this, "createOscillator", OscillatorNode); }
    createPanner() { return created(this, "createPanner", PannerNode); }
    createPeriodicWave(real, imag, constraints = undefined) {
      const where = call("createPeriodicWave", "BaseAudioContext");
      stateOf(this);
      want(arguments, 2, where);
      const re = list(float)(real, saysOf(where)), im = list(float)(imag, saysOf(where));
      return new PeriodicWave(secret, newWave(where, this, re, im, reader(where, constraints, "PeriodicWaveConstraints")("disableNormalization", Boolean) ?? false));
    }
    createScriptProcessor(bufferSize = 0, numberOfInputChannels = 2, numberOfOutputChannels = 2) {
      const where = call("createScriptProcessor", "BaseAudioContext"), no = (why) => err("IndexSizeError", `${where}: ${why}`), s = stateOf(this);
      let size = uint(bufferSize);
      const ins = uint(numberOfInputChannels), outs = uint(numberOfOutputChannels);
      if (!ins && !outs) throw no("number of input channels and output channels cannot both be zero.");
      if (ins > MOST) throw no(`number of input channels (${ins}) exceeds maximum (${MOST}).`);
      if (outs > MOST) throw no(`number of output channels (${outs}) exceeds maximum (${MOST}).`);
      if (!size) size = s.live ? 2048 : 256;
      else if (size < 256 || size > 16384 || size & (size - 1)) throw no(`buffer size (${size}) must be 0 or a power of two between 256 and 16384.`);
      console.warn("The ScriptProcessorNode is deprecated. Use AudioWorkletNode instead. (https://bit.ly/audio-worklet)");
      return new ScriptProcessorNode(secret, this, size, ins, outs);
    }
    createStereoPanner() { return created(this, "createStereoPanner", StereoPannerNode); }
    createWaveShaper() { return created(this, "createWaveShaper", WaveShaperNode); }
    async decodeAudioData(audioData, successCallback = undefined, errorCallback = undefined) {
      const where = call("decodeAudioData", "BaseAudioContext"), s = stateOf(this);
      want(arguments, 1, where);
      if (Object.prototype.toString.call(audioData) !== "[object ArrayBuffer]") throw new TypeError(`${where}: parameter 1 is not of type 'ArrayBuffer'.`);
      for (const [i, f] of [[2, successCallback], [3, errorCallback]]) if (f !== undefined && f !== null && typeof f !== "function") throw new TypeError(`${where}: parameter ${i} is not a function.`);
      const report = (f, v) => { try { f.call(this, v); } catch (e) { g.reportError(e); } };
      if (audioData.detached) {
        const e = err("DataCloneError", "Cannot decode detached ArrayBuffer");
        if (errorCallback) report(errorCallback, e);
        throw e;
      }
      return new Promise((yes, no) => {
        const id = ++lastDecode;
        decodes.set(id, (h, rate, ...data) => {
          if (!h) {
            const e = err("EncodingError", "Unable to decode audio data");
            no(e);
            if (errorCallback) report(errorCallback, e);
            return;
          }
          const b = bufferFrom(data.map((d) => new Float32Array(d)), rate, h);
          yes(b);
          if (successCallback) report(successCallback, b);
        });
        audio("decode", s.h, id, audioData.transfer());
      });
    }
  }
  const decodes = new Map();
  let lastDecode = 0;
  // created makes a node with the errors of the context's method.
  const created = (ctx, name, C, options = {}) => {
    stateOf(ctx);
    try { return new C(ctx, options); } catch (e) {
      const from = building(C.name);
      if (!String(e.message).startsWith(from)) throw e;
      const m = call(name, "BaseAudioContext") + e.message.slice(from.length);
      throw e instanceof DOMException ? err(e.name, m) : new e.constructor(m);
    }
  };
  const worklets = new WeakMap(), workletOf = found(worklets); // {ctx, port}
  const adds = new Map(); // what waits for a script: [yes, no, ctx], so that the context stays
  let lastAdd = 0;
  class Worklet {
    constructor() { if (arguments[0] !== secret) throw new TypeError(`${building(new.target?.name || "Worklet")}: Illegal constructor`); }
    addModule(moduleURL, options = undefined) {
      try {
        const where = call("addModule", "Worklet"), { ctx } = workletOf(this);
        want(arguments, 1, where);
        reader(where, options, "WorkletOptions")("credentials", oneOf("RequestCredentials", "omit", "same-origin", "include"));
        let u;
        try { u = new URL(String(moduleURL), document.baseURI); } catch (_) { throw err("SyntaxError", `'${moduleURL}' is not a valid URL.`); }
        portOf(this, true);
        return new Promise((yes, no) => { adds.set(++lastAdd, [yes, no, ctx]); audio("worklet add", stateOf(ctx).h, lastAdd, u.href); });
      } catch (e) { return Promise.reject(e); }
    }
  }
  // portOf is the worklet's port. begun: the other end goes to its scripts.
  const portOf = (worklet, begun) => {
    const w = workletOf(worklet);
    if (!w.port) { const { port1, port2 } = new MessageChannel(); w.port = port1; w.other = port2; }
    if (begun && w.other) { audio("worklet port", stateOf(w.ctx).h, leave(w.other)); w.other = null; }
    return w.port;
  };
  class AudioWorklet extends Worklet {
    constructor() { super(arguments[0]); worklets.set(this, { ctx: arguments[1], port: null, other: null }); }
    get port() { return portOf(this, false); }
  }
  idl(Worklet);
  idl(AudioWorklet);

  const maps = new WeakMap(), mapOf = found(maps);
  class AudioParamMap {
    constructor() {
      if (arguments[0] !== secret) throw new TypeError(`${building("AudioParamMap")}: Illegal constructor`);
      maps.set(this, arguments[1]);
    }
    get size() { return mapOf(this).size; }
    entries() { return walk(mapOf(this).entries()); }
    forEach(callback, thisArg = undefined) {
      const m = mapOf(this), where = call("forEach", "AudioParamMap");
      want(arguments, 1, where);
      if (typeof callback !== "function") throw new TypeError(`${where}: parameter 1 is not of type 'Function'.`);
      m.forEach((v, k) => { callback.call(thisArg, v, k, this); });
    }
    get(key) { want(arguments, 1, call("get", "AudioParamMap")); return mapOf(this).get(String(key)); }
    has(key) { want(arguments, 1, call("has", "AudioParamMap")); return mapOf(this).has(String(key)); }
    keys() { return walk(mapOf(this).keys()); }
    values() { return walk(mapOf(this).values()); }
  }
  const walks = new WeakMap(), walkProto = Object.create(Object.getPrototypeOf(Object.getPrototypeOf([][Symbol.iterator]())), {
    next: { value: { next() { return found(walks)(this).next(); } }.next, writable: true, enumerable: true, configurable: true },
    [Symbol.toStringTag]: { value: "AudioParamMap Iterator", configurable: true },
  });
  const walk = (it) => { const o = Object.create(walkProto); walks.set(o, it); return o; };
  idl(AudioParamMap);
  Object.defineProperty(AudioParamMap.prototype, Symbol.iterator, { value: AudioParamMap.prototype.entries, writable: true, configurable: true });

  const record = (v, bad) => {
    if (v === null || typeof v !== "object" && typeof v !== "function") throw bad("Only objects can be converted to record<K,V> types");
    return Object.fromEntries(Object.keys(v).map((k) => [k, double(v[k], bad)]));
  };
  class AudioWorkletNode extends AudioNode {
    constructor(context, name, options = {}) {
      const where = building("AudioWorkletNode"), no = (kind, why) => err(kind, `${where}: ${why}`);
      want(arguments, 2, where);
      need(where, 1, BaseAudioContext, context);
      name = String(name);
      const get = reader(where, options, "AudioWorkletNodeOptions"), mix = nodeOptions(where, options);
      const inputs = get("numberOfInputs", uint) ?? 1, outputs = get("numberOfOutputs", uint) ?? 1, sizes = get("outputChannelCount", list(uint));
      const values = get("parameterData", record);
      const more = get("processorOptions", (v, bad) => { if (v === null || typeof v !== "object" && typeof v !== "function") throw bad("Failed to convert value to 'object'."); return v; });
      if (!inputs && !outputs) throw no("NotSupportedError", "AudioWorkletNode cannot be created: Number of inputs and number of outputs cannot be both zero.");
      if (sizes) {
        if (sizes.length !== outputs) throw no("IndexSizeError", `AudioWorkletNode cannot be created: Length of specified 'outputChannelCount' (${sizes.length}) does not match the given number of outputs (${outputs}).`);
        for (const n of sizes) if (n < 1 || n > MOST) throw no("NotSupportedError", outside("channel count", n, 1, MOST));
      }
      const s = stateOf(context), known = s.processors.get(name);
      if (!s.ready) throw no("InvalidStateError", "AudioWorkletNode cannot be created: AudioWorklet does not have a valid AudioWorkletGlobalScope. Load a script via audioWorklet.addModule() first.");
      if (!known) throw no("InvalidStateError", `AudioWorkletNode cannot be created: The node name '${name}' is not defined in AudioWorkletGlobalScope.`);
      if (inputs > 1e4 || outputs > 1e4) throw no("NotSupportedError", "AudioWorkletNode cannot be created.");
      super(secret, make(AudioWorkletNode, context, "worklet", [inputs, outputs, sizes ? Float64Array.from(sizes) : null, Float64Array.from(known.flatMap((o) => [o.first, o.low, o.high]))], { inputs, outputs, late: true }));
      const n = of(this), map = new Map();
      known.forEach((o, i) => {
        const p = newParam(context, audio("param", n.h, i), `AudioWorkletNode("${name}").${o.name}`), h = paramOf(p).h;
        if (o.how === "k-rate") p.automationRate = o.how;
        if (values && Object.hasOwn(values, o.name)) audio("set", h, Math.fround(values[o.name]), false);
        map.set(o.name, p);
      });
      n.parameters = new AudioParamMap(secret, map);
      if (audio("watched", null)) shown(n, [...map.values()]);
      mixed(this, mix, where);
      const given = {};
      for (const [k, v] of Object.entries({ channelCount: mix.count, channelCountMode: mix.mode, channelInterpretation: mix.how, numberOfInputs: inputs, numberOfOutputs: outputs, outputChannelCount: sizes, parameterData: values, processorOptions: more })) if (v !== undefined) given[k] = v;
      const packed = pack(where + ": ", given), { port1, port2 } = new MessageChannel();
      n.port = port1;
      audio("worklet node", n.h, this, name, leave(port2), packed);
    }
    get parameters() { return of(this).parameters; }
    get port() { return of(this).port; }
  }
  idl(AudioWorkletNode);
  defineHandlers(AudioWorkletNode.prototype, ["onprocessorerror"]);
  idl(BaseAudioContext);
  defineHandlers(BaseAudioContext.prototype, ["onstatechange"]);
  const becomes = (ctx, state) => {
    const s = stateOf(ctx);
    if (s.state === state || s.state === "closed") return;
    s.state = state;
    audio("state", s.h, state);
    task(() => dispatch(ctx, new Event("statechange")));
  };

  // ---- OfflineAudioContext --------------------------------------------------
  class OfflineAudioCompletionEvent extends Event {
    constructor(type, eventInitDict) {
      const where = building("OfflineAudioCompletionEvent");
      want(arguments, 2, where);
      const renderedBuffer = reader(where, eventInitDict, "OfflineAudioCompletionEventInit")("renderedBuffer", (v, bad) => { if (is(AudioBuffer, v)) return v; throw bad("Failed to convert value to 'AudioBuffer'."); }, true);
      super(type, eventInitDict);
      eventOf.set(this, { renderedBuffer });
    }
    get renderedBuffer() { return eventOf.get(this).renderedBuffer; }
  }
  idl(OfflineAudioCompletionEvent);
  // A graph always renders 128 frames at a time, whatever the hint.
  const quantumHint = (where, get, rate = FASTEST) => {
    const v = get("renderSizeHint", (v, bad) => (typeof v === "string" ? oneOf("AudioContextRenderSizeCategory", "default", "hardware")(v, bad) : uint(v)));
    if (typeof v === "number" && !(v >= 1 && v <= 6 * rate)) throw err("NotSupportedError", `${where}: ${outside("renderSizeHint", v, 1, Math.floor(6 * rate))}`);
  };
  const goingAway = (name) => err(name, "Audio context is going away");
  class OfflineAudioContext extends BaseAudioContext {
    constructor(numberOfChannels, numberOfFrames, sampleRate) {
      const where = building("OfflineAudioContext"), no = (why) => err("NotSupportedError", `${where}: ${why}`);
      want(arguments, 1, where);
      let channels, length, rate;
      if (arguments.length < 3) {
        if (arguments.length === 2 || typeof numberOfChannels !== "object" && typeof numberOfChannels !== "function" && numberOfChannels !== undefined) throw new TypeError(`${where}: ${arguments.length === 2 ? "Overload resolution failed." : "The provided value is not of type 'OfflineAudioContextOptions'."}`);
        const get = reader(where, numberOfChannels, "OfflineAudioContextOptions");
        length = get("length", (v) => (v === null ? null : uint(v))) ?? null;
        channels = get("numberOfChannels", uint) ?? 1;
        rate = get("sampleRate", float, true);
        quantumHint(where, get, rate);
      } else [channels, length, rate] = [uint(numberOfChannels), uint(numberOfFrames), float(sampleRate, saysOf(where))];
      if (length === 0) throw no(below("number of frames", length, 1));
      if (!channels || channels > MOST) throw no(outside("number of channels", channels, 1, MOST));
      if (!(rate >= SLOWEST && rate <= FASTEST)) throw no(outside("sampleRate", rate, SLOWEST, FASTEST));
      super(secret, rate, channels, false);
      Object.assign(stateOf(this), { length, channels, given: 0, waits: [], stops: new Map(), started: false });
    }
    get length() { return stateOf(this).length; }
    startRendering(chunkSize = undefined) {
      return trying(() => {
        const s = stateOf(this), no = (name, why) => err(name, `${call("startRendering", "OfflineAudioContext")}: ${why}`);
        const chunk = arguments.length && chunkSize !== null ? uint(chunkSize) : null;
        if (s.state === "closed") throw no("InvalidStateError", "cannot call startRendering on an OfflineAudioContext in a stopped state.");
        if (s.length !== null && s.given >= s.length) throw no("InvalidStateError", "cannot call startRendering on an OfflineAudioContext that has already rendered all frames.");
        if (chunk === 0) throw no("NotSupportedError", "The requested chunk size cannot be zero.");
        let size = chunk ?? (s.length === null ? 128 : s.length - s.given);
        if (chunk !== null) size = Math.ceil(size / 128) * 128;
        if (s.length !== null) size = Math.min(size, s.length - s.given);
        if (size > 0xffffffff) throw no("NotSupportedError", "The requested chunk size is too large.");
        s.given += size;
        return new Promise((yes, fail) => {
          s.waits.push({ yes, fail, size });
          if (s.waits.length > 1) return;
          s.started = true;
          becomes(this, "running");
          audio("render", s.h, size);
        });
      });
    }
    suspend(suspendTime) {
      return trying(() => {
        const where = call("suspend", "OfflineAudioContext"), s = stateOf(this), no = (why) => err("InvalidStateError", `${where}: ${why}`);
        want(arguments, 1, where);
        const when = double(suspendTime, saysOf(where));
        if (s.state === "closed") throw no("the rendering is already finished");
        if (when < 0) throw no(`negative suspend time (${short(when)}) is not allowed`);
        if (s.length !== null && s.length / s.rate <= when) throw no(`cannot schedule a suspend at ${when} seconds because it is greater than or equal to the total render duration of ${s.length} frames (${Math.fround(s.length / s.rate)} seconds)`);
        const frame = Math.ceil(Math.trunc(when * s.rate) / 128) * 128;
        if (!(frame < 2 ** 53)) throw no(`suspend time (${short(when)}) is out of range`);
        const now = audio("frame", s.h), most = s.length ?? Infinity;
        if (frame < now) throw no(`suspend(${short(when)}) failed to suspend at frame ${frame} because it is earlier than the current frame of ${Math.min(now, most)} (${short(Math.min(now, most) / s.rate)} seconds)`);
        if (s.stops.has(frame)) throw no(`cannot schedule more than one suspend at frame ${frame} (${short(when)} seconds)`);
        return new Promise((yes, fail) => { s.stops.set(frame, { yes, fail }); audio("suspend at", s.h, frame); });
      });
    }
    resume() {
      return trying(() => {
        const s = stateOf(this), no = (why) => err("InvalidStateError", `${call("resume", "OfflineAudioContext")}: ${why}`);
        if (s.state === "closed") throw no(s.started ? "cannot resume a closed offline context" : "cannot resume an offline context that has not started");
        if (!s.started) throw no("cannot resume an offline context that has not started");
        if (s.state !== "running") { becomes(this, "running"); audio("go on", s.h); }
      });
    }
    close() {
      return trying(() => {
        const s = stateOf(this);
        if (s.state === "closed") throw err("InvalidStateError", `${call("close", "OfflineAudioContext")}: cannot close a closed offline context`);
        return new Promise((yes) => {
          audio("end", s.h);
          task(() => {
            s.started = false;
            becomes(this, "closed");
            for (const w of s.waits.splice(0)) w.fail(goingAway("AbortError"));
            for (const w of s.stops.values()) w.fail(goingAway("InvalidStateError"));
            s.stops.clear();
            yes();
          });
        });
      });
    }
  }
  const trying = (f) => { try { return Promise.resolve(f()); } catch (e) { return Promise.reject(e); } };
  idl(OfflineAudioContext);
  defineHandlers(OfflineAudioContext.prototype, ["oncomplete"]);
  const rendered = (ctx, h, ...data) => {
    const s = stateOf(ctx);
    if (s.state === "closed") return;
    const b = bufferFrom(data.map((d) => new Float32Array(d)), s.rate, h);
    s.waits.shift().yes(b);
    if (s.waits.length) { audio("render", s.h, s.waits[0].size); return; }
    if (s.length === null || s.given < s.length) return;
    s.started = false;
    becomes(ctx, "closed");
    const e = new Event("complete", {bubbles: true});
    Object.setPrototypeOf(e, OfflineAudioCompletionEvent.prototype);
    eventOf.set(e, { renderedBuffer: b });
    dispatch(ctx, e);
  };

  // ---- AudioContext ---------------------------------------------------------
  // An AudioContext runs from the start if the page may play sound by itself
  // (autoplay.go). If not it is suspended until resume(), or the start of a
  // source, after the user has used the page: blink's audio_context.cc.
  const maySound = () => { const a = host("windowActive"); return !a || a.sound !== 0; };
  const barred = (s) => { if (s.held && maySound()) s.held = false; return s.held; };
  const warnBarred = () => console.warn("The AudioContext was not allowed to start. It must be resumed (or created) after a user gesture on the page. https://developer.chrome.com/blog/autoplay/#web_audio");
  const runs = (c) => {
    becomes(c, "running");
    for (const [ok] of stateOf(c).waits.splice(0)) ok();
  };
  const closed = (what) => Promise.reject(err("InvalidStateError", `Cannot ${what} a closed AudioContext.`));
  const sinkOf = (v, bad) => {
    if (typeof v !== "object" && typeof v !== "function" || v === null) return String(v);
    const type = v.type;
    if (type === undefined) throw bad("Failed to read the 'type' property from 'AudioSinkOptions': Required member is undefined.");
    return new AudioSinkInfo(secret, oneOf("AudioSinkType", "none")(type, (why) => bad("Failed to read the 'type' property from 'AudioSinkOptions': " + why)));
  };
  class AudioSinkInfo {
    #type;
    constructor() { if (arguments[0] !== secret) throw new TypeError(`${building("AudioSinkInfo")}: Illegal constructor`); this.#type = arguments[1]; }
    get type() { return this.#type; }
  }
  idl(AudioSinkInfo);
  class AudioPlaybackStats {
    #ctx; #from = 0;
    constructor() { if (arguments[0] !== secret) throw new TypeError(`${building("AudioPlaybackStats")}: Illegal constructor`); this.#ctx = arguments[1]; }
    get underrunDuration() { return 0; }
    get underrunEvents() { return 0; }
    get totalDuration() { return this.#ctx.currentTime; }
    get averageLatency() { return this.#ctx.outputLatency; }
    get minimumLatency() { return this.#ctx.outputLatency; }
    get maximumLatency() { return this.#ctx.outputLatency; }
    resetLatency() { this.#from = this.#ctx.currentTime; }
    toJSON() { const o = {}; for (const k of ["underrunDuration", "underrunEvents", "totalDuration", "averageLatency", "minimumLatency", "maximumLatency"]) o[k] = this[k]; return o; }
  }
  idl(AudioPlaybackStats);
  class AudioContext extends BaseAudioContext {
    constructor(contextOptions = undefined) {
      const where = building("AudioContext"), get = reader(where, contextOptions, "AudioContextOptions");
      get("latencyHint", (v, bad) => (typeof v === "number" ? double(v, bad) : oneOf("AudioContextLatencyCategory", "balanced", "interactive", "playback")(v, bad)));
      const rate = get("sampleRate", float), sink = get("sinkId", sinkOf) ?? "";
      if (rate !== undefined && !(rate >= SLOWEST && rate <= FASTEST)) throw err("NotSupportedError", `${where}: ${outside("hardware sample rate", rate, SLOWEST, FASTEST)}`);
      quantumHint(where, get, rate);
      super(secret, rate ?? host("soundRate") ?? 48000, 2, true);
      const s = stateOf(this);
      Object.assign(s, { waits: [], held: true, byUser: false, sink, stats: new AudioPlaybackStats(secret, this) });
      s.starts = () => {
        if (s.state === "closed" || !s.held) return;
        const no = barred(s);
        if (s.state !== "suspended" || s.byUser) return;
        if (no) warnBarred(); else runs(this);
      };
      host("atPlace", "audioContextCreated");
      if (!barred(s)) runs(this); // at once, and its statechange comes later
    }
    get baseLatency() { return (host("soundRate") ?? 48000) / 100 / stateOf(this).rate; }
    get outputLatency() { const s = stateOf(this); return s.state === "running" ? audio("latency", s.h) : 0; }
    get onerror() { return stateOf(this).onerror ?? null; }
    set onerror(v) { const s = stateOf(this); if (s.onerror) this.removeEventListener("error", s.onerror); s.onerror = typeof v === "function" ? v : null; if (s.onerror) this.addEventListener("error", s.onerror); }
    get sinkId() { return stateOf(this).sink; }
    get playbackStats() { return stateOf(this).stats; }
    close() {
      return trying(() => {
        const s = stateOf(this);
        if (s.state === "closed") return closed("close");
        audio("end", s.h);
        host("atPlace", "audioContextClosed");
        return new Promise((ok) => task(() => {
          becomes(this, "closed");
          s.cleared = true;
          for (const [, no] of s.waits.splice(0)) no(err("InvalidStateError", "Cannot resume a closed AudioContext."));
          ok();
        }));
      });
    }
    createMediaElementSource(mediaElement) {
      want(arguments, 1, call("createMediaElementSource", "AudioContext"));
      need(call("createMediaElementSource", "AudioContext"), 1, HTMLMediaElement, mediaElement);
      return elementSource(call("createMediaElementSource", "AudioContext"), this, mediaElement);
    }
    createMediaStreamDestination() { return new MediaStreamAudioDestinationNode(this); }
    createMediaStreamSource(mediaStream) {
      const where = call("createMediaStreamSource", "AudioContext");
      want(arguments, 1, where);
      need(where, 1, MediaStream, mediaStream);
      return streamSource(where, this, mediaStream);
    }
    getOutputTimestamp() {
      const s = stateOf(this), t = this.currentTime;
      return s.state === "running" ? { contextTime: Math.max(0, t - this.outputLatency), performanceTime: performance.now() } : { contextTime: 0, performanceTime: 0 };
    }
    resume() {
      return trying(() => {
        const s = stateOf(this);
        if (s.state === "closed") return closed("resume");
        host("atPlace", "audioContextResumed");
        s.byUser = false;
        return new Promise((ok, no) => {
          s.waits.push([ok, no]);
          if (barred(s)) warnBarred(); else task(() => { if (!s.byUser && s.state !== "closed") runs(this); });
        });
      });
    }
    setSinkId(sinkId) {
      return trying(() => {
        const where = call("setSinkId", "AudioContext"), s = stateOf(this);
        want(arguments, 1, where);
        if (!audio("canSink", 0)) throw err("NotAllowedError", `${where}: Audio output selection is not allowed.`);
        const to = sinkOf(sinkId, saysOf(where));
        if (s.state === "closed") throw err("InvalidStateError", `Cannot proceed setSinkId on a closed AudioContext.`);
        if (typeof to === "string" && to !== "" && to !== "default") throw err("NotFoundError", `AudioContext.setSinkId(): failed: the device ${to} is not found.`);
        return new Promise((ok) => task(() => {
          const same = typeof to === "string" ? s.sink === to : typeof s.sink !== "string";
          if (!same) { s.sink = to; audio("quiet", s.h, typeof to !== "string"); dispatch(this, new Event("sinkchange")); }
          ok();
        }));
      });
    }
    suspend() {
      return trying(() => {
        const s = stateOf(this);
        if (s.state === "closed") return closed("suspend");
        s.byUser = true;
        becomes(this, "suspended");
        host("atPlace", "audioContextSuspended");
      });
    }
  }
  idl(AudioContext);
  defineHandlers(AudioContext.prototype, ["onsinkchange"]);

  const live = (where, ctx) => { if (!is(AudioContext, ctx)) throw new TypeError(`${where}: parameter 1 is not of type 'AudioContext'.`); return ctx; };
  const fed = new WeakSet();
  const elementSource = (where, ctx, el, C = MediaElementAudioSourceNode) => {
    if (fed.has(el)) throw err("InvalidStateError", `${where}: HTMLMediaElement already connected previously to a different MediaElementSourceNode.`);
    fed.add(el);
    return new C(secret, ctx, el);
  };
  class MediaElementAudioSourceNode extends AudioNode {
    constructor(context, options) {
      if (context === secret) {
        super(secret, make(MediaElementAudioSourceNode, arguments[1], "feed", [2], { inputs: 0, element: arguments[2] }));
        audio("feed element", of(this).h, arguments[2]);
        return;
      }
      const where = building("MediaElementAudioSourceNode");
      want(arguments, 2, where);
      live(where, context);
      const el = reader(where, options, "MediaElementAudioSourceOptions")("mediaElement", (v, bad) => { if (is(HTMLMediaElement, v)) return v; throw bad("Failed to convert value to 'HTMLMediaElement'."); }, true);
      return elementSource(where, context, el);
    }
    get mediaElement() { return of(this).element; }
  }
  idl(MediaElementAudioSourceNode);
  const streamSource = (where, ctx, stream) => {
    const track = stream.getAudioTracks().sort((a, b) => (a.id < b.id ? -1 : 1))[0];
    if (!track) throw err("InvalidStateError", `${where}: MediaStream has no audio track`);
    return new MediaStreamAudioSourceNode(secret, ctx, stream, track);
  };
  class MediaStreamAudioSourceNode extends AudioNode {
    constructor(context, options) {
      if (context === secret) {
        super(secret, make(MediaStreamAudioSourceNode, arguments[1], "feed", [2], { inputs: 0, stream: arguments[2] }));
        audio("feed track", of(this).h, arguments[3]._source);
        return;
      }
      const where = building("MediaStreamAudioSourceNode");
      want(arguments, 2, where);
      live(where, context);
      return streamSource(where, context, reader(where, options, "MediaStreamAudioSourceOptions")("mediaStream", (v, bad) => { if (is(MediaStream, v)) return v; throw bad("Failed to convert value to 'MediaStream'."); }, true));
    }
    get mediaStream() { return of(this).stream; }
  }
  idl(MediaStreamAudioSourceNode);
  class MediaStreamAudioDestinationNode extends AudioNode {
    constructor(context, options = undefined) {
      const where = building("MediaStreamAudioDestinationNode");
      want(arguments, 1, where);
      live(where, context);
      const mix = nodeOptions(where, options);
      super(secret, make(MediaStreamAudioDestinationNode, context, "tap", [2], { outputs: 0, mode: "explicit", rules: { ...plainRules, count: (v) => (v > 0 && v <= 8 ? null : ["NotSupportedError", outside("channel count", v, 1, 8)]) } }));
      mixed(this, mix, where);
      const source = audio("tap", of(this).h);
      of(this).stream = new MediaStream([new MediaStreamTrack("audio", "MediaStreamAudioDestinationNode", { source, settings: { sampleRate: context.sampleRate, channelCount: 2 } })]);
    }
    get stream() { return of(this).stream; }
  }
  idl(MediaStreamAudioDestinationNode);

  // What webaudio.go tells.
  return (what, ...args) => {
    switch (what) {
      case "registered": stateOf(args[0]).processors.set(args[1], JSON.parse(args[2])); return undefined;
      case "added": {
        const [ctx, id, kind, why] = args, s = stateOf(ctx), [yes, no] = adds.get(id);
        adds.delete(id);
        s.ready = true;
        if (!why) yes();
        else no(kind === "SyntaxError" ? new SyntaxError(why) : err(kind, why));
        return undefined;
      }
      case "processor failed": {
        const [, node, message, filename, lineno, colno] = args;
        dispatch(node, new ErrorEvent("processorerror", { message, filename, lineno, colno, error: null }));
        return undefined;
      }
      case "task": tasks.shift()(); return undefined;
      case "ended": dispatch(args[0], new Event("ended")); return undefined;
      case "process": return process(...args);
      case "rendered": rendered(...args); return undefined;
      case "suspended": {
        const [ctx, frame] = args, s = stateOf(ctx);
        if (s.state === "closed") return undefined;
        becomes(ctx, "suspended");
        s.stops.get(frame)?.yes();
        s.stops.delete(frame);
        return undefined;
      }
      case "decoded": { const [id, ...rest] = args, f = decodes.get(id); decodes.delete(id); f(...rest); return undefined; }
    }
    return undefined;
  };
})
