// After Blink's js-test.js: what it prints, in order.
if (self.document && self === top) {
  const said = {}, passed = testPassed, failed = testFailed, finished = finishJSTest;
  let n = 0;
  const say = (s) => { said["check " + String(++n).padStart(4, "0")] = s.slice(0, 300); };
  const done = () => { self.__done ??= JSON.stringify(said); };
  testPassed = function (m) { say("PASS " + m); passed(m); };
  testFailed = function (m) { say("FAIL " + m); failed(m); };
  finishJSTest = function () { finished(); setTimeout(done, 0); };
  addEventListener("load", () => { if (!self.jsTestIsAsync) setTimeout(done, 0); });
}
