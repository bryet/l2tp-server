package l2tp

import (
	"net"
	"strings"
	"testing"
)

func TestConfigValidate(t *testing.T) {
	base := Config{Server: "s", PSK: "k", Username: "u", Password: "p"}
	if err := base.validate(); err != nil {
		t.Fatalf("valid config rejected: %v", err)
	}
	for name, mut := range map[string]func(*Config){
		"no server":   func(c *Config) { c.Server = "" },
		"no psk":      func(c *Config) { c.PSK = "" },
		"no user":     func(c *Config) { c.Username = "" },
		"no password": func(c *Config) { c.Password = "" },
	} {
		c := base
		mut(&c)
		if err := c.validate(); err == nil {
			t.Errorf("%s: expected a validation error", name)
		}
	}
}

func TestMSCHAPUsernameLimit(t *testing.T) {
	limit := strings.Repeat("é", 128)
	for _, name := range []string{limit, limit + "x"} {
		client := Config{Server: "s", PSK: "k", Username: name, Password: "p"}
		inbound := Options{PublicIP: "192.0.2.1", PSK: "k", Users: []User{{Name: name, Password: "p"}}}
		wantOK := name == limit
		if err := client.validate(); (err == nil) != wantOK {
			t.Errorf("client username of %d bytes: %v", len(name), err)
		}
		if err := inbound.validate(); (err == nil) != wantOK {
			t.Errorf("inbound username of %d bytes: %v", len(name), err)
		}
	}
	// The direct server API must reject the account before checking the
	// wildcard listener's missing public IP or opening any sockets.
	cfg := ServerConfig{PSK: "k", Users: map[string]string{limit + "x": "p"}}
	if _, err := NewServer(cfg); err == nil || !strings.Contains(err.Error(), "username") {
		t.Fatalf("direct server accepted an oversized username: %v", err)
	}
}

func TestParseOptions(t *testing.T) {
	d, err := parseOptions(map[string]string{
		OptServer: "vpn.example.com", OptPSK: "k", OptUser: "u", OptPassword: "p",
		OptPort: "4500", OptDNS: "1.1.1.1, 8.8.8.8",
	})
	if err != nil {
		t.Fatal(err)
	}
	cfg := d.(dialer).cfg
	if cfg.Port != 4500 {
		t.Errorf("Port = %d, want 4500", cfg.Port)
	}
	if len(cfg.DNS) != 2 || !cfg.DNS[1].Equal(net.IPv4(8, 8, 8, 8)) {
		t.Errorf("DNS = %v, want [1.1.1.1 8.8.8.8]", cfg.DNS)
	}
	if _, err := parseOptions(map[string]string{OptServer: "s", OptPort: "nope"}); err == nil {
		t.Error("parseOptions accepted a non-numeric port")
	}
}

func TestParseIPListDropsJunk(t *testing.T) {
	got := parseIPList("1.1.1.1,,not-an-ip 9.9.9.9")
	if len(got) != 2 || !got[0].Equal(net.IPv4(1, 1, 1, 1)) || !got[1].Equal(net.IPv4(9, 9, 9, 9)) {
		t.Errorf("parseIPList = %v, want [1.1.1.1 9.9.9.9]", got)
	}
}

// A server with no PSK or no users cannot authenticate anyone, so NewServer must
// reject it before it opens a TUN or binds a socket.
func TestNewServerRequiresPSKAndUsers(t *testing.T) {
	if _, err := NewServer(ServerConfig{Users: map[string]string{"a": "b"}}); err == nil {
		t.Error("expected an error for a missing PSK")
	}
	if _, err := NewServer(ServerConfig{PSK: "k"}); err == nil {
		t.Error("expected an error for no configured users")
	}
}

func TestServerValidationBeforeBind(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*ServerConfig)
		want   string
	}{
		{"password", func(c *ServerConfig) { c.Users["alice"] = "" }, "password"},
		{"pool", func(c *ServerConfig) { c.Pool = "10.0.0.1/24" }, "pool"},
		{"listen", func(c *ServerConfig) { c.ListenIP = "not-an-ip" }, "listen"},
		{"mapped IPv6", func(c *ServerConfig) { c.ListenIP = "::ffff:127.0.0.1" }, "listen"},
		{"wildcard without public IP", func(c *ServerConfig) { c.ListenIP = "" }, "public_ip"},
		{"multicast public IP", func(c *ServerConfig) { c.PublicIP = "224.0.0.1" }, "public_ip"},
		{"negative port", func(c *ServerConfig) { c.Port = -1 }, "invalid listen port"},
		{"large port", func(c *ServerConfig) { c.Port = 65536 }, "invalid listen port"},
		{"NAT-T port", func(c *ServerConfig) { c.Port = 4500 }, "NAT-T"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := ServerConfig{ListenIP: "127.0.0.1", PSK: "test", Users: map[string]string{"alice": "test"}}
			tc.change(&cfg)
			srv, err := NewServer(cfg)
			if srv != nil {
				_ = srv.Close()
			}
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("NewServer returned %v, want validation error containing %q", err, tc.want)
			}
		})
	}
}
