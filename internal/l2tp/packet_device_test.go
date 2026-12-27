package l2tp

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/netip"
	"strings"
	"testing"
	"time"

	"example.com/l2tp-server/internal/ppp"
	"example.com/l2tp-server/internal/vlog"
)

type testSessionDevice struct{ bytes.Buffer }

func (*testSessionDevice) Close() error { return nil }

func TestPacketAdmissionDuringDeviceSetup(t *testing.T) {
	s, peer, policy := concurrentServerFixture(t)
	control := newConcurrentControl(t, s, peer, policy, 1701, 10)
	startConcurrentCall(control, 1)
	call := control.calls[1]
	address, err := call.assignIP("alice")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	entered, release := make(chan struct{}), make(chan struct{})
	device := newConcurrentDevice()
	s.cfg.PacketDeviceFactory = func(string, net.IP, uint16) (io.ReadWriteCloser, error) {
		close(entered)
		select {
		case <-release:
			return device, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	serverCallPPP{call}.NetworkUp(1400)
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal("device setup did not start")
	}
	// An authenticated call with an assigned address still gates early data.
	early := makeIPv4(address, s.gateway)
	call.dataFrame(ppp.EncapsulateIP(early))
	call.mu.Lock()
	admitted := call.ready || call.dataSeen
	call.mu.Unlock()
	if admitted {
		t.Fatal("admitted a packet before device setup finished")
	}
	close(release)
	waitForServerCallReady(t, ctx, call)
	first := makeIPv4(address, s.gateway)
	first[1] = 1 // Distinguish the new packet from a delayed copy of the early one.
	call.dataFrame(ppp.EncapsulateIP(first))
	assertPacket(t, "first packet after device setup", device.out, first)
}

func TestSessionPacketAdmission(t *testing.T) {
	address := net.IPv4(10, 20, 0, 2)
	packet := make([]byte, 20)
	packet[0], packet[3] = 0x45, 20
	copy(packet[12:16], address.To4())
	for _, tc := range []struct {
		name                 string
		ready, closed, spoof bool
		want                 int
	}{
		{name: "before PPP authentication"},
		{name: "negotiated session", ready: true, want: 20},
		{name: "forged source", ready: true, spoof: true},
		{name: "closed session", ready: true, closed: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			device := &testSessionDevice{}
			p := &serverCall{address: netip.MustParseAddr(address.String()), ready: tc.ready, closed: tc.closed, device: device, control: &serverControl{srv: &Server{}, tunnel: NewTunnel(RoleLNS, nil, nil)}}
			data := append([]byte(nil), packet...)
			if tc.spoof {
				data[15]++
			}
			p.dataFrame(ppp.EncapsulateIPPadded(data, 0))
			if device.Len() != tc.want {
				t.Fatalf("admitted %d bytes, want %d", device.Len(), tc.want)
			}
		})
	}
}

func TestTunnelSourceNATDiagnosticIsBounded(t *testing.T) {
	var logs bytes.Buffer
	address := net.IPv4(10, 20, 0, 2)
	device := &testSessionDevice{}
	p := &serverCall{address: netip.MustParseAddr(address.String()), ready: true, device: device,
		control: &serverControl{srv: &Server{logger: vlog.Text(&logs)}, tunnel: NewTunnel(RoleLNS, nil, nil)}}
	packet := make([]byte, 20)
	packet[0], packet[3], packet[9] = 0x45, 20, 6
	copy(packet[12:16], net.IPv4(192, 168, 1, 100).To4())
	for range 3 {
		p.dataFrame(ppp.EncapsulateIPPadded(packet, 0))
	}
	if device.Len() != 0 || strings.Count(logs.String(), "source-NAT required") != 1 {
		t.Fatalf("source check weakened or diagnostic repeated: %s", logs.String())
	}
	copy(packet[12:16], address.To4())
	for range 3 {
		p.dataFrame(ppp.EncapsulateIPPadded(packet, 0))
	}
	if device.Len() != 60 || strings.Count(logs.String(), "first tunnel IPv4 packet admitted") != 1 {
		t.Fatalf("valid packet path or bounded diagnostic broken: %s", logs.String())
	}
}

func TestClosedSessionDoesNotCreateDevice(t *testing.T) {
	called := false
	p := &serverCall{closed: true, username: "test", control: &serverControl{srv: &Server{cfg: ServerConfig{
		PacketDeviceFactory: func(string, net.IP, uint16) (io.ReadWriteCloser, error) { called = true; return nil, nil },
	}}}}
	serverCallPPP{p}.NetworkUp(1400)
	if called {
		t.Fatal("closed peer created a network stack")
	}
}
