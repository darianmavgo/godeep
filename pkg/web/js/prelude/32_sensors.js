// The Generic Sensor API and the events for how the device is held, after Chromium 162's
// modules/sensor, modules/device_orientation and services/device/generic_sensor. This
// computer has no sensors: the ones that pages can read are those that the developer tools
// make up (content/sensors.go), and else a page hears what it does in Chromium on a
// computer without any.
"use strict";
(function () {
  const g = globalThis;
  const _int = g.__internal, define = _int.__define, say = g.__console;
  const { DOMException, TypeError, Event, EventTarget } = g;
  if (!g.Sensor || !g.document) return;

  // The sensors by their names in the Emulation domain: { none, least, most, reading, at }.
  let sensors = {}, starts = 0;
  const later = (f) => _int.__task(f);
  const has = (type) => (sensors[type] && !sensors[type].none ? sensors[type] : null);
  const seen = () => { // SensorProxy::ShouldSuspendUpdates
    if (g.document.visibilityState !== "visible") return false;
    for (let w = g; ; w = w.parent) {
      try { if (w.document.hasFocus()) return true; } catch { return false; }
      if (w.parent === w) return false;
    }
  };
  const toMultiple = (v, by) => { const n = v / by; return by * (v < 0 ? -Math.floor(-n + 0.5) : Math.floor(n + 0.5)); };

  const policy = {
    accelerometer: ["accelerometer"], gravity: ["accelerometer"], "linear-acceleration": ["accelerometer"], gyroscope: ["gyroscope"],
    "relative-orientation": ["accelerometer", "gyroscope"], "absolute-orientation": ["accelerometer", "gyroscope", "magnetometer"],
  };
  const most = 60, usual = 10; // Hz, of all of them (sensor_traits.h)

  const own = new WeakMap(), running = new Set();
  const of = (s) => { const o = own.get(s); if (!o) throw new TypeError("Illegal invocation"); return o; };
  const readable = (o) => (o.state === 2 && o.reading ? o.reading : null);
  const fire = (s, type) => _int.__dispatchTo(s, new Event(type));
  const fail = (s, why, name = "NotReadableError") => {
    const o = of(s);
    if (o.state === 0 || o.failed) return;
    running.delete(s);
    o.reading = null, o.turn++, o.failed = true;
    const turn = o.turn;
    later(() => {
      if (o.turn !== turn) return;
      o.state = 0, o.failed = false;
      _int.__dispatchTo(s, new g.SensorErrorEvent("error", { error: new DOMException(why, name) }));
    });
  };
  // look gives a running sensor what is new when it looks for that again, as often as it
  // asked for (SensorProxyImpl::Poll), or at once.
  const look = (s, now) => {
    const o = of(s), from = has(o.type);
    if (o.state !== 2 || o.waits || !from?.reading || o.at === from.at || !seen()) return;
    const turn = o.turn, every = 1000 / o.rate, wait = every - (g.performance.now() - o.since) % every;
    const tell = () => {
      if (o.turn !== turn) return;
      o.waits = false;
      const is = has(o.type);
      if (!is?.reading) return;
      o.reading = is.reading, o.at = is.at, o.quaternion = null, o.time = g.performance.now();
      fire(s, "reading");
    };
    o.waits = true;
    if (now) later(tell);
    else g.setTimeout(tell, wait);
  };
  class Sensor extends EventTarget {
    constructor(key, type, options) {
      if (key !== own) throw new TypeError("Illegal constructor");
      super();
      const name = new.target.name;
      const wrong = (why) => new TypeError(`Failed to construct '${name}': ${why}`);
      const o = { type, state: 0, turn: 0, rate: 0, reading: null, since: 0, time: null, at: 0, waits: false, failed: false, quaternion: null };
      if (options != null && typeof options !== "object" && typeof options !== "function") throw wrong(`The provided value is not of type 'SpatialSensorOptions'.`);
      const rate = options?.frequency;
      if (rate !== undefined) {
        o.rate = Number(rate);
        if (!Number.isFinite(o.rate)) throw wrong("Failed to read the 'frequency' property from 'SensorOptions': The provided double value is non-finite.");
      }
      const frame = options?.referenceFrame;
      if (frame !== undefined && !["device", "screen"].includes(String(frame))) throw wrong(`Failed to read the 'referenceFrame' property from 'SpatialSensorOptions': The provided value '${frame}' is not a valid enum value of type LocalCoordinateSystem.`);
      const may = g.document.featurePolicy;
      if (may && !policy[type].every((f) => may.allowsFeature(f))) throw new DOMException(`Failed to construct '${name}': Access to sensor features is disallowed by permissions policy`, "SecurityError");
      if (o.rate > most) {
        o.rate = most;
        say("info", `Maximum allowed frequency value for this sensor type is ${most} Hz.`);
      }
      own.set(this, o);
    }
    get activated() { return of(this).state === 2; }
    get hasReading() { return !!readable(of(this)); }
    get timestamp() { const o = of(this); return readable(o) ? o.time : null; }
    start() {
      const o = of(this);
      if (o.state !== 0) return;
      o.state = 1;
      const turn = ++o.turn, s = this;
      later(() => {
        if (o.turn !== turn) return;
        const from = has(o.type);
        if (!from) { fail(s, "Could not connect to a sensor"); return; }
        const hi = from.most || most, lo = from.least || Math.min(1 / 3600, hi);
        o.rate = Math.max(lo, Math.min(hi, o.rate || usual));
        running.add(s);
        later(() => {
          if (o.turn !== turn) return;
          o.state = 2, o.at = 0, o.since = g.performance.now();
          fire(s, "activate");
          if (o.turn === turn) look(s, true);
        });
      });
    }
    stop() {
      const o = of(this);
      if (o.state === 0) return;
      o.state = 0, o.turn++, o.waits = o.failed = false, o.reading = null;
      running.delete(this);
    }
  }
  const xyz = {
    get x() { return readable(of(this))?.[0] ?? null; },
    get y() { return readable(of(this))?.[1] ?? null; },
    get z() { return readable(of(this))?.[2] ?? null; },
  };
  class Accelerometer extends Sensor { constructor(options = {}) { super(own, "accelerometer", options); } }
  // The two sensors that are Accelerometers too say themselves what they read.
  const measures = (s, type) => { of(s).type = type; };
  class GravitySensor extends Accelerometer { constructor(options = {}) { super(options); measures(this, "gravity"); } }
  class LinearAccelerationSensor extends Accelerometer { constructor(options = {}) { super(options); measures(this, "linear-acceleration"); } }
  class Gyroscope extends Sensor { constructor(options = {}) { super(own, "gyroscope", options); } }
  for (const C of [Accelerometer, Gyroscope]) Object.defineProperties(C.prototype, Object.getOwnPropertyDescriptors(xyz));
  const f64 = g.Float64Array, f32 = g.Float32Array;
  class OrientationSensor extends Sensor {
    constructor(key, type, options) {
      if (key !== own) throw new TypeError("Illegal constructor");
      super(key, type, options);
    }
    get quaternion() {
      const o = of(this), r = readable(o);
      return r ? (o.quaternion ??= Object.freeze([...r])) : null;
    }
    populateMatrix(target) {
      const no = "Failed to execute 'populateMatrix' on 'OrientationSensor': ", o = of(this);
      if (!arguments.length) throw new TypeError(no + "1 argument required, but only 0 present.");
      const matrix = g.DOMMatrix && target instanceof g.DOMMatrix;
      if (!matrix && !(target instanceof f32) && !(target instanceof f64)) throw new TypeError(no + "The provided value is not of type '(DOMMatrix or Float32Array or Float64Array)'.");
      if (!matrix && target.length < 16) throw new TypeError(no + "Target buffer must have at least 16 elements.");
      const r = readable(o);
      if (!r) throw new DOMException(no + "Sensor data is not available.", "NotReadableError");
      const [x, y, z, w] = r;
      const out = [1 - 2 * (y * y + z * z), 2 * (x * y - z * w), 2 * (x * z + y * w), 0, 2 * (x * y + z * w), 1 - 2 * (x * x + z * z), 2 * (y * z - x * w), 0,
        2 * (x * z - y * w), 2 * (y * z + x * w), 1 - 2 * (x * x + y * y), 0, 0, 0, 0, 1];
      for (let i = 0; i < 16; i++) target[matrix ? "m" + ((i >> 2) + 1) + ((i & 3) + 1) : i] = out[i];
    }
  }
  class AbsoluteOrientationSensor extends OrientationSensor { constructor(options = {}) { super(own, "absolute-orientation", options); } }
  class RelativeOrientationSensor extends OrientationSensor { constructor(options = {}) { super(own, "relative-orientation", options); } }
  _int.__defineHandlers(Sensor.prototype, ["onerror", "onreading", "onactivate"]);
  for (const [name, C] of Object.entries({ Sensor, Accelerometer, GravitySensor, LinearAccelerationSensor, Gyroscope, OrientationSensor, AbsoluteOrientationSensor, RelativeOrientationSensor })) {
    Object.defineProperty(C.prototype, Symbol.toStringTag, { value: name, configurable: true });
    for (const k of Object.getOwnPropertyNames(C.prototype)) if (k !== "constructor") Object.defineProperty(C.prototype, k, { enumerable: true });
    define(g, name, C);
  }

  // Parts of a DeviceMotionEvent.
  const triple = (name, names) => {
    const C = { [name]: class { constructor() { throw new TypeError("Illegal constructor"); } } }[name], values = new WeakMap();
    names.forEach((k, i) => Object.defineProperty(C.prototype, k, { get: Object.getOwnPropertyDescriptor({ get [k]() { const v = values.get(this); if (!v) throw new TypeError("Illegal invocation"); return v[i]; } }, k).get, enumerable: true, configurable: true }));
    Object.defineProperty(C.prototype, Symbol.toStringTag, { value: name, configurable: true });
    define(g, name, C);
    return (v) => { const o = Object.create(C.prototype); values.set(o, v || [null, null, null]); return o; };
  };
  const moves = triple("DeviceMotionEventAcceleration", ["x", "y", "z"]), turns = triple("DeviceMotionEventRotationRate", ["alpha", "beta", "gamma"]);

  // held is alpha, beta and gamma, in degrees, of a device that is turned as the
  // quaternion says (orientation_util.cc).
  const held = ([x, y, z, w]) => {
    const r = [1 - 2 * (y * y + z * z), 2 * (x * y - z * w), 2 * (x * z + y * w), 2 * (x * y + z * w), 1 - 2 * (x * x + z * z), 2 * (y * z - x * w), 2 * (x * z - y * w), 2 * (y * z + x * w), 1 - 2 * (x * x + y * y)];
    let a, b, c;
    for (const i of [6, 8]) if (Math.abs(r[i]) < 1e-8) r[i] = 0;
    if (r[8] > 0) { a = Math.atan2(-r[1], r[4]); b = Math.asin(Math.min(1, Math.max(-1, r[7]))); c = Math.atan2(-r[6], r[8]); }
    else if (r[8] < 0) { a = Math.atan2(r[1], -r[4]); b = -Math.asin(Math.min(1, Math.max(-1, r[7]))); b += b >= 0 ? -Math.PI : Math.PI; c = Math.atan2(r[6], -r[8]); }
    else if (r[6] > 0) { a = Math.atan2(-r[1], r[4]); b = Math.asin(Math.min(1, Math.max(-1, r[7]))); c = -Math.PI / 2; }
    else if (r[6] < 0) { a = Math.atan2(r[1], -r[4]); b = -Math.asin(Math.min(1, Math.max(-1, r[7]))); b += b >= 0 ? -Math.PI : Math.PI; c = -Math.PI / 2; }
    else { a = Math.atan2(r[3], r[0]); b = r[7] > 0 ? Math.PI / 2 : -Math.PI / 2; c = 0; }
    if (a < 0) a += 2 * Math.PI;
    const deg = (v) => toMultiple(v * 180 / Math.PI, 0.1);
    a = deg(a);
    return [a >= 360 ? 0 : a, deg(b), deg(c)];
  };

  // The three events of the window. Each is told as long as someone listens: at first, and
  // whenever its sensors have something new. Without sensors it is told once, of nothing.
  const pump = (type, needs, make, same) => {
    let on = false, last = null, wired = null, due = false;
    const heard = () => _int.__listens(g, type);
    const connected = () => { for (const list of needs) if (list.some((t) => has(t))) return true; return false; };
    // data is what there is to tell; undefined if a sensor has said nothing yet.
    const data = () => {
      const out = [];
      for (const list of needs) {
        const t = list.find((t) => has(t));
        if (t && !has(t).reading) return undefined;
        out.push(t ? [t, has(t).reading] : null);
      }
      return out;
    };
    const tell = (force) => {
      if (due) return;
      due = true;
      later(() => {
        due = false;
        if (!on || !heard() || g.document.visibilityState !== "visible") return;
        const now = data();
        if (now === undefined) return;
        const was = last, is = make(now);
        if (!force && was && same(was, is)) return;
        last = is;
        if (!connected()) on = false; // an event of nothing is the last one
        _int.__dispatchTo(g, is.event());
      });
    };
    return {
      type,
      reads: (t) => on && needs.some((list) => list.includes(t)),
      add() { if (!on) { on = true; wired = connected(); } tell(true); },
      gone() { if (!heard()) on = false; },
      // changed is for other sensors or other readings. Sensors that come are found when the
      // events start again, those that go are missed at once.
      changed(again) {
        if (!heard()) return;
        if (again || on && wired && !connected()) { on = true; wired = connected(); last = null; tell(true); } else if (on && wired) tell(false);
      },
    };
  };
  const near = (a, b, by) => a.every((v, i) => (v === null) === (b[i] === null) && Math.abs(v - b[i]) < by);
  const orientation = (type, needs, absolute) => pump(type, needs, ([from]) => {
    const v = from ? held(has(from[0]).raw) : [null, null, null], abs = from ? from[0] === "absolute-orientation" : absolute;
    return { v, event: () => new g.DeviceOrientationEvent(type, { alpha: v[0], beta: v[1], gamma: v[2], absolute: abs }) };
  }, (a, b) => near(a.v, b.v, 0.1));
  const pumps = [
    orientation("deviceorientation", [["relative-orientation", "absolute-orientation"]], false),
    orientation("deviceorientationabsolute", [["absolute-orientation"]], true),
    pump("devicemotion", [["accelerometer"], ["linear-acceleration"], ["gyroscope"]], ([all, moved, turned]) => ({
      v: [all, moved, turned],
      event: () => new g.DeviceMotionEvent("devicemotion", { acceleration: moves(moved?.[1]), accelerationIncludingGravity: moves(all?.[1]), rotationRate: turns(turned?.[1].map((v) => v * 180 / Math.PI)), interval: 1000 / 60 }),
    }), (a, b) => JSON.stringify(a.v) === JSON.stringify(b.v)),
  ];
  define(_int, "__tiltHeard", (type) => { if (!_int.__insecure) pumps.find((p) => p.type === type)?.add(); });
  define(_int, "__tiltUnheard", (type) => pumps.find((p) => p.type === type)?.gone());

  // What is measured is rounded, so that it doesn't tell which device it is (platform_sensor_util.cc).
  const rounded = (type, r) => {
    if (type === "relative-orientation" || type === "absolute-orientation") {
      const by = Math.PI / 1800, half = toMultiple(Math.acos(Math.min(1, Math.max(-1, r[3]))) * 2, by) / 2; // 0.1 degrees
      if (half === 0) return [0, 0, 0, 1];
      const az = toMultiple(Math.atan2(r[0], r[1]), by), el = toMultiple(Math.atan2(r[2], Math.hypot(r[0], r[1])), by), s = Math.sin(half);
      return [Math.sin(az) * Math.cos(el) * s, Math.cos(az) * Math.cos(el) * s, Math.sin(el) * s, Math.cos(half)];
    }
    return r.map((v) => toMultiple(v, type === "gyroscope" ? Math.PI / 1800 : 0.1));
  };
  // __sensors is told what the developer tools make up now; again counts how often the
  // events are to begin anew (DeviceOrientationController::RestartPumpIfNeeded).
  define(_int, "__sensors", (now = {}, again = 0) => {
    const was = sensors;
    sensors = now;
    for (const t in now) if (now[t].reading) { now[t].raw = now[t].reading; now[t].reading = rounded(t, now[t].raw); }
    for (const s of [...running]) { if (has(of(s).type) && was[of(s).type]?.id === now[of(s).type].id) look(s); else fail(s, "Could not connect to a sensor"); }
    const anew = again !== starts;
    starts = again;
    for (const p of pumps) p.changed(anew && p.type === "deviceorientation");
  });
  // __sensorsSeen is for when the page gets the focus or is in front again.
  define(_int, "__sensorsSeen", () => { for (const s of running) look(s); });
  define(_int, "__sensorRate", (type) => { let hz = 0; for (const s of running) if (of(s).type === type) hz = Math.max(hz, of(s).rate); if (hz === 0 && pumps.some((p) => p.reads(type))) hz = most; return hz; });
  const start = JSON.parse(g.__host?.("device") || "null");
  if (start?.sensors) { starts = start.tilts; _int.__sensors(start.sensors, start.tilts); }
})();
