// What the measurement of the developer tools' speed runs in their page, the same in
// Gomium and in Chromium (toolspeed_test.go).
globalThis.speed = (() => {
  const frame = () => new Promise(r => requestAnimationFrame(() => { const c = new MessageChannel(); c.port1.onmessage = () => r(); c.port2.postMessage(0); }));
  const all = (fn) => { const walk = (n) => { for (const c of n.querySelectorAll("*")) { fn(c); if (c.shadowRoot) walk(c.shadowRoot); } }; walk(document); };
  const seen = (e) => e.getClientRects().length > 0;
  const find = (sel) => { let got; all(e => { if (!got && e.matches(sel) && seen(e)) got = e; }); return got; };
  const marks = { elements: ".elements-disclosure li", console: ".cm-content", network: ".network-log-grid, .network-status-pane", sources: ".panel.sources, .sources.panel" };
  const stats = (l) => { const s = l.toSorted((a, b) => a - b); return { median: s[s.length >> 1], most: s.at(-1), sum: s.reduce((a, b) => a + b, 0) }; };
  const show = async (name) => { DevToolsAPI.showPanel(name); for (let i = 0; i < 2000; i++) { await frame(); if (find(marks[name])) return true; } throw new Error("no " + name); };
  return {
    ready: () => !!globalThis.DevToolsAPI && !!find(marks.elements) && find(marks.elements).parentNode.textContent.includes("body"),
    // until the tree of Elements has all rows and nothing has been added to it for ten frames
    whole: async (rows) => { let n = 0, same = 0; for (let i = 0; i < 20000 && same < 10; i++) { await frame(); let m = 0; all((e) => { if (e.localName === "li") m++; }); same = m >= rows && m === n ? same + 1 : 0; n = m; }
      if (same < 10) throw new Error("only " + n + " lines"); return n; },
    size: () => innerWidth + "x" + innerHeight + " " + (() => { let n = 0; all(() => n++); return n; })() + " elements",
    frames: async () => { const l = []; for (let i = 0; i < 60; i++) { const t = performance.now(); await frame(); l.push(performance.now() - t); } return stats(l); },
    // the first time each panel is shown
    first: async () => { const o = {}; for (const p of ["console", "network", "sources"]) { const t = performance.now(); await show(p); o[p] = performance.now() - t; } return o; },
    // to and fro between panels that are there
    again: async () => { const o = {}; for (let i = 0; i < 6; i++) for (const p of ["elements", "console", "network", "sources"]) {
      const t = performance.now(); DevToolsAPI.showPanel(p); await frame(); await frame(); (o[p] ??= []).push(performance.now() - t); await frame(); await frame(); }
      for (const p in o) o[p] = stats(o[p]); return o; },
    type: async (text) => { await show("console"); await frame(); find(".cm-content").focus(); await frame(); const l = [];
      for (const c of text) { const t = performance.now(); if (!document.execCommand("insertText", false, c)) throw new Error("not typed"); await frame(); l.push(performance.now() - t); await frame(); }
      const got = find(".cm-content").textContent; if (!got.includes(text)) throw new Error("typed " + got); return stats(l); },
    scroll: async (panel, rows) => { await show(panel); let box, n = 0;
      for (let i = 0; i < 400; i++) { box = undefined; n = 0; all(e => { const more = e.scrollHeight - e.clientHeight; if (more > n && e.clientHeight > 50 && seen(e) && /auto|scroll/.test(getComputedStyle(e).overflowY)) { box = e; n = more; } }); if (n > rows * 10) break; await frame(); }
      if (!(n > rows * 10)) throw new Error("only " + n + " to scroll");
      const l = [], by = Math.min(120, n / 60); box.scrollTop = 0; await frame();
      for (let i = 0; i < 60; i++) { const t = performance.now(); box.scrollTop += by; await frame(); l.push(performance.now() - t); }
      return { ...stats(l), height: n, at: box.scrollTop }; },
  };
})();
