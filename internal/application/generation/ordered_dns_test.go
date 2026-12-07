package generation_test

import (
	"encoding/json"
	"net/netip"
	"reflect"
	"testing"

	"go.yaml.in/yaml/v3"
	"relayloom/internal/adapters/target/mihomo"
	"relayloom/internal/adapters/target/singbox"
	"relayloom/internal/application/generation"
	"relayloom/internal/domain/resources"
	"relayloom/internal/domain/source"
)

func TestOrderedDNSMatchesPreservePriorityEndToEnd(t *testing.T) {
	direct := resources.Ref{Kind: "builtin", ID: "DIRECT"}
	ruleSets := map[string]resources.RuleSet{
		"geo-cn": {
			ID:         "geo-cn",
			Name:       "CN GeoSite",
			SourceKind: "geo",
			Geo:        &resources.GeoRule{Kind: "geosite", Code: "cn"},
		},
		"manual-ai": {
			ID:         "manual-ai",
			Name:       "Manual AI",
			SourceKind: "manual",
			Atoms:      []resources.RuleAtom{{Kind: "suffix", Value: "ai.example"}},
		},
		"remote-global": {
			ID:         "remote-global",
			Name:       "Global Remote",
			SourceKind: "remote",
			RemoteVariants: &resources.RemoteVariants{
				Mihomo:  &resources.RemoteRule{URL: "https://198.51.100.10/global.mrs", Format: "mihomo_mrs", MatchKind: "domain"},
				Singbox: &resources.RemoteRule{URL: "https://198.51.100.10/global.srs", Format: "singbox_binary", MatchKind: "domain"},
			},
		},
	}

	build := func(format string, order []string) (generation.FullSnapshot, string) {
		cfg := resources.Configuration{ID: "cfg-1", DnsPolicyRef: "dp-1"}
		dp := &resources.DnsPolicy{
			ID:   "dp-1",
			Name: "DNS",
			Mode: resources.DNSLocal,
			LocalDNS: resources.DNSDefinition{
				Enabled:           true,
				DefaultResolverID: "res-default",
				Resolvers: []resources.DNSResolver{
					{ID: "res-default", Name: "Default", Protocol: "https", Address: "1.1.1.1/dns-query", Outbound: &direct},
					{ID: "res-match", Name: "Matched", Protocol: "https", Address: "223.5.5.5/dns-query", Outbound: &direct},
				},
				Matches: []resources.DNSMatch{
					{ID: "m1", ResolverID: "res-match", RuleSetIDs: order},
				},
			},
		}
		snap := generation.Snapshot{Target: resources.Target{ID: "t1", Format: format}}
		full, issues := generation.ResolvePolicies(cfg, nil, dp, ruleSets, snap, resources.Scope{}, resources.WorkspaceCatalog{})
		if len(issues) > 0 {
			t.Fatalf("ResolvePolicies(%s) unexpected issues: %+v", format, issues)
		}
		full.Geo = generation.DefaultGeoSettings()
		hash, err := generation.DependencyHash(full, cfg, nil, 1)
		if err != nil {
			t.Fatalf("DependencyHash: %v", err)
		}
		return full, hash
	}

	orderA := []string{"geo-cn", "manual-ai", "remote-global"}
	orderB := []string{"remote-global", "manual-ai", "geo-cn"}

	mhA, hashMhA := build("mihomo", orderA)
	mhB, hashMhB := build("mihomo", orderB)
	if hashMhA == hashMhB {
		t.Fatal("reordering DNSMatch.RuleSetIDs must invalidate Mihomo dependency hash")
	}

	mihomoKeys := func(full generation.FullSnapshot) []string {
		raw, issues, err := mihomo.Compiler{}.Compile(full)
		if err != nil || len(issues) > 0 {
			t.Fatalf("mihomo compile failed: err=%v issues=%+v", err, issues)
		}
		var doc yaml.Node
		if err := yaml.Unmarshal(raw, &doc); err != nil {
			t.Fatalf("yaml unmarshal: %v", err)
		}
		root := doc.Content[0]
		for i := 0; i < len(root.Content); i += 2 {
			if root.Content[i].Value != "dns" {
				continue
			}
			dnsNode := root.Content[i+1]
			for j := 0; j < len(dnsNode.Content); j += 2 {
				if dnsNode.Content[j].Value != "nameserver-policy" {
					continue
				}
				pol := dnsNode.Content[j+1]
				keys := make([]string, 0, len(pol.Content)/2)
				for k := 0; k < len(pol.Content); k += 2 {
					keys = append(keys, pol.Content[k].Value)
				}
				return keys
			}
		}
		t.Fatal("nameserver-policy missing")
		return nil
	}

	gotMhA := mihomoKeys(mhA)
	gotMhB := mihomoKeys(mhB)
	if !reflect.DeepEqual(gotMhA, []string{"geosite:cn", "+.ai.example", "rule-set:Global Remote"}) {
		t.Fatalf("mihomo orderA = %v", gotMhA)
	}
	if !reflect.DeepEqual(gotMhB, []string{"rule-set:Global Remote", "+.ai.example", "geosite:cn"}) {
		t.Fatalf("mihomo orderB = %v", gotMhB)
	}

	sbA, hashSbA := build("singbox", orderA)
	sbB, hashSbB := build("singbox", orderB)
	if hashSbA == hashSbB {
		t.Fatal("reordering DNSMatch.RuleSetIDs must invalidate Sing-box dependency hash")
	}

	singboxFields := func(full generation.FullSnapshot) []string {
		raw, issues, err := singbox.Compiler{}.Compile(full)
		if err != nil || len(issues) > 0 {
			t.Fatalf("singbox compile failed: err=%v issues=%+v", err, issues)
		}
		var doc map[string]any
		if err := json.Unmarshal(raw, &doc); err != nil {
			t.Fatalf("json unmarshal: %v", err)
		}
		rules := doc["dns"].(map[string]any)["rules"].([]any)
		out := make([]string, 0, len(rules))
		for _, item := range rules {
			m := item.(map[string]any)
			if vals, ok := m["domain_suffix"].([]any); ok {
				out = append(out, "suffix:"+vals[0].(string))
			} else if vals, ok := m["rule_set"].([]any); ok {
				out = append(out, "set:"+vals[0].(string))
			}
		}
		return out
	}

	gotSbA := singboxFields(sbA)
	gotSbB := singboxFields(sbB)
	if len(gotSbA) != 3 || gotSbA[1] != "suffix:ai.example" || gotSbA[0] == gotSbB[0] || gotSbB[1] != "suffix:ai.example" {
		t.Fatalf("singbox order mismatch: A=%v B=%v", gotSbA, gotSbB)
	}
}

