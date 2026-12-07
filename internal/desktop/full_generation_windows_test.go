package desktop

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
	"relayloom/internal/adapters/target/shared"
	"relayloom/internal/domain/resources"
	"relayloom/internal/infrastructure/sqlite"
)

func TestFullTargetsCompileFixtureAndRequireExplicitBinding(t *testing.T) {
	ctx := t.Context()
	workspace, err := sqlite.OpenWorkspace(ctx, filepath.Join(t.TempDir(), "workspace"))
	if err != nil {
		t.Fatal(err)
	}
	defer workspace.Close()
	host := NewWorkspaceService(workspace)
	sources, configs, policies := NewSourceService(host), NewConfigService(host), NewPolicyService(host)
	draft := sources.PreviewImport(ctx, ImportDraft{Name: "Local fixture", Kind: "text", Text: "ss://aes-128-gcm:fixture-credential@127.0.0.1:12345#loopback"})
	if !draft.OK {
		t.Fatal(draft.Error)
	}
	imported := sources.CommitImport(ctx, ImportConfirmation{Token: draft.Data.Token})
	if !imported.OK {
		t.Fatal(imported.Error)
	}
	rp := requireGenerationResult(t, policies.CreateRoutingPolicy(ctx, RoutingPolicyDraft{Definition: resources.RoutingPolicy{
		Name: "Fixture Final", Mode: resources.RoutingReplace,
		LocalRules: []resources.RoutingRule{{ID: "final", Name: "Final", Final: true}},
	}}))
	unbound := configs.Create(ctx, ConfigDraft{Definition: resources.Configuration{
		Name:             "Unbound fixture",
		Scope:            []resources.Ref{{Kind: "source", ID: imported.Data.SourceID}},
		RoutingPolicyRef: rp.ID,
		Targets:          []resources.Target{{Format: "mihomo"}, {Format: "singbox"}},
	}})
	if !unbound.OK {
		t.Fatal(unbound.Error)
	}
	for _, tgt := range unbound.Data.Targets {
		_, _, issues, err := configs.compileTarget(ctx, *unbound.Data, tgt, nil)
		if err != nil || len(issues) == 0 || issues[0].Code != "MISSING_CATEGORY_BINDING" {
			t.Fatalf("expected MISSING_CATEGORY_BINDING for unbound final on %s, got issues=%+v err=%v", tgt.Format, issues, err)
		}
	}
	rpBound := requireGenerationResult(t, policies.CreateRoutingPolicy(ctx, RoutingPolicyDraft{Definition: resources.RoutingPolicy{
		Name: "Fixture Final Bound", Mode: resources.RoutingReplace,
		LocalRules: []resources.RoutingRule{{ID: "final", Name: "Final", Final: true, Outbound: resources.Ref{Kind: "builtin", ID: "REJECT"}}},
	}}))
	config := configs.Create(ctx, ConfigDraft{Definition: resources.Configuration{
		Name:             "Complete fixture",
		Scope:            []resources.Ref{{Kind: "source", ID: imported.Data.SourceID}},
		RoutingPolicyRef: rpBound.ID,
		Targets:          []resources.Target{{Format: "mihomo"}, {Format: "singbox"}},
	}})
	if !config.OK {
		t.Fatal(config.Error)
	}
	for _, target := range config.Data.Targets {
		_, data, issues, err := configs.compileTarget(ctx, *config.Data, target, nil)
		if err != nil || len(issues) != 0 || !bytes.Contains(data, []byte("127.0.0.1")) {
			t.Fatalf("%s compile: %v %v", target.Format, issues, err)
		}
		final := `"action": "reject"`
		if target.Format == "mihomo" {
			final = "MATCH,REJECT"
		}
		if !bytes.Contains(data, []byte(final)) {
			t.Fatalf("%s omitted explicit reject", target.Format)
		}
	}
}

