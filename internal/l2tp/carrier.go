package l2tp

import (
	"net"
	"time"

	"example.com/l2tp-server/internal/ikev1"
	"example.com/l2tp-server/internal/ppp"
)

const carrierGrace = 25 * time.Second

type carrierTransition struct {
	key          carrierKey
	policy       ikev1.TransportPolicy
	expires      time.Time
	calls        map[uint16]*serverCall
	proofs       map[uint16]*ppp.CarrierProof
	verified     map[uint16]bool
	firstData    map[uint16][]byte
	initializing bool
}

// Deleting an old SA is not deleting its PPP calls. Give the router a bounded
// interval to prove a replacement, rather than cascading its Delete to users.
func (t *serverControl) carrierMissing(reason error) {
	t.mu.Lock()
	if t.closed || t.draining || !t.carrierLostAt.IsZero() {
		t.mu.Unlock()
		return
	}
	lostAt := time.Now()
	t.carrierLostAt = lostAt
	t.carrierTimer = time.AfterFunc(carrierGrace, func() {
		t.mu.Lock()
		_, _, _, live := t.carrierLocked()
		closed := t.closed || t.carrierLostAt != lostAt
		t.mu.Unlock()
		if !live && !closed {
			t.srv.removeControl(t, reason)
		}
	})
	t.mu.Unlock()
}

// A candidate sees only fresh CHAP challenges, never the existing user data.
// All authenticated calls in a shared control tunnel must prove their account.
func (t *serverControl) startCandidate(p *serverPeer, spi uint32, policy ikev1.TransportPolicy, observed bool) *carrierTransition {
	t.mu.Lock()
	if t.closed || t.draining || !policyMatchesControl(policy, t.key) {
		t.mu.Unlock()
		return nil
	}
	if pending := t.pendingCarrier; pending != nil && time.Now().Before(pending.expires) {
		if pending.key == (carrierKey{p, spi}) {
			t.mu.Unlock()
			return pending
		}
		if !observed {
			t.mu.Unlock()
			return nil
		}
		// A packet naming the tunnel takes precedence over a speculative
		// probe offered to another simultaneous dial-up peer.
		t.pendingCarrier = nil
	}
	if !observed && time.Since(t.carrierWarnAt) < 2*time.Second {
		t.mu.Unlock()
		return nil
	}
	p.mu.Lock()
	entry, exists := p.sas[spi]
	valid := !p.closed && p.identity == t.key.identity && exists && time.Now().Before(entry.expires)
	p.mu.Unlock()
	if !valid {
		t.mu.Unlock()
		return nil
	}
	pending := &carrierTransition{key: carrierKey{p, spi}, policy: policy,
		expires: time.Now().Add(20 * time.Second), proofs: make(map[uint16]*ppp.CarrierProof),
		verified: make(map[uint16]bool), firstData: make(map[uint16][]byte), initializing: true}
	t.pendingCarrier, t.carrierWarnAt = pending, time.Now()
	calls := make([]*serverCall, 0, len(t.calls))
	for _, c := range t.calls {
		calls = append(calls, c)
	}
	t.mu.Unlock()
	proofs := make(map[uint16]*ppp.CarrierProof)
	proofCalls := make(map[uint16]*serverCall)
	for _, c := range calls {
		c.mu.Lock()
		ps, authenticated, closed := c.ppp, c.username != "", c.closed || c.draining
		c.mu.Unlock()
		if closed || !authenticated {
			continue
		}
		if ps == nil {
			t.cancelCandidate(pending)
			return nil
		}
		proof, err := ps.NewCarrierProof()
		if err != nil {
			t.cancelCandidate(pending)
			return nil
		}
		proofs[c.id] = proof
		proofCalls[c.id] = c
	}
	t.mu.Lock()
	if t.pendingCarrier != pending || t.closed {
		t.mu.Unlock()
		return nil
	}
	pending.proofs, pending.calls = proofs, proofCalls
	pending.initializing = false
	t.mu.Unlock()
	t.srv.logger.Printf("l2tp: validating replacement carrier tunnel=%d cookie=%x SPI=%#x accounts=%d", t.tunnel.LocalTunnelID(), p.cookie, spi, len(pending.proofs))
	if len(pending.proofs) == 0 {
		// No account can be inherited. Reset every unauthenticated negotiation
		// after switching, forcing fresh LCP/CHAP on the replacement SA.
		if !observed {
			// A sibling login may have the same identity. Do not move even an
			// unauthenticated call until a packet addresses this tunnel.
			t.cancelCandidate(pending)
			return nil
		}
		t.commitCandidate(pending)
	} else {
		go t.probeCandidate(pending)
	}
	return pending
}

func (t *serverControl) cancelCandidate(pending *carrierTransition) {
	t.mu.Lock()
	if t.pendingCarrier == pending {
		t.pendingCarrier = nil
	}
	t.mu.Unlock()
}

func (t *serverControl) probeCandidate(pending *carrierTransition) {
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	for {
		t.mu.Lock()
		active := t.pendingCarrier == pending && !t.closed && time.Now().Before(pending.expires)
		var ids []uint16
		if active {
			for id := range pending.proofs {
				if !pending.verified[id] {
					ids = append(ids, id)
				}
			}
		}
		t.mu.Unlock()
		if !active {
			t.cancelCandidate(pending)
			return
		}
		for _, id := range ids {
			_ = t.sendCandidatePPP(pending, id, pending.proofs[id].Challenge())
		}
		select {
		case <-tick.C:
		case <-t.done:
			return
		}
	}
}