func TestDNSMatchLegacyUnmarshalAndIPBootstrapValidationAndBuiltinPacks(t *testing.T) {
	var legacy resources.DNSMatch
	if err := json.Unmarshal([]byte(`{"ruleSetId":"rs-1","resolverId":"r1"}`), &legacy); err != nil {
		t.Fatalf("legacy unmarshal: %v", err)
	}
	if !reflect.DeepEqual(legacy.RuleSetIDs, []string{"rs-1"}) || legacy.ResolverID != "r1" {
		t.Fatalf("unexpected legacy match: %+v", legacy)
	}

	dns := resources.DNSDefinition{
		Enabled:           true,
		DefaultResolverID: "r1",
		Resolvers: []resources.DNSResolver{
			{ID: "r1", Name: "IP DoH", Protocol: "https", Address: "1.1.1.1/dns-query", BootstrapID: "r2"},
			{ID: "r2", Name: "Boot", Protocol: "udp", Address: "223.5.5.5"},
		},
	}
	if res := resources.ValidateDNSDefinition(dns, nil, resources.DNSDefinitionOptions{}); res.Code() != "INVALID_DNS_BOOTSTRAP" {
		t.Fatalf("expected INVALID_DNS_BOOTSTRAP for IP literal with bootstrapId, got %+v", res)
	}

	packs := resources.BuiltinDnsPacks()
	if len(packs) == 0 || len(packs[0].Presets) == 0 {
		t.Fatal("expected builtin DNS packs")
	}
	for _, pack := range packs {
		for _, preset := range pack.Presets {
			parsed, res := resources.ParseDNSResolverAddress(resources.DNSResolver{
				ID:       preset.Key,
				Name:     preset.Name,
				Protocol: preset.Protocol,
				Address:  preset.Address,
			})
			if !res.OK() {
				t.Fatalf("preset %s invalid: %+v", preset.Key, res)
			}
			if _, err := netip.ParseAddr(parsed.Hostname()); err != nil {
				t.Fatalf("builtin preset %s should use IP-literal host to avoid bootstrap traps, got %s", preset.Key, parsed.Hostname())
			}
		}
	}
}

