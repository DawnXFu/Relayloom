package netaddr

import (
	"net/netip"
	"slices"
	"testing"
)

func TestParseExternalIPv4RejectsNonRoutableAndTUNAddresses(t *testing.T) {
	valid := []string{"192.168.1.10", "10.66.66.4", "100.64.0.1", "172.27.179.150", "8.8.8.8"}
	for _, host := range valid {
		if _, ok := ParseExternalIPv4(host); !ok {
			t.Errorf("ParseExternalIPv4(%q) = false, want true", host)
		}
	}
	invalid := []string{
		"",
		"0.0.0.0",
		"127.0.0.1",
		"127.0.1.1",
		"169.254.1.2",
		"224.0.0.1",
		"255.255.255.255",
		"198.18.0.1",
		"198.19.255.254",
		"::1",
		"2001:db8::1",
		"localhost",
		"192.168.1.10:27891",
	}
	for _, host := range invalid {
		if _, ok := ParseExternalIPv4(host); ok {
			t.Errorf("ParseExternalIPv4(%q) = true, want false", host)
		}
	}
}

func TestRankExternalInterfacesExcludesProxyTUNAndDoesNotPromoteVirtual(t *testing.T) {
	addr := netip.MustParseAddr
	raw := []RawInterface{
		{Name: "Loopback", Up: true, Loopback: true, Addresses: []netip.Addr{addr("127.0.0.1")}},
		{Name: "Offline", Up: false, Addresses: []netip.Addr{addr("192.168.99.9")}},
		{Name: "Meta", Up: true, Addresses: []netip.Addr{addr("198.18.0.1")}},
		{Name: "sing-tun", Up: true, Addresses: []netip.Addr{addr("172.19.0.1")}},
		{Name: "Mihomo WinTUN", Up: true, Addresses: []netip.Addr{addr("172.18.0.1")}},
		{Name: "vEthernet (WSL)", Up: true, Addresses: []netip.Addr{addr("172.27.179.150")}},
		{Name: "Tailscale", Up: true, Addresses: []netip.Addr{addr("100.100.1.2"), addr("fe80::1")}},
		{Name: "WLAN", Up: true, Addresses: []netip.Addr{addr("169.254.10.1"), addr("192.168.1.10")}},
		{Name: "WireGuard", Up: true, Addresses: []netip.Addr{addr("10.66.66.4"), addr("10.66.66.4")}},
	}

	// Even when the host's outbound route points to a TUN IP or a WSL bridge,
	// TUN is excluded and WSL never outranks LAN/VPN adapters.
	for _, primary := range []string{"198.18.0.1", "172.19.0.1", "172.27.179.150"} {
		got := RankExternalInterfaces(raw, primary)
		want := []ExternalInterface{
			{Name: "Tailscale", Address: "100.100.1.2"},
			{Name: "WireGuard", Address: "10.66.66.4"},
			{Name: "WLAN", Address: "192.168.1.10"},
			{Name: "vEthernet (WSL)", Address: "172.27.179.150"},
		}
		if !slices.Equal(got, want) {
			t.Fatalf("RankExternalInterfaces(primary=%q) = %+v, want %+v", primary, got, want)
		}
	}

	// When primary is a real physical/VPN IP, it takes Tier 0.
	got := RankExternalInterfaces(raw, "192.168.1.10")
	want := []ExternalInterface{
		{Name: "WLAN", Address: "192.168.1.10"},
		{Name: "Tailscale", Address: "100.100.1.2"},
		{Name: "WireGuard", Address: "10.66.66.4"},
		{Name: "vEthernet (WSL)", Address: "172.27.179.150"},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("RankExternalInterfaces(primary=WLAN) = %+v, want %+v", got, want)
	}
}