func TestFullTargetsCompileWorkspaceProtocolsGroupsRemoteRulesAndDNS(t *testing.T) {
	ctx := t.Context()
	workspace, err := sqlite.OpenWorkspace(ctx, filepath.Join(t.TempDir(), "workspace"))
	if err != nil {
		t.Fatal(err)
	}
	defer workspace.Close()
	host := NewWorkspaceService(workspace)
	sources, configs, policies := NewSourceService(host), NewConfigService(host), NewPolicyService(host)
	draft := sources.PreviewImport(ctx, ImportDraft{Name: "Synthetic four protocols", Kind: "text", Text: strings.Join([]string{
		"ss://aes-128-gcm:relayloom-fixture@127.0.0.1:12341#Alpha",
		"vless://04e21f9e-b9c9-4b1b-a2fe-2ad8cf996305@127.0.0.1:12342?security=tls&type=ws&path=%2Ffixture&host=ws.example&sni=edge.example#Bravo",
		"trojan://relayloom-fixture@127.0.0.1:12343?sni=edge.example&alpn=h2#Charlie",
		"hysteria2://relayloom-fixture@127.0.0.1:12344?sni=edge.example&obfs=salamander&obfs-password=fixture#Delta",
	}, "\n")})
	imported := requireGenerationResult(t, sources.CommitImport(ctx, ImportConfirmation{Token: requireGenerationResult(t, draft).Token}))
	src := resources.Ref{Kind: "source", ID: imported.SourceID}
	catalog, err := workspace.WorkspaceCatalog(ctx)
	if err != nil {
		t.Fatal(err)
	}
	nodeIDs := catalog.SourceNodes[src.ID]
	if len(nodeIDs) != 4 {
		t.Fatalf("expected four normalized logical nodes, got %d", len(nodeIDs))
	}
	node := resources.Ref{Kind: "node", ID: nodeIDs[len(nodeIDs)-1]}
	autoID, selectID, fixedID := "grp-auto", "grp-select", "grp-fixed"
	autoRef := resources.Ref{Kind: "group", ID: autoID}
	selected := resources.Ref{Kind: "group", ID: selectID}
	fixedRef := resources.Ref{Kind: "group", ID: fixedID}
	loopback := resources.Ref{Kind: "builtin", ID: "DIRECT"}
	reject := resources.Ref{Kind: "builtin", ID: "REJECT"}
	localSet := requireGenerationResult(t, policies.CreateRuleSet(ctx, RuleSetDraft{Definition: resources.RuleSet{
		Name: "Inline DNS match", SourceKind: "manual",
		Atoms: []resources.RuleAtom{{Kind: "suffix", Value: "fixture.example"}},
	}}))
	dns := resources.DNSDefinition{
		Enabled:           true,
		DefaultResolverID: "https",
		Resolvers: []resources.DNSResolver{
			{ID: "udp", Name: "UDP bootstrap", Protocol: "udp", Address: "127.0.0.1:5300", Outbound: &loopback},
			{ID: "https", Name: "HTTPS", Protocol: "https", Address: "resolver.fixture.example/dns-query", BootstrapID: "udp", Outbound: &loopback},
			{ID: "proxied", Name: "Proxied HTTPS", Protocol: "https", Address: "127.0.0.1:8543/dns-query", Outbound: &fixedRef},
		},
		Matches: []resources.DNSMatch{{RuleSetIDs: []string{localSet.ID}, ResolverID: "proxied"}},
	}
	dp := requireGenerationResult(t, policies.CreateDnsPolicy(ctx, DnsPolicyDraft{Definition: resources.DnsPolicy{
		Name: "Full DNS", Mode: resources.DNSLocal, LocalDNS: dns,
	}}))
	for _, tc := range []struct {
		format, remoteFormat, groupKey, memberKey, nodeKey string
		decode                                             func([]byte, any) error
	}{
		{"mihomo", "mihomo_yaml", "proxy-groups", "proxies", "proxies", yaml.Unmarshal},
		{"singbox", "singbox_source", "outbounds", "outbounds", "outbounds", json.Unmarshal},
	} {
		t.Run(tc.format, func(t *testing.T) {
			remoteSet := requireGenerationResult(t, policies.CreateRuleSet(ctx, RuleSetDraft{Definition: resources.RuleSet{
				Name: "Remote " + tc.format, SourceKind: "remote",
				Remote: &resources.RemoteRule{
					URL: "http://127.0.0.1:8765/rules", Format: tc.remoteFormat, MatchKind: "domain",
				},
			}}))
			rp := requireGenerationResult(t, policies.CreateRoutingPolicy(ctx, RoutingPolicyDraft{Definition: resources.RoutingPolicy{
				Name: "Full " + tc.format + " Routing", Mode: resources.RoutingReplace,
				LocalRules: []resources.RoutingRule{
					{ID: "r-remote", Name: "Remote", RuleSetIDs: []string{remoteSet.ID}, Outbound: loopback},
					{ID: "r-inline", Name: "Inline", RuleSetIDs: []string{localSet.ID}, Outbound: fixedRef},
					{ID: "r-final", Name: "Final", Final: true, Outbound: reject},
				},
			}}))
			cfg := requireGenerationResult(t, configs.Create(ctx, ConfigDraft{Definition: resources.Configuration{
				Name:  "Full " + tc.format,
				Scope: []resources.Ref{src},
				Groups: []resources.Group{
					{ID: autoID, Name: "Latency", Mode: "urltest", Members: []resources.Ref{src}},
					{ID: selectID, Name: "Manual", Mode: "select", Members: []resources.Ref{node, src, autoRef}},
					{ID: fixedID, Name: "Fixed", Mode: "fixed", Selected: &selected, Members: []resources.Ref{node, selected}},
				},
				RoutingPolicyRef: rp.ID,
				DnsPolicyRef:     dp.ID,
				Targets:          []resources.Target{{Format: tc.format}},
			}}))
			target := cfg.Targets[0]
			check := requireGenerationResult(t, configs.preflightTarget(ctx, GroupRequest{ID: target.ID}))
			if len(check.Selections) != 4 || len(check.Diagnostics) != 0 {
				t.Fatalf("preflight failed: %v", check)
			}
			_, data, issues, err := configs.compileTarget(ctx, *cfg, target, nil)
			if err != nil || len(issues) != 0 {
				t.Fatalf("compile: %v %v", issues, err)
			}
			var artifact map[string]any
			if err := tc.decode(data, &artifact); err != nil {
				t.Fatal(err)
			}
			nameKey, ss := "name", "ss"
			if tc.format == "singbox" {
				nameKey, ss = "tag", "shadowsocks"
			}
			byName := func(key string) map[string]map[string]any {
				items := make(map[string]map[string]any)
				for _, entry := range artifact[key].([]any) {
					item := entry.(map[string]any)
					items[item[nameKey].(string)] = item
				}
				return items
			}
			nodes := byName(tc.nodeKey)
			protocols := map[string]bool{}
			for _, name := range []string{"Alpha", "Bravo", "Charlie", "Delta"} {
				if item, ok := nodes[name]; ok {
					protocols[item["type"].(string)] = true
				}
			}
			if !reflect.DeepEqual(protocols, map[string]bool{ss: true, "vless": true, "trojan": true, "hysteria2": true}) {
				t.Fatalf("protocols missing from generated target: %v", protocols)
			}
			groups := byName(tc.groupKey)
			latencyMembers := groups["Latency"][tc.memberKey].([]any)
			wantMembers := append([]any{latencyMembers[len(latencyMembers)-1]}, latencyMembers[:len(latencyMembers)-1]...)
			wantMembers = append(wantMembers, "Latency")
			if len(latencyMembers) != 4 || !reflect.DeepEqual(groups["Manual"][tc.memberKey], wantMembers) ||
				!reflect.DeepEqual(groups["Fixed"][tc.memberKey], []any{"Manual"}) {
				t.Fatal("dynamic expansion, deduplication or fixed group changed")
			}
			remoteTag := remoteSet.Name // Mihomo providers are not cache keys.
			if tc.format == "singbox" {
				// sing-box rule-set tags carry their cache identity marker.
				remoteTag += " (" + shared.IdentitySuffix(remoteSet.ID) + ")"
			}
			assertFullTargetPolicies(t, tc.format, artifact, "Fixed", remoteTag, dns)
		})
	}
}

