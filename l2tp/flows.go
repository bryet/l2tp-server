//go:build linux && with_gvisor

package l2tp

import (
	"fmt"
	"net"
	"sync"

	N "github.com/sagernet/sing/common/network"
)

func (i *Inbound) resourceBudget() *resourceBudget {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.budget == nil {
		i.budget = newResourceBudget(i.options.Limits)
	}
	return i.budget
}

type flowLease struct {
	once   sync.Once
	finish func(error)
	abort  func()
}

func (l *flowLease) close(err error) {
	first := false
	l.once.Do(func() { first = true })
	if first {
		l.finish(err)
	}
}

// Both the router callback and the connection's Close release the same lease.
// Session teardown also closes every admitted flow, even if an outbound forgets
// to invoke onClose. No callback is invoked with the handler lock held.
func (h *sessionHandler) reserveFlow(udp bool, closeConn func() error, onClose N.CloseHandlerFunc) (*flowLease, error) {
	b := h.inbound.resourceBudget()
	h.flowMu.Lock()
	defer h.flowMu.Unlock()
	if h.closed || h.ctx != nil && h.ctx.Err() != nil {
		return nil, net.ErrClosed
	}
	if udp && h.udpFlows >= b.limits.UDPNATPerSession {
		return nil, fmt.Errorf("l2tp: UDP NAT session limit exceeded")
	}
	release := b.reserve(h.user, false)
	if release == nil {
		return nil, fmt.Errorf("l2tp: connection resource limit exceeded")
	}
	if h.flows == nil {
		h.flows = make(map[*flowLease]struct{})
	}
	l := &flowLease{}
	l.finish = func(err error) {
		h.flowMu.Lock()
		delete(h.flows, l)
		if udp {
			h.udpFlows--
		}
		h.flowMu.Unlock()
		release()
		if onClose != nil {
			onClose(err)
		}
	}
	l.abort = func() { _ = closeConn(); l.close(net.ErrClosed) }
	h.flows[l] = struct{}{}
	if udp {
		h.udpFlows++
	}
	return l, nil
}

func (h *sessionHandler) close() {
	h.flowMu.Lock()
	h.closed = true
	flows := make([]*flowLease, 0, len(h.flows))
	for l := range h.flows {
		flows = append(flows, l)
	}
	h.flowMu.Unlock()
	for _, l := range flows {
		l.abort()
	}
	h.icmpMu.Lock()
	h.icmpPorts = nil
	h.icmpMu.Unlock()
}

type budgetConn struct {
	net.Conn
	lease *flowLease
}

// Let sing-box find the underlying CloseWrite on download EOF. A half-close
// must keep both the upload and its lease alive.
func (c *budgetConn) Upstream() any           { return c.Conn }
func (c *budgetConn) ReaderReplaceable() bool { return true }
func (c *budgetConn) WriterReplaceable() bool { return true }

func (c *budgetConn) Close() error { err := c.Conn.Close(); c.lease.close(err); return err }

type budgetPacketConn struct {
	N.PacketConn
	lease *flowLease
}

func (c *budgetPacketConn) Close() error { err := c.PacketConn.Close(); c.lease.close(err); return err }
