package guard

import (
	"context"
	"errors"
	"net/netip"
	"slices"
	"testing"
)

type fakeResolver map[string][]string

func (f fakeResolver) LookupNetIP(_ context.Context, _, host string) ([]netip.Addr, error) {
	ips, ok := f[host]
	if !ok {
		return nil, errors.New("no such host")
	}
	out := make([]netip.Addr, len(ips))
	for i, s := range ips {
		out[i] = netip.MustParseAddr(s)
	}
	return out, nil
}

func TestCheckURL(t *testing.T) {
	res := fakeResolver{
		"api.example.com":   {"93.184.216.34"},
		"internal.corp":     {"10.1.2.3"},
		"rebind.example":    {"93.184.216.34", "127.0.0.1"}, // any blocked answer fails
		"v6.example":        {"2606:2800:220:1:248:1893:25c8:1946"},
		"v6local.example":   {"fd00::1"},
		"metadata.example":  {"169.254.169.254"},
		"mapped.example":    {"::ffff:192.168.1.1"},
		"cluster.svc.local": {"10.96.0.10"},
	}
	strict, err := New(false, []string{"203.0.113.0/24"}, res)
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		url     string
		host    string
		blocked bool
	}{
		{"https://api.example.com/users", "api.example.com", false},
		{"https://API.example.com./x", "api.example.com", false},
		{"wss://v6.example/socket", "v6.example", false},
		{"http://169.254.169.254/latest/meta-data", "169.254.169.254", true},
		{"http://metadata.example/", "metadata.example", true},
		{"http://127.0.0.1:8090/echo", "127.0.0.1", true},
		{"http://localhost/", "localhost", true}, // does not resolve in the fake → blocked
		{"http://[::1]/", "::1", true},
		{"http://[::ffff:127.0.0.1]/", "::ffff:127.0.0.1", true},
		{"http://internal.corp/", "internal.corp", true},
		{"http://rebind.example/", "rebind.example", true},
		{"http://v6local.example/", "v6local.example", true},
		{"http://mapped.example/", "mapped.example", true},
		{"http://cluster.svc.local/", "cluster.svc.local", true},
		{"http://203.0.113.5/", "203.0.113.5", true}, // extra CIDR
		{"http://0.0.0.0/", "0.0.0.0", true},
		{"ftp://api.example.com/", "", true},
		{"/relative", "", true},
	}
	for _, tt := range tests {
		t.Run(tt.url, func(t *testing.T) {
			host, err := strict.CheckURL(context.Background(), tt.url)
			if tt.blocked != (err != nil) {
				t.Fatalf("CheckURL(%q) err = %v, blocked want %v", tt.url, err, tt.blocked)
			}
			if err != nil {
				var be *BlockedError
				if !errors.Is(err, ErrBlocked) || !errors.As(err, &be) || be.Reason == "" {
					t.Errorf("error %v is not a BlockedError", err)
				}
				return
			}
			if host != tt.host {
				t.Errorf("host = %q, want %q", host, tt.host)
			}
		})
	}
}

func TestAllowPrivate(t *testing.T) {
	g, err := New(true, nil, fakeResolver{})
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range []string{"http://127.0.0.1:8090/", "http://169.254.169.254/", "http://unresolvable.invalid/"} {
		if _, err := g.CheckURL(context.Background(), u); err != nil {
			t.Errorf("%s blocked with private targets allowed: %v", u, err)
		}
	}
	if len(g.BlockedCIDRs()) != 0 {
		t.Error("no CIDRs should be passed to k6 when private targets are allowed")
	}
}

func TestBlockedCIDRs(t *testing.T) {
	g, err := New(false, []string{" 10.96.0.0/12 "}, nil)
	if err != nil {
		t.Fatal(err)
	}
	cidrs := g.BlockedCIDRs()
	for _, want := range []string{"169.254.0.0/16", "127.0.0.0/8", "fe80::/10", "10.96.0.0/12"} {
		if !slices.Contains(cidrs, want) {
			t.Errorf("BlockedCIDRs missing %s: %v", want, cidrs)
		}
	}
	if _, err := New(false, []string{"not-a-cidr"}, nil); err == nil {
		t.Error("invalid CIDR accepted")
	}
}
