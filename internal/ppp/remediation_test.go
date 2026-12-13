package ppp

import (
	"errors"
	"net"
	"testing"

	"example.com/l2tp-server/internal/mschap"
)

func TestAssignIPOnlyAfterSuccessfulAuthentication(t *testing.T) {
	for _, tc := range []struct {
		name, user, password        string
		known, allowed, assignFails bool
		wantAssign                  int
		wantUp                      bool
	}{
		{"success", "alice", "secret", true, true, false, 1, true},
		{"wrong", "alice", "wrong", true, true, false, 0, false},
		{"unknown-dummy-match", "unknown", "l2tp-dummy-authentication-password", false, true, false, 0, false},
		{"rate-limited", "alice", "secret", true, false, false, 0, false},
		{"pool-exhausted", "alice", "secret", true, true, true, 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := &wire{}
			ch, sh := &recordHandler{}, &serverRecordHandler{}
			client := New(tc.user, tc.password, w.clientTransport(), ch)
			assigned, results := 0, 0
			server := NewServer(ServerConfig{ServerIP: net.IPv4(10, 0, 0, 1), Auth: func(string) (string, bool) { return "secret", tc.known },
				AuthAllowed: func(string) bool { return tc.allowed }, AuthResult: func(string, bool) { results++ },
				AssignIP: func(string) (net.IP, error) {
					assigned++
					if tc.assignFails {
						return nil, errors.New("pool exhausted")
					}
					return net.IPv4(10, 0, 0, 5), nil
				},
			}, w.serverTransport(), sh)
			defer server.Close()
			client.Start()
			server.Start()
			w.drive(client, server)
			if assigned != tc.wantAssign || sh.up != tc.wantUp || ch.up != tc.wantUp || results != 1 {
				t.Fatalf("assignment=%d up=%v/%v results=%d", assigned, sh.up, ch.up, results)
			}
			if tc.wantUp && !ch.cfg.LocalIP.Equal(net.IPv4(10, 0, 0, 5)) {
				t.Fatal("wrong IPCP assignment")
			}
		})
	}
}

type reentrantServerHandler struct {
	s      *ServerSession
	events []string
}

func (h *reentrantServerHandler) Authenticated(string, string, [mschap.NTResponseLen]byte) {
	h.s.mu.Lock()
	h.s.mu.Unlock()
	h.events = append(h.events, "auth")
}
func (h *reentrantServerHandler) NetworkUp(uint16) {
	h.s.mu.Lock()
	h.s.mu.Unlock()
	h.events = append(h.events, "up")
}
func (h *reentrantServerHandler) NetworkDown() { h.s.Close(); h.events = append(h.events, "down") }
func (h *reentrantServerHandler) Closed(error) { h.s.Close(); h.events = append(h.events, "closed") }
func TestServerCallbacksRunOutsideSessionLock(t *testing.T) {
	w := &wire{}
	h := &reentrantServerHandler{}
	s := NewServer(ServerConfig{ClientIP: net.IPv4(10, 0, 0, 5), ServerIP: net.IPv4(10, 0, 0, 1), Auth: func(string) (string, bool) { return "secret", true }}, w.serverTransport(), h)
	h.s = s
	defer s.Close()
	c := New("alice", "secret", w.clientTransport(), &recordHandler{})
	c.Start()
	s.Start()
	w.drive(c, s)
	if len(h.events) != 2 || h.events[0] != "auth" || h.events[1] != "up" {
		t.Fatal(h.events)
	}
	s.withLock(func() { s.failLocked(errors.New("test")) })
	if h.events[2] != "closed" {
		t.Fatal(h.events)
	}
}
