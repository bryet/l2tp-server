package l2tp

import (
	"errors"
	"fmt"
	"io"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"example.com/l2tp-server/internal/esp"
	"example.com/l2tp-server/internal/ikev1"
	"example.com/l2tp-server/internal/ppp"
)

func TestUnauthenticatedCallsDoNotAllocatePoolAndDrainImmediately(t *testing.T) {
	s, p, policy := concurrentServerFixture(t)
	control := newConcurrentControl(t, s, p, policy, 1701, 10)
	for id := uint16(1); id <= 300; id++ {
		startConcurrentCall(control, id)
	}
	if len(s.byIP) != 0 || s.callCount != 300 {
		t.Fatal("unauthenticated calls allocated IPs")
	}
	for _, c := range control.calls {
		c.drain(errors.New("authentication failed"))
		if !c.closed || c.drainTimer != nil {
			t.Fatal("unauthenticated drain retained resources")
		}
	}
	if len(control.calls) != 0 || s.callCount != 0 {
		t.Fatal("pending calls leaked")
	}
	startConcurrentCall(control, 400)
	c := control.calls[400]
	address, err := c.assignIP("alice")
	if err != nil {
		t.Fatal(err)
	}
	if len(s.byIP) != 1 || !c.address.IsValid() {
		t.Fatal("authenticated address not indexed")
	}
	c.beginDrain(io.EOF)
	if c.closed || c.drainTimer == nil {
		t.Fatal("assigned address lost drain quarantine")
	}
	s.removeCall(c, io.EOF)
	if len(s.byIP) != 0 || s.callCount != 0 {
		t.Fatal("assigned address not released")
	}
	// Fill the pool to prove every address remains available after pending calls.
	var allocated []net.IP
	for {
		ip, err := s.pool.Allocate()
		if err != nil {
			break
		}
		allocated = append(allocated, ip)
	}
	found := false
	for _, ip := range allocated {
		if ip.Equal(address) {
			found = true
		}
		s.pool.Release(ip)
	}
	if !found || len(allocated) < 300 {
		t.Fatal("pool leaked")
	}
}

func TestDeviceCreationAndCloseDoNotBlockReceive(t *testing.T) {
	for _, action := range []string{"down", "drain", "remove"} {
		t.Run(action, func(t *testing.T) {
			s, p, policy := concurrentServerFixture(t)
			control := newConcurrentControl(t, s, p, policy, 1701, 10)
			startConcurrentCall(control, 1)
			c := control.calls[1]
			if _, err := c.assignIP("alice"); err != nil {
				t.Fatal(err)
			}
			entered, release := make(chan struct{}), make(chan struct{})
			d := newConcurrentDevice()
			s.cfg.PacketDeviceFactory = func(string, net.IP, uint16) (io.ReadWriteCloser, error) { close(entered); <-release; return d, nil }
			returned := make(chan struct{})
			go func() { serverCallPPP{c}.NetworkUp(1400); close(returned) }()
			select {
			case <-returned:
			case <-time.After(100 * time.Millisecond):
				t.Fatal("NetworkUp blocked receive")
			}
			<-entered
			switch action {
			case "down":
				serverCallPPP{c}.NetworkDown()
			case "drain":
				c.beginDrain(io.EOF)
			case "remove":
				s.removeCall(c, io.EOF)
			}
			close(release)
			select {
			case <-d.done:
			case <-time.After(time.Second):
				t.Fatal("stale factory result leaked")
			}
			c.mu.Lock()
			ready, device := c.ready, c.device
			c.mu.Unlock()
			if ready || device != nil {
				t.Fatal("stale device resurrected call")
			}
		})
	}
}

func TestSlowFactoryDoesNotDelayOtherESPCalls(t *testing.T) {
	s, p, policy := concurrentServerFixture(t)
	control := newConcurrentControl(t, s, p, policy, 1701, 10)
	startConcurrentCall(control, 1)
	startConcurrentCall(control, 2)
	a, b := control.calls[1], control.calls[2]
	if _, err := a.assignIP("alice"); err != nil {
		t.Fatal(err)
	}
	if _, err := b.assignIP("bob"); err != nil {
		t.Fatal(err)
	}
	device := newConcurrentDevice()
	b.mu.Lock()
	b.ready, b.device = true, device
	b.mu.Unlock()
	entered := make(chan struct{})
	created := newConcurrentDevice()
	s.cfg.PacketDeviceFactory = func(string, net.IP, uint16) (io.ReadWriteCloser, error) {
		close(entered)
		time.Sleep(200 * time.Millisecond)
		return created, nil
	}
	tr := esp.Transform{EncrID: 20, EncrKeyLn: 128, EncKey: make([]byte, 20)}
	p.sa.In, p.sa.Out = tr, tr
	sender := &esp.SA{SPIOut: 1, SPIIn: 2, Out: tr, In: tr}
	serverCallPPP{a}.NetworkUp(1400)
	<-entered
	ip := makeIPv4(b.address.AsSlice(), s.gateway)
	packet, err := sender.Encapsulate(wrapUDP(marshalData(control.tunnel.localTunnelID, b.id, ppp.EncapsulateIP(ip)), 1701, 1701), ipProtoUDP)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	p.handleESP(packet, p.nattAddr)
	if time.Since(start) > 100*time.Millisecond {
		t.Fatal("other ESP call delayed by stack factory")
	}
	assertPacket(t, "other ESP call", device.out, ip)
	serverCallPPP{a}.NetworkDown()
	select {
	case <-created.done:
	case <-time.After(time.Second):
		t.Fatal("stale slow device leaked")
	}
}

