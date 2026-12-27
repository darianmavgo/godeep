package devtools

import (
	"testing"
	"time"

	"godeep/pkg/web/content"
)

// An empty frame has the storage of the page around it.
func TestStorageOfEmptyFrame(t *testing.T) {
	at := site(t, map[string]string{"/": `<iframe></iframe><iframe src=/in></iframe>`, "/in": `<iframe></iframe>`})
	c := connect(t, newTab(t, at+"/"))
	c.want("Page.enable", `{}`, `{}`)
	var ids []string
	var in func(p *content.Page)
	in = func(p *content.Page) {
		p.FrameTree(func(i content.FrameInfo, sub *content.Page) {
			ids = append(ids, i.ID)
			if sub != nil {
				in(sub)
			}
		})
	}
	for end := time.Now().Add(20 * time.Second); len(ids) < 3; time.Sleep(2 * time.Millisecond) { // the frame's page comes later
		if time.Now().After(end) {
			t.Fatalf("%d frames, want 3", len(ids))
		}
		c.b.tick()
		ids = nil
		in(c.b.page)
	}
	for _, id := range ids {
		c.want("Storage.getStorageKey", `{"frameId":"`+id+`"}`, `{"storageKey":"`+at+`/"}`)
	}
}

func TestAttachDebugStack(t *testing.T) {
	c := connect(t, newTab(t, site(t, map[string]string{"/": ""})+"/"))
	c.want("Network.setAttachDebugStack", `{"enabled":false}`, `{}`)
	c.want("Network.setAttachDebugStack", `{"enabled":true}`, "Domain must be enabled")
	c.want("Network.enable", `{}`, `{}`)
	c.want("Network.setAttachDebugStack", `{"enabled":true}`, `{}`)
}
