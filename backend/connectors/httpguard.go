package connectors

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"time"
)

const outboundDialTimeout = 10 * time.Second

// newOutboundClient returns the HTTP client used by connectors that make
// outbound requests. The guarded dialer refuses to connect to loopback,
// private, link-local and other non-public addresses so a user cannot make the
// server reach internal services (SSRF). Redirects are followed through the
// same transport, so every hop is subject to the same check.
func newOutboundClient(allowPrivateTargets bool) *http.Client {
	return &http.Client{
		Timeout: 15 * time.Second,
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
				return guardDialContext(ctx, network, address, allowPrivateTargets)
			},
			TLSHandshakeTimeout:   outboundDialTimeout,
			ResponseHeaderTimeout: 15 * time.Second,
		},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return fmt.Errorf("outbound: too many redirects")
			}
			if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
				return fmt.Errorf("outbound: unsupported redirect scheme %q", req.URL.Scheme)
			}
			return nil
		},
	}
}

var blockedNetworks = func() []*net.IPNet {
	cidrs := []string{
		"0.0.0.0/8",
		"10.0.0.0/8",
		"100.64.0.0/10",
		"127.0.0.0/8",
		"169.254.0.0/16",
		"172.16.0.0/12",
		"192.0.0.0/24",
		"192.0.2.0/24",
		"192.88.99.0/24",
		"192.168.0.0/16",
		"198.18.0.0/15",
		"198.51.100.0/24",
		"203.0.113.0/24",
		"224.0.0.0/4",
		"240.0.0.0/4",
		"::/128",
		"::1/128",
		"::/96",
		"64:ff9b::/96",
		"64:ff9b:1::/48",
		"2001::/32",
		"2002::/16",
		"fc00::/7",
		"fe80::/10",
		"ff00::/8",
	}
	networks := make([]*net.IPNet, 0, len(cidrs))
	for _, cidr := range cidrs {
		_, network, err := net.ParseCIDR(cidr)
		if err != nil {
			panic(err)
		}
		networks = append(networks, network)
	}
	return networks
}()

func isBlockedIP(ip net.IP) bool {
	if ip == nil {
		return true
	}
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsUnspecified() ||
		ip.IsMulticast() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() {
		return true
	}
	for _, network := range blockedNetworks {
		if network.Contains(ip) {
			return true
		}
	}
	return false
}

// allowPrivateTargets is an explicit, opt-in escape hatch for local
// development and tests where outbound requests must reach a loopback server.
// It is disabled by default so production traffic cannot reach internal
// services.
func guardDialContext(ctx context.Context, network, address string, allowPrivateTargets bool) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, fmt.Errorf("outbound: invalid address %q: %w", address, err)
	}
	if host == "" || port == "" {
		return nil, fmt.Errorf("outbound: invalid address %q", address)
	}

	dialer := &net.Dialer{Timeout: outboundDialTimeout}
	if allowPrivateTargets {
		return dialer.DialContext(ctx, network, address)
	}

	resolved, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		return nil, fmt.Errorf("outbound: resolving %q: %w", host, err)
	}
	if len(resolved) == 0 {
		return nil, fmt.Errorf("outbound: %q resolved to no addresses", host)
	}

	var lastErr error
	for _, candidate := range resolved {
		if isBlockedIP(candidate.IP) {
			lastErr = fmt.Errorf("outbound: refusing to connect to blocked address %s", candidate.IP)
			continue
		}
		conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(candidate.IP.String(), port))
		if err != nil {
			lastErr = err
			continue
		}
		return conn, nil
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("outbound: host %q has no allowed address", host)
	}
	return nil, lastErr
}

func validateOutboundURL(raw string) error {
	parsed, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("outbound: invalid URL: %w", err)
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return fmt.Errorf("outbound: unsupported URL scheme %q", parsed.Scheme)
	}
	if parsed.Host == "" {
		return fmt.Errorf("outbound: URL has no host")
	}
	return nil
}
