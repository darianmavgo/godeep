package kernel

import (
	"strings"
	"testing"

	"godeep/pkg/uitree"
	"godeep/pkg/uiview"
)

// Each markup of the Focus view renders, reads back, keeps the same ids,
// and a change of data is patches, not a new document.
func TestFocusViewTemplates(t *testing.T) {
	v := &uiview.View{Name: "focus", Templates: focusTemplates()}
	off := focusViewData{Title: "Focus: off", Remaining: `x"<&>'{`, ApplyLabel: "Apply", InSync: true,
		Blocked: []focusSite{{Name: "x.com", ID: "782e636f6d"}}}
	on := off
	on.Title, on.Active, on.InSync = "Focus: blocking", true, false
	on.Blocked = append(on.Blocked, focusSite{Name: "cnn.com", ID: "636e6e2e636f6d"})
	for _, f := range []string{"xaml", "qml", "swiftui"} {
		a, ta, err := v.Render(f, off)
		if err != nil {
			t.Fatalf("%s: %v\n%s", f, err, a)
		}
		ids := strings.Join(ta.IDs(), ",")
		for _, id := range []string{"root", "title", "remaining", "site", "block", "start_25m", "start_1h", "start_2h", "apply", "note", "blocked", "unblock_782e636f6d"} {
			if !strings.Contains(","+ids+",", ","+id+",") {
				t.Errorf("%s: no id %s in %s", f, id, ids)
			}
		}
		b, tb, err := v.Render(f, on)
		if err != nil {
			t.Fatal(err)
		}
		ps, full := uitree.Diff(ta, tb, b)
		if full {
			t.Fatalf("%s: full redraw", f)
		}
		got := map[string]bool{}
		for _, p := range ps {
			got[p.Op+" "+p.ID] = true
		}
		if !got["set title"] || !got["replace blocked"] || !got["set apply"] {
			t.Errorf("%s: patches %+v", f, ps)
		}
	}
}

func TestFormField(t *testing.T) {
	if formField(`{"site":"x.com"}`, "site") != "x.com" || formField("junk", "site") != "" {
		t.Fatal("formField")
	}
}
