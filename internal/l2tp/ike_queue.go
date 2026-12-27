package l2tp

import "net"

// A per-peer FIFO preserves CBC/exchange ordering. Reservations bound both
// retained datagrams (256 total, at most 8 per peer) and active handlers (4).
// Neither UDP reader waits for DH or for queue capacity.
type ikeDatagram struct {
	packet  []byte
	address *net.UDPAddr
	natt    bool
}

func (p *serverPeer) queueIKE(d ikeDatagram) {
	p.mu.Lock()
	if p.closed || len(p.ikeQueue) >= 8 {
		p.mu.Unlock()
		<-p.srv.ikeSlots
		return
	}
	p.ikeQueue = append(p.ikeQueue, d)
	if !p.ikeRunning {
		p.ikeRunning = true
		go p.runIKEQueue()
	}
	p.mu.Unlock()
}

func (p *serverPeer) runIKEQueue() {
	for {
		p.mu.Lock()
		if p.closed {
			for range p.ikeQueue {
				<-p.srv.ikeSlots
			}
			p.ikeQueue = nil
		}
		if len(p.ikeQueue) == 0 {
			p.ikeRunning = false
			p.mu.Unlock()
			return
		}
		d := p.ikeQueue[0]
		p.ikeQueue[0] = ikeDatagram{}
		p.ikeQueue = p.ikeQueue[1:]
		p.mu.Unlock()

		select {
		case p.srv.cryptoSlots <- struct{}{}:
			p.mu.Lock()
			ignore := p.closed || p.ikeNATT && !d.natt
			p.mu.Unlock()
			if !ignore {
				p.ike.HandleInboundAuthenticated(d.packet, func() { p.noteIKEAddr(d.address, d.natt) })
			}
			<-p.srv.cryptoSlots
		case <-p.done:
		case <-p.srv.done:
		}
		<-p.srv.ikeSlots
	}
}
