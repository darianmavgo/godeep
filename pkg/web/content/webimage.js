// WebCodecs: ImageDecoder, as Chromium's image_decoder_external.cc has it. The
// files are read in webimage.go. Evaluated after webvideo.js as
// (codec, sound, page).
(function (codec, sound, page) {
  "use strict";
  const { err, idl, reader, u32, text, oneOf, buffers, gone, bytesOf, checkMoves, want, newID } = sound.tools;
  const g = globalThis, secret = {};
  const later = () => { const p = {}; p.promise = new Promise((yes, no) => { p.yes = yes; p.no = no; }); p.promise.catch(() => {}); return p; };
  const illegal = (name) => new TypeError(`Failed to construct '${name}': Illegal constructor`);
  const NEVER = -2, FOREVER = -1; // kAnimationNone, kAnimationLoopInfinite; 0 is once

  class ImageTrack {
    #t; // list, null once it is cut off; id, frames, repeat, on
    static { ImageTrack.of = (x) => x.#t; }
    constructor() {
      if (arguments[0] !== secret) throw illegal("ImageTrack");
      this.#t = arguments[1];
    }
    get frameCount() { return this.#t.frames; }
    get animated() { return this.#t.frames > 1 || this.#t.repeat !== NEVER; }
    get repetitionCount() { const r = this.#t.repeat; return r === NEVER ? 0 : r === FOREVER ? Infinity : r; }
    get selected() { return this.#t.on; }
    set selected(v) {
      const t = this.#t;
      if (!!v === t.on) return;
      t.on = !!v;
      if (t.list) t.list.changed(t.id);
    }
  }
  const trackOf = ImageTrack.of;
  delete ImageTrack.of;
  idl(ImageTrack);

  class ImageTrackList {
    #l;
    constructor() {
      if (arguments[0] !== secret) throw illegal("ImageTrackList");
      this.#l = arguments[1];
    }
    get length() { return this.#l.all.length; }
    get selectedIndex() { return this.#l.at; }
    get selectedTrack() { return this.#l.all[this.#l.at] ?? null; }
    get ready() { return this.#l.ready.promise; }
  }
  idl(ImageTrackList);
  Object.defineProperty(ImageTrackList.prototype, Symbol.iterator, { value: Array.prototype.values, writable: true, configurable: true });

  // trackList is the list that scripts see, and what the decoder does with it.
  const trackList = (update) => {
    const l = { all: [], at: -1, ready: later() }, list = new ImageTrackList(secret, l);
    l.changed = (id) => {
      if (l.at >= 0) trackOf(l.all[l.at]).on = l.at === id && trackOf(l.all[id]).on;
      l.at = trackOf(l.all[id]).on ? id : -1;
      update();
    };
    return Object.assign(l, {
      list,
      add(frames, repeat, on) {
        const id = l.all.length, track = new ImageTrack(secret, { list: l, id, frames, repeat, on });
        if (on) l.at = id;
        l.all.push(track);
        Object.defineProperty(list, id, { value: track, enumerable: true, configurable: true });
      },
      cut() {
        l.all.forEach((t, i) => { trackOf(t).list = null; delete list[i]; });
        l.all = [];
        l.at = -1;
      },
    });
  };

  const streamOf = (v) => typeof g.ReadableStream === "function" && v instanceof g.ReadableStream;
  const isBuffer = (v) => v instanceof ArrayBuffer || typeof SharedArrayBuffer === "function" && v instanceof SharedArrayBuffer;
  const input = (v, bad) => {
    if (!isBuffer(v) && !ArrayBuffer.isView(v) && !streamOf(v)) throw bad("The provided value is not of type '(ArrayBuffer or ArrayBufferView or ReadableStream)'.");
    return v;
  };
  const supported = (type) => !!codec("file type", 0, type);

  const colorsOf = (matrix, full, p, t) => ({
    fullRange: !!full, matrix,
    primaries: { 1: "bt709", 5: "bt470bg", 6: "smpte170m", 9: "bt2020", 12: "smpte432" }[p] ?? null,
    transfer: { 1: "bt709", 6: "smpte170m", 8: "linear", 13: "iec61966-2-1", 16: "pq", 18: "hlg" }[t] ?? null,
  });
  // How EXIF's orientations are quarter turns, then mirrored.
  const turns = [, [0, false], [0, true], [2, false], [2, true], [1, true], [1, false], [3, true], [3, false]];

  class ImageDecoder {
    #type; #tracks; #id = 0;
    #prefer;             // preferAnimation
    #completed = later();
    #complete = false;   // as scripts see it
    #ended = false;      // all data has been handed on
    #failed = false; #closed = false;
    #pending = [];       // { frame, resolve, reject, sent, tried, range, result }
    #sent = 0;
    #read = 0;           // bytes
    #looks = 0; #shows = 0; // answers to what was asked before these no longer count
    #asked = 0;
    #reader = null;
    constructor(init) {
      const where = "Failed to construct 'ImageDecoder'", no = (why) => new TypeError(`${where}: ${why}`);
      want(arguments, 1, where);
      const get = reader(where, init, "ImageDecoderInit");
      const conversion = get("colorSpaceConversion", oneOf("ColorSpaceConversion", "none", "default")) ?? "default";
      const data = get("data", input, true);
      get("desiredHeight", u32);
      get("desiredWidth", u32);
      this.#prefer = get("preferAnimation", Boolean);
      const moves = get("transfer", buffers) || [], type = get("type", text, true).toWellFormed();
      this.#tracks = trackList(() => this.#trackChanged());
      this.#type = type.toLowerCase();
      if (!supported(this.#type)) { this.#tracks.ready.no(this.#unsupported()); return; }
      const stream = streamOf(data);
      let bytes;
      if (stream) {
        if (data.locked || data._s?.disturbed) throw no("ImageDecoder can only accept readable streams that are not yet locked to a reader");
      } else {
        if (data.byteLength === 0) throw no("No image data provided");
        checkMoves(where, moves);
        if (gone(data)) throw no("data is detached.");
        bytes = bytesOf(data).slice();
        for (const b of moves) b.transfer();
      }
      this.#id = newID();
      sound.open.set(this.#id, (...m) => this.#hear(...m));
      codec("file", this.#id, this.#type, this.#prefer === undefined ? -1 : +this.#prefer, conversion === "none");
      if (stream) {
        this.#reader = data.getReader();
        this.#pull();
        return;
      }
      this.#complete = this.#ended = true;
      this.#completed.yes();
      codec("more", this.#id, 0, 1, bytes);
      this.#look();
    }
    get type() { return this.#type; }
    get complete() { return this.#complete; }
    get completed() { return this.#completed.promise; }
    get tracks() { return this.#tracks.list; }
    async decode(options = undefined) {
      const get = reader("Failed to execute 'decode' on 'ImageDecoder'", options, "ImageDecodeOptions");
      get("completeFramesOnly", Boolean); // what isn't complete never comes from here
      const frame = get("frameIndex", u32) ?? 0;
      if (this.#closed) throw err("InvalidStateError", "The decoder has been closed.");
      if (!this.#id) throw this.#unsupported();
      if (this.#tracks.all.length && this.#tracks.at < 0) throw err("InvalidStateError", "No selected track.");
      return new Promise((resolve, reject) => {
        this.#pending.push({ frame, resolve, reject, sent: false, tried: 0 });
        this.#satisfy();
      });
    }
    reset() { this.#reset(err("AbortError", "Aborted by reset.")); }
    close() {
      if (this.#closed) return;
      const why = err("AbortError", this.#failed ? "Aborted by close." : "Aborted by failure."); // the wrong way round in Chromium too
      if (!this.#failed && this.#id && !this.#tracks.all.length) this.#tracks.ready.no(why);
      if (!this.#complete) this.#completed.no(why);
      this.#reset(why);
      this.#looks = Infinity;
      if (this.#reader) { this.#reader.cancel().catch(() => {}); this.#reader = null; }
      if (this.#id) { codec("stop", this.#id); sound.open.delete(this.#id); this.#id = 0; }
      this.#tracks.cut();
      this.#type = "";
      this.#closed = true;
    }
    static async isTypeSupported(type) {
      want(arguments, 1, "Failed to execute 'isTypeSupported' on 'ImageDecoder'");
      return supported(String(type).toLowerCase());
    }
    #unsupported() { return err("NotSupportedError", `The provided image type (${this.#type}) is not supported`); }
    async #pull() {
      const from = this.#reader;
      while (!this.#closed) {
        let part;
        try { part = await from.read(); } catch { part = { done: true }; }
        if (this.#closed) return;
        const bytes = part.done || !(part.value instanceof Uint8Array) ? new Uint8Array(0) : part.value;
        this.#ended = part.done || bytes !== part.value;
        this.#read += bytes.length;
        if (bytes.length || this.#ended) {
          codec("more", this.#id, 0, +this.#ended, bytes);
          if (!this.#tracks.all.length || this.#tracks.at >= 0) { this.#look(); this.#satisfy(); }
        }
        if (this.#ended) return;
      }
    }
    #look() { codec("look", this.#id, ++this.#asked, 0); }
    #reset(why) {
      this.#sent = 0;
      this.#shows = this.#asked;
      const all = this.#pending;
      this.#pending = [];
      for (const r of all) r.reject(why);
    }
    #trackChanged() {
      this.#reset(err("AbortError", "Aborted by track change"));
      this.#looks = this.#asked;
      if (this.#tracks.at < 0) return;
      codec("again", this.#id, 0, +this.#tracks.all[this.#tracks.at].animated);
      this.#look();
      this.#satisfy();
    }
    #satisfy() {
      for (const r of this.#pending) {
        if (this.#failed) { r.error = err("EncodingError", `Failed to decode frame at index ${r.frame}`); continue; }
        if (r.sent || r.error || r.result) continue;
        if (!this.#complete) {
          if (this.#sent > 0) break;
          if (r.tried && r.tried === this.#read) break;
        }
        r.sent = true;
        r.tried = this.#read;
        this.#sent++;
        codec("show", this.#id, ++this.#asked, r.frame);
      }
      const over = this.#pending.filter((r) => r.error || r.result);
      this.#pending = this.#pending.filter((r) => !r.error && !r.result);
      for (const r of over) if (r.error) r.reject(r.error); else r.resolve(r.result);
    }
    #fail() {
      if (this.#failed) return;
      this.#failed = true;
      this.#shows = Infinity;
      if (!this.#tracks.all.length) this.#tracks.ready.no(err("InvalidStateError", "Failed to retrieve track metadata."));
      this.#satisfy();
      this.close();
    }
    #hear(what, n, ...m) {
      if (what === "look") { if (n > this.#looks) this.#looked(...m); } else if (n > this.#shows) this.#shown(...m);
    }
    #looked(complete, failed, frames, repeat, both) {
      const now = !this.#complete && !!complete, t = this.#tracks;
      this.#complete = !!complete;
      if (now) this.#completed.yes();
      if (failed) return this.#fail();
      if (!frames) return;
      if (t.all.length) Object.assign(trackOf(t.all[t.at]), { frames, repeat });
      else {
        if (both) {
          const still = this.#prefer === false;
          if (still) [frames, repeat] = [0, 0];
          t.add(1, NEVER, still);
          t.add(frames, repeat, !still);
        } else t.add(frames, repeat, true);
        t.ready.yes();
      }
      if (now) this.#satisfy();
    }
    #shown(status, format, w, h, bytes, matrix, full, primaries, transfer, turn, at, long) {
      const r = this.#pending[0];
      this.#sent--;
      if (status === "error") return this.#fail();
      r.sent = false;
      if (status === "index") r.error = new RangeError(`The frame index provided (${r.frame}) is outside the range [0, ${this.#tracks.all[this.#tracks.at].frameCount}).`);
      else if (status === "nothing" || status === "cut") {
        if (this.#complete) r.error = new RangeError(`Unexpected end of image. Request for frame index ${r.frame} can't be satisfied.`);
      } else r.result = { complete: true, image: page.frame(format, w, h, bytes, colorsOf(matrix, full, primaries, transfer), ...turns[turn], at, long < 0 ? null : long) };
      this.#satisfy();
    }
  }
  idl(ImageDecoder, "isTypeSupported");
})
