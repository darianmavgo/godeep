// Runs commands on editable pieces of a page: [html, command, value, ...],
// with | for the caret or [ and ] for the selection, and returns what comes out
// in the same way.
globalThis.editCases = (cases) => cases.map((c) => {
  const host = document.createElement("div");
  host.contentEditable = "true";
  document.body.appendChild(host);
  host.innerHTML = c[0];
  const find = (sign) => {
    const w = document.createTreeWalker(host, 4);
    for (let n; (n = w.nextNode());) {
      const i = n.data.indexOf(sign);
      if (i < 0) continue;
      n.deleteData(i, 1);
      if (n.data !== "") return [n, i];
      const p = n.parentNode, k = Array.prototype.indexOf.call(p.childNodes, n);
      n.remove();
      return [p, k];
    }
    return null;
  };
  const a = find("|") || find("["), b = find("]") || a;
  host.focus();
  getSelection().setBaseAndExtent(a[0], a[1], b[0], b[1]);
  const events = [];
  host.addEventListener("input", (e) => events.push(e.inputType));
  let out = "";
  try {
    for (let i = 1; i < c.length; i += 2) {
      if (c[i] === "move") getSelection().modify("move", ...c[i + 1].split(" "));
      else if (c[i] === "extend") getSelection().modify("extend", ...c[i + 1].split(" "));
      else if (!document.execCommand(c[i], false, c[i + 1])) events.push("no " + c[i]);
    }
    const s = getSelection(), r = s.getRangeAt(0).cloneRange();
    const put = (n, o, sign) => { if (n.nodeType === 3) n.insertData(o, sign); else n.insertBefore(document.createTextNode(sign), n.childNodes[o] || null); };
    if (s.isCollapsed) put(r.startContainer, r.startOffset, "|");
    else { put(r.endContainer, r.endOffset, "]"); put(r.startContainer, r.startOffset, "["); }
    out = host.innerHTML;
  } catch (e) { out = "threw " + e; }
  host.remove();
  return out + " " + events.join();
});
