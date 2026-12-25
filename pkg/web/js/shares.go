package js

import (
	"sync"

	"godeep/pkg/web/v8"
)

// Shares is the shared memory on its way between the scripts of an agent cluster:
// the pages of one origin in an isolated tab, and their workers. A message says
// its number, which means nothing to others.
type Shares struct {
	mu   sync.Mutex
	last int
	on   map[int]*v8.Shared
	kept []int // those that any number may take
}

// maxKept is how many of those there are at a time.
const maxKept = 64

func (s *Shares) put(x *v8.Shared, keep bool) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.on == nil {
		s.on = map[int]*v8.Shared{}
	}
	s.last++
	s.on[s.last] = x
	if keep {
		if s.kept = append(s.kept, s.last); len(s.kept) > maxKept {
			delete(s.on, s.kept[0])
			s.kept = s.kept[1:]
		}
	}
	return s.last
}

func (s *Shares) take(id int) *v8.Shared {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	x := s.on[id]
	for _, k := range s.kept {
		if k == id {
			return x
		}
	}
	delete(s.on, id)
	return x
}
