// Package netaddr holds pure IPv4 address validation and local network
// interface classification rules for external subscription delivery.
//
// It performs no network or OS I/O, so both application use cases and
// infrastructure adapters share one canonical definition without violating
// dependency direction.
package netaddr

import (
	"net/netip"
	"sort"
	"strings"
)

// ExternalInterface is one usable local IPv4 interface address that external
// devices on the same LAN or encrypted tunnel can reach.
type ExternalInterface struct {
	Name    string
	Address string
}

// RawInterface is an OS-independent snapshot of one local network interface.
type RawInterface struct {
	Name      string
	Up        bool
	Loopback  bool
	Addresses []netip.Addr
}

// ParseExternalIPv4 parses raw as a concrete routable IPv4 unicast address
// suitable for single-NIC external binding. It rejects loopback (127.0.0.0/8),
// unspecified (0.0.0.0), link-local (169.254.0.0/16), multicast (224.0.0.0/4),
// limited broadcast (255.255.255.255), IPv6, and RFC 2544 benchmark/proxy-TUN
// space (198.18.0.0/15).
func ParseExternalIPv4(raw string) (netip.Addr, bool) {
	addr, err := netip.ParseAddr(strings.TrimSpace(raw))
	if err != nil || !addr.IsValid() || !addr.Is4() {
		return netip.Addr{}, false
	}
	if !addr.IsGlobalUnicast() || isBenchmarkOrTUNv4(addr) {
		return netip.Addr{}, false
	}
	return addr, true
}

// IsConcreteExternalIPv4 reports whether raw is a valid single-NIC external
// IPv4 literal.
func IsConcreteExternalIPv4(raw string) bool {
	_, ok := ParseExternalIPv4(raw)
	return ok
}

// IsProxyTUNAdapter reports whether an OS interface name looks like a local
// proxy TUN/TAP virtual adapter (such as Mihomo/Clash Meta/sing-box WinTUN).
// External devices on the LAN cannot route to a host's local proxy TUN IP.
func IsProxyTUNAdapter(name string) bool {
	lower := strings.ToLower(strings.TrimSpace(name))
	if lower == "" {
		return false
	}
	// Preserve real cross-device mesh/VPN adapters even if their driver name
	// happens to contain "tun".
	for _, vpn := range []string{"tailscale", "wireguard", "wg", "zerotier", "openvpn"} {
		if strings.Contains(lower, vpn) {
			return false
		}
	}
	for _, token := range []string{
		"mihomo",
		"clash",
		"sing-tun",
		"sing-box",
		"singbox",
		"wintun",
		"utun",
		"meta",
		"nekobox",
		"v2ray",
		"xray",
	} {
		if strings.Contains(lower, token) {
			return true
		}
	}
	return lower == "tun" || strings.HasPrefix(lower, "tun0") || strings.HasPrefix(lower, "tun ")
}

// IsVirtualBridgeAdapter reports whether an OS interface name looks like a
// local VM or container virtual bridge. These stay selectable at the bottom of
// the list so WSL/VM users can opt in intentionally, while never outranking
// physical LAN or cross-device VPN adapters.
func IsVirtualBridgeAdapter(name string) bool {
	lower := strings.ToLower(strings.TrimSpace(name))
	for _, token := range []string{
		"vethernet",
		"wsl",
		"hyper-v",
		"vmware",
		"virtualbox",
		"vbox",
		"docker",
		"podman",
		"npcap",
		"loopback",
	} {
		if strings.Contains(lower, token) {
			return true
		}
	}
	return false
}

type rankedInterface struct {
	entry ExternalInterface
	tier  int
}

// RankExternalInterfaces filters and ranks local IPv4 interfaces for external
// subscription access. Proxy TUN adapters and non-routable/TUN IPs are excluded
// completely; virtual bridges stay at the bottom and are never promoted to
// Tier 0 even when primaryOutbound matches them.
func RankExternalInterfaces(raw []RawInterface, primaryOutbound string) []ExternalInterface {
	primary := ""
	if addr, ok := ParseExternalIPv4(primaryOutbound); ok {
		primary = addr.String()
	}
	seen := make(map[string]bool)
	ranked := make([]rankedInterface, 0, len(raw))
	for _, iface := range raw {
		if !iface.Up || iface.Loopback {
			continue
		}
		name := strings.TrimSpace(iface.Name)
		if IsProxyTUNAdapter(name) {
			continue
		}
		virtual := IsVirtualBridgeAdapter(name)
		for _, rawIP := range iface.Addresses {
			ip := rawIP.Unmap()
			if !ip.Is4() || !ip.IsGlobalUnicast() || isBenchmarkOrTUNv4(ip) {
				continue
			}
			addr := ip.String()
			if seen[addr] {
				continue
			}
			seen[addr] = true
			ranked = append(ranked, rankedInterface{
				entry: ExternalInterface{Name: name, Address: addr},
				tier:  interfaceTier(addr, ip, virtual, primary),
			})
		}
	}
	sort.Slice(ranked, func(i, j int) bool {
		if ranked[i].tier != ranked[j].tier {
			return ranked[i].tier < ranked[j].tier
		}
		li, lj := strings.ToLower(ranked[i].entry.Name), strings.ToLower(ranked[j].entry.Name)
		if li != lj {
			return li < lj
		}
		return ranked[i].entry.Address < ranked[j].entry.Address
	})
	result := make([]ExternalInterface, len(ranked))
	for i, item := range ranked {
		result[i] = item.entry
	}
	return result
}

func interfaceTier(addr string, ip netip.Addr, virtual bool, primary string) int {
	// Virtual bridges stay demoted even if the OS outbound probe matched one.
	if virtual {
		return 3
	}
	if primary != "" && addr == primary {
		return 0
	}
	if ip.IsPrivate() || isCGNAT(ip) {
		return 1
	}
	return 2
}

// isCGNAT reports whether ip belongs to 100.64.0.0/10 (Tailscale and similar
// encrypted overlay networks).
func isCGNAT(ip netip.Addr) bool {
	if !ip.Is4() {
		return false
	}
	b := ip.As4()
	return b[0] == 100 && b[1] >= 64 && b[1] <= 127
}

// isBenchmarkOrTUNv4 reports whether ip belongs to RFC 2544 (198.18.0.0/15),
// the standard FakeIP / local TUN range used by Mihomo, Clash and sing-box.
func isBenchmarkOrTUNv4(ip netip.Addr) bool {
	if !ip.Is4() {
		return false
	}
	b := ip.As4()
	return b[0] == 198 && (b[1] == 18 || b[1] == 19)
}