func TestDirectRemoteRuleSetAutoBreaksDNSBootstrapCycleViaProxy(t *testing.T) {
	direct := resources.Ref{Kind: "builtin", ID: "DIRECT"}
	proxyGroup := resources.Ref{Kind: "group", ID: "grp-proxy"}
	nodeRef := resources.Ref{Kind: "node", ID: "n1"}

	ruleSets := map[string]resources.RuleSet{
		"cn-remote": {
			ID:         "cn-remote",
			Name:       "China Remote",
			SourceKind: "remote",
			RemoteVariants: &resources.RemoteVariants{
				Mihomo:  &resources.RemoteRule{URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/meta/geo/geosite/cn.mrs", Format: "mihomo_mrs", MatchKind: "domain"},
				Singbox: &resources.RemoteRule{URL: "https://raw.githubusercontent.com/SagerNet/sing-geosite/rule-set/geosite-cn.srs", Format: "singbox_binary", MatchKind: "domain"},
			},
		},
		"ai-remote": {
			ID:         "ai-remote",
			Name:       "AI Remote",
			SourceKind: "remote",
			RemoteVariants: &resources.RemoteVariants{
				Mihomo:  &resources.RemoteRule{URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/meta/geo/geosite/category-ai-!cn.mrs", Format: "mihomo_mrs", MatchKind: "domain"},
				Singbox: &resources.RemoteRule{URL: "https://raw.githubusercontent.com/SagerNet/sing-geosite/rule-set/geosite-category-ai-!cn.srs", Format: "singbox_binary", MatchKind: "domain"},
			},
		},
	}

	cfg := resources.Configuration{
		ID:               "cfg-1",
		RoutingPolicyRef: "rp-1",
		DnsPolicyRef:     "dp-1",
		Groups: []resources.Group{
			{ID: "grp-proxy", Name: "Auto Proxy", Mode: "select", Members: []resources.Ref{nodeRef}},
		},
	}
	rp := &resources.RoutingPolicy{
		ID:   "rp-1",
		Name: "Routing",
		Mode: resources.RoutingReplace,
		LocalRules: []resources.RoutingRule{
			{ID: "r-cn", Name: "CN", RuleSetIDs: []string{"cn-remote"}, Outbound: direct},
			{ID: "r-ai", Name: "AI", RuleSetIDs: []string{"ai-remote"}, Outbound: proxyGroup},
			{ID: "r-final", Name: "Final", Final: true, Outbound: proxyGroup},
		},
	}
	dp := &resources.DnsPolicy{
		ID:   "dp-1",
		Name: "DNS",
		Mode: resources.DNSLocal,
		LocalDNS: resources.DNSDefinition{
			Enabled:           true,
			DefaultResolverID: "res-cn",
			Resolvers: []resources.DNSResolver{
				{ID: "res-proxy", Name: "Cloudflare DoH", Protocol: "https", Address: "1.1.1.1/dns-query", Outbound: &proxyGroup},
				{ID: "res-cn", Name: "AliDNS DoH", Protocol: "https", Address: "223.5.5.5/dns-query", Outbound: &direct},
			},
			Matches: []resources.DNSMatch{
				{ID: "m1", ResolverID: "res-proxy", RuleSetIDs: []string{"ai-remote"}},
				{ID: "m2", ResolverID: "res-cn", RuleSetIDs: []string{"cn-remote"}},
			},
		},
	}
	snap := generation.Snapshot{
		Target: resources.Target{ID: "t1", Format: "mihomo"},
		Nodes: []generation.Selection{{
			NodeID: "n1",
			Definition: generation.Definition{
				Name: "Node 1",
				Connection: source.Connection{
					Protocol: "ss", Server: "198.51.100.1", Port: 443, Cipher: "aes-128-gcm", Credential: "secret",
				},
			},
		}},
	}
	scope := resources.Scope{
		Nodes:  []string{"n1"},
		Groups: []string{"grp-proxy"},
	}
	full, issues := generation.ResolvePolicies(cfg, rp, dp, ruleSets, snap, scope, resources.WorkspaceCatalog{})
	if len(issues) > 0 {
		t.Fatalf("ResolvePolicies issues: %+v", issues)
	}
	raw, compileIssues, err := mihomo.Compiler{}.Compile(full)
	if err != nil || len(compileIssues) > 0 {
		t.Fatalf("expected auto cycle-break via proxy group, got err=%v issues=%+v", err, compileIssues)
	}
	var doc map[string]any
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("yaml unmarshal: %v", err)
	}
	providers := doc["rule-providers"].(map[string]any)
	cnProvider := providers["China Remote"].(map[string]any)
	if cnProvider["proxy"] != "Auto Proxy" {
		t.Fatalf("expected China Remote provider to download via Auto Proxy to avoid DNS cycle, got %v", cnProvider["proxy"])
	}
}

func TestProxiedDefaultDNSWithDomainNodeUsesDirectNodeResolver(t *testing.T) {
	direct := resources.Ref{Kind: "builtin", ID: "DIRECT"}
	proxyGroup := resources.Ref{Kind: "group", ID: "grp-proxy"}
	nodeRef := resources.Ref{Kind: "node", ID: "n1"}

	ruleSets := map[string]resources.RuleSet{
		"cn-remote": {
			ID:         "cn-remote",
			Name:       "China Remote",
			SourceKind: "remote",
			RemoteVariants: &resources.RemoteVariants{
				Mihomo:  &resources.RemoteRule{URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/meta/geo/geosite/cn.mrs", Format: "mihomo_mrs", MatchKind: "domain"},
				Singbox: &resources.RemoteRule{URL: "https://raw.githubusercontent.com/SagerNet/sing-geosite/rule-set/geosite-cn.srs", Format: "singbox_binary", MatchKind: "domain"},
			},
		},
		"ai-remote": {
			ID:         "ai-remote",
			Name:       "AI Remote",
			SourceKind: "remote",
			RemoteVariants: &resources.RemoteVariants{
				Mihomo:  &resources.RemoteRule{URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/meta/geo/geosite/category-ai-!cn.mrs", Format: "mihomo_mrs", MatchKind: "domain"},
				Singbox: &resources.RemoteRule{URL: "https://raw.githubusercontent.com/SagerNet/sing-geosite/rule-set/geosite-category-ai-!cn.srs", Format: "singbox_binary", MatchKind: "domain"},
			},
		},
	}

	cfg := resources.Configuration{
		ID:               "cfg-1",
		RoutingPolicyRef: "rp-1",
		DnsPolicyRef:     "dp-1",
		Groups: []resources.Group{
			{ID: "grp-proxy", Name: "Auto Proxy", Mode: "select", Members: []resources.Ref{nodeRef}},
		},
	}
	rp := &resources.RoutingPolicy{
		ID:   "rp-1",
		Name: "Routing",
		Mode: resources.RoutingReplace,
		LocalRules: []resources.RoutingRule{
			{ID: "r-cn", Name: "CN", RuleSetIDs: []string{"cn-remote"}, Outbound: direct},
			{ID: "r-ai", Name: "AI", RuleSetIDs: []string{"ai-remote"}, Outbound: proxyGroup},
			{ID: "r-final", Name: "Final", Final: true, Outbound: proxyGroup},
		},
	}
	// Whitelist mode: DefaultResolverID is proxied Cloudflare DoH, while
	// AliDNS DoH (DIRECT) is also present in resolvers. The proxy node uses a
	// domain server address so NeedsNodeDNS is true.
	dp := &resources.DnsPolicy{
		ID:   "dp-1",
		Name: "DNS",
		Mode: resources.DNSLocal,
		LocalDNS: resources.DNSDefinition{
			Enabled:           true,
			DefaultResolverID: "res-proxy",
			Resolvers: []resources.DNSResolver{
				{ID: "res-proxy", Name: "Cloudflare DoH", Protocol: "https", Address: "1.1.1.1/dns-query", Outbound: &proxyGroup},
				{ID: "res-cn", Name: "AliDNS DoH", Protocol: "https", Address: "223.5.5.5/dns-query", Outbound: &direct},
			},
			Matches: []resources.DNSMatch{
				{ID: "m1", ResolverID: "res-proxy", RuleSetIDs: []string{"ai-remote"}},
				{ID: "m2", ResolverID: "res-cn", RuleSetIDs: []string{"cn-remote"}},
			},
		},
	}
	scope := resources.Scope{
		Nodes:  []string{"n1"},
		Groups: []string{"grp-proxy"},
	}

	makeSnap := func(format string) generation.FullSnapshot {
		snap := generation.Snapshot{
			Target: resources.Target{ID: "t-" + format, Format: format},
			Nodes: []generation.Selection{{
				NodeID: "n1",
				Definition: generation.Definition{
					Name: "Domain Node",
					Connection: source.Connection{
						Protocol: "ss", Server: "proxy-node.example.com", Port: 443, Cipher: "aes-128-gcm", Credential: "secret",
					},
				},
			}},
		}
		full, issues := generation.ResolvePolicies(cfg, rp, dp, ruleSets, snap, scope, resources.WorkspaceCatalog{})
		if len(issues) > 0 {
			t.Fatalf("ResolvePolicies(%s) issues: %+v", format, issues)
		}
		return full
	}

	mhRaw, mhIssues, err := mihomo.Compiler{}.Compile(makeSnap("mihomo"))
	if err != nil || len(mhIssues) > 0 {
		t.Fatalf("mihomo compile failed: err=%v issues=%+v", err, mhIssues)
	}
	var mhDoc map[string]any
	if err := yaml.Unmarshal(mhRaw, &mhDoc); err != nil {
		t.Fatalf("yaml unmarshal: %v", err)
	}
	mhDNS := mhDoc["dns"].(map[string]any)
	if !reflect.DeepEqual(mhDNS["nameserver"], []any{"https://1.1.1.1/dns-query#Auto Proxy"}) {
		t.Fatalf("mihomo nameserver = %v", mhDNS["nameserver"])
	}
	if !reflect.DeepEqual(mhDNS["proxy-server-nameserver"], []any{"https://223.5.5.5/dns-query#DIRECT"}) {
		t.Fatalf("mihomo proxy-server-nameserver = %v", mhDNS["proxy-server-nameserver"])
	}
	if !reflect.DeepEqual(mhDNS["default-nameserver"], []any{"https://223.5.5.5/dns-query#DIRECT"}) {
		t.Fatalf("mihomo default-nameserver = %v", mhDNS["default-nameserver"])
	}

	sbRaw, sbIssues, err := singbox.Compiler{}.Compile(makeSnap("singbox"))
	if err != nil || len(sbIssues) > 0 {
		t.Fatalf("singbox compile failed: err=%v issues=%+v", err, sbIssues)
	}
	var sbDoc map[string]any
	if err := json.Unmarshal(sbRaw, &sbDoc); err != nil {
		t.Fatalf("json unmarshal: %v", err)
	}
	if sbDoc["dns"].(map[string]any)["final"] != "Cloudflare DoH" {
		t.Fatalf("singbox dns.final = %v", sbDoc["dns"].(map[string]any)["final"])
	}
	if sbDoc["route"].(map[string]any)["default_domain_resolver"] != "AliDNS DoH" {
		t.Fatalf("singbox route.default_domain_resolver = %v", sbDoc["route"].(map[string]any)["default_domain_resolver"])
	}
}
