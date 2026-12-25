// MediaRecorder, and what can be recorded besides the camera and the
// microphone: canvases and playing media. The files are written in
// webrecord.go. Evaluated after webimage.js as (codec, sound, page).
(function (codec, sound, page) {
  "use strict";
  const { err, idl, reader, text, oneOf, want, newID, task } = sound.tools;
  const { watchers, defineHandlers } = page;
  const g = globalThis, secret = {};
  sound.tools.send = page.dispatchTo;

  class BlobEvent extends Event {
    #data; #timecode;
    constructor(type, eventInitDict) {
      const where = "Failed to construct 'BlobEvent'";
      want(arguments, 2, where);
      const read = reader(where, eventInitDict, "BlobEventInit");
      const data = read("data", (v, bad) => { if (!(v instanceof Blob)) throw bad("Failed to convert value to 'Blob'."); return v; }, true);
      const timecode = read("timecode", (v, bad) => { v = Number(v); if (!Number.isFinite(v)) throw bad("The provided double value is non-finite."); return v; });
      super(type, eventInitDict);
      this.#data = data;
      this.#timecode = timecode ?? NaN;
    }
    get data() { return this.#data; }
    get timecode() { return this.#timecode; }
  }
  idl(BlobEvent);

  // ---- Tracks of canvases and media elements --------------------------------
  // A source is an id of capture.go, which gives its pictures or its sound to
  // elements and recorders.
  class CanvasCaptureMediaStreamTrack extends MediaStreamTrack {
    #canvas; #rate;
    constructor() {
      if (arguments[0] !== secret) throw new TypeError("Failed to construct 'CanvasCaptureMediaStreamTrack': Illegal constructor");
      const [, canvas, source, rate, label] = arguments;
      super("video", label, { source });
      this.#canvas = canvas;
      this.#rate = rate;
    }
    get canvas() { return this.#canvas; }
    requestFrame() { if (this._source && this.readyState === "live") codec("canvas frame", 0, this._source); }
    getSettings() {
      const { width, height } = this.#canvas;
      return { ...(height ? { aspectRatio: width / height } : {}), deviceId: this.label, frameRate: this.#rate, height, resizeMode: "none", width };
    }
    clone() {
      const t = new CanvasCaptureMediaStreamTrack(secret, this.#canvas, this.readyState === "live" ? this._source : "", this.#rate, this.label);
      t.enabled = this.enabled;
      if (this.readyState !== "live") t.readyState = "ended";
      return t;
    }
  }
  idl(CanvasCaptureMediaStreamTrack);
  const method = (C, o) => { for (const k in o) Object.defineProperty(C.prototype, k, { value: o[k], writable: true, enumerable: true, configurable: true }); };
  const label = () => btoa(String.fromCharCode(...crypto.getRandomValues(new Uint8Array(64))));

  method(HTMLCanvasElement, {
    captureStream(frameRequestRate = undefined) {
      const where = "Failed to execute 'captureStream' on 'HTMLCanvasElement'";
      if (!(this instanceof HTMLCanvasElement)) throw new TypeError("Illegal invocation");
      let rate = 60;
      if (frameRequestRate !== undefined) {
        rate = Number(frameRequestRate);
        if (!Number.isFinite(rate)) throw new TypeError(`${where}: The provided double value is non-finite.`);
        if (rate < 0) throw err("NotSupportedError", `${where}: Given frame rate is not supported.`);
      }
      const source = codec("canvas", 0, this, rate);
      if (!source) throw err("SecurityError", `${where}: Canvas is not origin-clean.`);
      return new MediaStream([new CanvasCaptureMediaStreamTrack(secret, this, source, rate, label())]);
    },
  });

  method(HTMLMediaElement, {
    captureStream() {
      const el = this, stream = new MediaStream();
      if (!(el instanceof HTMLMediaElement)) throw new TypeError("Illegal invocation");
      const event = (type, track) => task(() => page.dispatchTo(stream, new MediaStreamTrackEvent(type, { track })));
      let again = false; // it ended, and playing it gives new tracks
      const own = () => !(el.srcObject instanceof MediaStream);
      const drop = () => {
        const all = stream.getTracks();
        for (const t of all) {
          if (t.readyState !== "live") continue;
          t.stop();
          page.dispatchTo(t, new Event("ended"));
        }
        for (const t of all) { stream.removeTrack(t); event("removetrack", t); }
      };
      const tracks = () => {
        if (!own()) return el.srcObject.getTracks().map((t) => t.clone());
        const [video, audio] = codec("media", 0, el) || [];
        return [...(video ? [new MediaStreamTrack("video", video, { id: video, source: video, settings: { deviceId: video, width: el.videoWidth, height: el.videoHeight, resizeMode: "none" } })] : []),
          ...(audio ? [new MediaStreamTrack("audio", audio, { id: audio, source: audio, settings: { deviceId: audio, channelCount: 2, sampleRate: 48000, sampleSize: 16 } })] : [])];
      };
      const add = () => { for (const t of tracks()) { stream.addTrack(t); event("addtrack", t); } };
      if (el.readyState > 0) {
        const have = tracks();
        if (own() && codec("media foreign", 0, el)) {
          for (const t of have) t.stop();
          throw err("SecurityError", "Failed to execute 'captureStream' on 'HTMLMediaElement': Cannot capture from element with cross-origin data");
        }
        for (const t of have) stream.addTrack(t);
      }
      el.addEventListener("loadedmetadata", () => { // the tracks of another file before stay, as in Chromium
        again = false;
        if (!own()) drop();
        if (!own() || !codec("media foreign", 0, el)) add();
      });
      el.addEventListener("ended", () => { drop(); again = true; });
      el.addEventListener("play", () => { if (again && own()) { again = false; add(); } });
      return stream;
    },
  });

  // ---- MediaRecorder --------------------------------------------------------
  const HIGH_AUDIO = 510000, LOW_AUDIO = 5000, LOW_VIDEO = 75000;
  const clamp = (what, bps, lo, hi) => {
    const to = Math.min(Math.max(bps, lo), hi);
    if (to !== bps) console.warn(`Clamping calculated ${what} bitrate (${bps}bps) to the ${to < bps ? "maximum" : "minimum"} (${to}bps)`);
    return to;
  };
  const audioRate = (bps) => clamp("audio", bps, LOW_AUDIO, HIGH_AUDIO), videoRate = (bps) => clamp("video", bps, LOW_VIDEO, Infinity);
  // parse gives a type's container and codecs, or null for what can't be
  // written: there are encoders for VP8, VP9, AV1 and Opus.
  const parse = (type) => {
    if (type === "") return { container: "", codecs: [], video: "vp8" };
    const container = type.split(";", 1)[0].trim().toLowerCase();
    const m = /^(video|audio)\/(webm|x-matroska|matroska|mp4)$/.exec(container);
    if (!m) return null;
    const list = /;\s*codecs\s*=\s*(?:"([^"]*)"|([^;]*))/i.exec(type);
    const mp4 = m[2] === "mp4"; // its names are taken as they are
    const codecs = (list ? list[1] ?? list[2] : "").split(",").map((c) => mp4 ? c.trim() : c.trim().toLowerCase().split(".", 1)[0]).filter(Boolean);
    const known = [...(m[1] !== "video" ? [] : mp4 ? ["vp9", "av01"] : ["vp8", "vp9", "av01", "av1"]), ...(mp4 ? ["opus"] : ["opus", "pcm"])];
    const main = (c) => { const [is, , profile] = codec("encoder", 0, c); return is === "av1" && profile === 0; }; // of AV1
    if (!codecs.every((c) => known.includes(c) || m[1] === "video" && mp4 && main(c))) return null;
    return { container, codecs, video: codecs.some((c) => c.startsWith("av")) ? "av01" : mp4 || codecs.includes("vp9") ? "vp9" : "vp8" };
  };
  const bits = (v) => Math.min(Number(v) >>> 0, 0x7fffffff);

  class MediaRecorder extends EventTarget {
    #stream; #type; #is; #video; #audio; #all; #mode; #state = "inactive"; #keys;
    #run = null; // what start began: { id, tracks, begun, parts, first }
    #events = [];
    #runs = []; // those that have not said that they ended: one is heard after the other
    static { MediaRecorder.watch = (r, what, how) => r.#changed(what, how); }
    constructor(stream, options = undefined) {
      const where = "Failed to construct 'MediaRecorder'";
      want(arguments, 1, where);
      if (!(stream instanceof MediaStream)) throw new TypeError(`${where}: parameter 1 is not of type 'MediaStream'.`);
      const read = reader(where, options, "MediaRecorderOptions");
      const mode = read("audioBitrateMode", oneOf("BitrateMode", "constant", "variable")), audio = read("audioBitsPerSecond", bits), all = read("bitsPerSecond", bits), type = read("mimeType", text) ?? "";
      const video = read("videoBitsPerSecond", bits), count = read("videoKeyFrameIntervalCount", (v) => Number(v) >>> 0), gap = read("videoKeyFrameIntervalDuration", Number);
      super();
      if (gap !== undefined && count !== undefined) throw err("NotSupportedError", `${where}: Both videoKeyFrameIntervalDuration and videoKeyFrameIntervalCount can't be specified.`);
      this.#is = parse(type);
      this.#audio = audio ?? 128000;
      this.#video = video ?? 2500000;
      if (all !== undefined) {
        this.#audio = audioRate(Math.floor(all / 10));
        this.#video = videoRate(Math.max(all - this.#audio, 0));
      }
      if (!this.#is) throw err("NotSupportedError", `${where}: Failed to initialize native MediaRecorder the type provided (${type}) is not supported.`);
      this.#stream = stream;
      this.#type = type;
      this.#all = all;
      this.#mode = mode ?? "variable";
      this.#keys = [count ?? 0, gap ?? 0];
    }
    get stream() { return this.#stream; }
    get mimeType() { return this.#type; }
    get state() { return this.#state; }
    get videoBitsPerSecond() { return this.#video; }
    get audioBitsPerSecond() { return this.#audio; }
    get audioBitrateMode() { return this.#mode; }
    pause() {
      this.#active("pause");
      if (this.#state === "paused") return;
      this.#state = "paused";
      codec("record pause", this.#run.id);
      this.#tell(new Event("pause"));
    }
    requestData() {
      this.#active("requestData");
      codec("record take", this.#run.id);
    }
    resume() {
      this.#active("resume");
      if (this.#state === "recording") return;
      this.#state = "recording";
      codec("record resume", this.#run.id);
      this.#tell(new Event("resume"));
    }
    start(timeslice = undefined) {
      const where = "Failed to execute 'start' on 'MediaRecorder'";
      const slice = timeslice === undefined ? -1 : Math.max(Number(timeslice) | 0, 0);
      if (this.#state !== "inactive") throw err("InvalidStateError", `${where}: The MediaRecorder's state is '${this.#state}'.`);
      const tracks = this.#stream.getTracks(), video = tracks.filter((t) => t.kind === "video"), audio = tracks.filter((t) => t.kind === "audio");
      if (!tracks.length) throw err("NotSupportedError", `${where}: The MediaRecorder cannot start becausethere are no audio or video tracks available.`);
      if (!audio.length) {
        this.#audio = 0;
        if (this.#all !== undefined) this.#video = videoRate(this.#all);
      }
      if (!video.length) {
        this.#video = 0;
        if (this.#all !== undefined) this.#audio = audioRate(this.#all);
      }
      const see = video.find((t) => t.readyState === "live"), hear = audio.find((t) => t.readyState === "live");
      if (!see && !hear || see && this.#is.container.startsWith("audio")) throw err("NotSupportedError", `${where}: There was an error starting the MediaRecorder.`);
      const { codecs, video: kind } = this.#is, pcm = codecs.includes("pcm") && !codecs.includes("opus"), mp4 = this.#is.container.endsWith("mp4");
      const container = this.#is.container || (see ? "video/webm" : "audio/webm");
      const run = { id: newID(), tracks: [see, hear].filter(Boolean), all: tracks, begun: false, first: 0, error: null, held: [],
        type: `${container};codecs=${[...(see ? [kind] : []), ...(hear ? [pcm ? "pcm" : "opus"] : [])].join()}` };
      this.#run = run;
      this.#runs.push(run);
      this.#state = "recording";
      sound.open.set(run.id, (...m) => this.#hear(run, ...m));
      codec("record", run.id, see ? see._source || "-" : "", hear ? hear._source || "-" : "", pcm ? 1 : 0, this.#mode === "constant" ? 1 : 0, this.#video, this.#audio, slice, ...this.#keys, kind, mp4);
      recording.add(this);
    }
    stop() { if (this.#state !== "inactive") this.#end(null); }
    static isTypeSupported(type) {
      want(arguments, 1, "Failed to execute 'isTypeSupported' on 'MediaRecorder'");
      return !!parse(String(type));
    }

    #active(what) {
      if (this.#state === "inactive") throw err("InvalidStateError", `Failed to execute '${what}' on 'MediaRecorder': The MediaRecorder's state is 'inactive'.`);
    }
    #end(error) {
      this.#state = "inactive";
      this.#run.error = error;
      recording.delete(this);
      codec("record stop", this.#run.id);
    }
    // What the host says: that there is data, that this is all until now, and
    // that it was the last.
    #hear(run, what, bytes) {
      if (this.#runs[0] !== run) { run.held.push([what, bytes]); return; }
      if (!run.begun) {
        run.begun = true;
        this.#type = run.type;
        this.#tell(new Event("start"));
      }
      if (what === "begin") return;
      if (what === "end" && run.error) this.#tell(new ErrorEvent("error", { error: run.error }));
      const now = performance.now();
      this.#tell(new BlobEvent("dataavailable", { data: new Blob(bytes ? [bytes] : [], { type: run.type }), timecode: run.first ? now - run.first : 0 }));
      run.first ||= now;
      if (what !== "end") return;
      this.#tell(new Event("stop"));
      sound.open.delete(run.id);
      codec("stop", run.id);
      this.#runs.shift();
      const next = this.#runs[0];
      for (const m of next ? next.held.splice(0) : []) this.#hear(next, ...m);
    }
    #tell(e) {
      if (this.#events.push(e) === 1) task(() => { for (const e of this.#events.splice(0)) page.dispatchTo(this, e); });
    }
    #changed(what, how) {
      const run = this.#run;
      if (what === this.#stream) task(() => { if (this.#run === run && this.#state !== "inactive") this.#end(err("InvalidModificationError", `Tracks in MediaStream were ${how}.`)); });
      else if (run.tracks.includes(what) && run.tracks.every((t) => t.readyState === "ended")) task(() => { if (this.#run === run && this.#state !== "inactive") this.#end(null); });
    }
  }
  const recording = new Set(), watch = MediaRecorder.watch;
  delete MediaRecorder.watch;
  watchers.add((what, how) => { for (const r of [...recording]) watch(r, what, how); });
  idl(MediaRecorder, "isTypeSupported");
  defineHandlers(MediaRecorder.prototype, ["onstart", "onstop", "ondataavailable", "onpause", "onresume", "onerror"]);
})
