// navigator.mediaSession: what the page does for the media keys (mediasession.go
// in pkg/web/content calls __mediaHas and __mediaAct).
"use strict";
(function () {
  const _int = globalThis.__internal, own = globalThis.navigator?.mediaSession, acts = new Map();
  if (!own) return;
  own.setActionHandler = function setActionHandler(action, handler) {
    if (handler === null || handler === undefined) acts.delete(String(action)); else acts.set(String(action), handler);
  };
  _int.__mediaHas = (action) => acts.has(action);
  _int.__mediaAct = (action) => {
    const fn = acts.get(action);
    if (fn) try { fn.call(undefined, { action }); } catch (e) { _int.__reportError(e); }
  };
})();
