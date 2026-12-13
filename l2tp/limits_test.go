package l2tp

import (
	"sync"
	"testing"
)

func TestResourceBudgetLimitsAndRelease(t *testing.T) {
	for _, tc := range []struct {
		name   string
		limits ResourceLimits
		stacks bool
		users  []string
	}{
		{"sessions", ResourceLimits{Sessions: 1}, true, []string{"a", "b"}},
		{"connections", ResourceLimits{Connections: 1, ConnectionsPerUser: 1}, false, []string{"a", "b"}},
		{"per-user", ResourceLimits{Connections: 3, ConnectionsPerUser: 1}, false, []string{"a", "a"}},
		{"stack-memory", ResourceLimits{MemoryBytes: stackReservation}, true, []string{"a", "b"}},
		{"flow-memory", ResourceLimits{MemoryBytes: flowReservation}, false, []string{"a", "b"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newResourceBudget(tc.limits)
			release := b.reserve(tc.users[0], tc.stacks)
			if release == nil || b.reserve(tc.users[1], tc.stacks) != nil {
				t.Fatal("admission limit not enforced")
			}
			release()
			release()
			if b.sessions != 0 || b.flows != 0 || b.memory != 0 || len(b.users) != 0 {
				t.Fatal("release leaked budget")
			}
			r := b.reserve(tc.users[1], tc.stacks)
			if r == nil {
				t.Fatal("quota not reusable")
			}
			r()
		})
	}
}

func TestResourceBudgetConcurrentRelease(t *testing.T) {
	b := newResourceBudget(ResourceLimits{})
	release := b.reserve("a", false)
	var wg sync.WaitGroup
	for range 32 {
		wg.Add(1)
		go func() { defer wg.Done(); release() }()
	}
	wg.Wait()
	if b.memory != 0 || b.flows != 0 || len(b.users) != 0 {
		t.Fatal("concurrent double release")
	}
}
