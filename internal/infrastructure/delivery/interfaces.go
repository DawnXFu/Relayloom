package delivery

import (
	"net"
	"net/netip"
	"strconv"
	"strings"

	"relayloom/internal/domain/netaddr"
)

// ExternalInterface re-exports the pure domain adapter representation so
// existing callers importing delivery stay concise.
type ExternalInterface = netaddr.ExternalInterface

// IsConcreteExternalIPv4 reports whether host is a single routable IPv4
// address literal suitable for single-NIC external binding.
func IsConcreteExternalIPv4(host string) bool {
	return netaddr.IsConcreteExternalIPv4(host)
}

// EndpointForHost formats host:port, falling back to loopback when host is
// empty or the wildcard address.
func EndpointForHost(host string, port int) string {
	resolved := strings.TrimSpace(host)
	if resolved == "" || resolved == "0.0.0.0" {
		resolved = loopbackHost
	}
	return net.JoinHostPort(resolved, strconv.Itoa(port))
}

// URLForHost builds the full HTTP subscription URL for one concrete host and
// port. When host is empty or wildcard, it falls back to the loopback URL.
func URLForHost(host string, port int, token []byte) string {
	return "http://" + EndpointForHost(host, port) + Path(token)
}

// ListExternalInterfaces enumerates active non-loopback IPv4 interface
// addresses on this machine and delegates filtering and ranking to the pure
// netaddr domain rules.
func ListExternalInterfaces() []ExternalInterface {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	raw := make([]netaddr.RawInterface, 0, len(ifaces))
	for _, iface := range ifaces {
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		parsed := make([]netip.Addr, 0, len(addrs))
		for _, addr := range addrs {
			if ip, ok := addrToNetip(addr); ok {
				parsed = append(parsed, ip)
			}
		}
		raw = append(raw, netaddr.RawInterface{
			Name:      iface.Name,
			Up:        iface.Flags&net.FlagUp != 0,
			Loopback:  iface.Flags&net.FlagLoopback != 0,
			Addresses: parsed,
		})
	}
	return netaddr.RankExternalInterfaces(raw, primaryOutboundIPv4())
}

func addrToNetip(addr net.Addr) (netip.Addr, bool) {
	var ip net.IP
	switch v := addr.(type) {
	case *net.IPNet:
		ip = v.IP
	case *net.IPAddr:
		ip = v.IP
	default:
		return netip.Addr{}, false
	}
	parsed, ok := netip.AddrFromSlice(ip)
	if !ok {
		return netip.Addr{}, false
	}
	return parsed.Unmap(), true
}

// primaryOutboundIPv4 asks the OS routing table which local IPv4 address it
// would use for outbound traffic. UDP dial performs no network I/O.
func primaryOutboundIPv4() string {
	conn, err := net.Dial("udp4", "1.1.1.1:80")
	if err != nil {
		return ""
	}
	defer conn.Close()
	addr, ok := conn.LocalAddr().(*net.UDPAddr)
	if !ok || addr == nil {
		return ""
	}
	parsed, ok := netip.AddrFromSlice(addr.IP)
	if !ok {
		return ""
	}
	parsed = parsed.Unmap()
	if !netaddr.IsConcreteExternalIPv4(parsed.String()) {
		return ""
	}
	return parsed.String()
}
