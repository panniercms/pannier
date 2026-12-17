package netguard_test

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"strconv"
	"testing"
	"time"

	"github.com/panniercms/pannier/internal/netguard"
)

func TestCheck(t *testing.T) {
	cases := []struct {
		addr         string
		allowPrivate bool
		want         netguard.Reason
	}{
		{"93.184.215.14", false, ""},
		{"2606:4700::1111", false, ""},
		{"169.254.169.254", true, netguard.IsMetadata},
		{"fd00:ec2::254", true, netguard.IsMetadata},
		{"::ffff:169.254.169.254", true, netguard.IsMetadata},
		{"0.0.0.0", true, netguard.Unroutable},
		{"::", true, netguard.Unroutable},
		{"224.0.0.1", true, netguard.Unroutable},
		{"127.0.0.1", false, netguard.Private},
		{"::1", false, netguard.Private},
		{"10.1.2.3", false, netguard.Private},
		{"172.16.0.1", false, netguard.Private},
		{"192.168.1.1", false, netguard.Private},
		{"fd12:3456::1", false, netguard.Private},
		{"169.254.10.10", false, netguard.Private},
		{"fe80::1", false, netguard.Private},
		{"100.64.0.1", false, netguard.Private},
		{"100.127.255.255", false, netguard.Private},
		{"100.128.0.1", false, ""},
		{"127.0.0.1", true, ""},
		{"10.1.2.3", true, ""},
		{"100.64.0.1", true, ""},

		// The ECS and EKS credential endpoints are metadata: refused even
		// with private hosts allowed.
		{"169.254.170.2", true, netguard.IsMetadata},
		{"169.254.170.23", true, netguard.IsMetadata},
		{"fd00:ec2::23", true, netguard.IsMetadata},
		// Reserved: refused always.
		{"0.1.2.3", true, netguard.Unroutable},
		{"0.255.255.255", false, netguard.Unroutable},
		{"240.0.0.1", true, netguard.Unroutable},
		{"255.255.255.255", true, netguard.Unroutable},
		{"::7f00:1", true, netguard.Unroutable},
		{"::a9fe:a9fe", true, netguard.Unroutable},
		{"::5db8:d70e", false, netguard.Unroutable},
		// Not public: refused unless private hosts are allowed.
		{"192.0.0.1", false, netguard.Private},
		{"192.0.0.170", false, netguard.Private},
		{"192.0.0.1", true, ""},
		{"198.18.0.1", false, netguard.Private},
		{"198.19.255.255", false, netguard.Private},
		{"198.20.0.1", false, ""},
		{"fec0::1", false, netguard.Private},
		{"feff:ffff::1", false, netguard.Private},
		{"64:ff9b:1::a00:1", false, netguard.Private},
		{"64:ff9b:1:ffff::1", false, netguard.Private},
		// NAT64: the IPv4 address it reaches decides.
		{"64:ff9b::7f00:1", false, netguard.Private},
		{"64:ff9b::a00:1", false, netguard.Private},
		{"64:ff9b::c0a8:101", false, netguard.Private},
		{"64:ff9b::a9fe:a9fe", true, netguard.IsMetadata},
		{"64:ff9b::a9fe:aa02", true, netguard.IsMetadata},
		{"64:ff9b::a00:1", true, ""},
		{"64:ff9b::5db8:d70e", false, ""},
		{"64:ff9b::f000:1", true, netguard.Unroutable},
		// 6to4: 2002:AABB:CCDD:: reaches AA.BB.CC.DD.
		{"2002:7f00:1::1", false, netguard.Private},
		{"2002:a00:1::", false, netguard.Private},
		{"2002:a9fe:a9fe::1", true, netguard.IsMetadata},
		{"2002:c612:1::1", false, netguard.Private},
		{"2002:5db8:d70e::1", false, ""},
		{"2002:0:1::1", true, netguard.Unroutable},
		// Teredo: the client's address is the last 32 bits, inverted.
		{"2001:0:4136:e378:8000:63bf:80ff:fffe", false, netguard.Private},   // 127.0.0.1
		{"2001:0:4136:e378:8000:63bf:5601:5601", true, netguard.IsMetadata}, // 169.254.169.254
		{"2001:0:4136:e378:8000:63bf:a247:28f1", false, ""},                 // 93.184.215.14
		{"2001:0:4136:e378:8000:63bf:f5ff:fffe", false, netguard.Private},   // 10.0.0.1
		// A zone names an interface: the address is checked without it.
		{"fd00:ec2::254%eth0", true, netguard.IsMetadata},
		{"fd00:ec2::23%1", true, netguard.IsMetadata},
		{"fe80::1%eth0", false, netguard.Private},
		{"fd12:3456::1%en0", false, netguard.Private},
		{"ff02::1%eth0", true, netguard.Unroutable},
		{"64:ff9b::a9fe:a9fe%eth0", true, netguard.IsMetadata},
		{"::ffff:169.254.169.254%eth0", true, netguard.IsMetadata},
	}
	for _, c := range cases {
		got := netguard.Check(netip.MustParseAddr(c.addr), c.allowPrivate)
		var reason netguard.Reason
		if got != nil {
			reason = got.Reason
		}
		if reason != c.want {
			t.Errorf("Check(%s, %v) = %q, want %q", c.addr, c.allowPrivate, reason, c.want)
		}
	}
}

// A scoped address as the dialer hands it to Control, with its zone, is
// refused as the address itself.
func TestControlReadsScopedAddresses(t *testing.T) {
	control := netguard.Control(true)
	for _, address := range []string{"[fd00:ec2::254%eth0]:80", "[fd00:ec2::254%25eth0]:80", "[fd00:ec2::23%2]:443"} {
		err := control("tcp6", address, nil)
		var ge *netguard.Error
		if !errors.As(err, &ge) || (ge.Reason != netguard.IsMetadata && ge.Reason != netguard.Unreadable) {
			t.Errorf("Control(%s) = %v, want it refused", address, err)
		}
	}
	if err := netguard.Control(false)("tcp6", "[fe80::1%eth0]:80", nil); err == nil {
		t.Error("a scoped link-local address was allowed without private hosts")
	}
}

// The guard refuses at dial time, after resolution: "localhost" is a host
// name, and it is the address it resolves to that is refused.
func TestControlRefusesAtDialTime(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	port := ln.Addr().(*net.TCPAddr).Port
	d := net.Dialer{Timeout: time.Second, Control: netguard.Control(false)}
	_, err = d.DialContext(context.Background(), "tcp", net.JoinHostPort("localhost", strconv.Itoa(port)))
	var ge *netguard.Error
	if !errors.As(err, &ge) || ge.Reason != netguard.Private {
		t.Fatalf("dialing localhost gave %v, want a private address refused", err)
	}
	d.Control = netguard.Control(true)
	conn, err := d.DialContext(context.Background(), "tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		t.Fatalf("with private hosts allowed: %v", err)
	}
	_ = conn.Close()
}
