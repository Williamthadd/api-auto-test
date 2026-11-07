package domain

import (
	"net/netip"
	"strings"
	"time"

	"golang.org/x/net/idna"
)

// Allowlist verification methods.
const (
	VerifyDNSTXT      = "dns_txt"
	VerifyHTTPFile    = "http_file"
	VerifyManualAdmin = "manual_admin"
)

// AllowlistEntry is a target host a workspace may load-test once verified.
// VerifyToken is not secret: the owner publishes it in DNS or on the host.
type AllowlistEntry struct {
	ID           uint64     `json:"id"`
	Host         string     `json:"host"`
	VerifyMethod string     `json:"verifyMethod"`
	VerifyToken  string     `json:"verifyToken"`
	Verified     bool       `json:"verified"`
	VerifiedAt   *time.Time `json:"verifiedAt"`
	CreatedAt    time.Time  `json:"createdAt"`
}

var hostProfile = idna.New(idna.MapForLookup(), idna.Transitional(false), idna.StrictDomainName(true), idna.VerifyDNSLength(true))

// NormalizeHost canonicalizes an allowlist host: lowercase ASCII (punycode),
// no trailing dot. IP literals are allowed; schemes, ports, paths and
// wildcards are rejected.
func NormalizeHost(raw string) (string, error) {
	h := strings.TrimSpace(raw)
	if h == "" {
		return "", Invalid("host", "is required")
	}
	if strings.Contains(h, "://") || strings.ContainsAny(h, "/?#@ *") {
		return "", Invalid("host", "must be a bare host name such as api.example.com (no scheme, path or wildcard)")
	}
	if strings.HasPrefix(h, "[") && strings.HasSuffix(h, "]") {
		h = h[1 : len(h)-1]
	}
	if ip, err := netip.ParseAddr(h); err == nil {
		if ip.Zone() != "" {
			return "", Invalid("host", "must not include an IPv6 zone")
		}
		return ip.Unmap().String(), nil
	}
	if strings.Contains(h, ":") {
		return "", Invalid("host", "must not include a port")
	}
	h = strings.TrimSuffix(h, ".")
	ascii, err := hostProfile.ToASCII(h)
	if err != nil || ascii == "" || !strings.Contains(ascii, ".") && ascii != "localhost" {
		return "", Invalid("host", "is not a valid host name")
	}
	return strings.ToLower(ascii), nil
}
