package proxy

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"syscall"
)

// ErrBlocked matches every BlockedError.
var ErrBlocked = errors.New("destination address is not allowed")

// BlockedError is returned when the proxy refuses to connect to an address.
type BlockedError struct{ Addr string }

func (e *BlockedError) Error() string {
	return "Swagger Hub does not send requests to " + e.Addr + "."
}

func (e *BlockedError) Is(target error) bool { return target == ErrBlocked }

// alwaysBlocked covers cloud metadata services, link-local and "this host" addresses. These are
// never useful API targets and are the classic SSRF destinations.
var alwaysBlocked = []netip.Prefix{
	netip.MustParsePrefix("169.254.0.0/16"),     // IPv4 link-local, incl. 169.254.169.254 metadata
	netip.MustParsePrefix("fe80::/10"),          // IPv6 link-local
	netip.MustParsePrefix("0.0.0.0/8"),          // "this network"; 0.0.0.0 reaches localhost
	netip.MustParsePrefix("::/128"),             // IPv6 unspecified
	netip.MustParsePrefix("fd00:ec2::254/128"),  // AWS IPv6 metadata
	netip.MustParsePrefix("100.100.100.200/32"), // Alibaba Cloud metadata
}

// checkAddr reports whether the proxy may connect to ip.
func checkAddr(ip netip.Addr, allowPrivate bool) error {
	ip = ip.Unmap() // ::ffff:169.254.169.254 is the same host as 169.254.169.254
	for _, p := range alwaysBlocked {
		if p.Contains(ip) {
			return &BlockedError{Addr: ip.String()}
		}
	}
	if !allowPrivate && (ip.IsLoopback() || ip.IsPrivate() || ip.IsUnspecified() ||
		ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsInterfaceLocalMulticast()) {
		return &BlockedError{Addr: ip.String()}
	}
	return nil
}

// guardedDial resolves the host itself, refuses it if any of its addresses is blocked, then dials
// the checked IPs directly. Checking before dialing matters because some platforms (Windows)
// rewrite a dial to 0.0.0.0 or :: into a loopback dial before the Control hook sees it.
func guardedDial(d *net.Dialer, allowPrivate bool) func(ctx context.Context, network, addr string) (net.Conn, error) {
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, err
		}
		var ips []netip.Addr
		if ip, err := netip.ParseAddr(host); err == nil {
			ips = []netip.Addr{ip}
		} else if ips, err = net.DefaultResolver.LookupNetIP(ctx, "ip", host); err != nil {
			return nil, err
		}
		for _, ip := range ips {
			if err := checkAddr(ip, allowPrivate); err != nil {
				return nil, err
			}
		}
		lastErr := errors.New("no addresses found for " + host)
		for _, ip := range ips {
			conn, err := d.DialContext(ctx, network, net.JoinHostPort(ip.Unmap().String(), port))
			if err == nil {
				return conn, nil
			}
			lastErr = err
		}
		return nil, lastErr
	}
}

// dialControl re-checks the exact address right before each connection, as a second layer.
func dialControl(allowPrivate bool) func(network, address string, _ syscall.RawConn) error {
	return func(_, address string, _ syscall.RawConn) error {
		ap, err := netip.ParseAddrPort(address)
		if err != nil {
			return &BlockedError{Addr: address} // fail closed
		}
		return checkAddr(ap.Addr(), allowPrivate)
	}
}
