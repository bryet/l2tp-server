package dataplane

import (
	"net"
	"runtime"
	"sync"
	"testing"
)

func TestAddrPoolAllocateRelease(t *testing.T) {
	pool, gw, err := NewAddrPool("10.10.10.0/24")
	if err != nil {
		t.Fatal(err)
	}
	if !gw.Equal(net.ParseIP("10.10.10.1")) {
		t.Fatalf("gateway = %v, want 10.10.10.1", gw)
	}
	// First client address should be .2.
	ip1, err := pool.Allocate()
	if err != nil {
		t.Fatal(err)
	}
	if !ip1.Equal(net.ParseIP("10.10.10.2")) {
		t.Fatalf("first alloc = %v, want 10.10.10.2", ip1)
	}
	ip2, _ := pool.Allocate()
	if ip2.Equal(ip1) {
		t.Fatal("pool handed out a duplicate")
	}
	// Release ip1 and confirm it can be reused.
	pool.Release(ip1)
	got, _ := pool.Allocate()
	if !got.Equal(ip1) {
		t.Fatalf("released address not reused: got %v", got)
	}
}

func TestAddrPoolReusesReleasedAddressesInOrder(t *testing.T) {
	p, _, err := NewAddrPool("10.10.10.0/29")
	if err != nil {
		t.Fatal(err)
	}

	allocated := make([]net.IP, 0, 4)
	for range 4 {
		ip, err := p.Allocate()
		if err != nil {
			t.Fatal(err)
		}
		allocated = append(allocated, ip)
	}

	// Return the addresses out of order. The smallest free address should win
	// each time, regardless of release order.
	p.Release(allocated[3])
	p.Release(allocated[1])
	for _, want := range []net.IP{allocated[1], allocated[3]} {
		got, err := p.Allocate()
		if err != nil {
			t.Fatal(err)
		}
		if !got.Equal(want) {
			t.Fatalf("reused address = %v, want %v", got, want)
		}
	}
}

func TestAddrPoolReleaseIsIdempotent(t *testing.T) {
	p, _, err := NewAddrPool("192.168.5.0/30")
	if err != nil {
		t.Fatal(err)
	}

	ip, err := p.Allocate()
	if err != nil {
		t.Fatal(err)
	}
	p.Release(ip)
	p.Release(ip)

	got, err := p.Allocate()
	if err != nil {
		t.Fatal(err)
	}
	if !got.Equal(ip) {
		t.Fatalf("reused address = %v, want %v", got, ip)
	}
	if _, err := p.Allocate(); err == nil {
		t.Fatal("duplicate release created an extra address")
	}
}

func TestAddrPoolRejectsInvalidPools(t *testing.T) {
	for _, cidr := range []string{
		"10.10.10.0/31",
		"10.10.10.0/32",
		"2001:db8::/64",
		"not-a-cidr",
	} {
		if _, _, err := NewAddrPool(cidr); err == nil {
			t.Errorf("NewAddrPool(%q) = nil error, want rejection", cidr)
		}
	}
}

func TestAddrPoolMetadataReturnsCopies(t *testing.T) {
	p, _, err := NewAddrPool("10.0.0.0/24")
	if err != nil {
		t.Fatal(err)
	}

	network := p.Network()
	network.IP[0] = 192
	network.Mask[3] = 255
	mask := p.Netmask()
	mask[0] = 0

	gotNetwork := p.Network()
	if !gotNetwork.IP.Equal(net.ParseIP("10.0.0.0")) {
		t.Fatalf("network IP changed through returned copy: %v", gotNetwork.IP)
	}
	if gotNetwork.Mask[3] != 0 {
		t.Fatalf("network mask changed through returned copy: %v", gotNetwork.Mask)
	}
	if gotMask := p.Netmask(); gotMask[0] != 255 {
		t.Fatalf("netmask changed through returned copy: %v", gotMask)
	}
}

func TestAddrPoolConcurrentAllocateRelease(t *testing.T) {
	p, _, err := NewAddrPool("10.20.0.0/24")
	if err != nil {
		t.Fatal(err)
	}

	const workers = 32
	const rounds = 200
	var wg sync.WaitGroup
	var activeMu sync.Mutex
	active := make(map[string]struct{})
	errs := make(chan error, 1)
	start := make(chan struct{})
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for range rounds {
				ip, err := p.Allocate()
				if err != nil {
					select {
					case errs <- err:
					default:
					}
					return
				}
				key := ip.String()
				activeMu.Lock()
				if _, exists := active[key]; exists {
					activeMu.Unlock()
					select {
					case errs <- &duplicateAddressError{address: key}:
					default:
					}
					return
				}
				active[key] = struct{}{}
				activeMu.Unlock()

				runtime.Gosched()
				activeMu.Lock()
				delete(active, key)
				activeMu.Unlock()
				p.Release(ip)
			}
		}()
	}
	close(start)
	wg.Wait()
	select {
	case err := <-errs:
		t.Fatal(err)
	default:
	}
}

type duplicateAddressError struct {
	address string
}

func (e *duplicateAddressError) Error() string {
	return "duplicate active address: " + e.address
}

func BenchmarkAddrPoolAllocateRelease(b *testing.B) {
	p, _, err := NewAddrPool("10.30.0.0/16")
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		ip, err := p.Allocate()
		if err != nil {
			b.Fatal(err)
		}
		p.Release(ip)
	}
}

func TestAddrPoolExhaustion(t *testing.T) {
	// /30 has 4 addresses: network, .1 gateway, .2 client, broadcast => 1 usable.
	pool, _, err := NewAddrPool("192.168.5.0/30")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Allocate(); err != nil {
		t.Fatalf("first allocation should succeed: %v", err)
	}
	if _, err := pool.Allocate(); err == nil {
		t.Fatal("expected exhaustion on a /30 pool")
	}
}

func TestAddrPoolNetmask(t *testing.T) {
	pool, _, err := NewAddrPool("10.0.0.0/24")
	if err != nil {
		t.Fatal(err)
	}
	nm := pool.Netmask()
	if nm[0] != 255 || nm[1] != 255 || nm[2] != 255 || nm[3] != 0 {
		t.Fatalf("netmask = %v, want 255.255.255.0", nm)
	}
}
