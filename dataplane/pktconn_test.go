// The PacketConn internals these exercise (the local-address cache, the GC
// clock) are in pktconn_linux.go; pktconn_other.go is a portable stub with
// none of them. Without this tag the whole package failed to typecheck off
// Linux, which the platform work made visible.
//go:build linux

package dataplane

import (
	"errors"
	"net"
	"net/netip"
	"os"
	"sync"
	"syscall"
	"testing"
	"time"
)

func TestPacketConnActivePeerSurvivesFlood(t *testing.T) {
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	pc := NewPacketConn(conn)
	defer pc.Close()
	peer := &net.UDPAddr{IP: net.IPv4(192, 0, 2, 1), Port: 4500}
	local := mustAddr("127.0.0.2")
	pc.remember(peer, local)
	for n := range 10000 {
		pc.remember(&net.UDPAddr{IP: net.IPv4(198, 51, byte(n>>8), byte(n)), Port: 4500}, mustAddr("127.0.0.1"))
		if n%64 == 0 {
			if got, ok := pc.lookup(peer); !ok || got != local {
				t.Fatal("active peer evicted by source flood")
			}
		}
	}
	if got, ok := pc.lookup(peer); !ok || got != local {
		t.Fatal("active binding lost")
	}
	if len(pc.locals) != peerAddrMax || pc.lru.Len() != peerAddrMax {
		t.Fatal("LRU capacity incorrect")
	}
	pc.remember(peer, mustAddr("127.0.0.3"))
	if got, _ := pc.lookup(peer); got != mustAddr("127.0.0.3") {
		t.Fatal("changed local address not updated")
	}
}

func mustAddr(s string) netip.Addr { return netip.MustParseAddr(s) }

// The behaviour under test is only observable on a socket bound to the wildcard,
// because that is the case where the kernel has a choice to make. Loopback
// provides the multi-homing for free: 127.0.0.1 and 127.0.0.2 are both local, so
// a client can reach a wildcard-bound server on either and check which address
// the reply came from.

func TestPacketConnRepliesFromTheAddressContacted(t *testing.T) {
	server, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4zero})
	if err != nil {
		t.Fatalf("binding server: %v", err)
	}
	pc := NewPacketConn(server)
	defer pc.Close()

	if !pc.PreservesSource() {
		t.Skip("IP_PKTINFO unavailable on this host; the wrapper is a pass-through")
	}
	port := server.LocalAddr().(*net.UDPAddr).Port

	// Echo one datagram back to whoever sent it.
	go func() {
		buf := make([]byte, 64)
		for {
			n, from, err := pc.ReadFromUDP(buf)
			if err != nil {
				return
			}
			_, _ = pc.WriteToUDP(buf[:n], from)
		}
	}()

	for _, target := range []string{"127.0.0.1", "127.0.0.2"} {
		t.Run(target, func(t *testing.T) {
			client, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.ParseIP("127.0.0.1")})
			if err != nil {
				t.Fatalf("binding client: %v", err)
			}
			defer client.Close()

			dst := &net.UDPAddr{IP: net.ParseIP(target), Port: port}
			if _, err := client.WriteToUDP([]byte("ping"), dst); err != nil {
				t.Fatalf("sending: %v", err)
			}

			_ = client.SetReadDeadline(time.Now().Add(3 * time.Second))
			buf := make([]byte, 64)
			_, from, err := client.ReadFromUDP(buf)
			if err != nil {
				t.Fatalf("no reply from %s: %v", target, err)
			}

			// The point: the reply must come from the address contacted, not
			// from whatever the route lookup would otherwise have picked.
			if got := from.IP.String(); got != target {
				t.Errorf("contacted %s but the reply came from %s", target, got)
			}
		})
	}
}

