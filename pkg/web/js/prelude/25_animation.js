// Web Animations: Element.animate, Animation, KeyframeEffect, getAnimations
// and document.timeline. A page's animations keep their time here; the page
// host (pkg/web/content/animate.go) shows them and says when they end. Those
// of CSS (CSSAnimation, CSSTransition) are the host's, seen from here.
"use strict";
(function () {
  const g = globalThis;
  const _int = g.__internal;
  const define = _int.__define;
  const __host = g.__host;
  const host = (...a) => (typeof __host === "function" ? __host(...a) : null);
  const now = () => g.performance.now();
  const fail = (name, msg) => { throw new DOMException(msg, name); };
  const known = new Map(); // the animations that the host has, by id
  let ids = 0;
  const lines = new WeakMap(); // the timelines that follow scrolling: {of, view, axis, inset}

  class AnimationTimeline {
    get currentTime() { const r = lines.get(this) && lineAt(this); return r === undefined ? now() : r && percent(r[1]); }
    get duration() { return lines.has(this) ? percent(100) : null; }
  }
  class DocumentTimeline extends AnimationTimeline {
    #origin;
    constructor(o = {}) { super(); this.#origin = +(o && o.originTime) || 0; }
    get currentTime() { return now() - this.#origin; }
  }
  const timeline = new DocumentTimeline();

  // ---- values with a unit, as the times of what follows scrolling are
  class CSSStyleValue { constructor() { if (new.target === CSSStyleValue) throw new TypeError("Illegal constructor"); } }
  class CSSNumericValue extends CSSStyleValue { constructor() { super(); if (new.target === CSSNumericValue) throw new TypeError("Illegal constructor"); } }
  const finite = (v, what) => { v = +v; if (!Number.isFinite(v)) throw new TypeError("Failed to " + what + ": The provided double value is non-finite."); return v; };
  const units = { "%": "percent", "": "number" };
  class CSSUnitValue extends CSSNumericValue {
    #value; #unit;
    constructor(value, unit) {
      if (arguments.length < 2) throw new TypeError("Failed to construct 'CSSUnitValue': 2 arguments required, but only " + arguments.length + " present.");
      super();
      this.#value = finite(value, "construct 'CSSUnitValue'");
      unit = String(unit).toLowerCase();
      unit = units[unit] || unit;
      if (!/^(number|percent|em|ex|cap|ch|ic|lh|rlh|rem|rex|rcap|rch|ric|[sld]?v(w|h|i|b|min|max)|cq(w|h|i|b|min|max)|cm|mm|q|in|pt|pc|px|deg|grad|rad|turn|s|ms|hz|khz|dpi|dpcm|dppx|x|fr)$/.test(unit)) throw new TypeError("Failed to construct 'CSSUnitValue': Invalid unit: " + unit);
      this.#unit = unit;
    }
    get value() { return this.#value; }
    set value(v) { this.#value = finite(v, "set the 'value' property on 'CSSUnitValue'"); }
    get unit() { return this.#unit; }
    toString() { return this.#value + (this.#unit === "percent" ? "%" : this.#unit === "number" ? "" : this.#unit); }
  }
  const percent = (v) => new CSSUnitValue(v, "percent"), px = (v) => new CSSUnitValue(v, "px");

  // ---- the timelines of scrolling (pkg/web/content/scriptline.go)
  const isElement = (v) => v instanceof g.Element;
  const axisOf = (o, what) => {
    const v = o.axis === undefined ? "block" : String(o.axis);
    if (!/^(block|inline|x|y)$/.test(v)) throw new TypeError("Failed to construct '" + what + "': Failed to read the 'axis' property from '" + what + "Options': The provided value '" + v + "' is not a valid enum value of type ScrollAxis.");
    return v;
  };
  const line = (t) => { const l = lines.get(t); if (!l) throw new TypeError("Illegal invocation"); return l; };
  const across = (l) => {
    if (l.axis === "x" || l.axis === "y") return l.axis === "x";
    const flat = !l.of || !l.of.isConnected || !/^(vertical|sideways)/.test(g.getComputedStyle(l.of).writingMode);
    return (l.axis === "inline") === flat;
  };
  // spec is one as the host reads it, and at where it is: on, how far, the
  // range's ends, the offsets, what scrolls.
  const spec = (t, from, to) => { const l = line(t); return [l.of ? _int.__idOf(l.of) : 0, l.view, across(l), l.inset, from || "normal", to || "normal"]; };
  const lineAt = (t, from, to) => { const r = host("timelineAt", ...spec(t, from, to)); return r && r[0] ? r : null; };
  const options = (o, what) => {
    if (o !== null && o !== undefined && typeof o !== "object" && typeof o !== "function") throw new TypeError("Failed to construct '" + what + "': The provided value is not of type '" + what + "Options'.");
    return o || {};
  };
  class ScrollTimeline extends AnimationTimeline {
    constructor(o = {}) {
      super();
      if (new.target === ViewTimeline || new.target.prototype instanceof ViewTimeline) return;
      o = options(o, "ScrollTimeline");
      const axis = axisOf(o, "ScrollTimeline"), of = o.source === undefined ? g.document.scrollingElement : o.source;
      if (of !== null && !isElement(of)) throw new TypeError("Failed to construct 'ScrollTimeline': Failed to read the 'source' property from 'ScrollTimelineOptions': Failed to convert value to 'Element'.");
      lines.set(this, { of, view: false, axis, inset: "" });
    }
    get source() {
      const l = line(this);
      if (!l.view) return l.of;
      if (!l.of || !l.of.isConnected) return null;
      const r = host("timelineAt", ...spec(this));
      return (r && r[6] && _int.__wrap(r[6])) || g.document.scrollingElement;
    }
    get axis() { return line(this).axis; }
  }
  class ViewTimeline extends ScrollTimeline {
    constructor(o) {
      if (!arguments.length) throw new TypeError("Failed to construct 'ViewTimeline': 1 argument required, but only 0 present.");
      super();
      o = options(o, "ViewTimeline");
      const axis = axisOf(o, "ViewTimeline"), of = o.subject;
      if (of === undefined) throw new TypeError("Failed to construct 'ViewTimeline': Missing subject in ViewTimelineOptions");
      if (!isElement(of)) throw new TypeError("Failed to construct 'ViewTimeline': Failed to read the 'subject' property from 'ViewTimelineOptions': Failed to convert value to 'Element'.");
      let inset = o.inset === undefined ? "auto" : o.inset;
      const bad = () => { throw new TypeError("Failed to construct 'ViewTimeline': Invalid inset"); };
      if (typeof inset === "object" && inset !== null && typeof inset[Symbol.iterator] === "function") {
        const all = Array.from(inset);
        if (!all.length || all.length > 2) bad();
        inset = all.map((v) => { if (!(v instanceof CSSNumericValue) && String(v) !== "auto") throw new TypeError("Failed to construct 'ViewTimeline': inset must be CSSNumericValue or auto"); return String(v); }).join(" ");
      } else inset = String(inset);
      if (!g.CSS.supports("view-timeline-inset", inset)) bad();
      lines.set(this, { of, view: true, axis, inset });
    }
    get subject() { return line(this).of; }
    get startOffset() { const r = lineAt(this); return r && px(r[4]); }
    get endOffset() { const r = lineAt(this); return r && px(r[5]); }
  }
  for (const [C, names] of [[AnimationTimeline, ["currentTime", "duration"]], [CSSUnitValue, ["value", "unit"]], [ScrollTimeline, ["source", "axis"]], [ViewTimeline, ["subject", "startOffset", "endOffset"]]]) {
    for (const n of names) Object.defineProperty(C.prototype, n, { enumerable: true });
  }
  for (const C of [CSSStyleValue, CSSNumericValue, CSSUnitValue, ScrollTimeline, ViewTimeline]) Object.defineProperty(C.prototype, Symbol.toStringTag, { value: C.name, configurable: true });
  // An end of a range: "entry 10%", "normal", or {rangeName, offset}.
  const rangeEnd = (v, name, last) => {
    if (v === undefined || v === null) return "normal";
    let s = v;
    if (typeof v === "object" && !(v instanceof CSSNumericValue)) s = (v.rangeName === undefined || v.rangeName === "none" ? "" : v.rangeName + " ") + (v.offset === undefined ? (last ? "100%" : "0%") : v.offset);
    s = String(s).trim();
    if (!g.CSS.supports("animation-range-" + (last ? "end" : "start"), s)) throw new TypeError("Failed to set the '" + name + "' property on 'Animation': Animation range must be a name <length-percent> pair");
    return s;
  };
  const rangeOf = (s, last) => {
    if (s === "normal") return s;
    const m = /^([a-z-]+)?\s*(.*)$/i.exec(s), n = /^([-+.\de]+?)(%|[a-z]+)?$/i.exec(m[2]);
    return { rangeName: m[1] || "none", offset: !m[2] ? percent(last ? 100 : 0) : n ? new CSSUnitValue(+n[1], n[2] || "px") : m[2] };
  };

  // ---- keyframes: [offset, css, easing, props] of each
  const kebab = (k) => (k === "cssFloat" ? "float" : k === "cssOffset" ? "offset" : k.startsWith("--") ? k : k.replace(/[A-Z]/g, (m) => "-" + m.toLowerCase()).replace(/^(webkit|moz|ms)-/, "-$1-"));
  const meta = { __proto__: null, offset: 1, easing: 1, composite: 1, computedOffset: 1 };
  const composite = (v, auto) => {
    v = String(v);
    if (v !== "replace" && v !== "add" && v !== "accumulate" && !(auto && v === "auto")) throw new TypeError("Failed to read the 'composite' property: The provided value '" + v + "' is not a valid enum value of type CompositeOperation.");
    return v;
  };
  const keyframes = (src) => {
    if (src === null || src === undefined) return [];
    if (typeof src !== "object" && typeof src !== "function") throw new TypeError("Failed to execute 'animate' on 'Element': The provided value is not of type 'object'.");
    let list = [];
    if (typeof src[Symbol.iterator] === "function") {
      for (const f of src) list.push(Object.assign({}, f));
    } else {
      const at = new Map(), arr = (v) => (Array.isArray(v) ? v : v === undefined || v === null ? [] : [v]);
      for (const k of Object.keys(src)) {
        if (meta[k]) continue;
        const vals = arr(src[k]);
        vals.forEach((v, i) => {
          const o = vals.length === 1 ? 1 : i / (vals.length - 1);
          if (!at.has(o)) at.set(o, {});
          at.get(o)[k] = v;
        });
      }
      list = [...at].sort((a, b) => a[0] - b[0]).map(([o, f]) => Object.assign(f, { computedOffset: o }));
      const offs = arr(src.offset), eases = arr(src.easing), adds = arr(src.composite);
      list.forEach((f, i) => {
        if (i < offs.length && offs[i] !== null) f.offset = offs[i];
        if (eases.length) f.easing = eases[i % eases.length];
        if (adds.length) f.composite = adds[i % adds.length];
      });
    }
    let last = 0;
    for (const f of list) {
      if (f.offset === undefined || f.offset === null) { f.offset = null; continue; }
      f.offset = +f.offset;
      if (!(f.offset >= 0 && f.offset <= 1)) throw new TypeError("Failed to execute 'animate' on 'Element': Offsets must be null or in the range [0,1].");
      if (f.offset < last) throw new TypeError("Failed to execute 'animate' on 'Element': Offsets must be monotonically non-decreasing.");
      last = f.offset;
    }
    // Those without an offset are spread evenly between those with one.
    const n = list.length, off = list.map((f) => f.offset ?? f.computedOffset ?? null);
    if (n && off[n - 1] === null) off[n - 1] = 1;
    if (n > 1 && off[0] === null) off[0] = 0;
    for (let i = 1, from = 0; i < n; i++) {
      if (off[i] === null) continue;
      for (let j = from + 1; j < i; j++) off[j] = off[from] + (off[i] - off[from]) * (j - from) / (i - from);
      from = i;
    }
    return list.map((f, i) => {
      const out = { offset: f.offset ?? null, computedOffset: off[i], easing: f.easing === undefined ? "linear" : String(f.easing), composite: f.composite === undefined ? "auto" : composite(f.composite, true) };
      for (const k of Object.keys(f)) if (!meta[k] && f[k] !== undefined && f[k] !== null) out[k] = String(f[k]);
      return out;
    });
  };

  // ---- effects
  const timed = (old, o) => {
    if (o === undefined || o === null) return old;
    if (typeof o !== "object") o = { duration: o };
    const t = Object.assign({}, old);
    for (const k of ["delay", "endDelay", "iterationStart", "iterations"]) {
      if (o[k] === undefined) continue;
      t[k] = +o[k];
      if (Number.isNaN(t[k]) || (k[0] === "i" && t[k] < 0) || (k !== "iterations" && !Number.isFinite(t[k]))) throw new TypeError("Failed to read the '" + k + "' property from 'EffectTiming': The provided value is not valid.");
    }
    if (o.duration !== undefined) {
      t.duration = o.duration === "auto" ? "auto" : +o.duration;
      if (t.duration !== "auto" && !(t.duration >= 0)) throw new TypeError("Failed to execute 'animate' on 'Element': duration must be non-negative or auto.");
    }
    for (const k of ["direction", "easing", "fill"]) if (o[k] !== undefined) t[k] = String(o[k]);
    return t;
  };
  const plain = { delay: 0, direction: "normal", duration: "auto", easing: "linear", endDelay: 0, fill: "auto", iterationStart: 0, iterations: 1 };

  class AnimationEffect {
    _t = plain; _of = null; // the animation it is in
    getTiming() { return Object.assign({}, this._t); }
    updateTiming(o) { this._t = timed(this._t, o); if (this._of) this._of._send(); }
    _length() {
      const t = this._t, whole = this._of ? this._of._whole() : null;
      if (whole === null) return t.duration === "auto" ? 0 : t.duration;
      if (!(t.iterations > 0) || t.iterations === Infinity) return 0;
      return t.duration === "auto" ? whole / t.iterations : t.duration * this._scale(whole);
    }
    // _scale makes parts of the range out of ms, for what follows scrolling.
    _scale(whole) {
      const t = this._t, all = Math.max(0, t.delay) + (t.duration === "auto" ? 0 : t.duration * t.iterations) + Math.max(0, t.endDelay);
      return t.duration === "auto" || !(all > 0) || all === Infinity ? 0 : whole / all;
    }
    _active() { const d = this._length(); return d === 0 || this._t.iterations === 0 ? 0 : d * this._t.iterations; }
    _end() { const whole = this._of ? this._of._whole() : null; if (whole !== null) return whole; return Math.max(0, this._t.delay + this._active() + this._t.endDelay); }
    getComputedTiming() {
      const t = this._t, d = this._length(), active = this._active();
      const out = Object.assign(this.getTiming(), { duration: d, fill: t.fill === "auto" ? "none" : t.fill, activeDuration: active, endTime: this._end(), localTime: null, progress: null, currentIteration: null });
      const whole = this._of ? this._of._whole() : null, local = this._of ? this._of._now() : null;
      if (whole !== null) for (const k of ["duration", "activeDuration", "endTime"]) out[k] = percent(out[k]);
      if (local === null) return out;
      out.localTime = whole === null ? local : percent(local);
      const at = local - (whole === null ? t.delay : Math.max(0, t.delay) * this._scale(whole)), back = this._of.playbackRate < 0;
      let times;
      if (at < 0 || (at === 0 && back)) {
        if (out.fill !== "backwards" && out.fill !== "both") return out;
        times = t.iterationStart;
      } else if (at >= active) {
        if (at > active || !back) if (out.fill !== "forwards" && out.fill !== "both") return out;
        times = t.iterationStart + t.iterations;
      } else times = t.iterationStart + at / d;
      let n = Math.floor(times), p = times - n;
      if (times === Infinity) { n = Infinity; p = 1; } else if (p === 0 && at >= active && t.iterations > 0) { n--; p = 1; }
      const odd = n !== Infinity && n % 2 === 1;
      if (t.direction === "reverse" || (t.direction === "alternate" && odd) || (t.direction === "alternate-reverse" && !odd)) p = 1 - p;
      out.progress = p; out.currentIteration = n;
      return out;
    }
  }
  class KeyframeEffect extends AnimationEffect {
    #target; #frames; #pseudo;
    #adds = "replace";
    get composite() { return this.#adds; }
    set composite(v) { v = String(v); if (v !== "replace" && v !== "add" && v !== "accumulate") return; this.#adds = v; if (this._of) this._of._send(); }
    constructor(target, frames, o) {
      super();
      if (target instanceof KeyframeEffect) {
        this.#target = target.target; this.#frames = target.getKeyframes(); this.#pseudo = target.pseudoElement; this._t = target.getTiming(); this.#adds = target.composite;
        return;
      }
      this.#target = target || null;
      this.#frames = keyframes(frames);
      this.#pseudo = (o && typeof o === "object" && o.pseudoElement) || null;
      if (o && typeof o === "object" && o.composite !== undefined) this.#adds = composite(o.composite);
      this._t = timed(plain, o);
    }
    get target() { return this.#target; }
    set target(v) { if (this._of) this._of._drop(); this.#target = v; if (this._of) this._of._send(); }
    get pseudoElement() { return this.#pseudo; }
    set pseudoElement(v) { if (this._of) this._of._drop(); this.#pseudo = v || null; if (this._of) this._of._send(); }
    getKeyframes() { return this.#frames.map((f) => Object.assign({}, f)); }
    setKeyframes(f) { this.#frames = keyframes(f); if (this._of) this._of._send(); }
    _props() { return [...new Set(this.#frames.flatMap((f) => Object.keys(f).filter((k) => !meta[k])))].map(kebab); }
    _rows() {
      return this.#frames.map((f) => [f.computedOffset, Object.keys(f).filter((k) => !meta[k]).map((k) => kebab(k) + ":" + f[k].replace(/;[^]*$/, "")).join(";"), f.easing, f.composite === "auto" ? this.#adds : f.composite]);
    }
  }

  // ---- animations
  class Animation extends EventTarget {
    #effect = null; #start = null; #hold = null; #rate = 1; #finished = null; #done = false; #replace = "active"; #soon = 0;
    #from = "normal"; #to = "normal";
    constructor(effect, tl) {
      super();
      this.id = "";
      this._id = ++ids;
      this._tl = tl === undefined ? timeline : tl;
      if (effect) { this.#effect = effect; effect._of = this; }
    }
    get effect() { return this.#effect; }
    set effect(e) {
      this._drop();
      if (this.#effect) this.#effect._of = null;
      this.#effect = e || null;
      if (e) { if (e._of) e._of.effect = null; e._of = this; }
      this._send();
    }
    get timeline() { return this._tl; }
    set timeline(v) {
      v = v || null;
      if (v === this._tl) return;
      const t = this._now(), was = this._lined(), state = this.playState, part = t === null ? null : t / (this.#end() || 1);
      this._tl = v;
      if (was === this._lined()) { this._send(); return; }
      if (this.#done) this.#finished = null;
      this.#done = false;
      if (state === "paused") this.#hold = this._lined() ? part : part * this.#end();
      else if (state !== "idle") { this.#hold = null; this.#start = this._lined() ? 0 : now() - (part || 0) * this.#end() / (this.#rate || 1); }
      this._send();
    }
    // What follows scrolling has #start 0 while it does; that is how far it is
    // ahead otherwise, as a part of the range, and #hold where it is held.
    _lined() { return this._tl instanceof ScrollTimeline; }
    _line() { return lineAt(this._tl, this.#from, this.#to); }
    _whole() { if (!this._lined()) return null; const l = this._line(); return l ? Math.max(0, l[3] - l[2]) : 100; }
    get rangeStart() { return rangeOf(this.#from, false); }
    set rangeStart(v) { this.#from = rangeEnd(v, "rangeStart", false); this._send(); }
    get rangeEnd() { return rangeOf(this.#to, true); }
    set rangeEnd(v) { this.#to = rangeEnd(v, "rangeEnd", true); this._send(); }
    get overallProgress() { const t = this._now(), end = this.#end(); return t === null || !this.#effect ? null : end === Infinity ? 0 : end <= 0 ? (t < 0 ? 0 : 1) : Math.min(1, Math.max(0, t / end)); }
    get pending() { return false; }
    get replaceState() { return this.#replace; }
    get ready() { return Promise.resolve(this); }
    get startTime() {
      if (!this._lined() || this.#start === null) return this.#start;
      const l = this._line();
      return !l ? percent(0) : percent((this.#rate < 0 ? l[3] : l[2]) - this.#start * (l[3] - l[2]) / this.#rate);
    }
    set startTime(v) {
      if (this._lined()) {
        if (v !== null && !(v instanceof CSSUnitValue && v.unit === "percent")) throw new TypeError("Failed to set the 'startTime' property on 'Animation': Invalid startTime. Setting startTime using absolute time values is not supported for progress based animations.");
        const l = this._line(), t = this._now(), end = this.#end();
        this.#done = false;
        if (v === null) { this.#hold = t === null ? 0 : t / (end || 1); this.#start = null; } else { this.#hold = null; this.#start = l && l[3] > l[2] ? ((this.#rate < 0 ? l[3] : l[2]) - v.value) * this.#rate / (l[3] - l[2]) : 0; }
        this._send();
        return;
      }
      if (v instanceof CSSUnitValue) v = v.unit === "s" ? v.value * 1000 : v.value;
 this.#hold = v === null ? this.currentTime : null; this.#start = v === null ? null : +v; this.#done = false; this._send(); }
    get currentTime() { const t = this._now(); return t !== null && this._lined() ? percent(t) : t; }
    _now() {
      if (this._lined()) {
        if (this.#hold === null && this.#start === null) return null;
        const l = this._line();
        if (this.#hold !== null) return this.#hold * (l ? l[3] - l[2] : 100);
        if (!l) return null;
        const end = l[3] - l[2], t = (this.#rate < 0 ? l[1] - l[3] : l[1] - l[2]) * this.#rate + this.#start * end;
        return this.#done ? Math.max(0, Math.min(end, t)) : t;
      }
      if (this.#hold !== null) return this.#hold;
      if (this.#start === null) return null;
      const t = (now() - this.#start) * this.#rate;
      return this.#rate > 0 ? Math.min(t, this.#end()) : this.#rate < 0 ? Math.max(t, 0) : t;
    }
    set currentTime(v) {
      if (v === null) { if (this.currentTime !== null) throw new TypeError("Failed to set the 'currentTime' property on 'Animation': currentTime may not be changed from resolved to unresolved"); return; }
      if (this._lined()) {
        if (!(v instanceof CSSUnitValue && v.unit === "percent")) throw new TypeError("Failed to set the 'currentTime' property on 'Animation': Invalid currentTime. Setting currentTime using absolute time values is not supported for progress based animations.");
        const end = this.#end() || 1, t = this._now();
        if (this.#start === null) this.#hold = v.value / end; else this.#start += (v.value - (t || 0)) / end;
      } else this.#seek(v instanceof CSSUnitValue ? (v.unit === "s" ? v.value * 1000 : v.value) : +v);
      this.#done = false;
      this._send();
    }
    get playbackRate() { return this.#rate; }
    set playbackRate(v) { if (this._lined()) { this.#rate = +v; if (this.#start !== null) this.#start = 0; this.#done = false; this._send(); return; } const t = this.currentTime; this.#rate = +v; if (t !== null) { this.#seek(t); this.#done = false; this._send(); } }
    updatePlaybackRate(v) { this.playbackRate = v; }
    get playState() {
      const t = this._now();
      if (t === null && this._lined() && this.#start !== null) return "running"; // it waits for something to scroll
      if (t === null) return "idle";
      if (this.#over(t) && (this.#start !== null || this.#done)) return "finished";
      return this.#start === null ? "paused" : "running";
    }
    get finished() {
      if (!this.#finished) {
        let done, no;
        const p = new Promise((y, n) => { done = y; no = n; });
        p.catch(() => {});
        this.#finished = { p, done, no };
        if (this.playState === "finished") done(this);
      }
      return this.#finished.p;
    }
    #end() { return this.#effect ? this.#effect._end() : 0; }
    #over(t) { return this.#rate > 0 ? t >= this.#end() : this.#rate < 0 && t <= 0; }
    #seek(t) {
      if (this.#start === null || this.#rate === 0) this.#hold = t;
      else { this.#hold = null; this.#start = now() - t / this.#rate; }
    }
    play() {
      if (this._lined()) {
        if (this.#done) this.#finished = null;
        this.#done = false; this.#replace = "active"; this.#hold = null; this.#start = 0;
        this._send();
        return;
      }
      let t = this.currentTime;
      const end = this.#end();
      if (this.#rate >= 0 && (t === null || t < 0 || t >= end)) t = 0;
      else if (this.#rate < 0 && (t === null || t <= 0 || t > end)) {
        if (end === Infinity) fail("InvalidStateError", "Failed to execute 'play' on 'Animation': Cannot play reversed Animation with infinite target effect end.");
        t = end;
      }
      if (this.#done) this.#finished = null;
      this.#done = false; this.#replace = "active";
      this.#start = now();
      this.#seek(t);
      this._send();
    }
    pause() {
      const t = this._now();
      if (this._lined()) {
        if (this.#start === null && this.#hold !== null) return;
        if (this.#done) this.#finished = null;
        this.#hold = t === null ? 0 : t / (this.#end() || 1);
        this.#start = null; this.#done = false;
        this._send();
        return;
      }
      if (this.#start === null && t !== null && !this.#done) return;
      if (this.#done) this.#finished = null;
      this.#hold = t === null ? (this.#rate < 0 ? this.#end() : 0) : t;
      this.#start = null; this.#done = false;
      this._send();
    }
    reverse() { if (this._lined()) { this.#rate = -this.#rate; this.play(); return; } const t = this.currentTime; this.#rate = -this.#rate; this.#start = this.#start ?? 0; if (t !== null) this.#seek(t); this.play(); }
    finish() {
      if (this.#rate === 0 || (this.#rate > 0 && this.#end() === Infinity)) fail("InvalidStateError", "Failed to execute 'finish' on 'Animation': Cannot finish Animation with an infinite target effect end.");
      if (this._lined()) {
        const end = this.#end() || 1, to = this.#rate > 0 ? 1 : 0, t = this._now();
        this.#hold = null;
        this.#start = (this.#start || 0) + (t === null ? 0 : to - t / end);
        this._send();
        this._there();
        return;
      }
      const t = this.#rate > 0 ? this.#end() : 0;
      this.#start = now() - t / this.#rate; this.#hold = null;
      this._ended();
    }
    cancel() {
      const was = this.playState, t = this.currentTime;
      this.#start = this.#hold = null; this.#done = false; this.#soon++;
      this._drop();
      if (was === "idle") return;
      if (this.#finished) { this.#finished.no(new DOMException("The user aborted a request.", "AbortError")); this.#finished = null; }
      this.#tell("cancel", null, t);
    }
    persist() { this.#replace = "persisted"; this._send(); }
    commitStyles() {
      const e = this.#effect, el = e && e.target;
      if (!el || !el.isConnected) fail("InvalidStateError", "Failed to execute 'commitStyles' on 'Animation': Target element is not rendered.");
      const st = g.getComputedStyle(el), vals = e._props().map((p) => [p, st.getPropertyValue(p)]);
      for (const [p, v] of vals) el.style.setProperty(p, v);
    }
    #tell(type, currentTime) {
      Promise.resolve().then(() => _int.__dispatchTo(this, new g.AnimationPlaybackEvent(type, { currentTime, timelineTime: this._tl ? this._tl.currentTime : null })));
    }
    // _there and _back are told of what follows scrolling, when that has brought
    // it to its end or away from there.
    _there() {
      if (this.#done || this.#start === null) return;
      this.#done = true;
      const n = ++this.#soon;
      Promise.resolve().then(() => {
        if (n !== this.#soon || !this.#done) return;
        this.finished; // makes the promise
        this.#finished.done(this);
        this.#tell("finish", this.currentTime);
      });
    }
    _back() { if (this.#done) { this.#done = false; this.#soon++; this.#finished = null; } }
    // _ended is its end, which the host or finish() brings about.
    _ended() {
      if (this.#done || this.#start === null) return;
      this.#done = true;
      this.#hold = this.#rate > 0 ? this.#end() : 0;
      const n = ++this.#soon;
      this._send();
      Promise.resolve().then(() => {
        if (n !== this.#soon || !this.#done) return;
        this.finished; // makes the promise
        this.#finished.done(this);
        this.#tell("finish", this.#hold);
      });
    }
    _removed() { this.#replace = "removed"; known.delete(this._id); this.#tell("remove", this.currentTime); }
    _at(current, playing) { this.#hold = playing ? null : current; this.#start = playing ? now() - current : null; }
    // _send tells the host how it goes on.
    _send() {
      const e = this.#effect, t = this._now();
      if (this.#replace === "removed") return;
      if (this._lined()) {
        if (!e || !(e.target instanceof g.Element) || (this.#hold === null && this.#start === null)) return this._drop();
        known.set(this._id, this);
        this._tellHost(0, this.#rate, this.#start !== null, false, [...spec(this._tl, this.#from, this.#to), e._t.duration === "auto", this.#start === null, this.#start === null ? this.#hold : this.#start]);
        return;
      }
      if (!this._tl) return this._drop();
      if (t === null || !e || !(e.target instanceof g.Element)) return this._drop();
      const o = e._t, fill = o.fill, on = this.#start !== null && !this.#done;
      if (this.#done && (this.#rate > 0 ? fill !== "forwards" && fill !== "both" && !(o.endDelay < 0) : fill !== "backwards" && fill !== "both" && o.delay > 0)) return this._drop();
      known.set(this._id, this);
      this._tellHost(t, this.#rate, on, this.#done);
    }
    _tellHost(t, rate, on, done, line) {
      const e = this.#effect, o = e._t;
      const p = /^::?(before|after)$/i.exec(e.pseudoElement || "");
      host("animate", this._id, _int.__idOf(e.target), p ? "::" + p[1].toLowerCase() : "", e._rows(),
        line ? (o.duration === "auto" ? 0 : o.duration) : e._length(), o.delay, o.endDelay, o.iterations, o.easing, o.direction, o.fill, t, rate, on, done, this.#replace === "persisted", line);
    }
    _drop() { if (known.delete(this._id)) host("animateDrop", this._id); }
  }
  _int.__defineHandlers(Animation.prototype, ["onfinish", "oncancel", "onremove"]);

  // Those of CSS. The host counts them, so a pause here is a pause there.
  const tellCSS = function (t, rate, on) { host("animateCSS", this._id, t, rate, on); };
  class CSSAnimation extends Animation { get animationName() { return this._name; } }
  class CSSTransition extends Animation { get transitionProperty() { return this._name; } }
  for (const C of [CSSAnimation, CSSTransition]) Object.defineProperty(C.prototype, "_tellHost", { value: tellCSS });

  const list = (node, below) => {
    const out = [];
    const rows = host("animations", node ? _int.__idOf(node) : 0, !!below) || [];
    for (const [id, target, pseudo, kind, name, current, playing, length, delay, times] of rows) {
      let a = known.get(id);
      if (!a && kind) {
        const e = new KeyframeEffect(_int.__wrap(target), kind === 2 ? [{ offset: 0 }, { offset: 1 }] : [], { duration: length, delay, iterations: times < 0 ? Infinity : times, fill: "backwards", pseudoElement: pseudo || undefined });
        a = new (kind === 2 ? CSSTransition : CSSAnimation)(e);
        a._id = id; a._name = name;
        a._at(current, playing);
        known.set(id, a);
      }
      if (a && a.playState !== "idle") out.push(a);
    }
    return out;
  };
  // __animated is told by the host that an animation has come to its end, or
  // has been taken away.
  _int.__animated = (id, how) => {
    const a = known.get(id);
    if (!a) return;
    if (how === "end") {
      a._ended();
      if (id < 0) known.delete(id);
    } else if (how === "cancel") {
      known.delete(id);
      a.cancel();
    } else if (how === "there") a._there();
    else if (how === "back") a._back();
    else a._removed();
  };

  Object.defineProperties(g.Element.prototype, {
    animate: { writable: true, enumerable: true, configurable: true, value: function animate(frames, o) {
      const a = new Animation(new KeyframeEffect(this, frames, o), o && o.timeline);
      if (o && typeof o === "object") {
        if (o.id !== undefined) a.id = String(o.id);
        if (o.rangeStart !== undefined) a.rangeStart = o.rangeStart;
        if (o.rangeEnd !== undefined) a.rangeEnd = o.rangeEnd;
      }
      a.play();
      return a;
    } },
    getAnimations: { writable: true, enumerable: true, configurable: true, value: function getAnimations(o) { return list(this, o && o.subtree); } },
  });
  Object.defineProperties(g.Document.prototype, {
    getAnimations: { writable: true, enumerable: true, configurable: true, value: function getAnimations() { return list(null, true); } },
    timeline: { get() { return timeline; }, enumerable: true, configurable: true },
  });
  for (const [name, C] of Object.entries({ CSSStyleValue, CSSNumericValue, CSSUnitValue, AnimationTimeline, DocumentTimeline, ScrollTimeline, ViewTimeline, AnimationEffect, KeyframeEffect, Animation, CSSAnimation, CSSTransition })) define(g, name, C);
})();
