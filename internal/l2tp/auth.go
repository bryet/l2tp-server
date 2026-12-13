package l2tp

import (
	"container/list"
	"sync"
	"time"
)

const (
	maxAuthFailures      = 4096
	authFailureThreshold = 5
	authFailureWindow    = time.Minute
)

type authKey struct {
	peer peerIdentity
	user string
}
type authFailure struct {
	key   authKey
	count int
	until time.Time
}
type authLimiter struct {
	mu      sync.Mutex
	entries map[authKey]*list.Element
	lru     list.List
}

func (l *authLimiter) allowed(key authKey, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	e := l.entries[key]
	if e == nil {
		return true
	}
	f := e.Value.(*authFailure)
	if !now.Before(f.until) {
		delete(l.entries, key)
		l.lru.Remove(e)
		return true
	}
	l.lru.MoveToFront(e)
	return f.count < authFailureThreshold
}
func (l *authLimiter) result(key authKey, success bool, now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	e := l.entries[key]
	if success {
		if e != nil {
			delete(l.entries, key)
			l.lru.Remove(e)
		}
		return
	}
	if l.entries == nil {
		l.entries = make(map[authKey]*list.Element)
	}
	if e == nil {
		if len(l.entries) >= maxAuthFailures {
			old := l.lru.Back()
			delete(l.entries, old.Value.(*authFailure).key)
			l.lru.Remove(old)
		}
		e = l.lru.PushFront(&authFailure{key: key, until: now.Add(authFailureWindow)})
		l.entries[key] = e
	}
	f := e.Value.(*authFailure)
	if !now.Before(f.until) {
		f.count = 0
		f.until = now.Add(authFailureWindow)
	}
	if f.count < authFailureThreshold {
		f.count++
	}
	l.lru.MoveToFront(e)
}
func (s *Server) authAllowed(peer peerIdentity, user string) bool {
	return s.authFailures.allowed(authKey{peer, user}, time.Now())
}
func (s *Server) authResult(peer peerIdentity, user string, success bool) {
	s.authFailures.result(authKey{peer, user}, success, time.Now())
}
