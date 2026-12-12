package connectors

import (
	"context"
	"net"
	"testing"
)

func TestIsBlockedIP(t *testing.T) {
	blocked := []string{
		"0.0.0.0",
		"10.0.0.1",
		"100.64.0.1",
		"127.0.0.1",
		"169.254.169.254",
		"172.16.0.1",
		"192.168.1.1",
		"192.88.99.1",
		"198.18.0.1",
		"224.0.0.1",
		"::",
		"::1",
		"::192.168.0.1",
		"64:ff9b:1::1",
		"2001::1",
		"2002::1",
		"fc00::1",
		"fe80::1",
	}
	for _, raw := range blocked {
		ip := net.ParseIP(raw)
		if ip == nil {
			t.Fatalf("invalid test IP %q", raw)
		}
		if !isBlockedIP(ip) {
			t.Errorf("expected %s to be blocked", raw)
		}
	}

	allowed := []string{
		"1.1.1.1",
		"8.8.8.8",
		"2001:4860:4860::8888",
	}
	for _, raw := range allowed {
		ip := net.ParseIP(raw)
		if ip == nil {
			t.Fatalf("invalid test IP %q", raw)
		}
		if isBlockedIP(ip) {
			t.Errorf("expected %s to be allowed", raw)
		}
	}
}

func TestValidateOutboundURL(t *testing.T) {
	valid := []string{
		"http://example.com/hook",
		"https://example.com/hook?x=1",
	}
	for _, raw := range valid {
		if err := validateOutboundURL(raw); err != nil {
			t.Errorf("expected %q to be valid, got %v", raw, err)
		}
	}

	invalid := []string{
		"ftp://example.com/hook",
		"file:///etc/passwd",
		"http://",
		"not a url",
	}
	for _, raw := range invalid {
		if err := validateOutboundURL(raw); err == nil {
			t.Errorf("expected %q to be rejected", raw)
		}
	}
}

func TestGuardDialContextBlocksLoopback(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer func() {
		_ = listener.Close()
	}()

	if conn, err := guardDialContext(context.Background(), "tcp", listener.Addr().String()); err == nil {
		_ = conn.Close()
		t.Fatal("expected loopback dial to be blocked")
	}
}

func TestGuardDialContextAllowsLoopbackWhenExplicitlyEnabled(t *testing.T) {
	t.Setenv("WEBHOOK_ALLOW_PRIVATE_TARGETS", "true")
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer func() {
		_ = listener.Close()
	}()

	conn, err := guardDialContext(context.Background(), "tcp", listener.Addr().String())
	if err != nil {
		t.Fatalf("expected loopback dial to be allowed: %v", err)
	}
	_ = conn.Close()
}
