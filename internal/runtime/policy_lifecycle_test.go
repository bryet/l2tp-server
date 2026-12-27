package runtime

import (
	"context"
	"errors"
	"net"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/log"
	N "github.com/sagernet/sing/common/network"
)

type policyCloseProbe struct{ closed chan struct{} }

func (p *policyCloseProbe) Start(stage adapter.StartStage, scope *adapter.Scope) error {
	if stage == adapter.StartStateInitialize {
		scope.Add(p.Close)
	}
	return nil
}
func (p *policyCloseProbe) Close() error { close(p.closed); return nil }

type policyPacketProbe struct {
	N.PacketConn
	closed chan struct{}
}

func (p *policyPacketProbe) Close() error { close(p.closed); return nil }

func TestPolicyUDPInvalidationIsSelective(t *testing.T) {
	g := &policyGeneration{runtime: &policyRuntime{}}
	g.acquire()
	defer g.release()
	ctx := context.WithValue(context.Background(), policyContextKey{}, g)
	tracker := NewSessionTracker()
	a := &policyPacketProbe{closed: make(chan struct{})}
	b := &policyPacketProbe{closed: make(chan struct{})}
	first := tracker.RoutedPacketConnection(ctx, a, adapter.InboundContext{Inbound: "vpn", User: "alice"}, nil, &testOutbound{tag: "a"})
	second := tracker.RoutedPacketConnection(ctx, b, adapter.InboundContext{Inbound: "vpn", User: "bob"}, nil, &testOutbound{tag: "b"})
	defer first.Close()
	defer second.Close()
	g.retire(policyImpact{tags: map[string]bool{"a": true}})
	select {
	case <-a.closed:
	default:
		t.Fatal("affected UDP flow remained open")
	}
	select {
	case <-b.closed:
		t.Fatal("unrelated UDP flow was closed")
	default:
	}
	if sessions := tracker.Sessions(); len(sessions) != 1 || sessions[0].User != "bob" {
		t.Fatalf("UDP sessions: %v", sessions)
	}
}

func TestRetiredPolicyRejectsLateRoutesAndDrains(t *testing.T) {
	probe := &policyCloseProbe{closed: make(chan struct{})}
	p := &policyRuntime{scope: adapter.NewScope(context.Background(), log.NewNOPFactory().Logger())}
	if err := p.scope.Start("probe", probe, adapter.StartStateInitialize); err != nil {
		t.Fatal(err)
	}
	g := &policyGeneration{runtime: p}
	g.acquire() // an old route evaluation is still in flight
	g.retire(policyImpact{tags: map[string]bool{"a": true}})
	tracker := NewSessionTracker()
	client, server := net.Pipe()
	defer client.Close()
	ctx := context.WithValue(context.Background(), policyContextKey{}, g)
	tracked := tracker.RoutedConnection(ctx, server, adapter.InboundContext{Inbound: "vpn", User: "alice"}, nil, &testOutbound{tag: "a"})
	defer tracked.Close()
	if len(tracker.Sessions()) != 0 {
		t.Fatal("late route escaped invalidation")
	}
	select {
	case <-probe.closed:
		t.Fatal("disposed policy while route evaluation was in flight")
	default:
	}
	g.release()
	select {
	case <-probe.closed:
	case <-time.After(time.Second):
		t.Fatal("retired policy leaked")
	}
}

func commitTestPolicy(r *policyRouter, candidate *policyRuntime) error {
	r.mu.Lock()
	base := r.current
	r.mu.Unlock()
	return (&PolicyUpdate{box: &Box{policy: r}, base: base, runtime: candidate}).Commit()
}

func TestPolicyRouterReleasesDrainedGenerations(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &policyRouter{}
		publish := func() {
			t.Helper()
			if err := commitTestPolicy(r, policyShutdownRuntime(t)); err != nil {
				t.Fatal(err)
			}
		}
		// DNS-only updates preserve references held by earlier connections.
		publish()
		first := r.acquire()
		publish()
		second := r.acquire()
		publish()
		current := r.current

		// Shutdown must still see a generation while its cleanup is blocked.
		finish := make(chan struct{})
		second.runtime.scope.Add(func() error { <-finish; return nil })
		second.release()
		synctest.Wait()
		if !slices.Equal(r.all, []*policyGeneration{first, second, current}) {
			t.Error("router dropped a generation before cleanup finished")
		}

		// Drain out of order, without another update to trigger cleanup.
		close(finish)
		synctest.Wait()
		if !second.runtime.closed.Load() || first.runtime.closed.Load() || current.runtime.closed.Load() {
			t.Fatal("draining a generation closed the wrong policy")
		}
		if !slices.Equal(r.all, []*policyGeneration{first, current}) {
			t.Fatalf("router retained %d generations after the middle policy closed, want 2", len(r.all))
		}
		first.release()
		synctest.Wait()
		if !first.runtime.closed.Load() || !slices.Equal(r.all, []*policyGeneration{current}) || r.current != current {
			t.Fatal("router should retain only the current policy after all old references drain")
		}
	})
}

