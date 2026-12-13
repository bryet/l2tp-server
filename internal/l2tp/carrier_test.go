package l2tp

import (
	"bytes"
	"encoding/binary"
	"io"
	"net"
	"testing"
	"time"

	"example.com/l2tp-server/internal/esp"
	"example.com/l2tp-server/internal/mschap"
	"example.com/l2tp-server/internal/ppp"
)

type carrierTestTransport func([]byte) error

func (f carrierTestTransport) SendPPP(b []byte) error { return f(b) }

// Authenticate real PPP state machines; carrier tests then compute real
// MS-CHAPv2 responses to each newly generated challenge.
func authenticateCarrierCall(t *testing.T, c *serverCall, user, password string) *ppp.Session {
	t.Helper()
	toServer, toClient := make(chan []byte, 128), make(chan []byte, 128)
	c.ppp.Close()
	handler := &sharedPPPHandler{}
	client := ppp.New(user, password, carrierTestTransport(func(b []byte) error { toServer <- bytes.Clone(b); return nil }), handler)
	server := ppp.NewServer(ppp.ServerConfig{ServerIP: c.control.srv.gateway, AssignIP: c.assignIP,
		Auth: func(u string) (string, bool) { return password, u == user }},
		carrierTestTransport(func(b []byte) error { toClient <- bytes.Clone(b); return nil }), serverCallPPP{c})
	c.ppp = server
	c.control.srv.cfg.PacketDeviceFactory = func(string, net.IP, uint16) (io.ReadWriteCloser, error) { return newConcurrentDevice(), nil }
	t.Cleanup(server.Close)
	client.Start()
	server.Start()
	deadline := time.NewTimer(3 * time.Second)
	defer deadline.Stop()
	for {
		c.mu.Lock()
		ready := c.ready
		c.mu.Unlock()
		if handler.up && ready {
			break
		}
		select {
		case b := <-toServer:
			server.Receive(b)
		case b := <-toClient:
			client.Receive(b)
		case <-time.After(time.Millisecond):
		case <-deadline.C:
			t.Fatal("PPP authentication stalled")
		}
	}
	return client
}

func replacementFixture(t *testing.T, s *Server, p *serverPeer, spi uint32) *serverPeer {
	t.Helper()
	tr := esp.Transform{EncrID: 12, EncrKeyLn: 128, IntegID: 2,
		EncKey: bytes.Repeat([]byte{1}, 16), IntegKey: bytes.Repeat([]byte{2}, 20)}
	q := &serverPeer{srv: s, cookie: [8]byte{byte(spi)}, identity: p.identity,
		addr: cloneUDPAddr(p.addr), nattAddr: cloneUDPAddr(p.nattAddr),
		controls: map[*serverControl]bool{}, done: make(chan struct{}), inSPI: spi}
	q.sa = &esp.SA{SPIIn: spi, SPIOut: spi + 1, Out: tr, In: tr}
	q.sas = map[uint32]timedSA{spi: {sa: q.sa, expires: time.Now().Add(time.Hour), transport: p.sas[p.inSPI].transport}}
	s.byCookie[q.cookie], s.bySPI[spi] = q, q
	return q
}

func pppCarrierResponse(t *testing.T, challenge []byte, user, password string) []byte {
	t.Helper()
	// PPP header (4), CP header (4), Value-Size (1), challenge (16).
	if len(challenge) < 25 || challenge[8] != 16 {
		t.Fatal("invalid challenge")
	}
	var auth, peer [mschap.ChallengeLen]byte
	copy(auth[:], challenge[9:25])
	copy(peer[:], []byte("fresh-peer-proof"))
	nt := mschap.GenerateNTResponse(auth, peer, user, password)
	frame := make([]byte, 4+4+50+len(user))
	copy(frame, []byte{0xff, 3, 0xc2, 0x23, 2, challenge[5]})
	binary.BigEndian.PutUint16(frame[6:8], uint16(len(frame)-4))
	frame[8] = 49
	copy(frame[9:25], peer[:])
	copy(frame[33:57], nt[:])
	copy(frame[58:], user)
	return frame
}

