// Package netguard decides which network addresses Pannier may connect to
// on an administrator's say-so: the mail server of the Mail tool (ADR 0035)
// and the URLs of webhooks (ADR 0045). It checks the address at dial time,
// after the host name was resolved, through a net.Dialer's Control
// function, so a host name that resolves to a private address, or changes
// to one between a check and the connection (DNS rebinding), is refused all
// the same.
//
// It imports the standard library only, so the mailer package, which an
// application may use without the rest of Pannier, can use it too.
package netguard

import (
	"net/netip"
	"syscall"
)

// Metadata are the cloud metadata and credential services, which hold an
// instance's or a task's credentials: the instance metadata service
// (169.254.169.254, fd00:ec2::254), the ECS task credentials endpoint
// (169.254.170.2) and the EKS Pod Identity agent (169.254.170.23,
// fd00:ec2::23). Pannier never connects to them.
var Metadata = []netip.Addr{
	netip.MustParseAddr("169.254.169.254"),
	netip.MustParseAddr("fd00:ec2::254"),
	netip.MustParseAddr("169.254.170.2"),
	netip.MustParseAddr("169.254.170.23"),
	netip.MustParseAddr("fd00:ec2::23"),
}

// reserved are ranges no host is reached at, refused always: "this
// network" (0.0.0.0/8, which some systems connect to as the local host),
// the reserved 240.0.0.0/4 with the broadcast address, and the deprecated
// IPv4-compatible IPv6 addresses (::a.b.c.d, RFC 4291).
var reserved = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("::/96"),
}

// nonPublic are ranges that are not on the public internet, beyond what
// net/netip calls private, loopback or link-local; refused unless private
// hosts are allowed.
var nonPublic = []netip.Prefix{
	// The shared address space of carrier-grade NAT (RFC 6598).
	netip.MustParsePrefix("100.64.0.0/10"),
	// IETF protocol assignments (RFC 6890), such as DS-Lite and NAT64
	// discovery.
	netip.MustParsePrefix("192.0.0.0/24"),
	// Benchmarking (RFC 2544).
	netip.MustParsePrefix("198.18.0.0/15"),
	// Local-use NAT64 (RFC 8215): where the IPv4 address sits depends on
	// the network, so it cannot be checked.
	netip.MustParsePrefix("64:ff9b:1::/48"),
	// Site-local, deprecated (RFC 3879) but still routed by some stacks.
	netip.MustParsePrefix("fec0::/10"),
}

// The IPv6 ranges that carry an IPv4 address: the address they reach is
// checked by the same rules.
var (
	// nat64 is the well-known NAT64 prefix (RFC 6052): the IPv4 address is
	// the last 32 bits.
	nat64 = netip.MustParsePrefix("64:ff9b::/96")
	// sixToFour is 6to4 (RFC 3056): the IPv4 address follows 2002:.
	sixToFour = netip.MustParsePrefix("2002::/16")
	// teredo is Teredo (RFC 4380): the client's IPv4 address is the last
	// 32 bits, inverted.
	teredo = netip.MustParsePrefix("2001::/32")
)

// embedded returns the IPv4 address an IPv6 address of NAT64, 6to4 or
// Teredo reaches, or false.
func embedded(addr netip.Addr) (netip.Addr, bool) {
	if !addr.Is6() {
		return netip.Addr{}, false
	}
	b := addr.As16()
	switch {
	case nat64.Contains(addr):
		return netip.AddrFrom4([4]byte{b[12], b[13], b[14], b[15]}), true
	case sixToFour.Contains(addr):
		return netip.AddrFrom4([4]byte{b[2], b[3], b[4], b[5]}), true
	case teredo.Contains(addr):
		return netip.AddrFrom4([4]byte{^b[12], ^b[13], ^b[14], ^b[15]}), true
	}
	return netip.Addr{}, false
}

