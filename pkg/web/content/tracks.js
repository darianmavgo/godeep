// Text tracks: subtitles, captions and the like, from <track> elements in
// WebVTT or from scripts. media.js calls this with what the two share.
(function (kit) {
  const g = globalThis, { priv, inner, handlers, idl, task, fire, err, want, finite } = kit;
  const track = (o) => { const p = priv.get(o); if (!p) throw new TypeError("Illegal invocation"); return p; };

  // indexed is a list that scripts read by number and can't write to.
  const indexed = (list, all) => {
    const at = (k) => (typeof k === "string" && /^(0|[1-9]\d*)$/.test(k) ? +k : -1);
    const p = new Proxy(list, {
      get: (t, k) => { const i = at(k); return i >= 0 ? all()[i] : Reflect.get(t, k, p); },
      set: (t, k, v) => (at(k) >= 0 ? false : Reflect.set(t, k, v, p)),
      has: (t, k) => { const i = at(k); return i >= 0 ? i < all().length : Reflect.has(t, k); },
      deleteProperty: (t, k) => { const i = at(k); return i >= 0 ? i >= all().length : Reflect.deleteProperty(t, k); },
      defineProperty: (t, k, d) => (at(k) >= 0 ? false : Reflect.defineProperty(t, k, d)),
      ownKeys: (t) => [...all().keys()].map(String).concat(Reflect.ownKeys(t)),
      getOwnPropertyDescriptor: (t, k) => {
        const i = at(k), l = i >= 0 ? all() : null;
        return l ? (i < l.length ? { value: l[i], writable: false, enumerable: true, configurable: true } : undefined) : Reflect.getOwnPropertyDescriptor(t, k);
      },
    });
    return p;
  };
  const only = (k) => { if (k !== inner) throw new TypeError("Illegal constructor"); };
  const iterate = (C) => Object.defineProperty(C.prototype, Symbol.iterator, { value: Array.prototype[Symbol.iterator], writable: true, configurable: true });

  // ---- Cues -----------------------------------------------------------------
  const real = (v, what) => { if (Number.isNaN(v = +v) || v === -Infinity) throw new TypeError(`Failed to set '${what}': The provided double value is non-finite.`); return v; };
  const word = (key, words) => ({ get() { return track(this)[key]; }, set(v) { v = String(v); const p = track(this); if (words.includes(v)) { p[key] = v; changed(this); } } });
  const share = (v, what) => { if (!Number.isFinite(v = +v)) throw new TypeError("The provided double value is non-finite."); if (v < 0 || v > 100) throw err("IndexSizeError", `Failed to set '${what}': The value provided (${v}) is not between 0 and 100.`); return v; };
  // changed is that a cue which shows has to be drawn anew.
  const changed = (c) => { const t = track(c).track; if (t) kit.redraw(track(t).el); };

  class TextTrackCue extends EventTarget {
    constructor(k, p) { only(k); super(); priv.set(this, { id: "", start: 0, end: 0, pause: false, track: null, active: false, ...p }); }
    get track() { return track(this).track; }
    get id() { return track(this).id; }
    set id(v) { track(this).id = String(v); }
    get startTime() { return track(this).start; }
    set startTime(v) { const p = track(this); v = finite(v, "startTime"); if (p.start !== v) { p.start = v; replace(this, p); } }
    get endTime() { return track(this).end; }
    set endTime(v) { const p = track(this); v = real(v, "endTime"); if (p.end !== v) { p.end = v; replace(this, p); } }
    get pauseOnExit() { return track(this).pause; }
    set pauseOnExit(v) { track(this).pause = !!v; }
  }
  handlers(TextTrackCue, "enter exit");
  idl(TextTrackCue);

  class VTTCue extends TextTrackCue {
    constructor(start, end, text) {
      want(arguments, 3, "VTTCue");
      super(inner, { start: finite(start, "startTime"), end: real(end, "endTime"), text: String(text), region: null, vertical: "", snap: true, line: "auto", lineAlign: "start", position: "auto", positionAlign: "auto", size: 100, align: "center" });
    }
    get text() { return track(this).text; }
    set text(v) { track(this).text = String(v); changed(this); }
    get region() { return track(this).region; }
    set region(v) { if (v !== null && v !== undefined && !(v instanceof VTTRegion)) throw new TypeError("Failed to set the 'region' property on 'VTTCue': Failed to convert value to 'VTTRegion'."); track(this).region = v || null; changed(this); }
    get snapToLines() { return track(this).snap; }
    set snapToLines(v) { track(this).snap = !!v; changed(this); }
    get line() { return track(this).line; }
    set line(v) { track(this).line = v === "auto" ? v : finite(v, "line"); changed(this); }
    get position() { return track(this).position; }
    set position(v) { track(this).position = v === "auto" ? v : share(v, "position"); changed(this); }
    get size() { return track(this).size; }
    set size(v) { track(this).size = share(v, "size"); changed(this); }
    getCueAsHTML() { track(this); return fragment(this.text); }
  }
  for (const [name, d] of Object.entries({
    vertical: word("vertical", ["", "rl", "lr"]), // Chrome doesn't tell lineAlign and positionAlign
    align: word("align", ["start", "center", "end", "left", "right"]),
  })) Object.defineProperty(VTTCue.prototype, name, { ...d, enumerable: true, configurable: true });
  idl(VTTCue);

  class VTTRegion {
    constructor() { priv.set(this, { id: "", width: 100, lines: 3, regionAnchorX: 0, regionAnchorY: 100, viewportAnchorX: 0, viewportAnchorY: 100, scroll: "" }); }
    get id() { return track(this).id; }
    set id(v) { track(this).id = String(v); }
    get lines() { return track(this).lines; }
    set lines(v) { track(this).lines = v >>> 0; }
  }
  for (const k of ["width", "regionAnchorX", "regionAnchorY", "viewportAnchorX", "viewportAnchorY"]) Object.defineProperty(VTTRegion.prototype, k, { get() { return track(this)[k]; }, set(v) { track(this)[k] = share(v, k); }, enumerable: true, configurable: true });
  Object.defineProperty(VTTRegion.prototype, "scroll", { ...word("scroll", ["", "up"]), set(v) { if (v === "" || v === "up") track(this).scroll = v; }, enumerable: true, configurable: true });
  idl(VTTRegion);

  // ---- Lists ----------------------------------------------------------------
  class TextTrackCueList {
    constructor(k, all) { only(k); const p = indexed(this, all); priv.set(this, { all }); priv.set(p, { all }); return p; }
    get length() { return track(this).all().length; }
    getCueById(id) { want(arguments, 1, "getCueById"); id = String(id); return id === "" ? null : track(this).all().find((c) => c.id === id) || null; }
  }
  iterate(TextTrackCueList);
  idl(TextTrackCueList);

  class TextTrackList extends EventTarget {
    constructor(k, all) { only(k); super(); const p = indexed(this, all), rec = { all }; priv.set(this, rec); priv.set(p, rec); return p; }
    get length() { return track(this).all().length; }
    getTrackById(id) { want(arguments, 1, "getTrackById"); id = String(id); return track(this).all().find((t) => t.id === id) || null; }
  }
  handlers(TextTrackList, "change addtrack removetrack");
  iterate(TextTrackList);
  idl(TextTrackList);

  // ---- Tracks ---------------------------------------------------------------
  const kinds = ["subtitles", "captions", "descriptions", "chapters", "metadata"];
  const later = (a, b) => a.start - b.start || (a.end === b.end ? 0 : b.end - a.end);
  // enter puts cue c in its place by time: behind those of the same time.
  const enter = (p, c) => {
    const q = priv.get(c);
    let i = p.cues.length;
    while (i > 0 && later(priv.get(p.cues[i - 1]), q) > 0) i--;
    p.cues.splice(i, 0, c);
  };
  const replace = (c, q) => {
    if (!q.track) return;
    const p = priv.get(q.track);
    p.cues.splice(p.cues.indexOf(c), 1);
    enter(p, c);
    march(p.el);
  };
  class TextTrack extends EventTarget {
    constructor(k, p) {
      only(k);
      super();
      p = { el: null, node: null, kind: "subtitles", label: "", lang: "", mode: "disabled", cues: [], ...p };
      p.list = new TextTrackCueList(inner, () => p.cues);
      p.now = new TextTrackCueList(inner, () => p.cues.filter((c) => priv.get(c).active));
      priv.set(this, p);
    }
    get kind() { const p = track(this); return p.node ? p.node.kind : p.kind; }
    get label() { const p = track(this); return p.node ? p.node.label : p.label; }
    get language() { const p = track(this); return p.node ? p.node.srclang : p.lang; }
    get id() { const p = track(this); return p.node ? p.node.id : ""; }
    get inBandMetadataTrackDispatchType() { track(this); return ""; }
    get mode() { return track(this).mode; }
    set mode(v) {
      const p = track(this);
      v = String(v);
      if (!["disabled", "hidden", "showing"].includes(v) || p.mode === v) return;
      p.mode = v;
      if (v === "disabled") for (const c of p.cues) priv.get(c).active = false;
      if (p.el) told(p.el, "change");
      if (p.node) begin(p.node);
      kit.redraw(p.el);
      march(p.el);
    }
    get cues() { const p = track(this); return p.mode === "disabled" ? null : p.list; }
    get activeCues() { const p = track(this); return p.mode === "disabled" ? null : p.now; }
    addCue(c) {
      want(arguments, 1, "addCue");
      const p = track(this);
      if (!(c instanceof TextTrackCue)) throw new TypeError("Failed to execute 'addCue' on 'TextTrack': parameter 1 is not of type 'TextTrackCue'.");
      const q = priv.get(c);
      if (q.track) q.track.removeCue(c);
      q.track = this;
      enter(p, c);
      const m = p.el && media.get(p.el);
      if (m && m.began && q.start <= p.el.currentTime && p.el.currentTime < q.end) step(p.el, m); else march(p.el);
    }
    removeCue(c) {
      want(arguments, 1, "removeCue");
      const p = track(this);
      if (!(c instanceof TextTrackCue)) throw new TypeError("Failed to execute 'removeCue' on 'TextTrack': parameter 1 is not of type 'TextTrackCue'.");
      const i = p.cues.indexOf(c), q = priv.get(c);
      if (i < 0) throw err("NotFoundError", "Failed to execute 'removeCue' on 'TextTrack': The specified cue is not listed in the TextTrack's list of cues.");
      p.cues.splice(i, 1);
      q.track = null;
      if (q.active) { q.active = false; kit.redraw(p.el); }
    }
  }
  handlers(TextTrack, "cuechange");
  idl(TextTrack);

  // What each element has: its tracks from scripts, the list, which <track>s
  // it had when last looked at, and how far its cues have been told.
  const media = new WeakMap();
  const has = (el) => {
    let m = media.get(el);
    if (!m) {
      m = { own: [], known: [], events: [], at: NaN, timer: 0 };
      m.all = () => [...nodes(el).map((n) => n.track), ...m.own];
      m.list = new TextTrackList(inner, m.all);
      media.set(el, m);
    }
    return m;
  };
  const nodes = (el) => { const l = []; for (let n = el.firstElementChild; n; n = n.nextElementSibling) if (n.localName === "track") l.push(n); return l; };
  // told queues an event of the list, which has one change for several.
  const told = (el, type, t) => {
    const l = has(el).list, p = priv.get(l);
    if (type === "change") {
      if (p.changing) return;
      p.changing = true;
    }
    task(() => {
      if (type === "change") p.changing = false;
      l.dispatchEvent(t ? new g.TrackEvent(type, { track: t }) : new Event(type));
    });
  };

  // sync looks at which <track>s el has now.
  const sync = (el) => {
    const m = media.get(el);
    if (!m && !el.firstElementChild) return;
    const { known } = has(el), now = nodes(el);
    if (now.length === known.length && now.every((n, i) => n === known[i])) return;
    has(el).known = now;
    for (const n of known) if (!now.includes(n)) {
      const p = priv.get(n.track);
      if (p.el === el) p.el = null;
      for (const c of p.cues) priv.get(c).active = false;
      told(el, "removetrack", n.track);
    }
    for (const n of now) if (!known.includes(n)) {
      priv.get(n.track).el = el;
      told(el, "addtrack", n.track);
    }
    choose(el);
    march(el);
  };
  // choose turns the default tracks on, in a task of its own.
  const choose = (el) => {
    const m = has(el);
    if (m.choosing) return;
    m.choosing = true;
    task(() => { m.choosing = false; pick(el); });
  };
  const pick = (el) => {
    sync(el);
    let shown = has(el).all().some((t) => t.mode === "showing" && (t.kind === "subtitles" || t.kind === "captions"));
    for (const n of nodes(el)) {
      const t = n.track, p = priv.get(t);
      if (!p.chosen) {
        p.chosen = true;
        if (n.default && t.mode === "disabled") {
          if (t.kind === "metadata") t.mode = "hidden";
          else if (t.kind === "subtitles" || t.kind === "captions") { if (!shown) { shown = true; t.mode = "showing"; } }
          else t.mode = t.kind === "descriptions" ? "showing" : "hidden";
        }
      }
      begin(n);
    }
  };

  // ---- <track> --------------------------------------------------------------
  const T = g.HTMLTrackElement, recs = new WeakMap();
  const rec = (n) => { let r = recs.get(n); if (!r) recs.set(n, (r = { track: null, ready: 0, run: 0, src: null })); return r; };
  ["NONE", "LOADING", "LOADED", "ERROR"].forEach((k, i) => { for (const o of [T, T.prototype]) Object.defineProperty(o, k, { value: i, enumerable: true }); });
  const getter = (C, name, get) => Object.defineProperty(C.prototype, name, { get, configurable: true, enumerable: true });
  getter(T, "track", function () { if (!(this instanceof T)) throw new TypeError("Illegal invocation"); const r = rec(this); return (r.track ||= new TextTrack(inner, { node: this, el: this.parentNode instanceof HTMLMediaElement ? this.parentNode : null })); });
  getter(T, "readyState", function () { if (!(this instanceof T)) throw new TypeError("Illegal invocation"); return rec(this).ready; });
  // begin loads the file of n if its track is on and it is in a media element.
  const begin = (n) => {
    const r = rec(n);
    if (r.src !== null || n.track.mode === "disabled" || !(n.parentNode instanceof HTMLMediaElement)) return;
    const el = n.parentNode, run = ++r.run, src = (r.src = n.getAttribute("src") || "");
    waiting(el);
    const end = (ready) => { if (r.run !== run) return; r.ready = ready; fire(n, ready === 2 ? "load" : "error"); waiting(el); };
    task(() => {
      if (r.run !== run) return;
      r.ready = 1;
      if (src === "") { end(3); return; }
      const cross = el.getAttribute("crossorigin");
      let url;
      try { url = new URL(src, document.baseURI); } catch (_) { end(3); return; }
      fetch(url, cross === null ? { mode: url.protocol === "data:" ? "cors" : "same-origin" } : { mode: "cors", credentials: cross.toLowerCase() === "use-credentials" ? "include" : "same-origin" })
        .then((a) => { if (!a.ok) throw new Error("HTTP " + a.status); return a.arrayBuffer(); })
        .then((b) => {
          if (r.run !== run) return;
          const cues = parse(new TextDecoder().decode(b));
          if (cues) for (const c of cues) n.track.addCue(c);
          task(() => end(cues ? 2 : 3));
        }).catch(() => task(() => end(3)));
    });
  };
  // renewed is that the src of n was set.
  const renewed = (n) => {
    const r = rec(n), p = priv.get(n.track);
    if (r.ready > 0 && r.src === (n.getAttribute("src") || "")) return; // the same again
    if (r.src !== null && r.ready < 2) task(() => fire(n, "error")); // that one was given up
    r.run++; r.src = null; r.ready = 0;
    for (const c of p.cues.splice(0)) { const q = priv.get(c); q.track = null; q.active = false; }
    begin(n);
    if (n.parentNode instanceof HTMLMediaElement) choose(n.parentNode);
  };
  // waiting tells the player whether el waits for its tracks before it plays.
  const waiting = (el) => kit.wait(el, nodes(el).some((n) => n.track.mode !== "disabled" && rec(n).src !== null && rec(n).ready < 2));

  // ---- Telling the time -----------------------------------------------------
  // march is the standard's "time marches on": it tells which cues begin and
  // end at the element's time, and when to look again.
  const march = (el) => {
    const m = el && media.get(el);
    if (!m || m.soon) return;
    m.soon = true;
    queueMicrotask(() => { m.soon = false; step(el, m); });
  };
  const step = (el, m) => {
    clearTimeout(m.timer);
    const on = el.readyState > 0 && m.began, now = el.currentTime, last = m.at;
    const all = [];
    let next = Infinity;
    m.all().forEach((t, i) => {
      const p = priv.get(t);
      if (p.mode !== "disabled") p.cues.forEach((c, j) => all.push([c, priv.get(c), t, i, j]));
    });
    if (!on && !all.some((x) => x[1].active)) return;
    const events = [], hit = new Set();
    let pause = false;
    m.at = now;
    for (const x of all) {
      const [c, q, t] = x, is = on && q.start <= now && now < q.end;
      if (is) {
        if (!q.active) { events.push([q.start, x, 0]); hit.add(t); }
        next = Math.min(next, q.end);
      } else {
        const missed = !q.active && !m.seeks && q.start >= last && q.start <= now && q.end <= now;
        if (missed) events.push([q.start, x, 0]);
        if (missed || q.active) { events.push([Math.max(q.start, q.end), x, 1]); hit.add(t); if (q.pause && !m.seeks && on) pause = true; }
        if (q.start > now) next = Math.min(next, q.start);
      }
      q.active = is;
    }
    m.seeks = false;
    if (on && !el.paused && next < Infinity) m.timer = setTimeout(() => step(el, m), Math.max(1, Math.min(1000, (next - now) * 1000 / (el.playbackRate || 1))));
    if (!hit.size) return;
    if (pause) el.pause();
    events.sort((a, b) => a[0] - b[0] || a[1][3] - b[1][3] || a[1][4] - b[1][4] || a[2] - b[2]);
    for (const [, x, k] of events) task(() => fire(x[0], k ? "exit" : "enter"));
    for (const t of m.all()) if (hit.has(t)) task(() => { fire(t, "cuechange"); const n = priv.get(t).node; if (n) fire(n, "cuechange"); });
    kit.redraw(el);
  };

  // ---- WebVTT ---------------------------------------------------------------
  const clock = (s) => {
    const m = /^(?:(\d{2,}):)?([0-5]\d):([0-5]\d)\.(\d{3})(?!\d)/.exec(s);
    return m ? [m[0].length, +(m[1] || 0) * 3600 + +m[2] * 60 + +m[3] + +m[4] / 1000] : null;
  };
  const percent = (s) => { const m = /^(\d+(?:\.\d+)?)%$/.exec(s); return m && +m[1] <= 100 ? +m[1] : null; };
  const settings = (q, text, regions) => {
    for (const s of text.split(/[\t\n\f\r ]+/)) {
      const i = s.indexOf(":"), k = s.slice(0, i), v = s.slice(i + 1);
      if (i < 1 || v === "") continue;
      const [first, second, more] = v.split(",");
      switch (k) {
        case "region": q.region = regions.get(v) || null; break;
        case "vertical": if (v === "rl" || v === "lr") q.vertical = v; break;
        case "line": {
          if (more !== undefined || second !== undefined && !["start", "center", "end"].includes(second)) break;
          const p = percent(first);
          if (p !== null) { q.line = p; q.snap = false; } else if (/^-?\d+$/.test(first)) { q.line = +first; q.snap = true; } else break;
          if (second !== undefined) q.lineAlign = second;
          break;
        }
        case "position": {
          const p = percent(first);
          if (p === null || more !== undefined || second !== undefined && !["line-left", "center", "line-right"].includes(second)) break;
          q.position = p;
          if (second !== undefined) q.positionAlign = second;
          break;
        }
        case "size": { const p = percent(v); if (p !== null) q.size = p; break; }
        case "align": if (["start", "center", "end", "left", "right"].includes(v)) q.align = v; break;
      }
    }
    if (q.line !== "auto" || q.size !== 100 || q.vertical !== "") q.region = null;
  };
  // timing reads "from --> to settings".
  const timing = (l) => {
    l = l.replace(/^[\t\n\f\r ]+/, "");
    const a = clock(l);
    if (!a) return null;
    const m = /^[\t\n\f\r ]*-->[\t\n\f\r ]*/.exec(l = l.slice(a[0]));
    if (!m) return null;
    const b = clock(l = l.slice(m[0].length));
    return b && [a[1], b[1], l.slice(b[0])];
  };
  // parse reads a WebVTT file. It gives null for what isn't one.
  const parse = (text) => {
    text = text.replace(/\0/g, "\ufffd").replace(/\r\n?/g, "\n");
    if (!/^WEBVTT(?:[ \t\n]|$)/.test(text)) return null;
    const lines = text.split("\n"), cues = [], regions = new Map();
    let i = 1;
    if (i < lines.length && lines[i] !== "") { if (!lines[i].includes("-->")) while (i < lines.length && lines[i] !== "" && !lines[i].includes("-->")) i++; }
    while (i < lines.length) {
      if (lines[i] === "") { i++; continue; }
      // A block: up to an empty line, or the time of the next cue.
      let cue = null, head = "", n = 0;
      const body = [];
      for (; i < lines.length && lines[i] !== ""; i++, n++) {
        const l = lines[i];
        if (l.includes("-->")) {
          if (n > 1 || n === 1 && cue !== null) break;
          const t = timing(l);
          if (t) { cue = new VTTCue(t[0], t[1], ""); const q = priv.get(cue); q.id = body.join("\n"); settings(q, t[2], regions); }
          else cue = false;
          body.length = 0;
          continue;
        }
        if (n === 0) head = l;
        body.push(l);
      }
      if (cue) { priv.get(cue).text = body.join("\n"); cues.push(cue); }
      else if (cue === null && /^REGION[\t ]*$/.test(head)) {
        const r = new VTTRegion(), q = priv.get(r), two = (v) => { const p = v.split(",").map(percent); return p.length === 2 && !p.includes(null) ? p : null; };
        for (const s of body.slice(1).join(" ").split(/[\t\n\f\r ]+/)) {
          const j = s.indexOf(":"), k = s.slice(0, j), v = s.slice(j + 1);
          if (j < 1 || v === "") continue;
          if (k === "id") q.id = v;
          else if (k === "width") q.width = percent(v) ?? q.width;
          else if (k === "lines") { if (/^\d+$/.test(v)) q.lines = +v; }
          else if (k === "regionanchor") [q.regionAnchorX, q.regionAnchorY] = two(v) || [q.regionAnchorX, q.regionAnchorY];
          else if (k === "viewportanchor") [q.viewportAnchorX, q.viewportAnchorY] = two(v) || [q.viewportAnchorX, q.viewportAnchorY];
          else if (k === "scroll" && v === "up") q.scroll = "up";
        }
        if (q.id) regions.set(q.id, r);
      }
    }
    return cues;
  };

  const area = document.createElement("textarea");
  const plain = (s) => { if (!s.includes("&")) return s; area.innerHTML = s.replace(/</g, "&lt;"); return area.value; };
  // fragment is the text of a cue as nodes.
  const fragment = (text) => {
    const root = document.createDocumentFragment(), open = [[root, ""]], langs = [];
    const add = (n) => open[open.length - 1][0].appendChild(n);
    for (const m of text.matchAll(/<([^>]*)(?:>|$)|[^<]+/g)) {
      if (m[1] === undefined) { add(document.createTextNode(plain(m[0]))); continue; }
      const tag = m[1], top = open[open.length - 1][1];
      if (tag[0] === "/") {
        const name = tag.slice(1);
        if (name === top && name) { open.pop(); if (name === "lang") langs.pop(); }
        else if (name === "ruby" && top === "rt") { open.pop(); open.pop(); }
        continue;
      }
      if (/^\d/.test(tag)) {
        const t = clock(tag);
        if (t && t[0] === tag.length) add(document.createProcessingInstruction("timestamp", tag));
        continue;
      }
      const [, name, classes, note] = /^([^.\t\n\f\r ]*)((?:\.[^\t\n\f\r ]*)?)(?:[\t\n\f\r ]+([^]*))?$/.exec(tag) || [];
      const as = { c: "span", i: "i", b: "b", u: "u", ruby: "ruby", rt: "rt", v: "span", lang: "span" }[name];
      if (!as || name === "rt" && top !== "ruby") continue;
      const n = document.createElement(as), list = classes.split(".").filter(Boolean), said = plain((note || "").trim().replace(/[\t\n\f\r ]+/g, " "));
      if (name === "v") n.title = said;
      if (list.length) n.className = list.join(" ");
      if (name === "lang") { langs.push(said); n.lang = said; }
      add(n);
      open.push([n, name]);
    }
    if (!root.firstChild) root.appendChild(document.createTextNode(""));
    return root;
  };

  // place works out where a cue shows (WebVTT, "apply WebVTT cue settings").
  // Vertical text and regions aren't done: it shows as the others do.
  const place = (q, line) => {
    const at = { start: 0, left: 0, center: 0.5, end: 1, right: 1 }[q.align];
    const pos = q.position === "auto" ? at * 100 : q.position;
    const by = { "line-left": 0, center: 0.5, "line-right": 1 }[q.positionAlign] ?? at;
    const width = Math.min(q.size, by === 0 ? 100 - pos : by === 1 ? pos : 2 * Math.min(pos, 100 - pos));
    if (q.line !== "auto") line = q.snap ? q.line : q.line < 0 || q.line > 100 ? 100 : q.line;
    else if (!q.snap) line = 100;
    const text = [];
    const walk = (n, b, i, u) => {
      for (n = n.firstChild; n; n = n.nextSibling) {
        if (n.nodeType === 3) { if (n.data) text.push({ Text: n.data, Bold: b, Italic: i, Underline: u }); }
        else if (n.nodeType === 1) walk(n, b || n.localName === "b", i || n.localName === "i", u || n.localName === "u");
      }
    };
    walk(fragment(q.text), false, false, false);
    return { Text: text, Snap: q.snap, Line: line, Left: pos - by * width, Width: width, Align: at };
  };

  // ---- What elements have ---------------------------------------------------
  const M = HTMLMediaElement.prototype;
  const mine = (el) => { if (!(el instanceof HTMLMediaElement)) throw new TypeError("Illegal invocation"); return el; };
  for (const k of ["audioTracks", "videoTracks"]) delete M[k]; // Chrome has none
  Object.defineProperty(M, "textTracks", { get() { sync(mine(this)); return has(this).list; }, configurable: true, enumerable: true });
  Object.defineProperty(M, "addTextTrack", { value: function addTextTrack(kind, label = "", language = "") {
    want(arguments, 1, "addTextTrack");
    mine(this);
    if (!kinds.includes(kind = String(kind))) throw new TypeError("Failed to execute 'addTextTrack' on 'HTMLMediaElement': The provided value '" + kind + "' is not a valid enum value of type TextTrackKind.");
    const t = new TextTrack(inner, { el: this, kind, label: String(label), lang: String(language), mode: "hidden" });
    has(this).own.push(t);
    told(this, "addtrack", t);
    told(this, "change");
    return t;
  }, writable: true, configurable: true, enumerable: true });

  return {
    sync, pick, renewed, march,
    // The element begins to play, or jumps: cues before that weren't missed.
    from(el, at) { const m = media.get(el); if (m) { m.began = true; m.seeks = Number.isNaN(m.at) || at; step(el, m); } },
    // Nothing plays any more.
    end(el) { const m = media.get(el); if (m) { m.began = false; m.at = NaN; step(el, m); } },
    // The subtitles that show now, as dom.Cue has them, in JSON.
    shown(el) {
      const out = [], m = media.get(el);
      let nth = 0; // of the tracks that show
      if (m) for (const t of m.all()) {
        const p = priv.get(t);
        if (p.mode !== "showing" || !["subtitles", "captions"].includes(t.kind)) continue;
        nth++;
        for (const c of p.cues) if (priv.get(c).active && priv.get(c).text) out.push(place(priv.get(c), -nth));
      }
      return JSON.stringify(out);
    },
  };
})
