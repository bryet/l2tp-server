package runtime

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"reflect"
	"sync"

	"github.com/sagernet/sing-box/option"
)

// PolicyUpdate prepares a replacement policy while the previous generation
// serves traffic. Abort releases prepared resources when it is not committed.
type PolicyUpdate struct {
	box       *Box
	base      *policyGeneration
	runtime   *policyRuntime
	options   option.Options
	impact    policyImpact
	once      sync.Once
	commitErr error
}

func (u *PolicyUpdate) Abort() {
	u.once.Do(func() {
		u.commitErr = net.ErrClosed
		if u.runtime != nil {
			u.runtime.close()
		}
	})
}

func (u *PolicyUpdate) Commit() error {
	u.once.Do(func() {
		u.commitErr = u.publish()
		if u.commitErr != nil && u.runtime != nil {
			u.runtime.close()
		}
	})
	return u.commitErr
}

// The invalidation set and even the decision to skip a rebuild are only
// valid for the generation that was read during preparation.
func (u *PolicyUpdate) publish() error {
	r := u.box.policy
	r.mu.Lock()
	if r.stopped {
		r.mu.Unlock()
		return net.ErrClosed
	}
	if r.current != u.base {
		r.mu.Unlock()
		return fmt.Errorf("policy changed during preparation, reload again")
	}
	u.box.applied = u.options
	if u.runtime == nil {
		r.mu.Unlock()
		return nil
	}
	previous := append([]*policyGeneration(nil), r.all...)
	g := u.runtime.generation
	r.current = g
	r.all = append(r.all, g)
	r.mu.Unlock()

	// Earlier DNS-only updates may still hold affected connections. Retirement
	// can run callbacks and wait for I/O, so it must stay outside the lock.
	for _, old := range previous {
		old.retire(u.impact)
	}
	r.mu.Lock()
	live := r.all[:0]
	for _, old := range r.all {
		old.mu.Lock()
		keep := !old.runtime.closed.Load()
		old.mu.Unlock()
		if keep {
			live = append(live, old)
		}
	}
	clear(r.all[len(live):])
	r.all = live
	r.mu.Unlock()
	return nil
}

func (c *Core) PreparePolicy(raw []byte) (*PolicyUpdate, error) {
	b, err := c.running()
	if err != nil {
		return nil, err
	}
	options, err := c.decodeOptions(raw)
	if err != nil {
		return nil, err
	}
	b.policy.mu.Lock()
	generation := b.policy.acquireLocked()
	applied := b.applied
	b.policy.mu.Unlock()
	if generation == nil {
		return nil, net.ErrClosed
	}
	defer generation.release()
	current := generation.runtime
	// There is no separate panel transaction to apply access changes in the
	// standalone server. Never report a new PSK or user list as live on reload.
	if !sameOptions(applied.Inbounds, options.Inbounds) || !sameOptions(applied.Endpoints, options.Endpoints) || !sameOptions(applied.Services, options.Services) {
		return nil, fmt.Errorf("changes to inbounds, credentials, endpoints or services require restarting the server")
	}
	if !sameOptions(policyBase(applied), policyBase(options)) {
		return nil, fmt.Errorf("changes to global settings require stopping the core before saving; current dial-up sessions are unchanged")
	}
	update := &PolicyUpdate{box: b, base: generation, options: options}
	if sameOptions(applied.Route, options.Route) && sameOptions(applied.DNS, options.DNS) && sameOptions(applied.Outbounds, options.Outbounds) && sameOptions(applied.HTTPClients, options.HTTPClients) {
		return update, nil
	}
	// These services hold native manager references outside the routing entry.
	// Refuse an incomplete reload instead of claiming it applied or redialling.
	if len(options.Endpoints) != 0 || len(options.Services) != 0 || len(options.CertificateProviders) != 0 || (options.Experimental != nil && (options.Experimental.ClashAPI != nil || options.Experimental.V2RayAPI != nil)) {
		return nil, fmt.Errorf("policy hot reload is not supported with endpoints, core services or certificate providers; stop the core before saving")
	}
	if options.NTP != nil && options.NTP.Enabled {
		return nil, fmt.Errorf("policy hot reload is not supported with NTP enabled; stop the core before saving")
	}
	if options.Experimental != nil && options.Experimental.CacheFile != nil && options.Experimental.CacheFile.Enabled {
		return nil, fmt.Errorf("policy hot reload is not supported with persistent core cache enabled; stop the core before saving")
	}
	// Native inbound dialers (Reality/ShadowTLS detours, TLS DNS resolvers)
	// capture managers at construction and are not routed by policyRouter.
	// Reject incomplete reloads rather than leaving them on retired resources.
	for _, inbound := range applied.Inbounds {
		if err := validateInboundPolicyReferences(c.ctx, inbound); err != nil {
			return nil, err
		}
	}
	for _, inbound := range options.Inbounds {
		if err := validateInboundPolicyReferences(c.ctx, inbound); err != nil {
			return nil, err
		}
	}
	for _, inbound := range b.inbound.Inbounds() {
		if inbound.Type() == "tun" {
			return nil, fmt.Errorf("policy hot reload is not supported with TUN inbounds; stop the core before saving")
		}
	}
	changed := changedOutboundTags(applied.Outbounds, options.Outbounds)
	p, err := b.preparePolicy(options, current, changed)
	if err != nil {
		return nil, fmt.Errorf("prepare policy (current configuration remains running): %w", err)
	}
	update.runtime = p
	if !sameOptions(applied.Route, options.Route) || !sameOptions(applied.HTTPClients, options.HTTPClients) {
		// A route rule may depend on sniffed data, DNS answers or a remote
		// rule-set. Re-evaluating stored metadata would invent another router.
		update.impact.all = true
	} else {
		update.impact.tags = changed
	}
	return update, nil
}