func inAny(addr netip.Addr, prefixes []netip.Prefix) bool {
	for _, p := range prefixes {
		if p.Contains(addr) {
			return true
		}
	}
	return false
}

// Reason says why an address was refused.
type Reason string

// The reasons.
const (
	// Unreadable is an address the guard could not parse.
	Unreadable Reason = "unreadable"
	// IsMetadata is a cloud metadata address, refused always.
	IsMetadata Reason = "metadata"
	// Unroutable is an unspecified or multicast address, refused always.
	Unroutable Reason = "unroutable"
	// Private is a loopback, private, link-local or shared address,
	// refused unless private hosts are allowed.
	Private Reason = "private"
)

// Error is a refused address.
type Error struct {
	Address string
	Reason  Reason
}

func (e *Error) Error() string {
	switch e.Reason {
	case IsMetadata:
		return e.Address + " is a cloud metadata address"
	case Private:
		return e.Address + " is a private or local address"
	case Unroutable:
		return e.Address + " is not an address to connect to"
	}
	return "the address " + e.Address + " cannot be checked"
}

// Check returns why addr may not be connected to, or nil. Metadata,
// unspecified, multicast and reserved addresses (0.0.0.0/8, 240.0.0.0/4,
// IPv4-compatible IPv6) are always refused; loopback, private (RFC 1918,
// unique local), link-local, shared (100.64.0.0/10), protocol
// (192.0.0.0/24), benchmarking (198.18.0.0/15), site-local and local-use
// NAT64 addresses unless allowPrivate. An address of NAT64 (64:ff9b::/96),
// 6to4 or Teredo is checked by the IPv4 address it reaches. A scoped IPv6
// address (fe80::1%eth0) is checked without its zone, which names the
// interface, not another address.
func Check(addr netip.Addr, allowPrivate bool) *Error {
	addr = plain(addr)
	if v4, ok := embedded(addr); ok {
		if e := Check(v4, allowPrivate); e != nil {
			return &Error{Address: addr.String(), Reason: e.Reason}
		}
		return nil
	}
	for _, m := range Metadata {
		if addr == m {
			return &Error{Address: addr.String(), Reason: IsMetadata}
		}
	}
	if addr.IsUnspecified() || addr.IsMulticast() || addr.IsInterfaceLocalMulticast() || addr.IsLinkLocalMulticast() ||
		(inAny(addr, reserved) && !addr.IsLoopback()) {
		return &Error{Address: addr.String(), Reason: Unroutable}
	}
	if !allowPrivate && IsPrivate(addr) {
		return &Error{Address: addr.String(), Reason: Private}
	}
	return nil
}

// IsPrivate reports whether addr is loopback, private, link-local, shared
// or another range not on the public internet, directly or through the
// IPv4 address a NAT64, 6to4 or Teredo address reaches.
func IsPrivate(addr netip.Addr) bool {
	addr = plain(addr)
	if v4, ok := embedded(addr); ok {
		return IsPrivate(v4)
	}
	return addr.IsLoopback() || addr.IsPrivate() || addr.IsLinkLocalUnicast() || inAny(addr, nonPublic)
}

// plain is addr without an IPv4-mapped prefix and without an IPv6 zone: a
// zoned address compares unequal to the same address unzoned, and no
// prefix contains it, so every check reads it plain.
func plain(addr netip.Addr) netip.Addr { return addr.Unmap().WithZone("") }

// Control returns a net.Dialer's Control function that refuses what Check
// refuses. The error it returns is an *Error, wrapped by the dialer in a
// *net.OpError.
func Control(allowPrivate bool) func(network, address string, _ syscall.RawConn) error {
	return func(_, address string, _ syscall.RawConn) error {
		ap, err := netip.ParseAddrPort(address)
		if err != nil {
			return &Error{Address: address, Reason: Unreadable}
		}
		if e := Check(ap.Addr(), allowPrivate); e != nil {
			return e
		}
		return nil
	}
}