func proveCandidate(t *testing.T, c *serverCall, pending *carrierTransition) {
	t.Helper()
	proof := pending.proofs[c.id]
	if proof == nil {
		t.Fatal("missing account proof")
	}
	response := pppCarrierResponse(t, proof.Challenge(), c.username, c.control.srv.cfg.Users[c.username])
	c.control.receiveCandidate(pending.key.peer, pending.key.spi, pending.policy,
		header{tunnelID: c.control.tunnel.localTunnelID, sessionID: c.id, payload: response})
}

func TestIKuaiTwoLinesProveReplacementBeforeOldSADelete(t *testing.T) {
	s, p, policy := concurrentServerFixture(t)
	s.cfg.Users = map[string]string{"alice": "alice-pass", "bob": "bob-pass"}
	a := newConcurrentControl(t, s, p, policy, 11452, 10)
	b := newConcurrentControl(t, s, p, policy, 56206, 11)
	startConcurrentCall(a, 1)
	startConcurrentCall(b, 2)
	ac, bc := a.calls[1], b.calls[2]
	authenticateCarrierCall(t, ac, "alice", "alice-pass")
	authenticateCarrierCall(t, bc, "bob", "bob-pass")
	q := replacementFixture(t, s, p, 3)
	pa, pb := a.startCandidate(q, 3, policy, true), b.startCandidate(q, 3, policy, true)
	if pa == nil || pb == nil || a.current.peer != p || b.current.peer != p {
		t.Fatal("unproved peer acquired data")
	}
	proveCandidate(t, ac, pa)
	proveCandidate(t, bc, pb)
	if a.current.peer != q || b.current.peer != q {
		t.Fatal("verified replacement not selected")
	}
	p.DeleteESP(2)
	if a.closed || b.closed || !ac.ready || !bc.ready || ac.username != "alice" || bc.username != "bob" {
		t.Fatal("old SA delete damaged authenticated sibling lines")
	}
	if ac.address == bc.address {
		t.Fatal("lines share address")
	}
}

func TestIKuaiReplacementRejectsWrongAccountAndSurvivesEarlyDelete(t *testing.T) {
	s, p, policy := concurrentServerFixture(t)
	s.cfg.Users = map[string]string{"alice": "alice-pass"}
	control := newConcurrentControl(t, s, p, policy, 11452, 10)
	startConcurrentCall(control, 1)
	call := control.calls[1]
	authenticateCarrierCall(t, call, "alice", "alice-pass")
	q := replacementFixture(t, s, p, 3)
	pending := control.startCandidate(q, 3, policy, true)
	if pending == nil {
		t.Fatal("missing candidate")
	}
	wrong := pppCarrierResponse(t, pending.proofs[1].Challenge(), "alice", "wrong-password")
	control.receiveCandidate(q, 3, policy, header{tunnelID: control.tunnel.localTunnelID, sessionID: 1, payload: wrong})
	if control.current.peer != p || control.provedPeers[q] != nil {
		t.Fatal("wrong credential moved carrier")
	}
	p.DeleteESP(2)
	if control.closed || !call.ready || control.carrierLostAt.IsZero() {
		t.Fatal("Delete cascaded to live PPP before handover")
	}
	proveCandidate(t, call, pending)
	if control.current.peer != q || control.closed || !call.ready {
		t.Fatal("valid replacement could not recover after Delete")
	}
}

func TestIKuaiUnauthenticatedHandoverRestartsPPP(t *testing.T) {
	s, p, policy := concurrentServerFixture(t)
	control := newConcurrentControl(t, s, p, policy, 56206, 10)
	startConcurrentCall(control, 1)
	q := replacementFixture(t, s, p, 3)
	// Do not steal an independent dialing session just because identities match.
	if control.startCandidate(q, 3, policy, false) != nil || control.current.peer != p {
		t.Fatal("speculative peer moved unauthenticated PPP")
	}
	control.carrierWarnAt = time.Time{}
	pending := control.startCandidate(q, 3, policy, true)
	if pending == nil || control.current.peer != q {
		t.Fatal("observed unauthed handover failed")
	}
	call := control.calls[1]
	if call.username != "" || call.ready {
		t.Fatal("handover skipped PPP authentication")
	}
}
