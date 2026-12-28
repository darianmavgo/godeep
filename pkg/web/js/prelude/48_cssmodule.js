// The style sheet that a script imports as a module of the type "css". Its text
// comes with the addresses in it made absolute.
"use strict";
(function () {
  const { CSSStyleSheet, __host: host } = globalThis;
  const { replaceSync } = CSSStyleSheet.prototype, call = Reflect.apply;
  globalThis.__internal.__cssModule = (text, url) => {
    const sheet = new CSSStyleSheet();
    call(replaceSync, sheet, [text]);
    if (host) host("sheet", "module", sheet._id, url);
    return sheet;
  };
})();
