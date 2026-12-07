package p2p

import (
	"net"

	"github.com/gnolang/gno/tm2/pkg/p2p/types"
)

// ipSource returns the source ip belongs to: the IPv4 address it is or carries,
// IPv4-mapped or NAT64, or else its IPv6 /64, which one host commonly holds whole
func ipSource(ip net.IP) string {
	if v4 := ip.To4(); v4 != nil {
		return v4.String()
	}

	// A NAT64 translator in front of an IPv6-only node shows each IPv4 client
	// as 64:ff9b:: followed by the client's IPv4 address
	if (&types.NetAddress{IP: ip}).RFC6052() {
		return ip[net.IPv6len-net.IPv4len:].String()
	}

	return ip.Mask(net.CIDRMask(64, 128)).String() + "/64"
}
