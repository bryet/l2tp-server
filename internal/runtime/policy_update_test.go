package runtime

import (
	"context"
	"fmt"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	mDNS "github.com/miekg/dns"
	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/common/urltest"
	"github.com/sagernet/sing-box/option"
	M "github.com/sagernet/sing/common/metadata"
	"github.com/sagernet/sing/service"
)

func policyTestConfig(answer, timeout string) []byte {
	return []byte(fmt.Sprintf(`{"log":{"level":"error"},"outbounds":[{"type":"direct","tag":"a","connect_timeout":%q},{"type":"direct","tag":"b"}],"dns":{"servers":[{"type":"hosts","tag":"hosts","predefined":{"reload.test":[%q]}}]},"route":{"rules":[{"auth_user":"bob","action":"route","outbound":"b"}],"final":"a"}}`, timeout, answer))
}

func policyTestCore(t *testing.T) *Core {
	t.Helper()
	c := NewCore()
	if err := c.Start(policyTestConfig("192.0.2.1", "5s")); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Stop() })
	return c
}

// These decisions precede candidate construction. Exercise the real decoder
// and PreparePolicy under -race without starting a native network monitor.
func TestPolicyReloadStartupSettings(t *testing.T) {
	const raw = `{"log":{"level":"error"},"inbounds":[{"type":"l2tp","tag":"vpn","listen_port":500,"public_ip":"192.0.2.1","psk":"test-only","users":[{"name":"alice","password":"first"}]}]}`
	c := NewCore()
	var applied option.Options
	if err := applied.UnmarshalJSONContext(c.ctx, []byte(raw)); err != nil {
		t.Fatal(err)
	}
	initial := policyShutdownRuntime(t)
	router := &policyRouter{current: initial.generation, all: []*policyGeneration{initial.generation}}
	c.instance = &Box{policy: router, applied: applied}
	c.isRunning = true

	for _, tc := range []struct{ from, to, want string }{
		{`"error"`, `"info"`, "global settings"},
		{`"listen_port":500`, `"listen_port":1500`, "inbounds"},
		{`"test-only"`, `"changed"`, "inbounds"},
		{`"first"`, `"second"`, "inbounds"},
	} {
		next := strings.Replace(raw, tc.from, tc.to, 1)
		update, err := c.PreparePolicy([]byte(next))
		if err == nil {
			update.Abort()
			t.Fatalf("accepted change to %s", tc.from)
		}
		if !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("change to %s: %v", tc.from, err)
		}
	}
	update, err := c.PreparePolicy([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	defer update.Abort()
	if update.runtime != nil {
		t.Fatal("unchanged policy prepared a replacement")
	}
	if err := update.Commit(); err != nil {
		t.Fatal(err)
	}
	if router.current != initial.generation || initial.closed.Load() || initial.generation.refs != 0 {
		t.Fatal("rejected or unchanged reload disturbed the active policy")
	}
}

func policyTestConnection(t *testing.T, c *Core, user string) net.Conn {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		_, _ = io.Copy(conn, conn)
	}()
	client, server := net.Pipe()
	t.Cleanup(func() { client.Close(); server.Close() })
	go c.GetInstance().policy.RouteConnectionEx(context.Background(), server, adapter.InboundContext{Inbound: "test", User: user, Source: M.ParseSocksaddr("192.0.2.10:1234"), Destination: M.SocksaddrFromNet(listener.Addr())}, nil)
	policyEcho(t, client)
	return client
}
func policyEcho(t *testing.T, conn net.Conn) {
	t.Helper()
	_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
	if _, err := conn.Write([]byte("ping")); err != nil {
		t.Fatal(err)
	}
	var response [4]byte
	if _, err := io.ReadFull(conn, response[:]); err != nil {
		t.Fatal(err)
	}
	if string(response[:]) != "ping" {
		t.Fatalf("echo: %q", response)
	}
	_ = conn.SetDeadline(time.Time{})
}
func policyDNSAnswer(t *testing.T, c *Core, want string) {
	t.Helper()
	query := new(mDNS.Msg)
	query.SetQuestion("reload.test.", mDNS.TypeA)
	d := &accessDNS{policy: c.GetInstance().policy}
	answer, err := d.Exchange(context.Background(), query, adapter.DNSQueryOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(answer.Answer) != 1 || answer.Answer[0].(*mDNS.A).A.String() != want {
		t.Fatalf("DNS: %v", answer)
	}
}

func TestPolicyDNSReloadPreservesBusinessConnections(t *testing.T) {
	c := policyTestCore(t)
	box := c.GetInstance()
	conn := policyTestConnection(t, c, "alice")
	policyDNSAnswer(t, c, "192.0.2.1")
	update, err := c.PreparePolicy(policyTestConfig("192.0.2.2", "5s"))
	if err != nil {
		t.Fatal(err)
	}
	defer update.Abort()
	policyDNSAnswer(t, c, "192.0.2.1") // preparation has no externally visible change
	if err := update.Commit(); err != nil {
		t.Fatal(err)
	}
	if c.GetInstance() != box {
		t.Fatal("policy update rebuilt core/access")
	}
	policyDNSAnswer(t, c, "192.0.2.2")
	policyEcho(t, conn)
}

func TestPolicyRejectsStaleCommit(t *testing.T) {
	for _, answer := range []string{"192.0.2.1", "192.0.2.3"} {
		t.Run(answer, func(t *testing.T) {
			c := policyTestCore(t)
			conn := policyTestConnection(t, c, "alice")
			stale, err := c.PreparePolicy(policyTestConfig(answer, "5s"))
			if err != nil {
				t.Fatal(err)
			}
			defer stale.Abort()
			active := policyTestConfig("192.0.2.2", "5s")
			next, err := c.PreparePolicy(active)
			if err != nil {
				t.Fatal(err)
			}
			defer next.Abort()
			if err := next.Commit(); err != nil {
				t.Fatal(err)
			}
			if err := stale.Commit(); err == nil || stale.Commit() != err {
				t.Fatal("stale policy commit must consistently fail")
			}
			if stale.runtime != nil && !stale.runtime.closed.Load() {
				t.Error("stale candidate leaked")
			}
			policyDNSAnswer(t, c, "192.0.2.2")
			policyEcho(t, conn)
			unchanged, err := c.PreparePolicy(active)
			if err != nil {
				t.Fatal(err)
			}
			defer unchanged.Abort()
			if unchanged.runtime != nil {
				t.Fatal("applied options disagree with the live policy")
			}
		})
	}
}

func TestPolicyProbeHistoryIsIsolated(t *testing.T) {
	c := policyTestCore(t)
	current := service.PtrFromContext[urltest.HistoryStorage](c.GetInstance().policy.current.runtime.ctx)
	current.StoreURLTestHistory("a", &adapter.URLTestHistory{Delay: 10})
	current.StoreURLTestHistory("b", &adapter.URLTestHistory{Delay: 20})
	update, err := c.PreparePolicy(policyTestConfig("192.0.2.2", "6s"))
	if err != nil {
		t.Fatal(err)
	}
	defer update.Abort()
	candidate := service.PtrFromContext[urltest.HistoryStorage](update.runtime.ctx)
	if candidate == current {
		t.Fatal("candidate shares active probe history and subscriptions")
	}
	if candidate.LoadURLTestHistory("a") != nil {
		t.Error("changed outbound inherited an old probe result")
	}
	if sample := candidate.LoadURLTestHistory("b"); sample == nil || sample.Delay != 20 {
		t.Error("unchanged outbound lost its probe result")
	}
	candidate.DeleteURLTestHistory("b")
	update.Abort()
	if current.LoadURLTestHistory("b") == nil {
		t.Fatal("abandoned reload changed active probe history")
	}
}

func TestPolicyProbeHistoryFollowsDetours(t *testing.T) {
	config := func(timeout string) []byte {
		return []byte(fmt.Sprintf(`{"log":{"level":"error"},"outbounds":[
			{"type":"socks","tag":"outer","server":"192.0.2.3","server_port":1080,"detour":"middle"},
			{"type":"socks","tag":"middle","server":"192.0.2.2","server_port":1080,"detour":"base"},
			{"type":"direct","tag":"base","connect_timeout":%q},
			{"type":"direct","tag":"other"}
		]}`, timeout))
	}
	c := NewCore()
	if err := c.Start(config("5s")); err != nil {
		t.Fatal(err)
	}
	defer c.Stop()
	active := service.PtrFromContext[urltest.HistoryStorage](c.GetInstance().policy.current.runtime.ctx)
	for _, tag := range []string{"outer", "middle", "base", "other"} {
		active.StoreURLTestHistory(tag, &adapter.URLTestHistory{Delay: 30})
	}
	update, err := c.PreparePolicy(config("6s"))
	if err != nil {
		t.Fatal(err)
	}
	defer update.Abort()
	candidate := service.PtrFromContext[urltest.HistoryStorage](update.runtime.ctx)
	for _, tag := range []string{"outer", "middle", "base"} {
		if !update.impact.matches(tag) || candidate.LoadURLTestHistory(tag) != nil {
			t.Errorf("changed path %q must invalidate both connections and probe history", tag)
		}
	}
	if update.impact.matches("other") || candidate.LoadURLTestHistory("other") == nil {
		t.Error("unrelated path lost connections or history")
	}
}

// A candidate's interface monitor can reset networking before publication.
// Exercise that callback directly so this also detects cross-generation
// ownership on machines with only a loopback interface.
func TestPolicyCandidateNetworkResetIsIsolated(t *testing.T) {
	c := policyTestCore(t)
	conn := policyTestConnection(t, c, "alice")
	for _, commit := range []bool{false, true} {
		update, err := c.PreparePolicy(policyTestConfig("192.0.2.2", "5s"))
		if err != nil {
			t.Fatal(err)
		}
		defer update.Abort()
		update.runtime.network.ResetNetwork(context.Background())
		policyEcho(t, conn)
		if commit {
			if err := update.Commit(); err != nil {
				t.Fatal(err)
			}
			fresh := policyTestConnection(t, c, "alice")
			update.runtime.network.ResetNetwork(context.Background())
			_ = fresh.SetReadDeadline(time.Now().Add(time.Second))
			if _, err := fresh.Read(make([]byte, 1)); err != io.EOF {
				t.Fatalf("network reset did not close its own generation: %v", err)
			}
		} else {
			update.Abort()
		}
		policyEcho(t, conn)
	}
}

func TestPolicyOutboundReloadClosesOnlyDependentConnections(t *testing.T) {
	c := policyTestCore(t)
	alice := policyTestConnection(t, c, "alice")
	bob := policyTestConnection(t, c, "bob")
	update, err := c.PreparePolicy(policyTestConfig("192.0.2.1", "6s"))
	if err != nil {
		t.Fatal(err)
	}
	defer update.Abort()
	if err := update.Commit(); err != nil {
		t.Fatal(err)
	}
	_ = alice.SetReadDeadline(time.Now().Add(time.Second))
	if _, err := alice.Read(make([]byte, 1)); err != io.EOF {
		t.Fatalf("old outbound connection was not closed: %v", err)
	}
	policyEcho(t, bob)
	policyEcho(t, policyTestConnection(t, c, "alice"))
}

func TestPolicyPreparationFailureAndAbortKeepCurrent(t *testing.T) {
	c := policyTestCore(t)
	conn := policyTestConnection(t, c, "alice")
	bad := strings.Replace(string(policyTestConfig("192.0.2.2", "5s")), `"final":"a"`, `"final":"missing"`, 1)
	if update, err := c.PreparePolicy([]byte(bad)); err == nil {
		update.Abort()
		t.Fatal("invalid default outbound accepted")
	}
	badRule := strings.Replace(string(policyTestConfig("192.0.2.2", "5s")), `"outbound":"b"`, `"outbound":"missing"`, 1)
	if update, err := c.PreparePolicy([]byte(badRule)); err == nil {
		update.Abort()
		t.Fatal("dangling route outbound accepted")
	}
	policyDNSAnswer(t, c, "192.0.2.1")
	policyEcho(t, conn)
	update, err := c.PreparePolicy(policyTestConfig("192.0.2.2", "5s"))
	if err != nil {
		t.Fatal(err)
	}
	update.Abort()
	update.Abort()
	policyDNSAnswer(t, c, "192.0.2.1")
	policyEcho(t, conn)
}

func TestPolicyRulesForceReconnectWithoutRebuildingCore(t *testing.T) {
	c := policyTestCore(t)
	box := c.GetInstance()
	conn := policyTestConnection(t, c, "alice")
	next := strings.Replace(string(policyTestConfig("192.0.2.1", "5s")), `"final":"a"`, `"final":"b"`, 1)
	update, err := c.PreparePolicy([]byte(next))
	if err != nil {
		t.Fatal(err)
	}
	defer update.Abort()
	if err := update.Commit(); err != nil {
		t.Fatal(err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(time.Second))
	if _, err := conn.Read(make([]byte, 1)); err != io.EOF {
		t.Fatalf("old rule connection was not closed: %v", err)
	}
	if box != c.GetInstance() {
		t.Fatal("access core replaced")
	}
	policyEcho(t, policyTestConnection(t, c, "alice"))
}

func TestPolicyAbortClosesCandidateScopeOnly(t *testing.T) {
	c := policyTestCore(t)
	conn := policyTestConnection(t, c, "alice")
	box := c.GetInstance()
	update, err := c.PreparePolicy(policyTestConfig("192.0.2.2", "5s"))
	if err != nil {
		t.Fatal(err)
	}
	scope := update.runtime.scope
	update.Abort()
	update.Abort()
	if scope.Context().Err() == nil || box.scope.Context().Err() != nil {
		t.Fatal("abort leaked the candidate scope or cancelled the access scope")
	}
	policyDNSAnswer(t, c, "192.0.2.1")
	policyEcho(t, conn)
}

func TestPolicyGlobalChangeRefusedWithoutDisconnect(t *testing.T) {
	c := policyTestCore(t)
	conn := policyTestConnection(t, c, "alice")
	raw := strings.Replace(string(policyTestConfig("192.0.2.2", "5s")), `"level":"error"`, `"level":"info"`, 1)
	if update, err := c.PreparePolicy([]byte(raw)); err == nil {
		update.Abort()
		t.Fatal("global settings changed during a policy update")
	}
	policyDNSAnswer(t, c, "192.0.2.1")
	policyEcho(t, conn)
}
