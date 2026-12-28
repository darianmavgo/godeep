package devtools

import (
	"bytes"
	"embed"
	"encoding/base64"
	"maps"
	"strings"
	"time"

	"godeep/pkg/web/content"
	"github.com/darianmavgo/gomium/web/dom"
	"github.com/darianmavgo/gomium/web/layout"
)

// Chromium's controls of videos and sounds have pictures from its own style sheet
// (mediaControls.css), each in its own address. Network tells of them like of those of
// the page. Gomium draws its controls itself, so nothing is loaded here.

//go:embed playericons/*.svg
var playerFiles embed.FS // Chromium's; see playericons/LICENSE

const iconPause = 100 * time.Millisecond

// playerIcons tells of the pictures of the controls that a tab shows. The page's
// goroutine has it.
type playerIcons struct {
	n     *network
	look  *Nodes // for what the controls are made of
	pages map[*content.Page]map[string]bool
	waits bool
	on    bool
}

func (i *playerIcons) start() {
	if i.on {
		return
	}
	i.on, i.look, i.pages = true, &Nodes{s: i.n.s, players: map[*dom.Node]*player{}}, map[*content.Page]map[string]bool{}
	i.follow(false)
}

func (i *playerIcons) stop() {
	for p := range i.pages {
		p.Watch(i, nil)
	}
	i.on, i.look, i.pages = false, nil, nil
}

func (i *playerIcons) changed() {
	if i.waits {
		return
	}
	i.waits = true
	i.n.s.target.Do(func(p *content.Page) {
		if p == nil || p.Runtime == nil {
			i.waits = false
			return
		}
		p.Runtime.After(iconPause, func() {
			i.waits = false
			if i.on && !i.n.s.over && i.n.s.page == p {
				i.n.s.guard("Network", func() { i.follow(true) })
			}
		})
	})
}

// follow looks at all pages again. Without tell it only notes what was there before the
// client listened.
func (i *playerIcons) follow(tell bool) {
	waits := i.waits
	i.waits = true // looking at a page may lay it out
	defer func() { i.waits = waits }()
	is, seen := map[*content.Page]bool{}, map[*dom.Node]bool{}
	var all func(p *content.Page)
	all = func(p *content.Page) {
		if p == nil {
			return
		}
		is[p] = true
		if i.pages[p] == nil {
			i.pages[p] = map[string]bool{}
			p.Watch(i, i.changed)
		}
		if p.Doc != nil {
			p.Doc.WalkShadow(func(n *dom.Node) {
				if layout.HasControls(n) {
					seen[n] = true
					i.see(p, n, tell)
				}
			})
		}
		p.Frames(func(_ *dom.Node, sub *content.Page) { all(sub) })
	}
	all(i.n.s.page)
	for p := range i.pages {
		if !is[p] {
			p.Watch(i, nil)
			delete(i.pages, p)
		}
	}
	maps.DeleteFunc(i.look.players, func(n *dom.Node, _ *player) bool { return !seen[n] })
}

func (i *playerIcons) see(p *content.Page, n *dom.Node, tell bool) {
	s := p.PlayerOf(n)
	if s.W <= 0 {
		return
	}
	acting := n.Tag == "video" && s.Audio && !s.Video
	white := n.Tag == "video" && !acting || n.Tag == "audio" && s.Dark
	for _, name := range playerPictures(i.look.insideMedia(n, p), n.Tag == "video", s.Source || n.HasAttr("src") || firstOf(n, "source") != nil) {
		if white && !strings.HasPrefix(name, "loading") || s.Dark {
			name += "_white"
		}
		if i.pages[p][name] {
			continue
		}
		i.pages[p][name] = true
		if b, err := playerFiles.ReadFile("playericons/" + name + ".svg"); err == nil && tell {
			b = bytes.ReplaceAll(b, []byte("\r"), nil) // if git has put it there
			p.TellIcon("data:image/svg+xml;base64,"+base64.StdEncoding.EncodeToString(b), b, n)
		}
	}
}

// playerPictures are the names of the pictures that the controls in tree show.
func playerPictures(tree []*dom.Node, video, source bool) (l []string) {
	if video && source { // it always begins with loading
		l = append(l, "loading_mask_1", "loading_mask_2")
	}
	found := map[string]*dom.Node{}
	var walk func(n *dom.Node)
	walk = func(n *dom.Node) {
		if n.Get("style") == goneStyle {
			return
		}
		if n.Tag == "input" && found[n.Get("pseudo")] == nil {
			found[n.Get("pseudo")] = n
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	for _, n := range tree {
		walk(n)
	}
	if found["-internal-media-controls-overflow-button"] != nil {
		l = append(l, "ic_menu")
	}
	if n := found["-webkit-media-controls-play-button"]; n != nil {
		l = append(l, either(n.Get("class") == "pause", "ic_play_arrow", "ic_pause"))
	}
	if n := found["-webkit-media-controls-mute-button"]; n != nil {
		l = append(l, either(n.Get("class") == "muted", "ic_volume_off", "ic_volume_up"))
	}
	if found["-webkit-media-controls-fullscreen-button"] != nil {
		l = append(l, "ic_fullscreen")
	}
	return l
}
