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

  class AnimationTimeline { get currentTime() { return now(); } get duration() { return null; } }
  class DocumentTimeline extends AnimationTimeline {
    #origin;
    constructor(o = {}) { super(); this.#origin = +(o && o.originTime) || 0; }
    get currentTime() { return now() - this.#origin; }
  }
  const timeline = new DocumentTimeline();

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
    if (typeof src !== "object") throw new TypeError("Failed to execute 'animate' on 'Element': The provided value is not of type 'object'.");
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
    _length() { return this._t.duration === "auto" ? 0 : this._t.duration; }
    _active() { const d = this._length(); return d === 0 || this._t.iterations === 0 ? 0 : d * this._t.iterations; }
    _end() { return Math.max(0, this._t.delay + this._active() + this._t.endDelay); }
    getComputedTiming() {
      const t = this._t, d = this._length(), active = this._active();
      const out = Object.assign(this.getTiming(), { duration: d, fill: t.fill === "auto" ? "none" : t.fill, activeDuration: active, endTime: this._end(), localTime: null, progress: null, currentIteration: null });
      const local = this._of ? this._of.currentTime : null;
      if (local === null) return out;
      out.localTime = local;
      const at = local - t.delay, back = this._of.playbackRate < 0;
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
    id = "";
    constructor(effect, tl) {
      super();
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
    set timeline(v) { this._tl = v; }
    get pending() { return false; }
    get replaceState() { return this.#replace; }
    get ready() { return Promise.resolve(this); }
    get startTime() { return this.#start; }
    set startTime(v) { this.#hold = v === null ? this.currentTime : null; this.#start = v === null ? null : +v; this.#done = false; this._send(); }
    get currentTime() {
      if (this.#hold !== null) return this.#hold;
      if (this.#start === null) return null;
      const t = (now() - this.#start) * this.#rate;
      return this.#rate > 0 ? Math.min(t, this.#end()) : this.#rate < 0 ? Math.max(t, 0) : t;
    }
    set currentTime(v) {
      if (v === null) { if (this.currentTime !== null) throw new TypeError("Failed to set the 'currentTime' property on 'Animation': currentTime may not be changed from resolved to unresolved"); return; }
      this.#seek(+v);
      this.#done = false;
      this._send();
    }
    get playbackRate() { return this.#rate; }
    set playbackRate(v) { const t = this.currentTime; this.#rate = +v; if (t !== null) { this.#seek(t); this.#done = false; this._send(); } }
    updatePlaybackRate(v) { this.playbackRate = v; }
    get playState() {
      const t = this.currentTime;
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
      const t = this.currentTime;
      if (this.#start === null && t !== null && !this.#done) return;
      if (this.#done) this.#finished = null;
      this.#hold = t === null ? (this.#rate < 0 ? this.#end() : 0) : t;
      this.#start = null; this.#done = false;
      this._send();
    }
    reverse() { const t = this.currentTime; this.#rate = -this.#rate; this.#start = this.#start ?? 0; if (t !== null) this.#seek(t); this.play(); }
    finish() {
      if (this.#rate === 0 || (this.#rate > 0 && this.#end() === Infinity)) fail("InvalidStateError", "Failed to execute 'finish' on 'Animation': Cannot finish Animation with an infinite target effect end.");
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
      Promise.resolve().then(() => _int.__dispatchTo(this, new g.AnimationPlaybackEvent(type, { currentTime, timelineTime: now() })));
    }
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
      const e = this.#effect, t = this.currentTime;
      if (this.#replace === "removed") return;
      if (t === null || !e || !(e.target instanceof g.Element)) return this._drop();
      const o = e._t, fill = o.fill, on = this.#start !== null && !this.#done;
      if (this.#done && (this.#rate > 0 ? fill !== "forwards" && fill !== "both" && !(o.endDelay < 0) : fill !== "backwards" && fill !== "both" && o.delay > 0)) return this._drop();
      known.set(this._id, this);
      this._tellHost(t, this.#rate, on, this.#done);
    }
    _tellHost(t, rate, on, done) {
      const e = this.#effect, o = e._t;
      const p = /^::?(before|after)$/i.exec(e.pseudoElement || "");
      host("animate", this._id, _int.__idOf(e.target), p ? "::" + p[1].toLowerCase() : "", e._rows(),
        e._length(), o.delay, o.endDelay, o.iterations, o.easing, o.direction, o.fill, t, rate, on, done, this.#replace === "persisted");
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
    } else a._removed();
  };

  Object.defineProperties(g.Element.prototype, {
    animate: { writable: true, enumerable: true, configurable: true, value: function animate(frames, o) {
      const a = new Animation(new KeyframeEffect(this, frames, o), o && o.timeline);
      if (o && typeof o === "object" && o.id !== undefined) a.id = String(o.id);
      a.play();
      return a;
    } },
    getAnimations: { writable: true, enumerable: true, configurable: true, value: function getAnimations(o) { return list(this, o && o.subtree); } },
  });
  Object.defineProperties(g.Document.prototype, {
    getAnimations: { writable: true, enumerable: true, configurable: true, value: function getAnimations() { return list(null, true); } },
    timeline: { get() { return timeline; }, enumerable: true, configurable: true },
  });
  for (const [name, C] of Object.entries({ AnimationTimeline, DocumentTimeline, AnimationEffect, KeyframeEffect, Animation, CSSAnimation, CSSTransition })) define(g, name, C);
})();
