package httpx

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"syscall"
	"time"
)

var ErrPrivateAddress = errors.New("private or reserved network address")

// Addresses that IsGlobalUnicast still classifies as unicast but that are
// unsuitable as destinations for tenant-provided public URLs.
var reservedNetworks = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("64:ff9b::/96"),
	netip.MustParsePrefix("64:ff9b:1::/48"),
	netip.MustParsePrefix("100::/64"),
	netip.MustParsePrefix("2001:db8::/32"),
	netip.MustParsePrefix("2002::/16"),
}

func publicAddress(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.Zone() != "" {
		return false
	}
	for _, prefix := range reservedNetworks {
		if prefix.Contains(ip) {
			return false
		}
	}
	return true
}

// OutboundURL supplies early validation for user-defined HTTP destinations.
// Use OutboundTransport for the actual connection, including redirects.
// Error messages intentionally omit the URL, which may contain credentials.
func OutboundURL(ctx context.Context, value string, allowPrivate bool) (*url.URL, error) {
	u, err := url.Parse(value)
	if err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.Fragment != "" {
		return nil, errors.New("expected an HTTP(S) URL without user information or a fragment")
	}
	if allowPrivate {
		return u, nil
	}
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", u.Hostname())
	if err != nil || len(ips) == 0 {
		return nil, errors.New("destination host could not be resolved")
	}
	for _, ip := range ips {
		if !publicAddress(ip) {
			return nil, ErrPrivateAddress
		}
	}
	return u, nil
}

// OutboundTransport verifies the numeric destination selected by net.Dialer
// immediately before connect. A DNS change after URL validation cannot
// bypass the check. Do not let environment proxies resolve these addresses.
func OutboundTransport(allowPrivate bool) *http.Transport {
	dialer := &net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}
	if !allowPrivate {
		dialer.ControlContext = func(_ context.Context, _, address string, _ syscall.RawConn) error {
			ap, err := netip.ParseAddrPort(address)
			if err != nil || !publicAddress(ap.Addr()) {
				return ErrPrivateAddress
			}
			return nil
		}
	}
	return &http.Transport{
		DialContext:       dialer.DialContext,
		ForceAttemptHTTP2: true,
		MaxIdleConns:      256, MaxIdleConnsPerHost: 64,
		IdleConnTimeout: 90 * time.Second, TLSHandshakeTimeout: 10 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second, DisableCompression: true,
	}
}

// NoRedirect keeps signed requests and their payloads at the intended endpoint.
func NoRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
