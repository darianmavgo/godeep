package tls

import (
	"container/list"
	"sync"
	"time"
)

// Sessions are what servers gave to go on with at the next connection, kept as
// Chromium keeps them (net/ssl/ssl_client_session_cache.cc): in memory, the two
// last of each server, one of TLS 1.3 for one connection only, so that who
// listens can't tell by it that two connections are the same browser's.
type Sessions struct {
	Now func() time.Time // nil: time.Now

	mu  sync.Mutex
	by  map[string]*list.Element
	use list.List // of *sessionsOf, the last used first
}

type sessionsOf struct {
	key string
	two [2]*ClientSessionState // the newer first
}

const (
	mostSessions    = 1024           // SSLClientSessionCache::Config::max_entries
	sessionLasts    = 2 * time.Hour  // SSL_DEFAULT_SESSION_TIMEOUT
	sessionLastsDHE = 48 * time.Hour // SSL_DEFAULT_SESSION_PSK_DHE_TIMEOUT, of TLS 1.3
)

// For is s for the server key, a name with a port.
func (s *Sessions) For(key string) ClientSessionCache { return sessionsFor{s, key} }

type sessionsFor struct {
	*Sessions
	key string
}

func (s sessionsFor) Get(string) (*ClientSessionState, bool) { return s.get(s.key) }

func (s sessionsFor) Put(_ string, cs *ClientSessionState) { s.put(s.key, cs) }

func (s *Sessions) get(key string) (*ClientSessionState, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.by[key]
	if e == nil {
		return nil, false
	}
	s.use.MoveToFront(e)
	of := e.Value.(*sessionsOf)
	cs := of.two[0]
	if cs == nil {
		return nil, false
	}
	lasts := sessionLasts
	if cs.session.version == VersionTLS13 {
		lasts = sessionLastsDHE
		of.two = [2]*ClientSessionState{of.two[1]}
	}
	now := time.Now()
	if s.Now != nil {
		now = s.Now()
	}
	if age := now.Sub(time.Unix(int64(cs.session.createdAt), 0)); age < 0 || age >= lasts {
		s.drop(e) // the other is older
		return nil, false
	}
	return cs, true
}

// put with nil forgets the server: a session of it didn't work.
func (s *Sessions) put(key string, cs *ClientSessionState) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.by[key]
	switch {
	case cs == nil || cs.session == nil:
		if e != nil {
			s.drop(e)
		}
		return
	case e == nil:
		if s.by == nil {
			s.by = map[string]*list.Element{}
		}
		e = s.use.PushFront(&sessionsOf{key: key})
		s.by[key] = e
		if s.use.Len() > mostSessions {
			s.drop(s.use.Back())
		}
	default:
		s.use.MoveToFront(e)
	}
	of := e.Value.(*sessionsOf)
	of.two = [2]*ClientSessionState{cs, of.two[0]}
}

func (s *Sessions) drop(e *list.Element) {
	delete(s.by, e.Value.(*sessionsOf).key)
	s.use.Remove(e)
}
