package ingest

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"
)

// ErrSSRFBlocked is returned whenever an outbound URL resolves to a forbidden or private IP.
var ErrSSRFBlocked = errors.New("outbound request blocked by SSRF policy")

var blockedPrefixes = mustParsePrefixes([]string{
	"0.0.0.0/8",       // RFC1122 unspecified / "this" network
	"10.0.0.0/8",      // RFC1918 private
	"100.64.0.0/10",   // RFC6598 CGNAT
	"127.0.0.0/8",     // Loopback
	"169.254.0.0/16",  // Link-local & cloud metadata (169.254.169.254)
	"172.16.0.0/12",   // RFC1918 private
	"192.0.0.0/24",    // IETF protocol assignments
	"192.0.2.0/24",    // TEST-NET-1
	"192.168.0.0/16",  // RFC1918 private
	"198.18.0.0/15",   // Benchmarking
	"198.51.100.0/24", // TEST-NET-2
	"203.0.113.0/24",  // TEST-NET-3
	"224.0.0.0/4",     // Multicast
	"240.0.0.0/4",     // Reserved / broadcast
	"::/128",          // IPv6 unspecified
	"::1/128",         // IPv6 loopback
	"fc00::/7",        // IPv6 ULA private
	"fe80::/10",       // IPv6 link-local
	"ff00::/8",        // IPv6 multicast
	"2001:db8::/32",   // IPv6 documentation
})

func mustParsePrefixes(cidrs []string) []netip.Prefix {
	out := make([]netip.Prefix, 0, len(cidrs))
	for _, c := range cidrs {
		out = append(out, netip.MustParsePrefix(c))
	}
	return out
}

// IsBlockedIP returns true if ip belongs to loopback, private, link-local/metadata, ULA, or reserved space.
func IsBlockedIP(ip net.IP) bool {
	if ip == nil {
		return true
	}
	addr, ok := netip.AddrFromSlice(ip)
	if !ok {
		return true
	}
	// Normalize IPv4-mapped IPv6 addresses (e.g. ::ffff:127.0.0.1, ::ffff:169.254.169.254).
	addr = addr.Unmap()
	if !addr.IsValid() || addr.IsLoopback() || addr.IsPrivate() ||
		addr.IsLinkLocalUnicast() || addr.IsLinkLocalMulticast() ||
		addr.IsMulticast() || addr.IsUnspecified() {
		return true
	}
	for _, p := range blockedPrefixes {
		if p.Contains(addr) {
			return true
		}
	}
	return false
}

// ValidateOutboundURL checks scheme and host syntax before dialing.
func ValidateOutboundURL(rawURL string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return nil, fmt.Errorf("invalid url: %w", err)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return nil, fmt.Errorf("%w: disallowed scheme %q", ErrSSRFBlocked, u.Scheme)
	}
	host := u.Hostname()
	if host == "" {
		return nil, fmt.Errorf("%w: empty hostname", ErrSSRFBlocked)
	}
	if strings.EqualFold(host, "localhost") || strings.HasSuffix(strings.ToLower(host), ".localhost") {
		return nil, fmt.Errorf("%w: localhost forbidden", ErrSSRFBlocked)
	}
	if ip := net.ParseIP(host); ip != nil && IsBlockedIP(ip) {
		return nil, fmt.Errorf("%w: blocked literal IP %s", ErrSSRFBlocked, ip.String())
	}
	return u, nil
}

// NewSSRFSafeHTTPClient builds an http.Client enforcing dual-layer SSRF checks:
//  1. Custom DialContext resolves DNS and rejects ALL private/loopback/metadata IPs, then dials the verified IP.
//  2. CheckRedirect re-validates every redirect target scheme/host/IP and caps redirect chains at 5 hops.
func NewSSRFSafeHTTPClient(timeout time.Duration) *http.Client {
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	dialer := &net.Dialer{
		Timeout:   5 * time.Second,
		KeepAlive: 30 * time.Second,
	}
	transport := &http.Transport{
		Proxy:                 nil, // Never bypass SSRF policy through ambient proxy settings
		MaxIdleConns:          32,
		IdleConnTimeout:       30 * time.Second,
		TLSHandshakeTimeout:   5 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, fmt.Errorf("%w: invalid address %q", ErrSSRFBlocked, addr)
			}
			if ip := net.ParseIP(host); ip != nil {
				if IsBlockedIP(ip) {
					return nil, fmt.Errorf("%w: blocked IP %s", ErrSSRFBlocked, ip.String())
				}
				return dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
			}

			resolved, err := net.DefaultResolver.LookupIPAddr(ctx, host)
			if err != nil {
				return nil, fmt.Errorf("resolve host %q: %w", host, err)
			}
			if len(resolved) == 0 {
				return nil, fmt.Errorf("%w: host %q resolved to no IPs", ErrSSRFBlocked, host)
			}
			for _, ipAddr := range resolved {
				if IsBlockedIP(ipAddr.IP) {
					return nil, fmt.Errorf("%w: host %q resolved to blocked IP %s", ErrSSRFBlocked, host, ipAddr.IP.String())
				}
			}
			// Dial the validated IP directly to eliminate DNS-rebinding TOCTOU windows.
			return dialer.DialContext(ctx, network, net.JoinHostPort(resolved[0].IP.String(), port))
		},
	}

	return &http.Client{
		Timeout:   timeout,
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return fmt.Errorf("%w: too many redirects", ErrSSRFBlocked)
			}
			if _, err := ValidateOutboundURL(req.URL.String()); err != nil {
				return err
			}
			return nil
		},
	}
}