func TestPacketConnConcurrentReadersPreserveDestination(t *testing.T) {
	server, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4zero})
	if err != nil {
		t.Fatal(err)
	}
	pc := NewPacketConn(server)
	defer pc.Close()
	if !pc.PreservesSource() {
		t.Skip("IP_PKTINFO unavailable")
	}

	// Each peer contacts exactly one local address. Interleave their packets
	// so a reader reusing another's control buffer can mix up destinations.
	var clients [4]*net.UDPConn
	for i := range clients {
		dst := &net.UDPAddr{IP: net.IPv4(127, 0, 0, byte(i+1)), Port: server.LocalAddr().(*net.UDPAddr).Port}
		clients[i], err = net.DialUDP("udp4", nil, dst)
		if err != nil {
			t.Fatal(err)
		}
		defer clients[i].Close()
	}
	const rounds = 8
	for range rounds {
		for i, client := range clients {
			if _, err := client.Write([]byte{byte(i + 1)}); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := pc.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range clients {
		wg.Go(func() {
			var b [1]byte
			for range rounds {
				n, from, err := pc.ReadFromUDP(b[:])
				if err != nil || n != 1 {
					t.Errorf("ReadFromUDP = %d, %v", n, err)
					return
				}
				want := netip.AddrFrom4([4]byte{127, 0, 0, b[0]})
				if got, _ := pc.lookup(from); got != want {
					t.Errorf("peer %v contacted %v, remembered %v", from, want, got)
				}
			}
		})
	}
	wg.Wait()
}

// ReadBatch must recover every datagram with its size and source intact, in
// however many calls the platform needs (one recvmmsg on Linux, one datagram
// per call elsewhere).
func TestPacketConnReadBatchRoundTrip(t *testing.T) {
	server, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatalf("binding server: %v", err)
	}
	pc := NewPacketConn(server)
	defer pc.Close()

	client, err := net.DialUDP("udp4", nil, server.LocalAddr().(*net.UDPAddr))
	if err != nil {
		t.Fatalf("dialing: %v", err)
	}
	defer client.Close()

	want := []string{"one", "two-2", "three-33", "four", "five-5555"}
	for _, w := range want {
		if _, err := client.Write([]byte(w)); err != nil {
			t.Fatalf("sending %q: %v", w, err)
		}
	}

	bufs := make([][]byte, len(want))
	for i := range bufs {
		bufs[i] = make([]byte, 64)
	}
	sizes := make([]int, len(want))
	froms := make([]*net.UDPAddr, len(want))
	_ = pc.SetReadDeadline(time.Now().Add(3 * time.Second))
	got := map[string]bool{}
	for len(got) < len(want) {
		n, err := pc.ReadBatch(bufs, sizes, froms)
		if err != nil {
			t.Fatalf("ReadBatch (have %d/%d): %v", len(got), len(want), err)
		}
		for i := range n {
			got[string(bufs[i][:sizes[i]])] = true
			if froms[i] == nil || froms[i].Port != client.LocalAddr().(*net.UDPAddr).Port {
				t.Errorf("datagram %d: source %v, want the client's %v", i, froms[i], client.LocalAddr())
			}
		}
	}
	for _, w := range want {
		if !got[w] {
			t.Errorf("datagram %q not received", w)
		}
	}
}

// Batched reads must keep the property the wrapper exists for: a reply still
// goes out from the address each datagram was sent to, because every message in
// the batch carries its own IP_PKTINFO control data.
func TestPacketConnReadBatchPreservesSource(t *testing.T) {
	server, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4zero})
	if err != nil {
		t.Fatalf("binding server: %v", err)
	}
	pc := NewPacketConn(server)
	defer pc.Close()

	if !pc.PreservesSource() {
		t.Skip("IP_PKTINFO unavailable on this host; the wrapper is a pass-through")
	}
	port := server.LocalAddr().(*net.UDPAddr).Port

	// Echo every datagram of every batch back to whoever sent it.
	go func() {
		bufs := make([][]byte, 8)
		for i := range bufs {
			bufs[i] = make([]byte, 64)
		}
		sizes := make([]int, len(bufs))
		froms := make([]*net.UDPAddr, len(bufs))
		for {
			n, err := pc.ReadBatch(bufs, sizes, froms)
			for i := range n {
				_, _ = pc.WriteToUDP(bufs[i][:sizes[i]], froms[i])
			}
			if err != nil {
				return
			}
		}
	}()

	for _, target := range []string{"127.0.0.1", "127.0.0.2"} {
		t.Run(target, func(t *testing.T) {
			client, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.ParseIP("127.0.0.1")})
			if err != nil {
				t.Fatalf("binding client: %v", err)
			}
			defer client.Close()

			dst := &net.UDPAddr{IP: net.ParseIP(target), Port: port}
			if _, err := client.WriteToUDP([]byte("ping"), dst); err != nil {
				t.Fatalf("sending: %v", err)
			}

			_ = client.SetReadDeadline(time.Now().Add(3 * time.Second))
			buf := make([]byte, 64)
			_, from, err := client.ReadFromUDP(buf)
			if err != nil {
				t.Fatalf("no reply from %s: %v", target, err)
			}
			if got := from.IP.String(); got != target {
				t.Errorf("contacted %s but the reply came from %s", target, got)
			}
		})
	}
}