func (t *serverControl) sendCandidatePPP(pending *carrierTransition, id uint16, frame []byte) error {
	t.tunnel.mu.Lock()
	call := t.tunnel.calls[id]
	if call == nil || call.closed {
		t.tunnel.mu.Unlock()
		return net.ErrClosed
	}
	peerID := call.peerID
	t.tunnel.mu.Unlock()
	p := pending.key.peer
	p.mu.Lock()
	entry, ok := p.sas[pending.key.spi]
	to, closed := cloneUDPAddr(p.nattAddr), p.closed
	p.mu.Unlock()
	if closed || !ok || !time.Now().Before(entry.expires) {
		return net.ErrClosed
	}
	packet := marshalData(uint16(t.tunnel.peerTunnelID.Load()), peerID, frame)
	out, err := encapsulateL2TP(entry.sa, packet, t.key.destination, t.key.source)
	if err != nil {
		return err
	}
	_, err = t.srv.nattConn.WriteToUDP(out, to)
	return err
}

func (t *serverControl) receiveCandidate(p *serverPeer, spi uint32, policy ikev1.TransportPolicy, h header) {
	pending := t.startCandidate(p, spi, policy, true)
	if pending == nil || h.isControl {
		return
	}
	t.mu.Lock()
	if pending.initializing {
		t.mu.Unlock()
		return
	}
	noAccount := len(pending.proofs) == 0
	if noAccount {
		t.mu.Unlock()
		// A no-account transition commits immediately, then uses fresh PPP.
		if t.addCarrier(p, spi, policy, true) {
			t.tunnel.acceptCallData(h)
		}
		return
	}
	if t.pendingCarrier != pending {
		t.mu.Unlock()
		return
	}
	proof := pending.proofs[h.sessionID]
	if proof == nil || t.calls[h.sessionID] != pending.calls[h.sessionID] {
		t.mu.Unlock()
		return
	}
	// Retain at most one IP packet per call while the fresh proof is in flight.
	// It is not delivered until all accounts prove ownership on this carrier.
	if _, ip := ppp.IsIP(h.payload); ip && pending.firstData[h.sessionID] == nil && len(h.payload) <= 65535 {
		pending.firstData[h.sessionID] = append([]byte(nil), h.payload...)
	}
	success, valid := proof.Verify(h.payload)
	if valid {
		pending.verified[h.sessionID] = true
	}
	complete := valid && len(pending.verified) == len(pending.proofs)
	t.mu.Unlock()
	if valid {
		_ = t.sendCandidatePPP(pending, h.sessionID, success)
	}
	if complete {
		t.commitCandidate(pending)
	}
}

func (t *serverControl) commitCandidate(pending *carrierTransition) {
	t.mu.Lock()
	if t.pendingCarrier != pending || t.closed || pending.initializing || !time.Now().Before(pending.expires) || len(pending.verified) != len(pending.proofs) {
		t.mu.Unlock()
		return
	}
	// Do not inherit a newly authenticated call that was not in the snapshot.
	var restart []*ppp.ServerSession
	for id, c := range t.calls {
		c.mu.Lock()
		user, ps, closed := c.username, c.ppp, c.closed || c.draining
		c.mu.Unlock()
		if closed {
			continue
		}
		if user != "" && (!pending.verified[id] || pending.calls[id] != c) {
			t.mu.Unlock()
			return
		}
		if user == "" && ps != nil {
			restart = append(restart, ps)
		}
	}
	if t.provedPeers == nil {
		t.provedPeers = make(map[*serverPeer]map[*serverCall]string)
	}
	if len(t.provedPeers) >= 512 && t.provedPeers[pending.key.peer] == nil {
		t.mu.Unlock()
		return
	}
	if len(t.peerHistory) >= 512 && !t.peerHistory[pending.key.peer] {
		t.mu.Unlock()
		return
	}
	proved := make(map[*serverCall]string)
	for id, c := range pending.calls {
		if t.calls[id] == c && pending.verified[id] {
			c.mu.Lock()
			proved[c] = c.username
			c.mu.Unlock()
		}
	}
	t.provedPeers[pending.key.peer] = proved
	t.authRevision++
	if !t.addCarrierLocked(pending.key.peer, pending.key.spi, pending.policy, true) {
		delete(t.provedPeers, pending.key.peer)
		delete(t.authorizedPeers, pending.key.peer)
		t.pendingCarrier = nil
		t.mu.Unlock()
		return
	}
	t.current = pending.key
	t.pendingCarrier = nil
	t.carrierLostAt = time.Time{}
	if t.carrierTimer != nil {
		t.carrierTimer.Stop()
		t.carrierTimer = nil
	}
	t.mu.Unlock()
	t.srv.logger.Printf("l2tp: replacement carrier verified tunnel=%d cookie=%x SPI=%#x", t.tunnel.LocalTunnelID(), pending.key.peer.cookie, pending.key.spi)
	for _, ps := range restart {
		ps.RestartUnauthenticated()
	}
	for id, frame := range pending.firstData {
		t.tunnel.acceptCallData(header{tunnelID: t.tunnel.localTunnelID, sessionID: id, payload: frame})
	}
}

// iKuai can create the L2TP tunnel on an old SA before its new Main Mode
// finishes. Prompt a proof on that new SA without ever sharing existing data.
func (s *Server) offerReplacement(p *serverPeer, spi uint32, policy ikev1.TransportPolicy) {
	p.mu.Lock()
	identity := p.identity
	p.mu.Unlock()
	s.mu.Lock()
	var controls []*serverControl
	for _, t := range s.byTunnel {
		t.mu.Lock()
		known := t.peerHistory[p]
		t.mu.Unlock()
		if !known && t.key.identity == identity && policyMatchesControl(policy, t.key) {
			controls = append(controls, t)
		}
	}
	s.mu.Unlock()
	for _, t := range controls {
		t.startCandidate(p, spi, policy, false)
	}
}
