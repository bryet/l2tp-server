package l2tp

import (
	"fmt"
	"sync"
)

// ResourceLimits are shared by all PPP stacks on one inbound. MemoryBytes is
// an admission budget, not a measurement or hard RSS limit: native stack and
// outbound allocations can exceed the reserved estimates. Use a cgroup memory
// limit for a process-wide hard limit.
type ResourceLimits struct {
	Sessions           int    `json:"sessions,omitempty"`
	Connections        int    `json:"connections,omitempty"`
	ConnectionsPerUser int    `json:"connections_per_user,omitempty"`
	UDPNATPerSession   uint32 `json:"udp_nat_per_session,omitempty"`
	MemoryBytes        int64  `json:"memory_bytes,omitempty"`
}

const (
	stackReservation int64 = 1 << 20
	flowReservation  int64 = 256 << 10
)

func (l ResourceLimits) withDefaults() ResourceLimits {
	if l.Sessions == 0 {
		l.Sessions = 128
	}
	if l.Connections == 0 {
		l.Connections = 4096
	}
	if l.ConnectionsPerUser == 0 {
		l.ConnectionsPerUser = min(256, l.Connections)
	}
	if l.UDPNATPerSession == 0 {
		l.UDPNATPerSession = 256
	}
	if l.MemoryBytes == 0 {
		l.MemoryBytes = 256 << 20
	}
	return l
}
func (l ResourceLimits) validate() error {
	l = l.withDefaults()
	if l.Sessions < 1 || l.Sessions > 4096 || l.Connections < 1 || l.Connections > 1048576 ||
		l.ConnectionsPerUser < 1 || l.ConnectionsPerUser > l.Connections ||
		l.UDPNATPerSession > 16384 || l.MemoryBytes < stackReservation {
		return fmt.Errorf("l2tp: invalid resource limits")
	}
	return nil
}

type resourceBudget struct {
	mu              sync.Mutex
	limits          ResourceLimits
	sessions, flows int
	memory          int64
	users           map[string]int
}

func newResourceBudget(l ResourceLimits) *resourceBudget {
	return &resourceBudget{limits: l.withDefaults(), users: make(map[string]int)}
}

// reserve returns an idempotent release, or nil when admission is refused.
func (b *resourceBudget) reserve(user string, stack bool) func() {
	b.mu.Lock()
	cost := flowReservation
	if stack {
		cost = stackReservation
	}
	full := cost > b.limits.MemoryBytes-b.memory
	if stack {
		full = full || b.sessions >= b.limits.Sessions
	} else {
		full = full || b.flows >= b.limits.Connections || b.users[user] >= b.limits.ConnectionsPerUser
	}
	if full {
		b.mu.Unlock()
		return nil
	}
	b.memory += cost
	if stack {
		b.sessions++
	} else {
		b.flows++
		b.users[user]++
	}
	b.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			b.mu.Lock()
			defer b.mu.Unlock()
			b.memory -= cost
			if stack {
				b.sessions--
			} else {
				b.flows--
				b.users[user]--
				if b.users[user] == 0 {
					delete(b.users, user)
				}
			}
		})
	}
}