func TestCallSendReleasesTunnelLock(t *testing.T) {
	a := &multiCallAudit{}
	entered, release := make(chan struct{}), make(chan struct{})
	tunnel := NewServerTunnel(func([]byte) error { close(entered); <-release; return nil }, a)
	defer tunnel.Abort()
	tunnel.state = stateEstablished
	tunnel.peerTunnelID.Store(7)
	tunnel.calls[1] = &tunnelCall{localID: 1, peerID: 2, up: true, sequenceData: true}
	done := make(chan error, 1)
	go func() { done <- tunnel.SendCallPPP(1, []byte{1}) }()
	<-entered
	locked := make(chan struct{})
	go func() { tunnel.mu.Lock(); tunnel.mu.Unlock(); close(locked) }()
	select {
	case <-locked:
	case <-time.After(time.Second):
		t.Fatal("send held tunnel lock")
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestAuthFailureLimiterIsBoundedAndScoped(t *testing.T) {
	var l authLimiter
	now := time.Now()
	key := authKey{peer: peerIdentity{id: "router"}, user: "alice"}
	for range authFailureThreshold {
		if !l.allowed(key, now) {
			t.Fatal("early limit")
		}
		l.result(key, false, now)
	}
	if l.allowed(key, now) {
		t.Fatal("repeated failures admitted")
	}
	if !l.allowed(authKey{peer: key.peer, user: "bob"}, now) || !l.allowed(authKey{peer: peerIdentity{id: "other"}, user: "alice"}, now) {
		t.Fatal("limit crossed account/peer")
	}
	if !l.allowed(key, now.Add(authFailureWindow)) {
		t.Fatal("limit did not expire")
	}
	for n := range 10000 {
		l.result(authKey{user: fmt.Sprint(n)}, false, now)
	}
	if len(l.entries) != maxAuthFailures || l.lru.Len() != maxAuthFailures {
		t.Fatal("failure cache unbounded")
	}
}

func TestPeerSAsBoundedAndSPIEvictedTogether(t *testing.T) {
	s, p, policy := concurrentServerFixture(t)
	var newest atomic.Uint32
	for n := uint32(2); n < 40; n++ {
		p.Established(ikev1.Result{PeerID: []byte{1, 0, 0, 0, 10, 0, 0, 2}, Transport: policy, InSPI: n, OutSPI: 100 + n, Lifetime: time.Hour})
		newest.Store(n)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.sas) != maxSAsPerPeer || p.inSPI != newest.Load() {
		t.Fatal("SA capacity/current incorrect")
	}
	for spi := range s.bySPI {
		if p.sas[spi].sa == nil {
			t.Fatal("SPI index retained evicted SA")
		}
	}
	if len(s.bySPI) != maxSAsPerPeer {
		t.Fatal("SPI index unbounded")
	}
}

func TestCarrierProofCannotAuthorizeFutureCall(t *testing.T) {
	s, p, policy := concurrentServerFixture(t)
	control := newConcurrentControl(t, s, p, policy, 1701, 10)
	startConcurrentCall(control, 1)
	a := control.calls[1]
	if _, err := a.assignIP("alice"); err != nil {
		t.Fatal(err)
	}
	q := replacementFixture(t, s, p, 3)
	control.provedPeers = map[*serverPeer]map[*serverCall]string{q: {a: "alice"}}
	if !control.addCarrier(q, 3, policy, true) {
		t.Fatal("proved call rejected")
	}
	startConcurrentCall(control, 2)
	b := control.calls[2]
	b.authPeer = p
	if _, err := b.assignIP("bob"); err != nil {
		t.Fatal(err)
	}
	if control.addCarrier(q, 3, policy, true) {
		t.Fatal("historical proof authorized new account")
	}
	control.mu.Lock()
	_, _, _, live := control.carrierLocked()
	current := control.current.peer
	control.mu.Unlock()
	if !live || current != p {
		t.Fatal("unproved carrier could send new user's data")
	}
	s.removeCall(a, io.EOF)
	if len(control.provedPeers[q]) != 0 {
		t.Fatal("call proof retained after removal")
	}
}

func TestSPICollisionPreservesExistingOwner(t *testing.T) {
	s, owner, policy := concurrentServerFixture(t)
	other := replacementFixture(t, s, owner, 3)
	other.Established(ikev1.Result{PeerID: []byte{1, 0, 0, 0, 10, 0, 0, 2}, Transport: policy, InSPI: owner.inSPI, OutSPI: 9, Lifetime: time.Hour})
	select {
	case <-other.done:
	case <-time.After(time.Second):
		t.Fatal("conflicting peer was not closed")
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if len(s.bySPI) != 1 || s.bySPI[owner.inSPI] != owner || s.byCookie[owner.cookie] != owner {
		t.Fatal("collision disturbed the existing SPI mapping")
	}
}
