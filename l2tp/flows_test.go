//go:build linux && with_gvisor

package l2tp

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"sync/atomic"
	"testing"

	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/log"
	tun "github.com/sagernet/sing-tun"
	M "github.com/sagernet/sing/common/metadata"
	N "github.com/sagernet/sing/common/network"
)

type failingStack struct{ closed bool }

func (*failingStack) Start() error   { return errors.New("start failed") }
func (*failingStack) ResetNetwork()  {}
func (s *failingStack) Close() error { s.closed = true; return nil }

func TestSessionStackFailureReleasesBudget(t *testing.T) {
	for _, failStart := range []bool{false, true} {
		in := &Inbound{logger: log.NewNOPFactory().Logger()}
		stack := &failingStack{}
		_, err := buildSessionDevice(context.Background(), in, "alice", netip.MustParseAddr("10.20.0.2"), netip.MustParsePrefix("10.20.0.1/24"), 1400,
			func(string, tun.StackOptions) (tun.Stack, error) {
				if failStart {
					return stack, nil
				}
				return nil, errors.New("create failed")
			})
		if err == nil || in.budget.sessions != 0 || in.budget.memory != 0 || failStart && !stack.closed {
			t.Fatal("failed stack retained quota/device")
		}
	}
}

func TestSessionBudgetUDPAndTeardown(t *testing.T) {
	in := &Inbound{logger: log.NewNOPFactory().Logger(), options: Options{Limits: ResourceLimits{Sessions: 1, Connections: 8, ConnectionsPerUser: 8, UDPNATPerSession: 1}}}
	ctx := context.Background()
	address, gateway := netip.MustParseAddr("10.20.0.2"), netip.MustParsePrefix("10.20.0.1/24")
	d, err := newSessionDevice(ctx, in, "alice", address, gateway, 1400)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if _, err := newSessionDevice(ctx, in, "bob", address, gateway, 1400); err == nil {
		t.Fatal("session limit ignored")
	}
	h := d.handler
	var closed, callbacks atomic.Int32
	closeConn := func() error { closed.Add(1); return nil }
	lease, err := h.reserveFlow(true, closeConn, func(error) { callbacks.Add(1) })
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.reserveFlow(true, closeConn, nil); err == nil {
		t.Fatal("UDP NAT limit ignored")
	}
	lease.close(nil)
	lease.close(nil)
	if callbacks.Load() != 1 || h.udpFlows != 0 {
		t.Fatal("flow callback/release not idempotent")
	}
	lease, err = h.reserveFlow(true, closeConn, nil)
	if err != nil {
		t.Fatal(err)
	}
	d.Close()
	d.Close()
	lease.close(net.ErrClosed)
	b := in.resourceBudget()
	if b.sessions != 0 || b.flows != 0 || b.memory != 0 || len(b.users) != 0 || closed.Load() != 1 {
		t.Fatal("teardown retained quota or flow")
	}
	if h.ctx.Err() == nil || h.icmpPorts != nil {
		t.Fatal("session context or cache retained")
	}
	if _, err := h.reserveFlow(false, closeConn, nil); err == nil {
		t.Fatal("closed session admitted flow")
	}
}

type dnsContextRouter struct {
	adapter.Router
	ctx context.Context
}

func (r *dnsContextRouter) HijackDNSPacket(ctx context.Context, _ []byte, _ N.PacketWriter, _ adapter.InboundContext) {
	r.ctx = ctx
}

type admissionRouter struct {
	adapter.Router
	tcp      net.Conn
	udp      N.PacketConn
	callback N.CloseHandlerFunc
	calls    int
}

func (r *admissionRouter) RouteConnectionEx(_ context.Context, c net.Conn, _ adapter.InboundContext, cb N.CloseHandlerFunc) {
	r.calls++
	r.tcp, r.callback = c, cb
}
func (r *admissionRouter) RoutePacketConnectionEx(_ context.Context, c N.PacketConn, _ adapter.InboundContext, cb N.CloseHandlerFunc) {
	r.calls++
	r.udp, r.callback = c, cb
}

type admissionPacketConn struct {
	N.PacketConn
	closed bool
}

func (c *admissionPacketConn) Close() error { c.closed = true; return nil }
func TestFlowEntrypointsRejectBeforeRoutingAndRelease(t *testing.T) {
	r := &admissionRouter{}
	in := &Inbound{router: r, options: Options{Limits: ResourceLimits{Connections: 1, ConnectionsPerUser: 1}}}
	h := &sessionHandler{inbound: in, user: "alice", ctx: context.Background()}
	a, b := net.Pipe()
	defer b.Close()
	h.NewConnectionEx(h.ctx, a, M.Socksaddr{}, M.Socksaddr{}, nil)
	if r.calls != 1 {
		t.Fatal("TCP not routed")
	}
	p := &admissionPacketConn{}
	refused := false
	h.NewPacketConnectionEx(h.ctx, p, M.Socksaddr{}, M.Socksaddr{}, func(err error) { refused = err != nil })
	if r.calls != 1 || !p.closed || !refused {
		t.Fatal("over-budget UDP reached router")
	}
	r.tcp.Close()
	r.callback(nil)
	if in.budget.flows != 0 {
		t.Fatal("TCP close leaked quota")
	}
	p = &admissionPacketConn{}
	h.NewPacketConnectionEx(h.ctx, p, M.Socksaddr{}, M.Socksaddr{}, nil)
	if r.calls != 2 {
		t.Fatal("released quota not reusable")
	}
	r.udp.Close()
	r.callback(nil)
	if in.budget.flows != 0 || h.udpFlows != 0 {
		t.Fatal("UDP close leaked quota")
	}
}

func TestDNSUsesSessionContext(t *testing.T) {
	r := &dnsContextRouter{}
	d := newPacketDevice(context.Background(), 1400)
	h := &sessionHandler{inbound: &Inbound{ctx: context.Background(), router: r}, ctx: d.ctx}
	h.NewDNSPacket(nil, M.Socksaddr{}, M.Socksaddr{}, nil)
	if r.ctx == nil || r.ctx.Err() != nil {
		t.Fatal("DNS did not start")
	}
	d.Close()
	if r.ctx.Err() == nil {
		t.Fatal("session close did not cancel DNS")
	}
}

func TestFlowCallbackCanCloseConnectionAgain(t *testing.T) {
	h := &sessionHandler{inbound: &Inbound{}, ctx: context.Background(), user: "a"}
	a, b := net.Pipe()
	defer b.Close()
	var wrapped *budgetConn
	lease, err := h.reserveFlow(false, a.Close, func(error) { _ = wrapped.Close() })
	if err != nil {
		t.Fatal(err)
	}
	wrapped = &budgetConn{Conn: a, lease: lease}
	if err := wrapped.Close(); err != nil {
		t.Fatal(err)
	}
	if h.inbound.budget.flows != 0 {
		t.Fatal("quota retained")
	}
}
