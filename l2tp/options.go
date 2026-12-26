package l2tp

import (
	"cmp"
	"context"
	"fmt"
	"net"
	"net/netip"

	"example.com/l2tp-server/internal/ppp"

	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/adapter/inbound"
	"github.com/sagernet/sing-box/log"
)

const Type = "l2tp"

type User struct {
	Name     string `json:"name"`
	Password string `json:"password"`
}

type Options struct {
	Listen     string         `json:"listen,omitempty"`
	ListenPort uint16         `json:"listen_port,omitempty"`
	PublicIP   string         `json:"public_ip"`
	PSK        string         `json:"psk"`
	Pool       string         `json:"pool,omitempty"`
	Users      []User         `json:"users,omitempty"`
	Limits     ResourceLimits `json:"limits,omitempty"`
}

func (u User) validate() error {
	if err := ppp.ValidateMSCHAPUsername(u.Name); err != nil {
		return err
	}
	if u.Password == "" {
		return fmt.Errorf("l2tp: password is required")
	}
	return nil
}

// Both entry points validate the same network settings before binding UDP.
func parseServerNetwork(listen, public string, port int, pool string) (net.IP, net.IP, error) {
	local, err := netip.ParseAddr(listen)
	if err != nil || !local.Is4() || local.IsMulticast() {
		return nil, nil, fmt.Errorf("l2tp: listen must be an IPv4 address")
	}
	addr, err := netip.ParseAddr(public)
	if err != nil || !addr.Is4() || addr.IsUnspecified() || addr.IsMulticast() {
		return nil, nil, fmt.Errorf("l2tp: public_ip must be a concrete IPv4 address")
	}
	if port < 1 || port > 65535 {
		return nil, nil, fmt.Errorf("l2tp: invalid listen port %d", port)
	}
	if port == nattPort {
		return nil, nil, fmt.Errorf("l2tp: IKE port conflicts with NAT-T port %d", nattPort)
	}
	p, err := netip.ParsePrefix(pool)
	if err != nil || !p.Addr().Is4() || p.Bits() < 16 || p.Bits() > 29 || p != p.Masked() || !p.Addr().IsPrivate() {
		return nil, nil, fmt.Errorf("l2tp: pool must be a canonical private IPv4 /16 through /29 subnet")
	}
	return local.AsSlice(), addr.AsSlice(), nil
}

func (o *Options) validate() error {
	o.Listen = cmp.Or(o.Listen, "0.0.0.0")
	o.ListenPort = cmp.Or(o.ListenPort, defaultPort)
	o.Pool = cmp.Or(o.Pool, defaultPool)
	if _, _, err := parseServerNetwork(o.Listen, o.PublicIP, int(o.ListenPort), o.Pool); err != nil {
		return err
	}
	if o.PSK == "" {
		return fmt.Errorf("l2tp: PSK is required")
	}
	if len(o.Users) == 0 {
		return fmt.Errorf("l2tp: at least one user is required")
	}
	names := make(map[string]bool)
	for _, u := range o.Users {
		if err := u.validate(); err != nil {
			return err
		}
		if names[u.Name] {
			return fmt.Errorf("l2tp: duplicate username")
		}
		names[u.Name] = true
	}
	if err := o.Limits.validate(); err != nil {
		return err
	}
	return nil
}

func RegisterInbound(registry *inbound.Registry) {
	inbound.Register[Options](registry, Type, func(ctx context.Context, router adapter.Router, logger log.ContextLogger, tag string, options Options) (adapter.Inbound, error) {
		if err := options.validate(); err != nil {
			return nil, err
		}
		return newInbound(ctx, router, logger, tag, options)
	})
}
