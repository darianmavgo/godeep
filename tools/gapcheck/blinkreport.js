// In place of WPT's testharnessreport.js: the results by the names of the tests.
if (self.document && self === top) {
  const brief = (s) => String(s ?? "").slice(0, 300);
  setup({ output: false, timeout_multiplier: 0.3 });
  add_completion_callback((tests, status) => {
    const out = {};
    if (status.status !== 0) out["(the file)"] = "FAIL " + brief(status.message);
    for (const t of tests) {
      let name = brief(t.name);
      for (let i = 2; name in out; i++) name = brief(t.name) + " (" + i + ")";
      out[name] = t.status === 0 ? "PASS" : "FAIL " + brief(t.message);
    }
    self.__done = JSON.stringify(out);
  });
} else if (self.document) {
  setup({ output: false });
}