func TestPolicyShutdownWaitsForRetiredCleanup(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &policyRouter{}
		first := policyShutdownRuntime(t)
		old, current := policyShutdownRuntime(t), policyShutdownRuntime(t)
		if err := commitTestPolicy(r, first); err != nil {
			t.Fatal(err)
		}
		firstRef := r.acquire()
		defer firstRef.release()
		// Closing the first policy signals that shutdown took its snapshot
		// while cleanup of the next policy was still blocked.
		snapshotTaken := make(chan struct{})
		first.scope.Add(func() error { close(snapshotTaken); return nil })
		if err := commitTestPolicy(r, old); err != nil {
			t.Fatal(err)
		}
		held := r.acquire()
		if err := commitTestPolicy(r, current); err != nil {
			t.Fatal(err)
		}
		cleanupErr := errors.New("policy cleanup failed")
		finish := make(chan struct{})
		allowCleanup := sync.OnceFunc(func() { close(finish) })
		defer allowCleanup()
		cleanupStarted := make(chan struct{})
		old.scope.Add(func() error {
			close(cleanupStarted)
			<-finish
			return cleanupErr
		})
		held.release()
		<-cleanupStarted

		stopped := make(chan error, 1)
		go func() { stopped <- r.shutdown() }()
		select {
		case err := <-stopped:
			t.Fatalf("shutdown returned before retired policy cleanup finished: %v", err)
		case <-snapshotTaken:
		}
		allowCleanup()
		if err := <-stopped; !errors.Is(err, cleanupErr) {
			t.Fatalf("shutdown returned %v, want %v", err, cleanupErr)
		}
		synctest.Wait()
		if !first.closed.Load() || !old.closed.Load() || !current.closed.Load() || len(r.all) != 0 {
			t.Fatal("shutdown did not release all policies")
		}
	})
}

func TestPolicyConcurrentSessionPublicationAndRetirement(t *testing.T) {
	p := &policyRuntime{}
	g := &policyGeneration{runtime: p}
	g.acquire()
	tracker := NewSessionTracker()
	ctx := context.WithValue(context.Background(), policyContextKey{}, g)
	var workers sync.WaitGroup
	for i := 0; i < 100; i++ {
		workers.Go(func() {
			client, server := net.Pipe()
			defer client.Close()
			tracked := tracker.RoutedConnection(ctx, server, adapter.InboundContext{Inbound: "vpn"}, nil, &testOutbound{tag: "a"})
			defer tracked.Close()
		})
	}
	g.retire(policyImpact{all: true})
	workers.Wait()
	if len(tracker.Sessions()) != 0 {
		t.Fatal("partially published sessions survived retirement")
	}
	g.release()
}

func TestPolicyInvalidationSurvivesSubsequentDNSUpdates(t *testing.T) {
	p := &policyRuntime{}
	g := &policyGeneration{runtime: p}
	g.acquire()
	defer g.release()
	g.retire(policyImpact{tags: map[string]bool{"a": true}})
	for i := 0; i < 1000; i++ {
		g.retire(policyImpact{})
	}
	if !g.impact.matches("a") || g.impact.matches("b") || len(g.impact.tags) != 1 {
		t.Fatal("DNS updates forgot or expanded prior invalidation")
	}
}

func TestPolicyScopeRetirementKeepsAccessScope(t *testing.T) {
	logger := log.NewNOPFactory().Logger()
	access := adapter.NewScope(context.Background(), logger)
	defer access.Close()
	probe := &policyCloseProbe{closed: make(chan struct{})}
	p := &policyRuntime{scope: adapter.NewScope(access.Context(), logger)}
	if err := p.scope.Start("probe", probe, adapter.StartStateInitialize); err != nil {
		t.Fatal(err)
	}
	g := &policyGeneration{runtime: p}
	g.retire(policyImpact{})
	select {
	case <-probe.closed:
	default:
		t.Fatal("retired policy did not close its scoped resources")
	}
	if p.scope.Context().Err() == nil || access.Context().Err() != nil {
		t.Fatal("policy retirement leaked its scope or cancelled access")
	}
	if err := p.close(); err != nil {
		t.Fatal(err)
	}
}