func requireGenerationResult[T any](t *testing.T, result Result[T]) *T {
	t.Helper()
	if !result.OK {
		t.Fatal(result.Error)
	}
	return result.Data
}

func assertFullTargetPolicies(t *testing.T, format string, artifact map[string]any, groupTag, remoteTag string, dns resources.DNSDefinition) {
	t.Helper()
	dnsConfig := artifact["dns"].(map[string]any)
	if format == "mihomo" {
		rules := artifact["rules"].([]any)
		provider := artifact["rule-providers"].(map[string]any)[remoteTag].(map[string]any)
		if rules[0] != "RULE-SET,"+remoteTag+",DIRECT" || rules[1] != "DOMAIN-SUFFIX,fixture.example,"+groupTag ||
			rules[len(rules)-1] != "MATCH,REJECT" || provider["proxy"] != "DIRECT" ||
			!reflect.DeepEqual(dnsConfig["nameserver"], []any{"https://resolver.fixture.example/dns-query#DIRECT"}) ||
			dnsConfig["nameserver-policy"].(map[string]any)["+.fixture.example"] != "https://127.0.0.1:8543/dns-query#"+groupTag ||
			!reflect.DeepEqual(dnsConfig["default-nameserver"], []any{"udp://127.0.0.1:5300#DIRECT"}) {
			t.Fatal("Mihomo provider, route order, or DNS bootstrap/detour changed")
		}
		return
	}
	route := artifact["route"].(map[string]any)
	rules := route["rules"].([]any)
	provider := route["rule_set"].([]any)[0].(map[string]any)
	servers := dnsConfig["servers"].([]any)
	https, proxied := servers[1].(map[string]any), servers[2].(map[string]any)
	resolverName := func(id string) string {
		for _, resolver := range dns.Resolvers {
			if resolver.ID == id {
				return resolver.Name
			}
		}
		return id
	}
	if !reflect.DeepEqual(rules[2].(map[string]any)["rule_set"], []any{remoteTag}) ||
		rules[3].(map[string]any)["outbound"] != groupTag || rules[len(rules)-1].(map[string]any)["action"] != "reject" ||
		provider["http_client"] == nil || proxied["detour"] != groupTag ||
		https["domain_resolver"] != resolverName(dns.Resolvers[0].ID) || dnsConfig["final"] != resolverName(dns.DefaultResolverID) {
		t.Fatal("sing-box provider, route order, or DNS bootstrap/detour changed")
	}
}
