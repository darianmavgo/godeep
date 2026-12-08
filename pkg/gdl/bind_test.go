package gdl

import (
	"testing"
	"time"
)

func TestTextAndExpand(t *testing.T) {
	d, err := Parse(`@doc "d"; row {
  clock: text { bind: signal(clock); format: "Mon 15:04"; }
  wifi: text { bind: signal(wifi).ssid; format: "wifi {}"; }
  plain: text { text: "hi"; }
  q: text { bind: sql("SELECT \"x\""); }
  l: list { bind: signal(tray); item: "p"; p: row { on-click: "pill {id}"; t: text { bind: item.label; } } }
}`)
	if err != nil {
		t.Fatal(err)
	}
	v := Values{
		Now:    func() time.Time { return time.Date(2026, 12, 7, 21, 5, 0, 0, time.UTC) },
		Signal: func(name, field string) string { return name + "." + field },
		SQL:    func(q string) string { return q },
	}
	for id, want := range map[string]string{"clock": "Mon 21:05", "wifi": "wifi wifi.ssid", "plain": "hi", "q": `SELECT "x"`} {
		if got := Text(d.Root.Find(id), v); got != want {
			t.Errorf("%s: %q, want %q", id, got, want)
		}
	}
	root := Expand(d.Root, func(n *Node) []map[string]string {
		if ParseSource(n.Bind).Name != "tray" {
			t.Errorf("rows asked for %s", n.ID)
		}
		return []map[string]string{{"id": "wifi", "label": "Wi-Fi"}, {"id": "bt", "label": "BT"}}
	})
	if root.Find("p") != nil || root.Find("p.1") == nil {
		t.Fatal("template not replaced by copies")
	}
	if got := Text(root.Find("t.1"), v); got != "BT" {
		t.Errorf("item text %q", got)
	}
	if got := root.Find("p.0").Fill(root.Find("p.0").Actions["click"]); got != "pill wifi" {
		t.Errorf("action %q", got)
	}
	if d.Root.Find("p") == nil {
		t.Error("Expand changed the document")
	}
}
