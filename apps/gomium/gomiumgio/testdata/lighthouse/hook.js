(() => { const W = self.Worker; self.said = []; self.result = null;
self.Worker = class extends W { constructor(...a) { super(...a); super.addEventListener("message", (e) => { const m = e.data; if (m && m.action === "sendProtocolMessage") self.said.push("> " + m.args.message); if (m && m.result && m.result.lhr) self.result = m.result; else if (m && m.result) self.result = m.result; }); }
postMessage(m, ...r) { if (m && m.action === "dispatchProtocolMessage") self.said.push("< " + JSON.stringify(m.args.message)); return super.postMessage(m, ...r); } }; return "hooked"; })()