func TestReadBatchTimeoutReturnsZero(t *testing.T) {
	_, recv, stop := benchUDPPair(t)
	defer stop()
	bufs := [][]byte{make([]byte, 8)}
	sizes := []int{-1}
	froms := make([]*net.UDPAddr, 1)
	for _, name := range []string{"BatchConn", "PacketConn"} {
		t.Run(name, func(t *testing.T) {
			if err := recv.SetReadDeadline(time.Now().Add(25 * time.Millisecond)); err != nil {
				t.Fatal(err)
			}
			var n int
			var err error
			if name == "BatchConn" {
				n, err = NewBatchConn(recv).ReadBatch(bufs, sizes)
			} else {
				n, err = NewPacketConn(recv).ReadBatch(bufs, sizes, froms)
			}
			if n != 0 || !errors.Is(err, os.ErrDeadlineExceeded) || sizes[0] != -1 || froms[0] != nil {
				t.Fatalf("ReadBatch = %d, %v, size=%d, from=%v", n, err, sizes[0], froms[0])
			}
		})
	}
}

func TestWriteBatchConnectedPeer(t *testing.T) {
	send, recv, stop := benchUDPPair(t)
	defer stop()
	var peer *net.UDPAddr
	for _, name := range []string{"BatchConn", "PacketConn"} {
		t.Run(name, func(t *testing.T) {
			pkts := [][]byte{[]byte(name)}
			var n int
			var err error
			if name == "BatchConn" {
				n, err = NewBatchConn(send).WriteBatch(pkts, peer)
			} else {
				n, err = NewPacketConn(send).WriteBatch(pkts, peer)
			}
			if n != 1 || err != nil {
				t.Fatalf("WriteBatch = %d, %v", n, err)
			}
			if err := recv.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
				t.Fatal(err)
			}
			var b [32]byte
			if n, err := recv.Read(b[:]); err != nil || string(b[:n]) != name {
				t.Fatalf("read = %d, %v, data=%q", n, err, b[:n])
			}
		})
	}
}

func TestWriteBatchPartialError(t *testing.T) {
	recv, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer recv.Close()
	send, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer send.Close()
	dst := recv.LocalAddr().(*net.UDPAddr)

	// Linux sendmmsg reports just the successful prefix. The next call
	// exposes the oversized datagram's error without sending anything.
	pkts := [][]byte{[]byte("ok"), make([]byte, 1<<16)}
	n, err := NewBatchConn(send).WriteBatch(pkts, dst)
	if n != 1 || !errors.Is(err, syscall.EMSGSIZE) {
		t.Errorf("BatchConn.WriteBatch = (%d, %v), want (1, EMSGSIZE)", n, err)
	}
	n, err = NewPacketConn(send).WriteBatch(pkts, dst)
	if n != 1 || !errors.Is(err, syscall.EMSGSIZE) {
		t.Errorf("PacketConn.WriteBatch = (%d, %v), want (1, EMSGSIZE)", n, err)
	}
}