// validateInboundPolicyReferences detects native dialers that bypass the
// stable policy entry. Keep such configurations running, but require an
// explicit core stop before replacing the managers they captured.
func validateInboundPolicyReferences(ctx context.Context, inbound option.Inbound) error {
	raw, err := inbound.MarshalJSONContext(ctx)
	if err != nil {
		return err
	}
	var fields map[string]any
	if err = json.Unmarshal(raw, &fields); err != nil {
		return err
	}
	// The top-level listen detour references another inbound, not an outbound
	// manager. Only nested handshake/dialer detours are policy references.
	delete(fields, "detour")
	var captured func(any) bool
	captured = func(value any) bool {
		switch value := value.(type) {
		case map[string]any:
			for key, field := range value {
				if key == "detour" {
					if tag, ok := field.(string); ok && tag != "" {
						return true
					}
				}
				if key == "domain_resolver" || key == "certificate_provider" {
					if field != nil {
						return true
					}
				}
				if captured(field) {
					return true
				}
			}
		case []any:
			for _, field := range value {
				if captured(field) {
					return true
				}
			}
		}
		return false
	}
	if captured(fields) {
		return fmt.Errorf("policy hot reload is not supported with native inbound policy references on %q; stop the core before saving", inbound.Tag)
	}
	return nil
}

func policyBase(o option.Options) option.Options {
	o.RawMessage, o.CommentsSet = nil, nil
	o.DNS, o.Route, o.Outbounds, o.HTTPClients = nil, nil, nil, nil
	o.Inbounds, o.Endpoints, o.Services = nil, nil, nil
	return o
}

func sameOptions(a, b any) bool {
	// Protocol Options fields are json:"-" and use context-aware marshalers.
	// Compare decoded values, never encoding/json's incomplete representation.
	return reflect.DeepEqual(a, b)
}

func changedOutboundTags(before, after []option.Outbound) map[string]bool {
	previous := make(map[string]option.Outbound, len(before))
	changed := make(map[string]bool)
	for i, outbound := range before {
		tag := outbound.Tag
		if tag == "" {
			tag = fmt.Sprint(i)
		}
		previous[tag] = outbound
	}
	for i, outbound := range after {
		tag := outbound.Tag
		if tag == "" {
			tag = fmt.Sprint(i)
		}
		old, found := previous[tag]
		if !found || !sameOptions(old, outbound) {
			changed[tag] = true
		}
		delete(previous, tag)
	}
	for tag := range previous {
		changed[tag] = true
	}
	return changed
}

// Include direct and transitive users of each changed detour, even when a
// dependency only exists in the old graph. Visit each affected tag once.
func includeDependentOutbounds(changed map[string]bool, current, next *policyRuntime) {
	if previous := current.outbound.Default(); previous != nil && previous.Tag() != next.outbound.Default().Tag() {
		changed[previous.Tag()] = true
	}
	if len(changed) == 0 {
		return
	}
	dependents := make(map[string][]string)
	for _, policy := range []*policyRuntime{current, next} {
		for _, outbound := range policy.outbound.Outbounds() {
			for _, dependency := range outbound.Dependencies() {
				dependents[dependency] = append(dependents[dependency], outbound.Tag())
			}
		}
	}
	queue := make([]string, 0, len(changed))
	for tag := range changed {
		queue = append(queue, tag)
	}
	for i := 0; i < len(queue); i++ {
		for _, tag := range dependents[queue[i]] {
			if !changed[tag] {
				changed[tag] = true
				queue = append(queue, tag)
			}
		}
	}
}
