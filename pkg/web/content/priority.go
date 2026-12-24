package content

import (
	"strconv"
	"strings"

	"godeep/pkg/web/dom"
)

// scanned is what Chromium's look ahead at the document says of how much its
// parts matter (HTMLPreloadScanner, and ComputeLoadPriority and
// AdjustImagePriority of ResourceFetcher). Only the page's goroutine uses it.
type scanned struct {
	late     map[*dom.Node]bool // scripts and sheets after a picture
	early    map[*dom.Node]bool // pictures that count as important
	pictures bool
	boosted  int
}

// scan is called for each element of the document as it was sent, in order.
func (s *scanned) scan(n *dom.Node, picture bool) {
	switch n.Tag {
	case "script", "link":
		if s.pictures && !s.late[n] {
			if s.late == nil {
				s.late = map[*dom.Node]bool{}
			}
			s.late[n] = true
		}
	case "img", "video":
		if !picture || strings.EqualFold(strings.TrimSpace(n.Get("loading")), "lazy") {
			return
		}
		s.pictures = true
		if s.boosted < 5 && !s.early[n] && !smallPicture(n) {
			if s.early == nil {
				s.early = map[*dom.Node]bool{}
			}
			s.early[n] = true
			s.boosted++
		}
	}
}

// smallPicture: its attributes say that it has 10000 pixels at most.
func smallPicture(n *dom.Node) bool {
	if n.Tag != "img" {
		return false
	}
	w, werr := strconv.Atoi(strings.TrimSpace(n.Get("width")))
	h, herr := strconv.Atoi(strings.TrimSpace(n.Get("height")))
	return werr == nil && w == 0 || herr == nil && h == 0 || werr == nil && herr == nil && w*h <= 10000
}

// priorityOf is the fetch.Request.Priority of what el loads, "" if Dest says
// enough.
func (p *Page) priorityOf(el *dom.Node) string {
	hint := strings.ToLower(strings.TrimSpace(el.Get("fetchpriority")))
	what := strings.ToLower(strings.TrimSpace(el.Get("as")))
	rel := el.Get("rel")
	switch {
	case el.Tag == "script":
		what = "script"
	case el.Tag == "img":
		what = "image"
	case el.Tag == "video":
		return p.pictureOf(el)
	case el.Tag != "link":
		return ""
	case hasWord(rel, "stylesheet"):
		what = "style"
	}
	switch what {
	case "script":
		classic := el.Tag == "script" && !isModule(el)
		switch {
		case hint == "high":
			return ""
		case hint == "low", classic && (el.HasAttr("async") || el.HasAttr("defer")):
			return "script_deferred"
		case classic && p.scanned.late[el]:
			return "script_late"
		}
	case "style":
		media := strings.TrimSpace(el.Get("media"))
		unused := media != "" && (isNonScreenMedia(media) || !p.screen().Matches(media))
		switch {
		case unused && hint == "high":
			return "style_low"
		case unused:
			return "style_unused"
		case p.scanned.late[el] && hint == "high":
			return "style_low"
		case p.scanned.late[el] && hint == "low":
			return "script_deferred" // none: the same as what goes without saying
		case p.scanned.late[el]:
			return "style_late"
		case hint == "low":
			return "style_low"
		}
	case "font":
		if hint == "low" {
			return "script_deferred"
		}
		return "font_preload"
	case "image":
		switch hint {
		case "high":
			return "image_seen"
		case "low":
			return ""
		}
		return p.pictureOf(el)
	}
	return ""
}

func (p *Page) pictureOf(el *dom.Node) string {
	if p.scanned.early[el] {
		return "image_early"
	}
	return ""
}
