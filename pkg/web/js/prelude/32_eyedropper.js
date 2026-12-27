// EyeDropper, after Chromium 162's modules/eyedropper/eye_dropper.cc: the person picks a
// color of what the window shows (content/eyedropper.go). The developer tools' color
// picker uses it.
"use strict";
(function () {
  const g = globalThis;
  const _int = g.__internal, define = _int.__define, host = g.__host;
  const { DOMException, TypeError, Promise, AbortSignal } = g;
  if (!g.EyeDropper) return;

  let open = null, opens = 0; // the one that is open in this window
  const EyeDropper = class EyeDropper {
    open(options = undefined) {
      const refuse = (why, name) => Promise.reject(new DOMException("Failed to execute 'open' on 'EyeDropper': " + why, name));
      const wrong = (why) => Promise.reject(new TypeError("Failed to execute 'open' on 'EyeDropper': " + why));
      if (!(this instanceof EyeDropper)) return Promise.reject(new TypeError("Illegal invocation"));
      if (options != null && typeof options !== "object" && typeof options !== "function") return wrong("The provided value is not of type 'ColorSelectionOptions'.");
      const signal = options?.signal;
      if (signal !== undefined && !(signal instanceof AbortSignal)) return wrong("Failed to read the 'signal' property from 'ColorSelectionOptions': Failed to convert value to 'AbortSignal'.");
      if (!g.navigator.userActivation.isActive) return refuse("EyeDropper::open() requires user gesture.", "NotAllowedError");
      if (open) return refuse("EyeDropper is already open.", "InvalidStateError");
      if (signal?.aborted) return Promise.reject(signal.reason);
      return new Promise((ok, no) => {
        const id = ++opens;
        const stop = () => { open = null; host("eyeDropper", id, "stop"); no(signal.reason); };
        open = { id, end(color, why) {
          open = null;
          signal?.removeEventListener("abort", stop);
          if (color) ok({ sRGBHex: color });
          else if (why) no(new DOMException(why, "OperationError"));
          else no(new DOMException("The user canceled the selection.", "AbortError"));
        } };
        signal?.addEventListener("abort", stop, { once: true });
        host("eyeDropper", id, "open");
      });
    }
  };
  Object.defineProperty(EyeDropper.prototype, Symbol.toStringTag, { value: "EyeDropper", configurable: true });
  Object.defineProperty(EyeDropper.prototype, "open", { enumerable: true });
  define(g, "EyeDropper", EyeDropper);
  define(_int, "__eyeDropped", (id, color, why) => { if (open?.id === id) open.end(color, why); });
})();
