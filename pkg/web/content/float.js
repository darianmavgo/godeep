// Picture in picture: the video of an element in a small window of its own,
// which float.go has. Evaluated after webaudio.js as (float, sound, page).
(function (float, sound, page) {
  "use strict";
  const { err, idl, want, task } = sound.tools;
  const g = globalThis, secret = {};

  class PictureInPictureWindow extends EventTarget {
    #w; #h;
    constructor() {
      if (arguments[0] !== secret) throw new TypeError("Failed to construct 'PictureInPictureWindow': Illegal constructor");
      super();
      [, this.#w, this.#h] = arguments;
    }
    get width() { if (!(#w in this)) throw new TypeError("Illegal invocation"); return this.#w; }
    get height() { if (!(#h in this)) throw new TypeError("Illegal invocation"); return this.#h; }
    static size(win, w, h) {
      if (win.#w === w && win.#h === h) return false;
      win.#w = w; win.#h = h;
      return true;
    }
  }
  const sized = PictureInPictureWindow.size;
  delete PictureInPictureWindow.size;
  idl(PictureInPictureWindow);
  page.defineHandlers(PictureInPictureWindow.prototype, ["onresize"]);

  const windows = new WeakMap(); // of the events
  class PictureInPictureEvent extends Event {
    constructor(type, eventInitDict) {
      const where = "Failed to construct 'PictureInPictureEvent'";
      want(arguments, 2, where);
      const w = sound.tools.reader(where, eventInitDict, "PictureInPictureEventInit")("pictureInPictureWindow", (v, bad) => {
        if (!(v instanceof PictureInPictureWindow)) throw bad("Failed to convert value to 'PictureInPictureWindow'.");
        return v;
      }, true);
      super(type, eventInitDict);
      windows.set(this, w);
    }
    get pictureInPictureWindow() {
      if (!windows.has(this)) throw new TypeError("Illegal invocation");
      return windows.get(this);
    }
  }
  idl(PictureInPictureEvent);

  let shown = null, win = null; // the element, and its window
  let askID = 0;
  const asks = new Map();
  const tell = (el, type, w) => page.dispatchTo(el, new PictureInPictureEvent(type, { bubbles: true, pictureInPictureWindow: w }));
  const left = () => {
    if (!shown) return;
    const el = shown, w = win;
    shown = win = null;
    sized(w, 0, 0);
    float("left", 0, el);
    tell(el, "leavepictureinpicture", w);
  };
  // refused is why el can't have the window, or null.
  const refused = (el) => {
    const no = (m) => err("InvalidStateError", m);
    const can = float("can", 0, el);
    if (can === 0) return err("SecurityError", 'Access to the feature "picture-in-picture" is disallowed by permissions policy.');
    if (can === 1) return err("NotSupportedError", "Picture-in-Picture is not available.");
    if (el.readyState === 0) return no("Metadata for the video element are not loaded yet.");
    if (!el.videoWidth) return no("The video element has no video track.");
    if (el.hasAttribute("disablepictureinpicture")) return no('"disablePictureInPicture" attribute is present.');
    return null;
  };
  // enter opens the window for el. ok gets it, and no why there is none.
  const enter = (el, ok, no) => {
    if (shown === el) return ok(win);
    if (g.document.fullscreenElement === el) g.document.exitFullscreen().catch(() => {});
    const size = float("open", 0, el, el.videoWidth, el.videoHeight, g.screen.availWidth, g.screen.availHeight);
    if (!size) return no(err("NotSupportedError", "Picture-in-Picture is not available."));
    task(() => {
      if (refused(el)) { float("close", 0, el); return no(err("InvalidStateError", "")); }
      left();
      shown = el;
      win = new PictureInPictureWindow(secret, ...size);
      float("entered", 0, el);
      tell(el, "enterpictureinpicture", win);
      ok(win);
    });
  };
  const leave = (ok) => { const el = shown; float("close", 0, el); task(() => { if (shown === el) left(); ok?.(); }); };

  const method = (C, o) => { for (const [k, d] of Object.entries(Object.getOwnPropertyDescriptors(o))) { d.enumerable = true; Object.defineProperty(C.prototype, k, d); } };
  const illegal = () => new TypeError("Illegal invocation");
  method(HTMLVideoElement, {
    requestPictureInPicture() {
      return new Promise((ok, no) => {
        if (!(this instanceof HTMLVideoElement)) throw illegal();
        const refuse = (e) => no(err(e.name, "Failed to execute 'requestPictureInPicture' on 'HTMLVideoElement': " + e.message));
        const why = refused(this);
        if (why) return refuse(why);
        if (shown) return enter(this, ok, no);
        const use = float("use", 0, this);
        if (use === 2) return enter(this, ok, no);
        if (use === 1) {
          const id = ++askID;
          asks.set(id, (allowed) => {
            if (!allowed) return refuse(err("NotAllowedError", "Must be handling a user gesture if there isn't already an element in Picture-in-Picture."));
            const why2 = refused(this);
            if (why2) return refuse(why2);
            enter(this, ok, no);
          });
          float("ask", 0, this, id);
          return;
        }
        return refuse(err("NotAllowedError", "Must be handling a user gesture if there isn't already an element in Picture-in-Picture."));
      });
    },
    get disablePictureInPicture() { if (!(this instanceof HTMLVideoElement)) throw illegal(); return this.hasAttribute("disablepictureinpicture"); },
    set disablePictureInPicture(v) { if (!(this instanceof HTMLVideoElement)) throw illegal(); this.toggleAttribute("disablepictureinpicture", !!v); },
  });
  page.defineHandlers(HTMLVideoElement.prototype, ["onenterpictureinpicture", "onleavepictureinpicture"]);
  // element is what the scripts of root, a document or a shadow root, see of it.
  const element = (root) => {
    let el = shown;
    if (!el) return null;
    for (let r; (r = el.getRootNode()) !== root; el = r.host) if (!(r instanceof ShadowRoot)) return root === g.document && r !== root && el === shown ? el : null;
    return el;
  };
  method(Document, {
    get pictureInPictureElement() { return element(this); },
    get pictureInPictureEnabled() { return this === g.document && float("can", 0, null) === 2; },
    exitPictureInPicture() {
      return new Promise((ok, no) => {
        if (!(this instanceof Document)) throw illegal();
        if (this !== g.document || !shown) return no(err("InvalidStateError", "Failed to execute 'exitPictureInPicture' on 'Document': There is no Picture-in-Picture element in this document."));
        leave(ok);
      });
    },
  });
  method(ShadowRoot, { get pictureInPictureElement() { return element(this); } });

  // What the window and the controls of the player ask for.
  return (what, x, y) => {
    switch (what) {
      case "is": return x === shown;
      case "may": return !refused(x);
      case "toggle": if (x === shown) leave(); else if (!refused(x)) enter(x, () => {}, () => {}); return;
      case "leave": if (shown) leave(); return;
      case "asked": { const f = asks.get(x); asks.delete(x); if (f) f(y); return; }
    }
    const el = shown;
    if (!el) return;
    switch (what) {
      case "size": if (sized(win, x, y)) page.dispatchTo(win, new Event("resize")); return;
      case "play": el.play().catch(() => {}); return;
      case "pause": el.pause(); return;
      case "seek": if (el.duration > 0 && el.duration < Infinity) el.currentTime = Math.min(el.duration, Math.max(0, x)); return;
      case "closed": el.pause(); left(); return;
      case "back": left(); return;
    }
  };
})
