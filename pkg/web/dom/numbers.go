package dom

import (
	"maps"
	"sync"
	"weak"
)

// Numbers are what the developer tools call the nodes of a tab for good (backendNodeId): all
// clients and the recordings of Performance have the same ones, as in Chromium. No number
// is given twice. Any goroutine may ask for the nodes of its own pages.
type Numbers struct {
	mu   sync.Mutex
	last int
	of   map[weak.Pointer[Node]]int
	node map[int]weak.Pointer[Node]
	tidy int // how many there may be before those of nodes that are gone are dropped
}

// Of is the number of n, 0 for nil.
func (s *Numbers) Of(n *Node) int {
	if n == nil {
		return 0
	}
	w := weak.Make(n)
	s.mu.Lock()
	defer s.mu.Unlock()
	id := s.of[w]
	if id == 0 {
		if s.of == nil {
			s.of, s.node, s.tidy = map[weak.Pointer[Node]]int{}, map[int]weak.Pointer[Node]{}, 1000
		}
		if len(s.of) >= s.tidy {
			maps.DeleteFunc(s.of, func(w weak.Pointer[Node], id int) bool {
				if w.Value() != nil {
					return false
				}
				delete(s.node, id)
				return true
			})
			s.tidy = max(1000, 2*len(s.of))
		}
		s.last++
		id = s.last
		s.of[w], s.node[id] = id, w
	}
	return id
}

// Node is the one with a number, or nil: it is gone, or there was none.
func (s *Numbers) Node(id int) *Node {
	s.mu.Lock()
	defer s.mu.Unlock()
	if w, ok := s.node[id]; ok {
		return w.Value()
	}
	return nil
}
