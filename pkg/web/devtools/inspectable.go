package devtools

import (
	"strings"

	"godeep/pkg/web/content"
)

// What chrome://inspect lists (chrome/browser/devtools/devtools_targets_ui.cc), and the tools
// for a worker that it opens (DevToolsWindow::OpenDevToolsWindow).

// Inspectable is what there is in a profile: the shared workers and service workers, the pages
// with what is Below them, and the tabs that these are in.
func Inspectable(tabs WindowList, bus *content.BroadcastBus) (l []Known) {
	for _, i := range workersOf(bus) {
		l = append(l, below(i))
	}
	var in []Known
	eachTab(tabs, func(i content.TabInfo) {
		m := tabInfo(i, false)
		k := Known{ID: i.ID, Kind: "page", Title: m["title"].(string), URL: m["url"].(string)}
		if strings.HasPrefix(k.URL, "devtools:") { // these are in no tab
			k.Kind = "other"
			l = append(l, k)
			return
		}
		if w := tabs.Tab(i.ID); w != nil {
			for _, t := range w.Below() {
				k.Below = append(k.Below, below(t))
			}
		}
		l = append(l, k)
		in = append(in, Known{ID: "tab-" + k.ID, Kind: "tab", Title: k.Title, URL: k.URL})
	})
	return append(l, in...)
}

func below(i *content.Inspected) Known {
	k := knownWorker(i)
	for _, t := range i.Below() {
		k.Below = append(k.Below, below(t))
	}
	return k
}

func eachTab(tabs WindowList, fn func(content.TabInfo)) {
	var all []content.TabInfo
	tabs.Watch(&content.TabWatcher{Came: func(i content.TabInfo) { all = append(all, i) }, Changed: func(content.TabInfo) {}, Went: func(string) {}})()
	for _, i := range all {
		fn(i)
	}
}

func workersOf(bus *content.BroadcastBus) (l []*content.Inspected) {
	bus.WatchWorkers(&content.Watcher{Came: func(i *content.Inspected, _ bool) bool { l = append(l, i); return false }, Changed: func(*content.Inspected) {}, Went: func(*content.Inspected) {}})()
	return l
}

// FindInspected is the worker or frame with an id among those, or nil.
func FindInspected(tabs WindowList, bus *content.BroadcastBus, id string) (found *content.Inspected) {
	var look func(l []*content.Inspected)
	look = func(l []*content.Inspected) {
		for _, i := range l {
			if i.ID() == id {
				found = i
			}
			look(i.Below())
		}
	}
	look(workersOf(bus))
	eachTab(tabs, func(i content.TabInfo) {
		if w := tabs.Tab(i.ID); w != nil {
			look(w.Below())
		}
	})
	return found
}

// OfWorker is the Target for tools of i alone, for Open.
func OfWorker(i *content.Inspected) Target { return inspected{i} }

func newWorkerSession(i inspected, send func([]byte)) *Session {
	s := &Session{born: turns.Add(1), target: i, send: send, parts: map[string]Part{}}
	s.root = s
	s.endsWith(i.Inspected)
	s.begin()
	s.hearsRun()
	return s
}
