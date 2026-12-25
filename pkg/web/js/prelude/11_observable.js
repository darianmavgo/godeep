// Observable and Subscriber, ported from Chromium 162's core/dom/observable.cc
// and subscriber.cc. All who subscribe while an observable is at work share one
// Subscriber. An observer in here is { next, error, complete }.
"use strict";
(function () {
  const g = globalThis;
  const _int = g.__internal;
  const { __define: define, __onAbort: onAbort, __reportError: report } = _int;
  const { AbortController, AbortSignal, Promise, TypeError, RangeError, Symbol, Set, Map } = g;
  const callable = (v) => typeof v === "function";
  const object = (v) => typeof v === "object" && v !== null || callable(v);
  const wrong = (op, why) => new TypeError("Failed to execute '" + op + "' on 'Observable': " + why);
  const quietly = (fn, ...args) => { try { fn(...args); } catch (e) { report(e); } };

  let subscriberFor, joinIt; // reach into a Subscriber
  let subscribe, observable, isObservable; // and into an Observable
  class Subscriber {
    #active = true; #control = new AbortController(); #teardowns = []; #all = new Set(); #off = new Map();
    constructor(key) { if (key !== joinIt) throw new TypeError("Illegal constructor"); }
    static {
      joinIt = (s, o, signal) => s.#join(o, signal);
      subscriberFor = (o, signal) => { const s = new Subscriber(joinIt); s.#join(o, signal, true); return s; };
    }
    #join(o, signal, first) {
      if (signal && signal.aborted) {
        if (first) this.#close(signal.reason);
        return;
      }
      this.#all.add(o);
      if (signal) this.#off.set(o, onAbort(signal, () => {
        if (!this.#active) return;
        this.#off.delete(o);
        this.#all.delete(o);
        if (this.#all.size === 0) this.#close(signal.reason);
      }));
    }
    #close(reason) {
      if (!this.#active) return;
      for (const off of this.#off.values()) off();
      this.#off.clear();
      this.#active = false;
      this.#control.abort(reason);
      const l = this.#teardowns;
      this.#teardowns = [];
      for (const fn of l.reverse()) quietly(fn);
    }
    next(value) { if (this.#active) for (const o of [...this.#all]) o.next(value); }
    error(error) {
      if (!this.#active) return report(error);
      this.#close(error);
      for (const o of [...this.#all]) o.error(error);
    }
    complete() {
      if (!this.#active) return;
      this.#close(undefined);
      for (const o of [...this.#all]) o.complete();
    }
    addTeardown(teardown) { if (this.#active) this.#teardowns.push(teardown); else quietly(teardown); }
    get active() { return this.#active; }
    get signal() { return this.#control.signal; }
  }

  // ---- What the page gives
  const member = (op, dict, o, name) => {
    const v = o[name];
    if (v !== undefined && !callable(v)) throw wrong(op, "Failed to read the '" + name + "' property from '" + dict + "': The provided value is not of type 'Function'.");
    return v;
  };
  const functions = (op, dict, v, names) => { // of a function or a dictionary
    if (callable(v)) return { next: v };
    if (v === undefined || v === null) return {};
    if (!object(v)) throw wrong(op, "The provided value is not of type '" + dict + "'.");
    const o = {};
    for (const n of names) o[n] = member(op, dict, v, n);
    return o;
  };
  const signalOf = (op, options) => {
    const s = options === undefined || options === null ? undefined : options.signal;
    if (s !== undefined && !(s instanceof AbortSignal)) throw wrong(op, "Failed to read the 'signal' property from 'SubscribeOptions': Failed to convert value to 'AbortSignal'.");
    return s;
  };
  const count = (v) => { v = Math.trunc(Number(v)); return v !== v || Math.abs(v) === Infinity ? 0 : v < 0 ? v + 2 ** 64 : v; };

  // ---- What an observable is made of
  const from = (value, op) => {
    if (isObservable(value)) return value;
    if (object(value)) {
      let method = value[Symbol.asyncIterator];
      if (method !== undefined && method !== null) {
        if (!callable(method)) throw wrong(op, "@@asyncIterator must be a callable.");
        return observable((s) => iterateLater(s, value));
      }
      method = value[Symbol.iterator];
      if (method !== undefined && method !== null) {
        if (!callable(method)) throw wrong(op, "@@iterator must be a callable.");
        return observable((s) => iterate(s, value));
      }
    }
    if (value instanceof Promise) {
      return observable((s) => { value.then((v) => { s.next(v); s.complete(); }, (e) => s.error(e)); });
    }
    throw wrong(op, "Cannot convert value to an Observable. Input value must be an Observable, async iterable, iterable, or Promise.");
  };
  const steps = (value, method) => {
    const it = method.call(value);
    if (!object(it)) throw new TypeError("Result of the Symbol.iterator method is not an object");
    return { it, next: it.next };
  };
  const iterate = (s, value) => {
    if (s.signal.aborted) return;
    let r;
    try {
      const method = value[Symbol.iterator];
      if (method === undefined || method === null) throw new TypeError("Object must be iterable");
      if (!callable(method)) throw new TypeError("@@iterator must be a callable.");
      r = steps(value, method);
    } catch (e) { s.error(e); return; }
    if (s.signal.aborted) return;
    const off = onAbort(s.signal, () => quietly(() => {
      const end = r.it.return;
      if (end === undefined || end === null) return;
      if (!object(end.call(r.it))) throw new TypeError("Iterator result is not an object");
    }));
    for (;;) {
      let v;
      try {
        const step = r.next.call(r.it);
        if (!object(step)) throw new TypeError("Iterator result " + String(step) + " is not an object");
        if (step.done) { off(); s.complete(); return; }
        v = step.value;
      } catch (e) { off(); s.error(e); return; }
      s.next(v);
      if (s.signal.aborted) return;
    }
  };
  const iterateLater = (s, value) => {
    if (s.signal.aborted) return;
    let r, sync = false;
    try {
      let method = value[Symbol.asyncIterator];
      if (method === undefined || method === null) {
        method = value[Symbol.iterator];
        sync = true;
      }
      if (method === undefined || method === null) throw new TypeError("Object must be iterable");
      if (!callable(method)) throw new TypeError("@@asyncIterator must be a callable.");
      r = { it: method.call(value) };
      if (!object(r.it)) throw new TypeError("Result of the Symbol.asyncIterator method is not an object");
      try { r.next = r.it.next; } catch (e) { r.next = () => { throw e; }; } // told later, as Chromium does
    } catch (e) { s.error(e); return; }
    if (s.signal.aborted) return;
    const off = onAbort(s.signal, () => {
      let done;
      try {
        const end = r.it.return;
        if (end === undefined || end === null) return;
        done = Promise.resolve(end.call(r.it, s.signal.reason));
      } catch (e) { done = Promise.reject(e); }
      done.then((v) => { if (!object(v)) throw new TypeError("Iterator result is not an object"); });
    });
    const fail = (e) => { off(); s.error(e); };
    const next = () => {
      if (s.signal.aborted) return;
      let p;
      try {
        const step = r.next.call(r.it);
        p = sync && object(step) ? Promise.resolve(step.value).then((value) => ({ value, done: step.done })) : Promise.resolve(step);
      } catch (e) { p = Promise.reject(e); }
      p.then((step) => {
        if (!object(step)) return fail(new TypeError("Expected next() Promise to resolve to an Object"));
        let v;
        try {
          if (step.done) { off(); s.complete(); return; }
          v = step.value;
        } catch (e) { fail(e); return; }
        s.next(v);
        next();
      }, fail);
    };
    next();
  };
  // through is an observable that passes on to s what source has, but for what
  // make's observer does differently.
  const through = (source, make) => observable((s) => {
    const o = make(s);
    if (o) subscribe(source, { next: (v) => s.next(v), error: (e) => s.error(e), complete: () => s.complete(), ...o }, s.signal);
  });
  // promised is a promise that make's observer settles; own if that can end the
  // subscription.
  const promised = (source, op, options, own, make) => {
    let signal = signalOf(op, options), control;
    if (own) {
      control = new AbortController();
      signal = signal ? AbortSignal.any([control.signal, signal]) : control.signal;
    }
    return new Promise((ok, no) => {
      if (signal && signal.aborted) return no(signal.reason);
      const off = signal ? onAbort(signal, () => no(signal.reason)) : () => {};
      const settled = (fn) => (v) => { off(); fn(v); };
      const yes = settled(ok), fail = settled(no);
      const attempt = (fn, then) => (v) => { // ends it if the page's function throws
        let r;
        try { r = fn(v); } catch (e) { fail(e); control.abort(e); return; }
        then(r, v);
      };
      subscribe(source, { error: fail, ...make(yes, fail, control, attempt) }, signal);
    });
  };

  class Observable {
    #run; #at = null;
    constructor(callback) { this.#run = callback; }
    static {
      isObservable = (v) => object(v) && #run in v;
      observable = (run) => new Observable(run);
      subscribe = (source, o, signal) => {
        if (source.#at && source.#at.active) return joinIt(source.#at, o, signal);
        const s = source.#at = subscriberFor(o, signal), run = source.#run;
        try { run(s); } catch (e) { s.error(e); } // which reports it if s is closed
      };
    }
    subscribe(observer, options) {
      const o = functions("subscribe", "Observer", observer, ["complete", "error", "next"]);
      subscribe(this, {
        next: (v) => { if (o.next) quietly(o.next, v); },
        error: (e) => { if (o.error) quietly(o.error, e); else report(e); },
        complete: () => { if (o.complete) quietly(o.complete); },
      }, signalOf("subscribe", options));
    }
    static from(value) { return from(value, "from"); }

    takeUntil(notifier) {
      return through(this, (s) => {
        const end = () => s.complete();
        subscribe(notifier, { next: end, error: end, complete() {} }, s.signal);
        return s.signal.aborted ? null : {};
      });
    }
    map(mapper) {
      return through(this, (s) => {
        let i = 0;
        return { next(v) { let r; try { r = mapper(v, i++); } catch (e) { s.error(e); return; } s.next(r); } };
      });
    }
    filter(predicate) {
      return through(this, (s) => {
        let i = 0;
        return { next(v) { let r; try { r = predicate(v, i++); } catch (e) { s.error(e); return; } if (r) s.next(v); } };
      });
    }
    take(amount) {
      const n = count(amount);
      return through(this, (s) => {
        let left = n;
        if (left === 0) { s.complete(); return null; }
        return { next(v) { s.next(v); if (--left === 0) s.complete(); } };
      });
    }
    drop(amount) {
      const n = count(amount);
      return through(this, (s) => {
        let left = n;
        return { next(v) { if (left > 0) left--; else s.next(v); } };
      });
    }
    flatMap(mapper) {
      return through(this, (s) => {
        let i = 0, busy = false, over = false;
        const waits = [];
        const process = (v) => {
          let inner;
          try { inner = from(mapper(v, i++), "flatMap"); } catch (e) { s.error(e); return; }
          subscribe(inner, {
            next: (x) => s.next(x), error: (e) => s.error(e),
            complete() {
              if (waits.length) return process(waits.shift());
              busy = false;
              if (over) s.complete();
            },
          }, s.signal);
        };
        return {
          next(v) { if (busy) waits.push(v); else { busy = true; process(v); } },
          complete() { over = true; if (!busy) s.complete(); },
        };
      });
    }
    switchMap(mapper) {
      return through(this, (s) => {
        let i = 0, control = null, over = false;
        return {
          next(v) {
            if (control) control.abort();
            const mine = control = new AbortController();
            let inner;
            try { inner = from(mapper(v, i++), "switchMap"); } catch (e) { s.error(e); return; }
            subscribe(inner, {
              next: (x) => s.next(x), error: (e) => s.error(e),
              complete() { if (over) s.complete(); else if (control === mine) control = null; },
            }, AbortSignal.any([mine.signal, s.signal]));
          },
          complete() { over = true; if (!control) s.complete(); },
        };
      });
    }
    inspect(inspector) {
      const o = functions("inspect", "ObservableInspector", inspector, ["abort", "complete", "error", "next", "subscribe"]);
      return through(this, (s) => {
        if (o.subscribe) try { (0, o.subscribe)(); } catch (e) { s.error(e); return null; }
        const off = o.abort ? onAbort(s.signal, () => quietly(o.abort, s.signal.reason)) : () => {};
        const tell = (fn, then) => (v) => {
          if (fn) try { fn(v); } catch (e) { off(); s.error(e); return; }
          then(v);
        };
        const complete = o.complete;
        return {
          next: tell(o.next, (v) => s.next(v)),
          error(e) { off(); tell(o.error, () => s.error(e))(e); },
          complete() { off(); tell(complete && (() => complete()), () => s.complete())(); },
        };
      });
    }
    catch(callback) {
      return through(this, (s) => ({
        error(e) {
          let inner;
          try { inner = from(callback(e), "catch"); } catch (e2) { s.error(e2); return; }
          subscribe(inner, { next: (v) => s.next(v), error: (x) => s.error(x), complete: () => s.complete() }, s.signal);
        },
      }));
    }
    finally(callback) { return through(this, (s) => { s.addTeardown(callback); return {}; }); }

    toArray(options) {
      return promised(this, "toArray", options, false, (ok) => { const l = []; return { next(v) { l.push(v); }, complete() { ok(l); } }; });
    }
    forEach(callback, options) {
      return promised(this, "forEach", options, true, (ok, no, control, attempt) => {
        let i = 0;
        return { next: attempt((v) => callback(v, i++), () => {}), complete() { ok(undefined); } };
      });
    }
    first(options) {
      return promised(this, "first", options, true, (ok, no, control) => ({ next(v) { ok(v); control.abort(); }, complete() { no(new RangeError("No values in Observable")); } }));
    }
    last(options) {
      return promised(this, "last", options, false, (ok, no) => {
        let any = false, value;
        return { next(v) { any = true; value = v; }, complete() { if (any) ok(value); else no(new RangeError("No values in Observable")); } };
      });
    }
    some(predicate, options) {
      return promised(this, "some", options, true, (ok, no, control, attempt) => {
        let i = 0;
        return { next: attempt((v) => predicate(v, i++), (r) => { if (r) { ok(true); control.abort(); } }), complete() { ok(false); } };
      });
    }
    every(predicate, options) {
      return promised(this, "every", options, true, (ok, no, control, attempt) => {
        let i = 0;
        return { next: attempt((v) => predicate(v, i++), (r) => { if (!r) { ok(false); control.abort(); } }), complete() { ok(true); } };
      });
    }
    find(predicate, options) {
      return promised(this, "find", options, true, (ok, no, control, attempt) => {
        let i = 0;
        return { next: attempt((v) => predicate(v, i++), (r, v) => { if (r) { ok(v); control.abort(); } }), complete() { ok(undefined); } };
      });
    }
    reduce(reducer, initialValue, options) {
      let any = arguments.length > 1, value = initialValue;
      return promised(this, "reduce", options, true, (ok, no, control, attempt) => {
        let i = 0;
        return {
          next: attempt((v) => { if (any) return reducer(value, v, i++); i++; return v; }, (r) => { any = true; value = r; }),
          complete() { if (any) ok(value); else no(new TypeError("Reduce of empty array with no initial value")); },
        };
      });
    }
  }
  Object.defineProperty(Observable.prototype.reduce, "length", { value: 1, configurable: true });
  for (const [n, k] of [["subscribe", 0], ["forEach", 1], ["some", 1], ["every", 1], ["find", 1], ["first", 0], ["last", 0], ["toArray", 0], ["inspect", 0]]) Object.defineProperty(Observable.prototype[n], "length", { value: k, configurable: true });
  for (const C of [Subscriber, Observable]) {
    for (const k of Object.getOwnPropertyNames(C.prototype)) if (k !== "constructor") Object.defineProperty(C.prototype, k, { enumerable: true });
    Object.defineProperty(C.prototype, Symbol.toStringTag, { value: C.name, configurable: true });
    define(g, C.name, C);
  }
  Object.defineProperty(Observable, "from", { enumerable: true });

  Object.defineProperty(g.EventTarget.prototype, "when", {
    value: { when(type, options) {
      const target = this === undefined || this === null ? g : this, o = options || {}, how = {};
      type = String(type);
      if (o.capture !== undefined) how.capture = !!o.capture;
      if (o.passive !== undefined) how.passive = !!o.passive;
      return observable((s) => {
        if (!s.signal.aborted) target.addEventListener(type, (e) => s.next(e), { ...how, signal: s.signal });
      });
    } }.when, writable: true, enumerable: true, configurable: true,
  });
  Object.defineProperty(g.EventTarget.prototype.when, "length", { value: 1, configurable: true });
})();
