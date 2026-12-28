package devtools

// The Elements panel has CodeMirror's parser read each property of the rules that match an
// element, its name and its value apart, and again for each element and each time that the
// page's styles change: the same few hundred short texts. V8 makes machine code of that
// parser, so Chromium's tools don't mind. Here what it has read is kept.
//
// The parser gives the same tree for the same text, and nobody changes a tree. The property is
// not enumerable, as parser.configure() copies those that are into parsers that read otherwise.

// cssKept replaces the parser's method once the tools' modules have run, which the first
// question for the preferences shows.
const cssKept = `(() => {
  const host = DevToolsHost, send = host.sendMessageToEmbedder;
  const most = 3000, longest = 2000;
  host.sendMessageToEmbedder = (m) => {
    if (!String(m).includes('"getPreferences"')) return send(m);
    host.sendMessageToEmbedder = send;
    send(m);
    import("` + Address + `third_party/codemirror.next/codemirror.next.js").then(({ css }) => {
      const parser = css.cssLanguage.parser, parse = parser.parse;
      let young = new Map(), old = new Map();
      Object.defineProperty(parser, "parse", { configurable: true, writable: true, value(text, ...how) {
        if (this !== parser || how.length || typeof text !== "string" || text.length > longest) return parse.call(this, text, ...how);
        let tree = young.get(text);
        if (tree) return tree;
        tree = old.get(text) ?? parse.call(this, text);
        if (young.size >= most) { old = young; young = new Map(); }
        young.set(text, tree);
        return tree;
      } });
    });
  };
})()`
