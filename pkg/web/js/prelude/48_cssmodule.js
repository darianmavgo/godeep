// The style sheet that a script imports as a module of the type "css". Its text
// comes with the addresses in it made absolute.
"use strict";
(function () {
  const { CSSStyleSheet } = globalThis;
  const { replaceSync } = CSSStyleSheet.prototype, call = Reflect.apply;
  globalThis.__internal.__cssModule = (text) => {
    const sheet = new CSSStyleSheet();
    call(replaceSync, sheet, [text]);
    return sheet;
  };
})();
