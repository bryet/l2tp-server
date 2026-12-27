package dataplane

import (
	"container/heap"
	"encoding/binary"
	"fmt"
	"net"
	"sync"
)

// AddrPool reserves the network, first host (gateway) and broadcast addresses.
// Virgin addresses advance monotonically; released addresses use a min-heap.
// Allocation remains lowest-first without rescanning every live lease.
type AddrPool struct {
	mu         sync.Mutex
	network    *net.IPNet
	gateway    uint32
	base, last uint32
	next       uint64
	free       addressHeap
	used       map[uint32]bool
}

type addressHeap []uint32

func (h addressHeap) Len() int           { return len(h) }
func (h addressHeap) Less(i, j int) bool { return h[i] < h[j] }
func (h addressHeap) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }
func (h *addressHeap) Push(v any)        { *h = append(*h, v.(uint32)) }
func (h *addressHeap) Pop() any {
	a := *h
	v := a[len(a)-1]
	*h = a[:len(a)-1]
	return v
}

func NewAddrPool(cidr string) (*AddrPool, net.IP, error) {
	_, ipnet, err := net.ParseCIDR(cidr)
	if err != nil {
		return nil, nil, err
	}
	if ipnet.IP.To4() == nil {
		return nil, nil, fmt.Errorf("dataplane: only IPv4 pools supported")
	}
	start := binary.BigEndian.Uint32(ipnet.IP.To4())
	ones, bits := ipnet.Mask.Size()
	size := uint64(1) << uint(bits-ones)
	if size < 4 {
		return nil, nil, fmt.Errorf("dataplane: pool %s too small", cidr)
	}
	p := &AddrPool{network: ipnet, gateway: start + 1, base: start + 2,
		last: uint32(uint64(start) + size - 2), next: uint64(start) + 2, used: make(map[uint32]bool)}
	return p, u32IP(p.gateway), nil
}

// Network returns an independent copy of the pool's network.
func (p *AddrPool) Network() *net.IPNet {
	return &net.IPNet{
		IP:   append(net.IP(nil), p.network.IP...),
		Mask: append(net.IPMask(nil), p.network.Mask...),
	}
}
func (p *AddrPool) Gateway() net.IP { return u32IP(p.gateway) }

// Netmask returns an independent copy of the pool's mask.
func (p *AddrPool) Netmask() net.IP {
	return append(net.IP(nil), p.network.Mask...)
}
func (p *AddrPool) Allocate() (net.IP, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	var v uint32
	if len(p.free) > 0 {
		v = heap.Pop(&p.free).(uint32)
	} else {
		if p.next > uint64(p.last) {
			return nil, fmt.Errorf("dataplane: address pool exhausted")
		}
		v = uint32(p.next)
		p.next++
	}
	p.used[v] = true
	return u32IP(v), nil
}
func (p *AddrPool) Release(ip net.IP) {
	v4 := ip.To4()
	if v4 == nil {
		return
	}
	v := binary.BigEndian.Uint32(v4)
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.used[v] {
		return
	}
	delete(p.used, v)
	heap.Push(&p.free, v)
}
func u32IP(v uint32) net.IP {
	ip := make(net.IP, 4)
	binary.BigEndian.PutUint32(ip, v)
	return ip
}