// The association table is a cache, and a cache on a public UDP socket has to be
// bounded or it is the denial of service the admission gate exists to prevent.
func TestPacketConnBoundsItsAssociationTable(t *testing.T) {
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatalf("binding: %v", err)
	}
	pc := NewPacketConn(conn)
	defer pc.Close()

	now := time.Unix(1_700_000_000, 0)
	pc.now = func() time.Time { return now }
	pc.lastGC = now
	local := net.ParseIP("127.0.0.1")

	for i := range peerAddrMax + 5_000 {
		pc.remember(&net.UDPAddr{IP: local, Port: 1024 + i%60000}, mustAddr("127.0.0.1"))
	}

	pc.mu.Lock()
	size := len(pc.locals)
	pc.mu.Unlock()
	if size > peerAddrMax {
		t.Errorf("association table grew to %d entries, past the %d cap", size, peerAddrMax)
	}
}

// Entries for peers that have gone quiet are dropped, so a server that has
// talked to many clients over its lifetime does not hold them all forever.
func TestPacketConnEvictsIdlePeers(t *testing.T) {
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatalf("binding: %v", err)
	}
	pc := NewPacketConn(conn)
	defer pc.Close()

	now := time.Unix(1_700_000_000, 0)
	pc.now = func() time.Time { return now }
	pc.lastGC = now

	for i := range 100 {
		pc.remember(&net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 2000 + i}, mustAddr("127.0.0.1"))
	}
	pc.mu.Lock()
	before := len(pc.locals)
	pc.mu.Unlock()

	now = now.Add(2 * peerAddrIdle)
	pc.remember(&net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 9999}, mustAddr("127.0.0.1"))

	pc.mu.Lock()
	after := len(pc.locals)
	pc.mu.Unlock()
	if after >= before {
		t.Errorf("idle associations were not evicted: %d before, %d after", before, after)
	}
}

// An unsolicited send -- to a peer never heard from -- must still work, falling
// back to the kernel's choice.
func TestPacketConnUnsolicitedSendWorks(t *testing.T) {
	sender, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatalf("binding sender: %v", err)
	}
	pc := NewPacketConn(sender)
	defer pc.Close()

	receiver, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.ParseIP("127.0.0.1")})
	if err != nil {
		t.Fatalf("binding receiver: %v", err)
	}
	defer receiver.Close()

	if _, err := pc.WriteToUDP([]byte("hello"), receiver.LocalAddr().(*net.UDPAddr)); err != nil {
		t.Fatalf("unsolicited send failed: %v", err)
	}

	_ = receiver.SetReadDeadline(time.Now().Add(3 * time.Second))
	buf := make([]byte, 16)
	n, _, err := receiver.ReadFromUDP(buf)
	if err != nil {
		t.Fatalf("receiving: %v", err)
	}
	if string(buf[:n]) != "hello" {
		t.Errorf("got %q, want hello", buf[:n])
	}
}

// BenchmarkPacketConnReadFromUDP measures the single-datagram path used by the
// IKE listener. It keeps the sender and peer stable so the result reflects the
// receive-side control-message handling rather than address-cache churn.
func BenchmarkPacketConnReadFromUDP(b *testing.B) {
	server, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		b.Fatal(err)
	}
	pc := NewPacketConn(server)
	defer pc.Close()
	if !pc.PreservesSource() {
		b.Skip("IP_PKTINFO unavailable on this host")
	}

	client, err := net.DialUDP("udp4", nil, server.LocalAddr().(*net.UDPAddr))
	if err != nil {
		b.Fatal(err)
	}
	defer client.Close()

	pkt := []byte("ike-datagram")
	buf := make([]byte, 2048)
	b.SetBytes(int64(len(pkt)))
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if _, err := client.Write(pkt); err != nil {
			b.Fatal(err)
		}
		n, _, err := pc.ReadFromUDP(buf)
		if err != nil {
			b.Fatal(err)
		}
		if n != len(pkt) {
			b.Fatalf("read %d bytes, want %d", n, len(pkt))
		}
	}
}
