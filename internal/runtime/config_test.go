package runtime

import (
	"strings"
	"testing"
)

func TestConfigRejectsTrailingData(t *testing.T) {
	for _, suffix := range []string{"\n{}", " garbage", "\n{"} {
		t.Run(suffix, func(t *testing.T) {
			raw := append(policyTestConfig("192.0.2.2", "5s"), suffix...)
			c := NewCore()
			defer c.Stop()
			if err := c.Start(raw); err == nil {
				t.Error("started with trailing data")
			}
			live := policyTestCore(t)
			if update, err := live.PreparePolicy(raw); err == nil {
				update.Abort()
				t.Error("prepared a policy with trailing data")
			}
			policyDNSAnswer(t, live, "192.0.2.1")
		})
	}
}

func TestConfigAcceptsCommentsAndWhitespace(t *testing.T) {
	c := NewCore()
	defer c.Stop()
	config := func(answer string) []byte {
		return []byte("// local policy\n" + string(policyTestConfig(answer, "5s")) + "\n/* end */\n")
	}
	if err := c.Start(config("192.0.2.1")); err != nil {
		t.Fatal(err)
	}
	update, err := c.PreparePolicy(config("192.0.2.2"))
	if err != nil {
		t.Fatal(err)
	}
	defer update.Abort()
	if err := update.Commit(); err != nil {
		t.Fatal(err)
	}
	policyDNSAnswer(t, c, "192.0.2.2")
}

func TestConfigRejectsMissingRouteOutboundAtStartup(t *testing.T) {
	c := NewCore()
	defer c.Stop()
	raw := string(policyTestConfig("192.0.2.1", "5s"))
	bad := strings.Replace(raw, `"outbound":"b"`, `"outbound":"missing"`, 1)
	if err := c.Start([]byte(bad)); err == nil || !strings.Contains(err.Error(), "missing") {
		t.Fatalf("start with missing rule target: %v", err)
	}
	if c.GetInstance() != nil || c.IsRunning() {
		t.Fatal("published a box with a missing rule target")
	}
	if err := c.Start([]byte(raw)); err != nil {
		t.Fatalf("retry with corrected rule: %v", err)
	}
}
