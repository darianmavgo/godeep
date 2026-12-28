// Web Animations: Element.animate, Animation, KeyframeEffect, getAnimations
// and document.timeline. A page's animations keep their time here; the page
// host (pkg/web/content/animate.go) shows them and says when they end. Those
// of CSS (CSSAnimation, CSSTransition) are the host's, seen from here.
"use strict";
(function () {
  const g = globalThis;
  const _int = g.__internal;
  const define = _int.__define;
  const __host = g.__host, __raf = g.__raf;
  const host = (...a) => (typeof __host === "function" ? __host(...a) : null);
  const now = () => host("timelineNow");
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
    constructor(o = {}) { super(); const at = o && o.originTime; this.#origin = at === undefined || at === null ? 0 : finite(at, "read the 'originTime' property from 'DocumentTimelineOptions'"); }
    get currentTime() { return now() - this.#origin; }
  }
  const timeline = new DocumentTimeline();

  // Values with a unit, as the times of what follows scrolling are (24_typed.js).
  const { CSSNumericValue, CSSUnitValue } = g;
  const finite = (v, what) => { v = +v; if (!Number.isFinite(v)) throw new TypeError("Failed to " + what + ": The provided double value is non-finite."); return v; };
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
  for (const [C, names] of [[AnimationTimeline, ["currentTime", "duration"]], [ScrollTimeline, ["source", "axis"]], [ViewTimeline, ["subject", "startOffset", "endOffset"]]]) {
    for (const n of names) Object.defineProperty(C.prototype, n, { enumerable: true });
  }
  for (const C of [ScrollTimeline, ViewTimeline]) Object.defineProperty(C.prototype, Symbol.toStringTag, { value: C.name, configurable: true });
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

  // ---- keyframes: {offset, computedOffset, easing, composite, props} of each,
  // props with the values of the properties by their CSS names.
  const __cssom = g.__cssom;
  const camel = (p) => (p === "float" ? "cssFloat" : p === "offset" ? "cssOffset" : p.startsWith("--") ? p : p.replace(/^-/, "").replace(/-([a-z])/g, (m, c) => c.toUpperCase()));
  const apart = /^(-webkit-)?(animation|transition)(-|$)|^(all|direction|unicode-bidi|writing-mode|text-orientation|contain|container|container-type|container-name|content-visibility-auto|will-change|text-size-adjust|-webkit-writing-mode|-webkit-text-orientation|timeline-scope|(scroll|view)-timeline(-.*)?)$/;
  // propertyOf is the CSS name of a member of a keyframe, or "" for others.
  const names = new Map();
  const propertyOf = (k) => {
    let p = names.get(k);
    if (p !== undefined) return p;
    if (k.startsWith("--")) p = k.length > 2 ? k : "";
    else if (k === "" || k === "float" || k === "offset" || k[0] === "-" || (k[0] >= "A" && k[0] <= "Z") || k.includes("-")) p = "";
    else {
      p = k === "cssFloat" ? "float" : k === "cssOffset" ? "offset" : k.replace(/[A-Z]/g, (m) => "-" + m.toLowerCase());
      p = __cssom("canon", p) || "";
      if (apart.test(p)) p = "";
    }
    if (names.size < 2000) names.set(k, p);
    return p;
  };
  let lengths = null; // of each shorthand, how many properties it has
  const rank = (p) => {
    if (!lengths) { lengths = new Map(); for (let l = __cssom("shorthands"), i = 0; i < l.length; i += 2) lengths.set(l[i], l[i + 1].split(" ").length); }
    return -(lengths.get(p) || 0) * 2 - (/-(block|inline)(-|$)|^(block|inline)-size$/.test(p) ? 1 : 0);
  };
  const adders = ["replace", "add", "accumulate"];
  const composite = (v, auto, where) => {
    v = String(v);
    if (!adders.includes(v) && !(auto && v === "auto")) throw new TypeError("Failed to read the 'composite' property from '" + where + "': The provided value '" + v + "' is not a valid enum value of type CompositeOperation" + (auto ? "OrAuto." : "."));
    return v;
  };
  const easings = new Map();
  const easingOf = (v) => {
    v = String(v);
    let e = easings.get(v);
    if (e === undefined) {
      if (v === "") throw new TypeError("Easing may not be the empty string");
      const t = __cssom("value", "transition-timing-function", v);
      e = typeof t === "string" ? host("easing", t) : null;
      if (typeof e !== "string") throw new TypeError(typeof t === "string" && t.replace(/\([^]*?\)/g, "").includes(",") ? "Easing may not be set to a list of values" : "'" + v + "' is not a valid value for easing");
      if (easings.size < 500) easings.set(v, e);
    }
    return e;
  };
  const finiteNumber = (v, name, dict) => { v = +v; if (!Number.isFinite(v)) throw new TypeError("Failed to read the '" + name + "' property from '" + dict + "': The provided double value is non-finite."); return v; };
  const ranges = ["none", "cover", "contain", "entry", "exit", "entry-crossing", "exit-crossing", "scroll"];
  // An offset is null, a number, or {rangeName, offset}, a place in a range.
  const offsetOf = (v) => {
    if (v === null || v === undefined) return null;
    if (typeof v === "number") return finiteNumber(v, "offset", "BaseKeyframe");
    const inRange = (name, far) => (name === "none" ? far / 100 : { offset: percent(far), rangeName: name });
    if (typeof v === "object" && !(v instanceof String)) {
      const name = v.rangeName === undefined ? "none" : String(v.rangeName), at = v.offset;
      if (!ranges.includes(name)) throw new TypeError("Failed to read the 'rangeName' property from 'TimelineRangeOffset': The provided value '" + name + "' is not a valid enum value of type TimelineRange.");
      if (at === undefined) throw new TypeError("timeline offset must be a range offset pair.  Missing the offset.");
      const far = at instanceof CSSNumericValue ? /^calc\(([-+.\de]+)%\)$|^([-+.\de]+)%$/i.exec(at.toString()) : null;
      if (!far) throw new TypeError("CSSNumericValue must be a percentage, resolvable at parse time, for a keyframe offset");
      return inRange(name, +(far[1] ?? far[2]));
    }
    const s = String(v).trim(), m = /^(?:([a-z-]+)\s+)?([-+]?[.\d][-+.\de]*)(%?)$/i.exec(s), name = m && m[1] ? m[1].toLowerCase() : "none";
    if (!m || !ranges.includes(name) || (name !== "none" && !m[3]) || Number.isNaN(+m[2])) throw new TypeError("timeline offset must be of the form [timeline-range-name] <percentage>");
    return m[3] ? inRange(name, +m[2]) : +m[2];
  };
  const inOrder = (list) => {
    let last = -Infinity;
    for (const o of list) {
      if (typeof o !== "number") continue;
      if (o < last) throw new TypeError("Offsets must be monotonically non-decreasing.");
      last = o;
    }
    for (const o of list) if (typeof o === "number" && (o < 0 || o > 1)) throw new TypeError("Offsets must be null or in the range [0,1].");
  };
  const setValue = (frame, p, v) => {
    const t = __cssom("value", p, v);
    if (typeof t === "string" && (t !== "" || p.startsWith("--"))) { delete frame.props[p]; frame.props[p] = t; }
  };
  const members = (o) => Object.keys(o).filter((k) => typeof k === "string").sort();
  const listOf = (v, one) => {
    if (typeof v === "object" && v !== null && typeof v[Symbol.iterator] === "function") return Array.from(v, one);
    return [one(v)];
  };
  // spread gives those without an offset one between their neighbours.
  const spread = (list) => {
    const n = list.length, off = list.map((f) => (typeof f.offset === "number" ? f.offset : null));
    if (n && off[n - 1] === null) off[n - 1] = 1;
    if (n > 1 && off[0] === null) off[0] = 0;
    for (let i = 1, from = 0; i < n; i++) {
      if (off[i] === null) continue;
      for (let j = from + 1; j < i; j++) off[j] = off[from] + (off[i] - off[from]) * (j - from) / (i - from);
      from = i;
    }
    list.forEach((f, i) => { f.computedOffset = f.offset !== null && typeof f.offset === "object" ? null : off[i]; });
    return list;
  };
  const newFrame = () => ({ offset: null, computedOffset: 0, easing: "linear", composite: "auto", props: {} });
  const keyframes = (src, what) => {
    if (src === null || src === undefined) return [];
    if (typeof src !== "object" && typeof src !== "function") throw new TypeError("Failed to " + what + ": parameter " + (what[0] === "c" ? 2 : 1) + " is not of type 'object'.");
    const iterator = src[Symbol.iterator];
    if (iterator !== undefined && iterator !== null) {
      if (typeof iterator !== "function") throw new TypeError("Failed to " + what + ": The object must have a callable @@iterator property.");
      const read = [];
      for (const f of { [Symbol.iterator]: () => iterator.call(src) }) {
        if (f !== null && f !== undefined && typeof f !== "object" && typeof f !== "function") throw new TypeError("Failed to " + what + ": Keyframes must be objects, or null or undefined");
        const one = { composite: "auto", easing: "linear", offset: null, pairs: [] };
        if (f) {
          let v = f.composite;
          if (v !== undefined) one.composite = composite(v, true, "BaseKeyframe");
          if ((v = f.easing) !== undefined) one.easing = String(v);
          if ((v = f.offset) !== undefined && v !== null) one.offset = typeof v === "number" ? finiteNumber(v, "offset", "BaseKeyframe") : typeof v === "object" ? v : String(v);
          for (const k of members(f)) {
            const p = propertyOf(k);
            if (!p) continue;
            v = f[k];
            if (!Array.isArray(v)) one.pairs.push([p, String(v)]);
          }
        }
        read.push(one);
      }
      const offsets = read.map((f) => offsetOf(f.offset));
      inOrder(offsets);
      return spread(read.map((f, i) => {
        const out = newFrame();
        out.offset = offsets[i];
        for (const [p, v] of f.pairs) setValue(out, p, v);
        out.composite = f.composite;
        out.easing = easingOf(f.easing);
        return out;
      }));
    }
    let v = src.composite;
    const adds = v === undefined ? [] : listOf(v, (c) => composite(c, true, "BasePropertyIndexedKeyframe"));
    const eases = (v = src.easing) === undefined ? ["linear"] : listOf(v, String);
    const offs = (v = src.offset) === undefined || v === null ? [] : listOf(v, offsetOf);
    const at = new Map();
    for (const k of members(src)) {
      const p = propertyOf(k);
      if (!p) continue;
      const vals = listOf(src[k], String);
      vals.forEach((v, i) => {
        const o = vals.length === 1 ? 1 : i / (vals.length - 1);
        if (!at.has(o)) at.set(o, newFrame());
        setValue(at.get(o), p, v);
      });
    }
    const list = [...at].sort((a, b) => a[0] - b[0]).map((e) => e[1]);
    let last = 0;
    list.forEach((f, i) => {
      if (i < offs.length && offs[i] !== null) {
        const o = offs[i];
        if (typeof o === "number") {
          if (o < last) throw new TypeError("Offsets must be monotonically non-decreasing.");
          last = o;
          if (o < 0 || o > 1) throw new TypeError("Offsets must be null or in the range [0,1].");
        }
        f.offset = o;
      }
      if (eases.length) f.easing = easingOf(eases[i % eases.length]);
      if (adds.length) f.composite = adds[i % adds.length];
    });
    for (let i = list.length; i < eases.length; i++) easingOf(eases[i]);
    return spread(list);
  };

  // ---- effects
  const ways = ["normal", "reverse", "alternate", "alternate-reverse"], fills = ["none", "forwards", "backwards", "both", "auto"];
  const plain = { delay: 0, direction: "normal", duration: "auto", easing: "linear", endDelay: 0, fill: "auto", iterationStart: 0, iterations: 1 };
  // timed is old with what o says, whose members are read in the order of IDL.
  const timed = (old, o, dict) => {
    if (o === undefined || o === null) return old;
    if (typeof o !== "object" && typeof o !== "function") o = { duration: +o };
    const said = {};
    for (const k of ["delay", "direction", "duration", "easing", "endDelay", "fill", "iterationStart", "iterations"]) {
      const v = o[k];
      if (v === undefined) continue;
      if (k === "delay" || k === "endDelay") {
        if (v instanceof CSSNumericValue) {
          if (!(v instanceof CSSUnitValue && v.unit === "percent")) throw new TypeError("Delay must be a finite double or percentage for animation delay.");
          said[k] = v;
        } else said[k] = finiteNumber(v, k, dict);
      } else if (k === "iterationStart") said[k] = finiteNumber(v, k, dict);
      else if (k === "iterations") said[k] = +v;
      else if (k === "duration") said[k] = typeof v === "number" || v instanceof CSSNumericValue ? v : typeof v === "object" ? String(v) : typeof v === "string" ? v : +v;
      else {
        said[k] = String(v);
        const all = k === "direction" ? ways : k === "fill" ? fills : null;
        if (all && !all.includes(said[k])) throw new TypeError("Failed to read the '" + k + "' property from '" + dict + "': The provided value '" + v + "' is not a valid enum value of type " + (k === "fill" ? "FillMode" : "PlaybackDirection") + ".");
      }
    }
    if (said.iterationStart < 0) throw new TypeError("iterationStart must be non-negative");
    if (said.iterations !== undefined && !(said.iterations >= 0)) throw new TypeError("iterationCount must be non-negative");
    if (said.duration !== undefined) {
      if (said.duration instanceof CSSNumericValue) throw new TypeError("Setting duration using CSSNumericValue is not supported.");
      if (said.duration !== "auto" && !(typeof said.duration === "number" && said.duration >= 0)) throw new TypeError("duration must be non-negative or auto");
    }
    if (said.easing !== undefined) said.easing = easingOf(said.easing);
    return Object.assign({}, old, said);
  };
  const near = (a, b, lined) => a === b || Math.abs(a - b) < (lined ? 1e-6 : 1e-3); // a microsecond
  const ms = (v) => (typeof v === "number" ? v : 0);
  const share = (v) => (typeof v === "number" ? 0 : v.value / 100);

  class AnimationEffect {
    _t = plain; _of = null; // the animation it is in
    constructor() { if (new.target === AnimationEffect) throw new TypeError("Illegal constructor"); }
    getTiming() { if (this._of) this._of._sync(true); return Object.assign({}, this._t); }
    updateTiming(o) {
      const of = this._of;
      if (o !== undefined && o !== null && typeof o !== "object" && typeof o !== "function") throw new TypeError("Failed to execute 'updateTiming' on 'AnimationEffect': The provided value is not of type 'OptionalEffectTiming'.");
      if (of && of._lined() && o && o.iterations === Infinity) throw new TypeError("Effect iterations cannot be Infinity when used with Scroll Timelines");
      const t = timed(this._t, o, "OptionalEffectTiming");
      if (t === this._t) return;
      this._t = t;
      if (of) of._changed(Object.keys(plain).filter((k) => o[k] !== undefined));
    }
    // _all is its timing with what the timeline makes of it, in ms, or in
    // percent of a timeline of scrolling.
    _all() {
      const t = this._t, whole = this._of ? this._of._whole() : null;
      let delay = ms(t.delay), after = ms(t.endDelay), each = t.duration === "auto" ? 0 : t.duration;
      if (whole !== null) {
        if (t.duration === "auto") {
          const a = share(t.delay), b = share(t.endDelay), range = whole * (1 - a - b);
          each = t.iterations > 0 && t.iterations !== Infinity ? range / t.iterations : 0;
          delay = whole * a; after = each > 0 ? whole * b : whole;
        } else {
          const active = each === 0 || t.iterations === 0 ? 0 : each * t.iterations, all = Math.max(0, delay + active + after);
          if (all === 0) delay = after = each = 0;
          else if (all === Infinity) { delay = after = 0; each = whole / t.iterations; } else { delay = delay / all * whole; after = after / all * whole; each = each / all * whole; }
        }
      }
      const active = each === 0 || t.iterations === 0 ? 0 : each * t.iterations;
      return { delay, after, each, active, end: Math.max(0, delay + active + after), whole };
    }
    _end() { return this._all().end; }
    // _where is what it is at local: its phase, how far and in which iteration,
    // with progress null if it isn't in effect.
    _where(local, back, inclusive) {
      const t = this._t, a = this._all(), out = { phase: "none", progress: null, iteration: null };
      if (local === null) return out;
      const from = Math.max(0, Math.min(a.delay, a.end)), to = Math.max(0, Math.min(a.delay + a.active, a.end));
      const lined = a.whole !== null;
      if (near(local, from, lined)) local = from;
      if (near(local, to, lined) && local !== from) local = to;
      const edge = !inclusive && !(a.whole !== null && this._of && this._of._ends());
      const phase = local < from || (local === from && back && edge) ? "before" : local > to || (local === to && !back && edge) ? "after" : "active";
      out.phase = phase;
      const fill = t.fill === "auto" ? "none" : t.fill;
      let at;
      if (phase === "before") {
        if (fill !== "backwards" && fill !== "both") return out;
        at = Math.max(0, local - a.delay);
      } else if (phase === "active") at = local - a.delay;
      else {
        if (fill !== "forwards" && fill !== "both") return out;
        at = Math.max(0, Math.min(a.active, local - a.delay));
      }
      const times = (a.each === 0 ? (phase === "before" ? 0 : t.iterations) : at / a.each) + t.iterationStart;
      let far = times === Infinity ? t.iterationStart % 1 : times % 1;
      if (Math.abs(1 - far) < 1e-9) far = 0;
      if (Math.abs(far) < 1e-9 && phase !== "before" && near(at, a.active, lined) && t.iterations !== 0) far = 1;
      const n = phase === "after" && t.iterations === Infinity ? Infinity : far === 1 ? Math.max(0, Math.floor(times + 1e-9) - 1) : Math.floor(times + 1e-9);
      const even = n === Infinity || n % 2 === 0;
      const on = t.direction === "normal" || (t.direction !== "reverse" && (t.direction === "alternate") === even);
      if (!on) far = 1 - far;
      out.iteration = n;
      out.progress = t.easing === "linear" ? far : host("eased", t.easing, far, on ? phase === "before" : phase === "after");
      return out;
    }
    getComputedTiming() {
      if (this._of) this._of._sync(true);
      const a = this._all(), local = this._of ? this._of._now() : null, w = this._where(local, !!this._of && this._of.playbackRate < 0);
      const say = (v) => (v === null || a.whole === null ? v : percent(v));
      return Object.assign({}, this._t, { duration: say(a.each), fill: this._t.fill === "auto" ? "none" : this._t.fill,
        activeDuration: say(a.active), endTime: say(a.end), localTime: say(local), progress: w.progress, currentIteration: w.iteration });
    }
  }
  const elementOrNull = (v, what) => {
    if (v === null || v === undefined) return null;
    if (!isElement(v)) throw new TypeError(what + "Failed to convert value to 'Element'.");
    return v;
  };
  const pseudoOf = (v) => {
    if (v === null || v === undefined) return null;
    v = String(v);
    const m = /^::?([a-z-]+)(\([^]*\))?$/i.exec(v);
    let ok = !!m && !(m[0][1] !== ":" && !/^:(before|after|first-line|first-letter)$/i.test(v));
    if (ok && /^(part|slotted|cue|-)/i.test(m[1])) ok = false;
    else if (ok && !/^view-transition/i.test(m[1])) try { ok = g.CSS.supports("selector(" + v + ")"); } catch { ok = false; }
    if (!ok) throw new DOMException(v + " is a syntactically invalid pseudo-element", "SyntaxError");
    return "::" + m[1].toLowerCase() + (m[2] || "");
  };
  const framesOf = (rows) => rows.map(([offset, easing, adds, ...props]) => {
    const f = { offset, computedOffset: offset, easing, composite: adds || "auto", props: {} };
    for (let i = 0; i < props.length; i += 2) f.props[props[i]] = props[i + 1];
    return f;
  });
  class KeyframeEffect extends AnimationEffect {
    #target = null; #frames = []; #pseudo = null; #adds = "replace";
    _css = false; // its keyframes are those of the style sheets
    constructor(target, frames, o) {
      super();
      if (!arguments.length) throw new TypeError("Failed to construct 'KeyframeEffect': 1 argument required, but only 0 present.");
      if (target instanceof KeyframeEffect && arguments.length === 1) {
        this.#target = target.target; this.#frames = target._frames(); this.#pseudo = target.pseudoElement; this._t = target.getTiming(); this.#adds = target.composite;
        return;
      }
      if (arguments.length < 2) throw new TypeError("Failed to construct 'KeyframeEffect': Overload resolution failed.");
      this.#target = elementOrNull(target, "Failed to construct 'KeyframeEffect': ");
      this._t = timed(plain, o, "EffectTiming");
      if (o && typeof o === "object") {
        const c = o.composite, p = o.pseudoElement;
        if (c !== undefined) this.#adds = composite(c, false, "KeyframeEffectOptions");
        this.#pseudo = pseudoOf(p);
      }
      this.#frames = keyframes(frames, "construct 'KeyframeEffect'");
    }
    get composite() { return this.#adds; }
    set composite(v) { v = String(v); if (!adders.includes(v)) return; this.#adds = v; if (this._of) this._of._changed(["composite"]); }
    get target() { return this.#target; }
    set target(v) { v = elementOrNull(v, "Failed to set the 'target' property on 'KeyframeEffect': "); if (v === this.#target) return; this.#moved(() => { this.#target = v; }); }
    get pseudoElement() { return this.#pseudo; }
    set pseudoElement(v) { v = pseudoOf(v); if (v === this.#pseudo) return; this.#moved(() => { this.#pseudo = v; }); }
    #moved(to) { this.#own(); if (this._of) this._of._drop(); to(); if (this._of) this._of._changed(["target"]); }
    #own() { if (this._css) { this.#frames = this._frames(true); this._css = false; } }
    // _keep has it keep the rows that the host had of its keyframes.
    _keep(rows) { if (this._css) { this.#frames = framesOf(rows || []); this._css = false; } }
    // _frames are its keyframes, those of the style sheets with computed values
    // and, but for raw, with what the element is where they say nothing.
    _frames(raw) {
      if (!this._css) return this.#frames.map((f) => Object.assign({}, f, { props: Object.assign({}, f.props) }));
      const rows = host("motionFrames", this._of ? this._of._id : 0, !!raw);
      return rows ? framesOf(rows) : this.#frames;
    }
    getKeyframes() {
      if (this._of) this._of._sync(true);
      const all = this._frames();
      return all.map((f) => {
        const out = { offset: f.offset !== null && typeof f.offset === "object" ? { offset: f.offset.offset, rangeName: f.offset.rangeName } : f.offset, easing: f.easing, composite: f.composite };
        for (const p of Object.keys(f.props)) out[camel(p)] = f.props[p];
        out.computedOffset = f.computedOffset;
        return out;
      });
    }
    setKeyframes(f) {
      if (!arguments.length) throw new TypeError("Failed to execute 'setKeyframes' on 'KeyframeEffect': 1 argument required, but only 0 present.");
      f = keyframes(f, "execute 'setKeyframes' on 'KeyframeEffect'");
      this._css = false;
      this.#frames = f;
      if (this._of) this._of._changed(["keyframes"]);
    }
    _detach() { this.#own(); }
    _adds(v) { this.#adds = v; }
    _props() { return [...new Set(this._frames().flatMap((f) => Object.keys(f.props)))]; }
    _rows() {
      return this._frames(true).map((f) => [f.computedOffset ?? 0, Object.keys(f.props).sort((a, b) => rank(a) - rank(b)).map((p) => p + ":" + f.props[p]).join(";"), f.easing, f.composite === "auto" ? this.#adds : f.composite]);
    }
  }

  // ---- animations, after Chromium's core/animation/animation.cc
  const { setTimeout, clearTimeout } = g;
  const waiting = new Set(); // those that begin or stop with the next frame
  const due = new Set(); // those that may be at their end
  let replaces = false; // some have ended, and may hide others that have
  let events = []; // to be sent as the next frame begins
  const wantFrame = () => { if (g.document.hidden) setTimeout(() => { _int.__motionFrame(); _int.__motionFramed(); }, 0); else __raf(0); };
  _int.__motionFrame = () => {
    host("motionFrame");
    told();
    for (const a of [...due]) { due.delete(a); a._look(); }
    if (replaces) { // after the promises of those that have ended
      replaces = false;
      for (const id of host("motionReplaced") || []) { const a = known.get(id); if (a) Promise.resolve().then(() => a._removed()); }
    }
    if (!events.length) return;
    const now = events;
    events = [];
    for (const [target, ev] of now) _int.__dispatchTo(target, ev);
  };
  // _int.__motionFramed is called when the callbacks of a frame have run.
  _int.__motionFramed = () => {
    if (!waiting.size) return;
    for (const a of [...waiting]) if (a._ready()) waiting.delete(a);
  };
  // told does what the host has to say of the animations since the last time.
  // With flush the styles are brought up to date for it.
  const made = []; // new ones, of which the developer tools hear how they go on
  const told = (flush) => {
    for (const row of host("motionTold", !!flush) || []) {
      if (typeof row[0] === "number") { _int.__animated(row[0], row[1], row[2]); continue; }
      const [type, id, name, elapsedTime, pseudoElement] = row, el = _int.__wrap(id);
      if (el) { events.push([el, _int.__motionOf(type, name, elapsedTime, pseudoElement)]); wantFrame(); }
    }
    // Those that began longer ago than a frame run already. All are made first, as in Chromium.
    for (const a of made.splice(0)) spied(a);
  };
  _int.__motionTold = () => told();
  const promise = () => {
    const o = { settled: false };
    o.p = new Promise((y, n) => { o.done = (v) => { o.settled = true; y(v); }; o.no = () => { o.settled = true; n(new DOMException("The user aborted a request.", "AbortError")); }; });
    o.p.catch(() => {});
    return o;
  };

  class Animation extends EventTarget {
    #effect = null; #start = null; #hold = null; #rate = 1; #next = null; // the rate that it gets as it is ready
    #wait = ""; // "play" or "pause", until it is ready
    #ready = null; #finished = null; #before = null; // the time when that was looked at last
    #told = false; #telling = false; #queued = false; // of its end
    #align = false; // it starts where the range of the timeline does
    #replace = "active"; #timer = 0; #sent = false;
    #from = "normal"; #to = "normal"; #id = "";
    constructor(effect = null, tl) {
      super();
      this._id = ++ids;
      if (effect !== null && !(effect instanceof AnimationEffect)) throw new TypeError("Failed to construct 'Animation': parameter 1 is not of type 'AnimationEffect'.");
      if (tl !== undefined && tl !== null && !(tl instanceof AnimationTimeline)) throw new TypeError("Failed to construct 'Animation': parameter 2 is not of type 'AnimationTimeline'.");
      this._tl = tl === undefined ? timeline : tl;
      if (effect) {
        if (this._lined() && effect._t.iterations === Infinity) throw new TypeError("Failed to construct 'Animation': Effect iterations cannot be Infinity when used with Scroll Timelines");
        if (effect._of) effect._of.effect = null;
        this.#effect = effect; effect._of = this;
      }
      if (spy && !(this instanceof CSSAnimation || this instanceof CSSTransition)) spied(this, true);
    }
    get id() { return this.#id; }
    set id(v) { this.#id = String(v); }
    get effect() { return this.#effect; }
    set effect(e) {
      if (e === undefined) e = null;
      if (e !== null && !(e instanceof AnimationEffect)) throw new TypeError("Failed to set the 'effect' property on 'Animation': Failed to convert value to 'AnimationEffect'.");
      const old = this.#effect;
      if (e === old) return;
      if (old) { old._detach(); old._of = null; }
      if (!e || !this.#css) this._drop();
      if (e) { if (e._of) e._of.effect = null; e._detach(); e._of = this; }
      this.#effect = e;
      this._changed(["effect", ...Object.keys(plain), "keyframes"]);
    }
    get timeline() { return this._tl; }
    set timeline(v) {
      if (v === undefined) v = null;
      if (v !== null && !(v instanceof AnimationTimeline)) throw new TypeError("Failed to set the 'timeline' property on 'Animation': Failed to convert value to 'AnimationTimeline'.");
      const was = this._tl;
      if (v === was) return;
      const state = this.#state(), t = this._now(), end = this.#end(), lined = was instanceof ScrollTimeline;
      const part = t !== null && end !== 0 && end !== Infinity ? t / end : null;
      this._tl = v;
      if (this._lined()) {
        if (state !== "idle" && part !== null) { this.#start = null; this.#hold = part * this.#end(); }
        if (state === "running" || state === "finished") { this.#play(true); this._send(); return; }
      } else if (t !== null && lined && part !== null) this.#seek(part * this.#end());
      if (this.#start === null && this.#hold === null) { if (this.#wait === "pause") this.#pause(); else if (this.#wait === "play") this.#play(true); }
      if (this.#start !== null) this.#hold = null;
      this.#update(false);
      this._send();
    }
    // What follows scrolling has its times in percent of the timeline.
    _lined() { return this._tl instanceof ScrollTimeline; }
    _line() { return lineAt(this._tl, this.#from, this.#to); }
    _whole() { if (!this._lined()) return null; const l = this._line(); return l ? Math.max(0, l[3] - l[2]) : 100; }
    // _ends reports whether the range ends where the timeline does, where the
    // effect goes on to show.
    _ends() { const l = this._line(); return !!l && (this.#rate < 0 ? l[2] <= 0 : l[3] >= 100); }
    get rangeStart() { return rangeOf(this.#from, false); }
    set rangeStart(v) { this.#from = rangeEnd(v, "rangeStart", false); this._send(); }
    get rangeEnd() { return rangeOf(this.#to, true); }
    set rangeEnd(v) { this.#to = rangeEnd(v, "rangeEnd", true); this._send(); }
    get overallProgress() { const t = this._now(), end = this.#end(); return t === null || !this.#effect ? null : end === Infinity ? 0 : end <= 0 ? (t < 0 ? 0 : 1) : Math.min(1, Math.max(0, t / end)); }
    get pending() { this._sync(true); return this.#wait !== ""; }
    get replaceState() { return this.#replace; }
    get ready() {
      if (!this.#ready) { this.#ready = promise(); if (!this.#wait) this.#ready.done(this); }
      return this.#ready.p;
    }
    get finished() {
      if (!this.#finished) { this.#finished = promise(); if (this.#state() === "finished" && !this.#telling) this.#finished.done(this); }
      return this.#finished.p;
    }

    // ---- its time
    #clock() {
      if (!this._tl) return null;
      if (!this._lined()) return this._tl.currentTime;
      const l = this._line();
      return l ? l[1] : null;
    }
    #begun() {
      if (this.#start === null || !this.#align || !this._lined()) return this.#start;
      const l = this._line();
      return l ? (this.#rate < 0 ? l[3] : l[2]) : null;
    }
    #free() { const s = this.#begun(), c = this.#clock(); return s === null || c === null ? null : (c - s) * this.#rate; }
    _now() {
      if (this.#hold !== null) return this.#hold;
      const t = this.#free();
      if (t === null || this.#wait || this._lined()) return t;
      // The frame that is to come will find it at its end.
      const rate = this.#coming(), end = this.#end();
      if (rate > 0 && t > end) return this.#before !== null && this.#before > end ? this.#before : end;
      if (rate < 0 && t < 0) return this.#before !== null && this.#before < 0 ? this.#before : 0;
      return t;
    }
    #coming() { return this.#next === null ? this.#rate : this.#next; }
    #arrive() { if (this.#next !== null) { this.#rate = this.#next; this.#next = null; } }
    #end() { return this.#effect ? this.#effect._end() : 0; }
    #limited(t) { const r = this.#coming(); return t !== null && ((r < 0 && t <= 0) || (r > 0 && (t >= this.#end() || near(t, this.#end(), this._lined())))); }
    #state() {
      const t = this._now();
      if (t === null && this.#start === null && !this.#wait) return "idle";
      if (this.#wait === "pause" || (this.#start === null && this.#wait !== "play")) return "paused";
      return this.#limited(t) ? "finished" : "running";
    }
    get playState() { this._sync(true); return this.#state(); }
    #say(t) { return t === null || !this._lined() ? t : percent(t); }
    #read(v, name) {
      const what = "Failed to set the '" + name + "' property on 'Animation': ";
      if (v === null || v === undefined) return null;
      if (this._lined()) {
        if (!(v instanceof CSSNumericValue)) throw new TypeError(what + "Invalid " + name + ". Setting " + name + " using absolute time values is not supported for progress based animations.");
        if (!(v instanceof CSSUnitValue && v.unit === "percent")) throw new TypeError(what + "Invalid " + name + ". CSSNumericValue must be a percentage for progress based animations.");
        return v.value;
      }
      if (v instanceof CSSNumericValue) {
        if (v instanceof CSSUnitValue) { if (v.unit === "s") return v.value * 1000; if (v.unit === "ms" || v.unit === "number") return v.value; }
        throw new TypeError(what + "Invalid " + name + ". CSSNumericValue must be either a number or a time value for time based animations.");
      }
      v = +v;
      if (!Number.isFinite(v)) throw new TypeError(what + "The provided double value is non-finite.");
      return v;
    }
    get startTime() { this._sync(false); return this.#say(this.#align && this._lined() && this.#clock() === null ? 0 : this.#begun()); }
    set startTime(v) {
      v = this.#read(v, "startTime");
      const stood = this.#state() === "paused";
      this.#align = false;
      const c = this.#clock();
      if (c === null && v !== null) this.#hold = null;
      const was = this._now();
      this.#arrive();
      this.#start = v;
      if (v !== null) { if (this.#rate !== 0) this.#hold = null; } else this.#hold = was;
      this.#settled();
      this.#update(true);
      this.#byScript(stood);
      this._send();
    }
    get currentTime() { this._sync(false); return this.#say(this._now()); }
    set currentTime(v) {
      if (v === null || v === undefined) { if (this._now() !== null) throw new TypeError("Failed to set the 'currentTime' property on 'Animation': currentTime may not be changed from resolved to unresolved"); return; }
      const begun = this.#begun(), align = this.#align;
      v = this.#read(v, "currentTime");
      if (align) { this.#align = false; this.#start = begun; }
      this.#seek(v);
      if (this.#wait === "pause") { this.#hold = v; this.#arrive(); this.#start = null; this.#settled(); }
      this.#update(true);
      this._send();
    }
    #seek(t) {
      const c = this.#clock();
      if (this.#hold !== null || this.#start === null || c === null || this.#rate === 0) this.#hold = t; else this.#start = c - t / this.#rate;
      if (c === null) this.#start = null;
      this.#before = null;
    }
    // #settled ends the waiting before the frame does.
    #settled() { if (!this.#wait) return; this.#wait = ""; waiting.delete(this); if (this.#ready && !this.#ready.settled) this.#ready.done(this); }

    get playbackRate() { return this.#rate; }
    set playbackRate(v) {
      v = finite(v, "set the 'playbackRate' property on 'Animation'");
      const lined = this._lined(), turns = (this.#coming() < 0) !== (v < 0), t = this._tl && !lined ? this._now() : null;
      this.#next = null;
      this.#rate = v;
      if (t !== null) { this.currentTime = t; return; }
      if (lined && turns && this.#start !== null && !this.#align) this.#start = this.#end() - this.#start;
      this._send();
    }
    updatePlaybackRate(v) {
      if (!arguments.length) throw new TypeError("Failed to execute 'updatePlaybackRate' on 'Animation': 1 argument required, but only 0 present.");
      v = finite(v, "execute 'updatePlaybackRate' on 'Animation'");
      const state = this.#state();
      this.#next = v;
      if (this.#wait) return;
      if (state === "running") this.#play(false);
      else {
        if (state === "finished") {
          const t = this.#free(), c = this.#clock();
          if (v === 0) this.#start = c; else if (c !== null) this.#start = t === null ? null : c - t / v;
        }
        this.#arrive();
        if (state === "finished") this.#update(false);
      }
      this._send();
    }

    // ---- what scripts have it do
    play() { this.#play(true); if (this.#css) this.#css.own.add("state"); this._send(); }
    #play(rewind) {
      const stopping = this.#wait === "pause", was = this.#wait !== "", lined = this._lined(), rate = this.#coming(), t = this._now(), end = this.#end();
      if (rate > 0 && rewind && !lined && (t === null || t < 0 || t >= end)) this.#hold = 0;
      else if (rate < 0 && rewind && !lined && (t === null || t <= 0 || t > end)) {
        if (end === Infinity) fail("InvalidStateError", "Failed to execute 'play' on 'Animation': Cannot play reversed Animation with infinite target effect end.");
        this.#hold = end;
      } else if (rate === 0 && t === null) this.#hold = 0;
      if (lined && rewind) { this.#align = true; this.#hold = t; }
      if (this.#hold !== null) this.#start = null;
      if (was) this.#wait = "";
      if (this.#hold === null && !lined && !stopping && this.#next === null) { waiting.delete(this); return; }
      if (this.#ready && !was) this.#ready = null;
      this.#await("play");
      this.#told = false;
      this.#replace = this.#replace === "removed" ? "active" : this.#replace;
      this.#update(false);
    }
    #await(what) { this.#wait = what; waiting.add(this); wantFrame(); }
    pause() { this.#pause(); if (this.#css) this.#css.own.add("state"); this._send(); }
    #pause() {
      if (this.#wait === "pause" || this.#state() === "paused") return;
      const lined = this._lined();
      if (this._now() === null && !lined) {
        if (this.#rate >= 0) this.#hold = 0;
        else {
          if (this.#end() === Infinity) fail("InvalidStateError", "Failed to execute 'pause' on 'Animation': Cannot play reversed Animation with infinite target effect end.");
          this.#hold = this.#end();
        }
      }
      if (this.#hold === null && this.#start === null) this.#align = true;
      if (this.#wait !== "play") this.#ready = null;
      this.#await("pause");
      this.#update(false);
    }
    reverse() {
      if (this.#clock() === null) fail("InvalidStateError", "Failed to execute 'reverse' on 'Animation': Cannot reverse an animation with no active timeline");
      const was = this.#next, stood = this.#state() === "paused";
      this.#next = -this.#coming() || 0;
      if (this.#next < 0 && this.#end() === Infinity && !this._lined()) { this.#next = was; fail("InvalidStateError", "Failed to execute 'reverse' on 'Animation': Cannot play reversed Animation with infinite target effect end."); }
      try { this.#play(true); } catch (e) { this.#next = was; throw e; }
      this.#byScript(stood);
      this._send();
    }
    finish() {
      const rate = this.#coming();
      if (rate === 0) fail("InvalidStateError", "Failed to execute 'finish' on 'Animation': Cannot finish Animation with a playbackRate of 0.");
      if (rate > 0 && this.#end() === Infinity) fail("InvalidStateError", "Failed to execute 'finish' on 'Animation': Cannot finish Animation with an infinite target effect end.");
      if (this.#align) { this.#start = this.#begun(); this.#align = false; }
      this.#arrive();
      const t = this.#rate < 0 ? 0 : this.#end(), c = this.#clock();
      this.#seek(t);
      if (this.#start === null && c !== null) this.#start = c - t / this.#rate;
      if (this.#wait && this.#start !== null) { if (this.#wait === "pause") this.#hold = null; this.#settled(); }
      this.#update(true, true);
      this._send();
    }
    cancel() {
      if (this.#css) this.#css.gone = true;
      const state = this.#state();
      if (state !== "idle") {
        if (this.#wait) {
          this.#wait = ""; waiting.delete(this);
          const old = this.#ready;
          this.#ready = null;
          if (old && !old.settled) old.no();
        }
        const old = this.#finished;
        if (old) { this.#finished = promise(); if (!old.settled) old.no(); }
        this.#tell("cancel", null);
      } else { this.#wait = ""; waiting.delete(this); }
      this.#arrive();
      this.#hold = this.#start = null;
      this.#told = this.#telling = false;
      if (this.#effect) this.#effect._detach();
      this._drop(true);
      if (spy) spied(this);
    }
    persist() { if (this.#replace === "persisted") return; this.#replace = "persisted"; this._send(); }
    commitStyles() {
      const e = this.#effect, el = e && e.target, what = "Failed to execute 'commitStyles' on 'Animation': ";
      if (!el || !el.style || e.pseudoElement) fail("NoModificationAllowedError", what + "Animation not associated with a styled element");
      if (!host("motionDrawn", _int.__idOf(el))) fail("InvalidStateError", what + "Target element is not rendered.");
      const w = e._where(this._now(), this.#rate < 0, true), vals = host("motionCommit", ...this.#row(this._now() ?? 0, this.#rate, false, false), w.progress, e._props()) || [];
      for (let i = 0; i < vals.length; i += 2) if (el.style.getPropertyValue(vals[i]) !== vals[i + 1]) el.style.setProperty(vals[i], vals[i + 1]);
    }

    // ---- frames, and its end
    // _ready begins or stops what waits for the frame. It reports false if there
    // is nothing yet that it could follow.
    _ready() {
      const c = this.#clock();
      if (!this.#wait) return true;
      if (c === null || (this._now() === null && !this.#align)) return this._lined() ? false : c === null;
      this.#commit(c);
      this._send();
      return true;
    }
    #commit(c) {
      const how = this.#wait;
      this.#wait = "";
      if (how === "play") {
        if (this.#align && this._lined()) { this.#arrive(); this.#hold = null; this.#start = 0; } else if (this.#hold !== null) {
          this.#arrive();
          if (this.#rate === 0) this.#start = c; else { this.#start = c - this.#hold / this.#rate; this.#hold = null; }
        } else if (this.#start !== null && this.#next !== null) {
          const t = (c - this.#start) * this.#rate;
          this.#arrive();
          if (this.#rate === 0) { this.#hold = t; this.#start = c; } else this.#start = c - t / this.#rate;
        }
      } else {
        if (this.#align && this.#hold === null) this.#start = 0;
        if (this.#start !== null && this.#hold === null) this.#hold = this.#free();
        this.#arrive();
        this.#start = null;
        this.#align = false;
      }
      if (this.#ready && !this.#ready.settled) this.#ready.done(this);
      this.#update(false);
    }
    // _look is when it may have come to its end, or left it.
    _look() { if (this.#state() !== "idle") { this.#update(false); this._send(); } }
    #update(sought, now) {
      if (this._lined() && this.#wait === "play" && this.#align) {
        this.#telling = this.#told = false;
        if (this.#finished && this.#finished.settled) this.#finished = promise();
        return;
      }
      const t = sought ? (this.#hold !== null ? this.#hold : this.#free()) : this.#free();
      if (t !== null && this.#start !== null && !this.#wait) {
        const rate = this.#coming(), end = this.#end(), was = this.#before;
        if (rate > 0 && (t >= end || near(t, end, this._lined()))) this.#hold = sought ? t : was !== null && was > end ? was : end;
        else if (rate < 0 && t <= 0) this.#hold = (sought ? t : was !== null && was <= 0 ? was : 0) || 0;
        else if (rate !== 0) {
          if (sought && this.#hold !== null) this.#start = this.#clock() - this.#hold / this.#rate;
          this.#hold = null;
        }
      }
      this.#before = this._now();
      if (this.#state() === "finished") {
        if (this.#told) return;
        if (now) this.#over();
        else {
          this.#telling = true;
          if (!this.#queued) { this.#queued = true; Promise.resolve().then(() => { this.#queued = false; if (!this.#telling) return; const c = this.#clock(); if (this.#wait && c !== null) { waiting.delete(this); this.#commit(c); this._send(); } this.#over(); }); }
        }
      } else {
        this.#telling = this.#told = false;
        if (this.#finished && this.#finished.settled) this.#finished = promise();
      }
    }
    #over() {
      if (this.#told) return;
      this.#telling = false;
      if (this.#state() !== "finished") return;
      if (this.#finished && !this.#finished.settled) this.#finished.done(this);
      this.#tell("finish", this._now());
      this.#told = true;
    }
    #tell(type, t) {
      events.push([this, new g.AnimationPlaybackEvent(type, { currentTime: this.#say(t), timelineTime: this._tl ? this._tl.currentTime : null })]);
      wantFrame();
    }
    _removed() { if (this.#replace === "persisted") return; this.#replace = "removed"; this.#sent = false; this.#tell("remove", this._now()); }
    // _shows reports whether it is among those of getAnimations().
    _shows() {
      const e = this.#effect;
      if (!e || this.#replace === "removed") return false;
      const w = e._where(this._now(), this.#rate < 0);
      return w.progress !== null || w.phase === "active" || (w.phase === "before" && this.#rate > 0) || (w.phase === "after" && this.#rate < 0);
    }

    // ---- the host shows it
    // _send tells the host how it goes on.
    _send() {
      this.#pass();
      if (spy) spied(this);
    }
    #pass() {
      const e = this.#effect, t = this._now();
      clearTimeout(this.#timer);
      if (this.#replace === "removed") return;
      if (!this._tl || !e || !(e.target instanceof g.Element) || t === null && !(this._lined() && (this.#start !== null || this.#wait))) { this._drop(!!e && !!e.target); this.#alone(t); return; }
      const on = !this.#wait && this.#start !== null && this.#hold === null && this.#rate !== 0;
      if (this._lined()) {
        const l = this._line(), whole = l ? l[3] - l[2] : 100, base = l ? (this.#rate < 0 ? l[3] : l[2]) : 0;
        const held = this.#start === null && !(this.#wait === "play" && this.#align), begun = this.#begun();
        const far = held ? (whole ? (this.#hold ?? 0) / whole : 0) : begun === null || !whole || this.#align ? 0 : (base - begun) * this.#rate / whole;
        this.#hand(0, !held, false, [...spec(this._tl, this.#from, this.#to), e._t.duration === "auto", held, far]);
        return;
      }
      if (!on) {
        if (e._where(t, this.#rate < 0).progress === null && !this._keeps() && !this._shows()) { this._drop(); return; }
      }
      const done = !on && this.#state() === "finished";
      if (done && !this.#css) { replaces = true; wantFrame(); }
      this.#hand(t, on, done);
    }
    _keeps() { return false; }
    // #alone waits for the end of what the host doesn't know of.
    #alone(t) {
      if (t === null || this.#wait || this.#start === null || this.#hold !== null || this.#rate === 0) return;
      const left = (this.#rate > 0 ? (this.#end() - t) / this.#rate : t / -this.#rate) / host("motionPace");
      if (left >= 0 && left < 2 ** 31) this.#timer = setTimeout(() => { due.add(this); wantFrame(); }, Math.max(0, left));
    }
    #hand(t, on, done, line) {
      known.set(this._id, this);
      this.#sent = true;
      this._tellHost(this.#row(t, this.#rate, on, done, line), t, this.#rate, on);
      if (this.#css) wantFrame(); // which sends its events
    }
    #row(t, rate, on, done, line) {
      const e = this.#effect, o = e._t, p = /^::?(before|after)$/i.exec(e.pseudoElement || "");
      return [this._id, _int.__idOf(e.target), p ? "::" + p[1].toLowerCase() : e.pseudoElement || "", e._rows(), line ? (o.duration === "auto" ? 0 : o.duration) : e._all().each,
        ms(o.delay), ms(o.endDelay), o.iterations, o.easing, o.direction, o.fill, t, rate, on, done, this.#replace === "persisted", line || null, o.iterationStart, this.#css ? this._name : "", this.#css ? (this instanceof CSSAnimation ? 1 : 2) : 0];
    }
    // Those of CSS are the host's until a script changes more than their time;
    // then they go on as those of scripts do, in their old place. #css is null
    // for others: own has what a script has set, and the styles don't any more.
    #css = null;
    _tellHost(row, t, rate, on) {
      const c = this.#css;
      if (c && c.syncing) return;
      if (!c || c.free || host("animateCSS", this._id, t, rate, on, c.own.has("state")) === false) { if (c) c.free = true; host("animate", ...row); }
    }
    _keeps() { return !!this.#css && !this.#css.gone; }
    // _changed is when a script has changed its effect.
    _changed(what) {
      const c = this.#css;
      if (c) { for (const k of what) c.own.add(k); c.free = true; }
      this.#update(false);
      this._send();
    }
    // _ofCSS makes it one of CSS, as the row of the host says.
    _ofCSS(row) {
      const [id, , , , name, current, playing, fresh] = row;
      this._id = id; this._name = name;
      this.#css = { own: new Set(), free: false, paused: !playing, syncing: false, gone: false };
      if (fresh) { this.#hold = current; this.#await(playing ? "play" : "pause"); } else if (playing) this.#start = now() - current; else this.#hold = current;
      this.#before = this._now();
      known.set(id, this);
      return this;
    }
    #byScript(was) { const c = this.#css; if (c && !c.syncing && was !== (this.#state() === "paused")) c.own.add("state"); }
    _took(rows) {
      if (this.#css) this.#css.gone = true;
      if (this.#effect && this.#effect._keep) this.#effect._keep(rows);
      this.#sent = false;
      this.cancel();
    }
    // _sync takes over what the styles say now, but for what a script has said.
    _sync(flush) {
      const c = this.#css;
      if (!c || c.syncing || c.gone) return;
      c.syncing = true;
      try {
        told(flush);
        const row = c.gone ? null : host("motion", this._id);
        if (!row) return;
        const e = this.#effect, f = facts(row);
        if (e && row[3] === 1) {
          if (!c.own.has("composite") && !c.own.has("effect")) e._adds(row[14]);
          for (const k of Object.keys(f)) if (c.own.has(k)) delete f[k];
          for (const k of Object.keys(f)) if (e._t[k] !== f[k]) { e._t = Object.assign({}, e._t, f); this.#update(false); break; }
        }
        if (c.paused === row[6]) {
          c.paused = !row[6];
          if (c.own.has("state")) return;
          if (c.paused) this.#pause(); else if (this.#state() === "paused") this.#play(false);
          if (spy) spied(this);
        }
      } finally { c.syncing = false; }
    }
    // _drop takes it from the host. One of CSS is over then, or cancelled.
    _drop(cancelled) { if (this.#sent || this._keeps() || cancelled && this._id < 0) { this.#sent = false; host("animateDrop", this._id, !!cancelled); } if (this._id > 0) known.delete(this._id); }
    _forget() { this.#sent = false; }

    // ---- for the developer tools
    // _unit is what they call the times of it in: what follows scrolling takes 16 µs
    // for each px.
    _unit() { const l = this._lined() ? this._line() : null; return l ? (l[5] - l[4]) * 0.016 / 100 : 1; }
    // _row is what they show of it (motionInfo in motionspy.go).
    _row() {
      const e = this.#effect, kind = this instanceof CSSAnimation ? 1 : this instanceof CSSTransition ? 2 : 0, lined = this._lined();
      let effect = null, line = null;
      if (e) {
        const t = e._t;
        effect = [ms(t.delay), ms(t.endDelay), t.iterationStart, t.iterations === Infinity ? -1 : t.iterations, e._all().each, t.direction, t.fill === "auto" ? "none" : t.fill, t.easing,
          e.target ? _int.__idOf(e.target) : 0, e.pseudoElement || "", kind === 2 ? [] : e._frames(true).map((f) => [f.computedOffset ?? 0, f.easing])];
      }
      if (lined) {
        const l = lines.get(this._tl), r = host("timelineAt", ...spec(this._tl, this.#from, this.#to)), of = this._tl.source;
        line = [of ? _int.__idOf(of) : 0, l.view && l.of ? _int.__idOf(l.of) : 0, across(l), r && r[0] ? r[4] : null, r && r[0] ? r[5] : null];
      }
      return [this._id, kind, this.#id || (kind ? this._name : ""), kind ? this._name : "", this.#state(), this.#wait !== "", this.#rate, this.#begun(), this._now() === null ? null : this._now() * this._unit(), effect, line];
    }
    _steer(what, v, w) {
      const c = this.#clock(), s = this.#begun(), far = c === null || s === null ? null : c - s, stood = this.#state() === "paused";
      switch (what) {
        case "time": { const t = stood || c === null ? this._now() : far; return t === null ? t : t * this._unit(); }
        case "pause":
          if (stood) return;
          this.pause();
          if ((c === null ? this._now() : far) !== null) this.#go(c === null ? this._now() : far);
          return;
        case "play": if (stood) { this.#play(false); if (this.#css) this.#css.own.add("state"); this._send(); } return;
        case "seek":
          if (!stood) this.play();
          this.#go(Math.min(v / this._unit(), this.#end()));
          return;
        case "timing": this.#effect.updateTiming({ duration: v, delay: w });
      }
    }
    #go(t) {
      if (this.#align) { this.#start = this.#begun(); this.#align = false; }
      this.#seek(t);
      if (this.#wait === "pause") { this.#hold = t; this.#arrive(); this.#start = null; this.#settled(); }
      this.#update(true);
      this._send();
    }
  }
  let spy = false; // the developer tools want to hear of all animations
  const watched = new Map(); // those they know, by id
  const spied = (a, made) => { watched.set(a._id, a); host("motionSpied", a._row(), !!made); };
  _int.__motionSpy = (on) => {
    watched.clear();
    spy = false;
    if (!on) return null;
    const l = list(null, true);
    spy = true;
    for (const a of l) watched.set(a._id, a);
    return l.filter((a) => a.effect.target.getRootNode() === g.document).map((a) => a._row());
  };
  _int.__motionObject = (id) => watched.get(id) ?? null;
  _int.__motionSteer = (id, what, v, w) => { const a = watched.get(id); return a ? a._steer(what, v, w) ?? null : null; };
  // __motionPace is called when their time goes at another pace.
  _int.__motionPace = () => { for (const a of known.values()) a._send(); };
  _int.__defineHandlers(Animation.prototype, ["onfinish", "oncancel", "onremove"]);

  const facts = (row) => ({ duration: row[8], delay: row[9], iterations: row[10] < 0 ? Infinity : row[10], direction: row[11], fill: row[12], easing: row[13] });
  const making = {};
  const ofCSS = (key) => { if (key !== making) throw new TypeError("Illegal constructor"); };
  class CSSAnimation extends Animation { constructor(key, e) { ofCSS(key); super(e); } get animationName() { return this._name; } }
  class CSSTransition extends Animation { constructor(key, e) { ofCSS(key); super(e); } get transitionProperty() { return this._name; } }
  const makeCSS = (C, row) => {
    const e = new KeyframeEffect(_int.__wrap(row[1]), null, { pseudoElement: row[2] || null });
    e._t = Object.assign({}, plain, facts(row));
    e._adds(row[14]);
    e._css = true;
    const a = new C(making, e)._ofCSS(row);
    if (spy) spied(a, true);
    return a;
  };

  const list = (node, below) => {
    const out = [];
    const rows = host("animations", node ? _int.__idOf(node) : 0, !!below) || [];
    told();
    for (const row of rows) {
      let a = known.get(row[0]);
      if (!a && row[3]) a = makeCSS(row[3] === 2 ? CSSTransition : CSSAnimation, row);
      if (a && a._shows()) out.push(a);
    }
    return out;
  };
  // __animated is told by the host that an animation has come to its end, or
  // has been taken away.
  _int.__animated = (id, how, rows) => {
    const a = known.get(id);
    if (how === "new") { // that the developer tools want to know of
      const row = !a && host("motion", id);
      if (row) made.push(makeCSS(row[3] === 2 ? CSSTransition : CSSAnimation, row));
      return;
    }
    if (!a) return;
    if (how === "end" || how === "there" || how === "back") { due.add(a); wantFrame(); } else if (how === "line") { waiting.add(a); wantFrame(); } else if (how === "cancel") {
      known.delete(id);
      a._took(rows);
    } else if (how === "style") { a._sync(false); if (spy) spied(a); }
    else if (how === "gone") a._forget();
  };

  Object.defineProperties(g.Element.prototype, {
    animate: { writable: true, enumerable: true, configurable: true, value: function animate(keyframes, options = undefined) {
      if (!arguments.length) throw new TypeError("Failed to execute 'animate' on 'Element': 1 argument required, but only 0 present.");
      const o = options && typeof options === "object" ? options : null, effect = new KeyframeEffect(this, keyframes, options), tl = o ? o.timeline : undefined;
      const a = new Animation(effect, tl);
      if (o) {
        if (o.id !== undefined) a.id = o.id;
        if (o.rangeStart !== undefined) a.rangeStart = o.rangeStart;
        if (o.rangeEnd !== undefined) a.rangeEnd = o.rangeEnd;
      }
      a.play();
      return a;
    } },
    getAnimations: { writable: true, enumerable: true, configurable: true, value: function getAnimations(options = {}) { return list(this, options && options.subtree); } },
  });
  Object.defineProperties(g.Document.prototype, {
    getAnimations: { writable: true, enumerable: true, configurable: true, value: function getAnimations() { return list(null, true).filter((a) => { const r = a.effect.target.getRootNode(); return r === this || !(r instanceof g.ShadowRoot); }); } },
    timeline: { get() { return timeline; }, enumerable: true, configurable: true },
  });
  if (g.ShadowRoot) Object.defineProperty(g.ShadowRoot.prototype, "getAnimations", { writable: true, enumerable: true, configurable: true, value: function getAnimations() {
    return list(null, true).filter((a) => a.effect && a.effect.target && a.effect.target.getRootNode() === this);
  } });
  for (const [name, C] of Object.entries({ AnimationTimeline, DocumentTimeline, ScrollTimeline, ViewTimeline, AnimationEffect, KeyframeEffect, Animation, CSSAnimation, CSSTransition })) define(g, name, C);
})();
