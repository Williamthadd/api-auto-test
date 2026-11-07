// Package guard keeps load tests away from internal infrastructure (SSRF).
//
// Two layers enforce the same CIDR list:
//
//  1. Before a run is queued, CheckURL resolves the target host and rejects
//     it if any address is blocked (fast feedback with a clear reason).
//  2. The same CIDRs are passed to k6 as --blacklist-ip, which k6 enforces at
//     connect time for every request, every redirect hop and every DNS
//     answer. That makes DNS rebinding and open redirects ineffective.
//
// With ALLOW_PRIVATE_TARGETS=true (the development default) nothing is
// blocked, so the local testbed is reachable.
package guard

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"strings"
	"time"
)

// DefaultBlocked are non-public ranges: loopback, link-local (incl. cloud
// metadata 169.254.169.254), private, CGNAT, unspecified, multicast,
// benchmarking and reserved space, for IPv4 and IPv6.
var DefaultBlocked = []string{
	"0.0.0.0/8",
	"10.0.0.0/8",
	"100.64.0.0/10",
	"127.0.0.0/8",
	"169.254.0.0/16",
	"172.16.0.0/12",
	"192.0.0.0/24",
	"192.168.0.0/16",
	"198.18.0.0/15",
	"224.0.0.0/4",
	"240.0.0.0/4",
	"::/128",
	"::1/128",
	"fc00::/7",
	"fe80::/10",
	"ff00::/8",
	"64:ff9b::/96", // NAT64 can embed private IPv4
}

// ErrBlocked is returned (wrapped in a *BlockedError) for forbidden targets.
var ErrBlocked = errors.New("target blocked")

// BlockedError explains why a target was refused. Its message is safe to
// show to the user.
type BlockedError struct {
	Host   string
	Reason string
}

func (e *BlockedError) Error() string {
	return fmt.Sprintf("target %s is not allowed: %s", e.Host, e.Reason)
}

// Is makes errors.Is(err, ErrBlocked) true.
func (e *BlockedError) Is(target error) bool { return target == ErrBlocked }

// Resolver is the subset of *net.Resolver the guard uses (fakes in tests).
type Resolver interface {
	LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error)
}

// Guard decides whether a target host may be load-tested.
type Guard struct {
	allowPrivate bool
	blocked      []netip.Prefix
	resolver     Resolver
}

// New builds a guard. extra adds CIDRs (e.g. cluster networks) to DefaultBlocked.
func New(allowPrivate bool, extra []string, resolver Resolver) (*Guard, error) {
	if resolver == nil {
		resolver = net.DefaultResolver
	}
	g := &Guard{allowPrivate: allowPrivate, resolver: resolver}
	for _, c := range append(append([]string{}, DefaultBlocked...), extra...) {
		p, err := netip.ParsePrefix(strings.TrimSpace(c))
		if err != nil {
			return nil, fmt.Errorf("guard: invalid CIDR %q: %w", c, err)
		}
		g.blocked = append(g.blocked, p.Masked())
	}
	return g, nil
}

// AllowPrivate reports whether private targets are permitted.
func (g *Guard) AllowPrivate() bool { return g.allowPrivate }

// BlockedCIDRs returns the CIDRs to pass to k6 --blacklist-ip (empty when
// private targets are allowed).
func (g *Guard) BlockedCIDRs() []string {
	if g.allowPrivate {
		return nil
	}
	out := make([]string, len(g.blocked))
	for i, p := range g.blocked {
		out[i] = p.String()
	}
	return out
}

func (g *Guard) blockedAddr(a netip.Addr) (netip.Prefix, bool) {
	a = a.Unmap()
	for _, p := range g.blocked {
		if p.Contains(a) {
			return p, true
		}
	}
	return netip.Prefix{}, false
}

// CheckURL validates an absolute URL's scheme and host and returns the
// lowercase host name.
func (g *Guard) CheckURL(ctx context.Context, raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" {
		return "", &BlockedError{Host: raw, Reason: "not an absolute URL"}
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https", "ws", "wss":
	default:
		return "", &BlockedError{Host: u.Hostname(), Reason: "scheme must be http, https, ws or wss"}
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	return host, g.CheckHost(ctx, host)
}

// CheckHost resolves host and fails if any of its addresses is blocked.
func (g *Guard) CheckHost(ctx context.Context, host string) error {
	if g.allowPrivate {
		return nil
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		if p, bad := g.blockedAddr(ip); bad {
			return &BlockedError{Host: host, Reason: fmt.Sprintf("address is in the blocked range %s", p)}
		}
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	addrs, err := g.resolver.LookupNetIP(ctx, "ip", host)
	if err != nil || len(addrs) == 0 {
		return &BlockedError{Host: host, Reason: "host name does not resolve"}
	}
	for _, a := range addrs {
		if p, bad := g.blockedAddr(a); bad {
			return &BlockedError{Host: host, Reason: fmt.Sprintf("resolves to %s, which is in the blocked range %s", a.Unmap(), p)}
		}
	}
	return nil
}
