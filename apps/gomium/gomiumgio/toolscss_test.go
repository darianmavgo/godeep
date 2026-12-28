package gomiumgio

import (
	"testing"
	"time"

	"godeep/fs/memfs"
	"godeep/pkg/settings"
)

// keptCSS changes a line in Styles there and back, and looks at what the tools' parser has
// kept (devtools.cssKept): every tree must still be what the text gives.
const keptCSS = `globalThis.said = ""; (async () => {
  const at = "devtools://devtools/bundled/";
  const { css } = await import(at + "third_party/codemirror.next/codemirror.next.js");
  const { ElementsPanel } = await import(at + "panels/elements/elements.js");
  const raw = (t) => t.buffer ? [...t.buffer] : [t.type.id, t.length, t.positions, t.children.map(raw), t.props && Reflect.ownKeys(t.props)];
  const parser = css.cssLanguage.parser, kept = parser.parse, trees = new Map();
  if (!Object.hasOwn(parser, "parse")) throw new Error("nothing is kept");
  let again = 0;
  parser.parse = function (text, ...how) {
    const t = kept.call(this, text, ...how);
    if (trees.has(text)) { again++; if (trees.get(text) !== t) throw new Error("another tree for " + text); }
    trees.set(text, t);
    return t;
  };
  const line = (name) => {
    for (const s of ElementsPanel.ElementsPanel.instance().stylesWidget.allSections())
      for (const e of s.propertiesTreeOutline.rootElement().children()) if (e.property?.name === name && !s.element.textContent.includes("user agent")) return e;
  };
  const until = async (ok) => { for (let i = 0; i < 400; i++) { if (ok()) return; await new Promise(r => setTimeout(r, 10)); } throw new Error("not in time: " + shown.length + " " + ok + " " + line("color")?.listItemElement.textContent); };
  const shown = [];
  for (const value of ["rgb(1 2 3 / 50%)", "red", "rgb(1 2 3 / 50%)", "1px", "red", "var(--c, blue)", "red"]) {
    const text = "color: " + value;
    await until(() => line("color"));
    await line("color").applyStyleText(text, true);
    await until(() => line("color")?.property.value === value);
    const reads = () => line("color")?.listItemElement.textContent.replaceAll("\u200b", "");
    await until(() => reads()?.includes(value.split("--")[0]));
    shown.push(true);
  }
  const bad = [];
  for (const [text, t] of trees) if (typeof text === "string" && JSON.stringify(raw(t)) !== JSON.stringify(raw(Object.getPrototypeOf(parser).parse.call(parser, text)))) bad.push(text);
  globalThis.said = JSON.stringify({ bad, shown: shown.length, some: trees.size > 5, again: again > 10 });
})().catch((e) => { globalThis.said = String(e?.stack ?? e); }); ""`

func TestToolsKeptCSS(t *testing.T) {
	r := openWith(t, settings.Open(memfs.New("GODEEPDATA")), "data:text/html,<title>One</title><style>body { color: green; margin: 0 1px } :root { --c: blue }</style><body>One")
	r.win.tab().openTools("elements", nil)
	r.toolsSay("Styles", "color", "green")
	r.toolsRun(keptCSS)
	got := ""
	for end := time.Now().Add(60 * time.Second); got == "" && time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
		r.frame(16*time.Millisecond, r.win.Frame)
		got = r.toolsRun("said")
	}
	if want := `{"bad":[],"shown":7,"some":true,"again":true}`; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
	r.win.Closed()
}
