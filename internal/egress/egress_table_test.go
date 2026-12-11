// Additional egress-policy tests: the resolution-failure paths (a DNS
// error is NOT a policy block), the multi-address dial fallback, the
// malformed-addr path, the package-level DialContext wrapper, and host
// normalisation. Complements egress_test.go, which pins the address
// classes themselves.
package egress

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"strings"
	"testing"
)

// TestResolveLookupFailureIsNotPolicyBlock: a resolver error is an
// infrastructure failure, not a policy block — callers must be able
// to tell the two apart (errors.Is(ErrBlocked) is false).
func TestResolveLookupFailureIsNotPolicyBlock(t *testing.T) {
	g := &Guard{
		Lookup: func(context.Context, string) ([]netip.Addr, error) {
			return nil, errors.New("dns: temporary failure")
		},
		Dial: func(context.Context, string, string) (net.Conn, error) { return nil, nil },
	}
	_, err := g.Resolve(context.Background(), "api.example.com")
	if err == nil {
		t.Fatal("resolver error swallowed")
	}
	if errors.Is(err, ErrBlocked) {
		t.Errorf("resolver error classified as a policy block: %v", err)
	}
	if !strings.Contains(err.Error(), "resolve") {
		t.Errorf("error = %q; want it to name the resolution failure", err.Error())
	}
}

// TestResolveEmptyAnswerRefused: a resolver that answers with nothing
// is refused, never dialled.
func TestResolveEmptyAnswerRefused(t *testing.T) {
	g := &Guard{
		Lookup: func(context.Context, string) ([]netip.Addr, error) { return nil, nil },
		Dial: func(context.Context, string, string) (net.Conn, error) {
			t.Fatal("Dial must not run for an empty answer")
			return nil, nil
		},
	}
	_, err := g.Resolve(context.Background(), "api.example.com")
	if err == nil || !strings.Contains(err.Error(), "no addresses") {
		t.Errorf("Resolve = %v; want a 'no addresses' error", err)
	}
}

// TestDialContextTriesAddressesUntilOneSucceeds: with several validated
// addresses, a failed dial falls through to the next; the connection
// comes from the address that succeeded.
func TestDialContextTriesAddressesUntilOneSucceeds(t *testing.T) {
	var dialed []string
	g := &Guard{
		Lookup: func(context.Context, string) ([]netip.Addr, error) {
			return []netip.Addr{netip.MustParseAddr("93.184.216.34"), netip.MustParseAddr("8.8.8.8")}, nil
		},
		Dial: func(_ context.Context, _ string, addr string) (net.Conn, error) {
			dialed = append(dialed, addr)
			if len(dialed) == 1 {
				return nil, errors.New("first address refused")
			}
			c1, c2 := net.Pipe()
			go func() { _, _ = c1.Write(nil); _ = c1.Close() }()
			return c2, nil
		},
	}
	conn, err := g.DialContext(context.Background(), "tcp", "api.example.com:443")
	if err != nil {
		t.Fatalf("DialContext = %v; want the second address's connection", err)
	}
	_ = conn.Close()
	if len(dialed) != 2 {
		t.Fatalf("dialed = %v; want both addresses tried", dialed)
	}
	if dialed[0] != "93.184.216.34:443" || dialed[1] != "8.8.8.8:443" {
		t.Errorf("dialed = %v; want IP literals in resolver order", dialed)
	}
}

// TestDialContextMalformedAddrRefused: an address with no port is a
// programming error — refused before any resolution or dialing.
func TestDialContextMalformedAddrRefused(t *testing.T) {
	g := &Guard{
		Lookup: func(context.Context, string) ([]netip.Addr, error) {
			t.Fatal("Lookup must not run for a malformed addr")
			return nil, nil
		},
		Dial: func(context.Context, string, string) (net.Conn, error) {
			t.Fatal("Dial must not run for a malformed addr")
			return nil, nil
		},
	}
	if _, err := g.DialContext(context.Background(), "tcp", "no-port-here"); err == nil {
		t.Fatal("malformed addr accepted")
	}
}

// TestPackageDialContextWrapperBlocksLoopback: the package-level
// DialContext (the transport integration point) applies the default
// guard's policy on every dial — a loopback destination is refused
// before the caller's dialer runs.
func TestPackageDialContextWrapperBlocksLoopback(t *testing.T) {
	called := false
	wrapped := DialContext(func(context.Context, string, string) (net.Conn, error) {
		called = true
		return nil, nil
	})
	_, err := wrapped(context.Background(), "tcp", "127.0.0.1:8080")
	if !errors.Is(err, ErrBlocked) {
		t.Errorf("loopback through the wrapper = %v; want ErrBlocked", err)
	}
	if called {
		t.Error("the wrapped dialer ran for a blocked destination")
	}
}

// TestResolveNormalisesHost: a trailing dot and upper-case letters are
// normalised before the resolver runs, so a resolver that keys its
// cache by exact name still sees one spelling.
func TestResolveNormalisesHost(t *testing.T) {
	var got string
	g := &Guard{
		Lookup: func(_ context.Context, host string) ([]netip.Addr, error) {
			got = host
			return []netip.Addr{netip.MustParseAddr("93.184.216.34")}, nil
		},
		Dial: func(context.Context, string, string) (net.Conn, error) { return nil, nil },
	}
	if _, err := g.Resolve(context.Background(), "API.Example.COM."); err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if got != "api.example.com" {
		t.Errorf("Lookup saw %q; want the normalised host", got)
	}
}
