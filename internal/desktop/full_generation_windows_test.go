package desktop

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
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
	sources, configs, policies := NewSourceService(host), NewConfigService(host), NewPoliciesService(host)
	draft := sources.PreviewImport(ctx, ImportDraft{Name: "Local fixture", Kind: "text", Text: "ss://aes-128-gcm:fixture-credential@127.0.0.1:12345#loopback"})
	if !draft.OK {
		t.Fatal(draft.Error)
	}
	imported := sources.CommitImport(ctx, ImportConfirmation{Token: draft.Data.Token})
	if !imported.OK {
		t.Fatal(imported.Error)
	}
	policy := policies.CreateRouting(ctx, RoutingDraft{Name: "Final", Classifications: []resources.Classification{{Name: "Final", Final: true}}})
	if !policy.OK {
		t.Fatal(policy.Error)
	}
	config := configs.Create(ctx, ConfigDraft{Definition: resources.Configuration{Name: "Complete fixture", RoutingPolicyID: policy.Data.ID, Scope: []resources.Ref{{Kind: "source", ID: imported.Data.SourceID}}, Targets: []resources.Target{{Format: "mihomo"}, {Format: "singbox"}}}})
	if !config.OK {
		t.Fatal(config.Error)
	}
	for _, target := range config.Data.Targets {
		_, data, issues, err := configs.compileTarget(ctx, *config.Data, target, nil)
		if err != nil || len(data) != 0 || len(issues) != 1 || issues[0].Code != "BINDING_MISSING" {
			t.Fatalf("%s accepted unbound final: %v %v", target.Format, issues, err)
		}
	}
	config.Data.RoutingBindings = []resources.Binding{{RequirementID: policy.Data.Classifications[0].ID, Outbound: resources.Ref{Kind: "builtin", ID: "REJECT"}}}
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
	sources, configs, library, policies := NewSourceService(host), NewConfigService(host), NewResourcesService(host), NewPoliciesService(host)
	draft := sources.PreviewImport(ctx, ImportDraft{Name: "Synthetic four protocols", Kind: "text", Text: strings.Join([]string{
		"ss://aes-128-gcm:relayloom-fixture@127.0.0.1:12341#Alpha",
		"vless://04e21f9e-b9c9-4b1b-a2fe-2ad8cf996305@127.0.0.1:12342?security=tls&type=ws&path=%2Ffixture&host=ws.example&sni=edge.example#Bravo",
		"trojan://relayloom-fixture@127.0.0.1:12343?sni=edge.example&alpn=h2#Charlie",
		"hysteria2://relayloom-fixture@127.0.0.1:12344?sni=edge.example&obfs=salamander&obfs-password=fixture#Delta",
	}, "\n")})
	imported := requireGenerationResult(t, sources.CommitImport(ctx, ImportConfirmation{Token: requireGenerationResult(t, draft).Token}))
	src := resources.Ref{Kind: "source", ID: imported.SourceID}
	graph, err := workspace.GroupGraph(ctx)
	if err != nil {
		t.Fatal(err)
	}
	nodeIDs := graph.SourceNodes[src.ID]
	if len(nodeIDs) != 4 {
		t.Fatalf("expected four normalized logical nodes, got %d", len(nodeIDs))
	}
	node := resources.Ref{Kind: "node", ID: nodeIDs[len(nodeIDs)-1]}
	auto := requireGenerationResult(t, library.CreateGroup(ctx, GroupDraft{Name: "Latency", Mode: "urltest", Members: []resources.Ref{src}}))
	autoRef := resources.Ref{Kind: "group", ID: auto.ID}
	selectGroup := requireGenerationResult(t, library.CreateGroup(ctx, GroupDraft{
		Name: "Manual", Mode: "select", Members: []resources.Ref{node, src, autoRef},
	}))
	selected := resources.Ref{Kind: "group", ID: selectGroup.ID}
	fixed := requireGenerationResult(t, library.CreateGroup(ctx, GroupDraft{Name: "Fixed", Mode: "fixed", Selected: &selected, Members: []resources.Ref{node, selected}}))
	fixedRef := resources.Ref{Kind: "group", ID: fixed.ID}
	loopback := resources.Ref{Kind: "builtin", ID: "DIRECT"}
	reject := resources.Ref{Kind: "builtin", ID: "REJECT"}
	localNode := requireGenerationResult(t, library.SaveRuleNode(ctx, RuleNodeDraft{
		Name: "Inline DNS match", SourceKind: "manual", Atoms: []resources.RuleAtom{{Kind: "suffix", Value: "fixture.example"}},
	}))
	localSet := requireGenerationResult(t, library.SaveRuleSet(ctx, RuleSetDraft{
		Name: "Inline rule set", Members: []resources.Ref{{Kind: "rule_node", ID: localNode.ID}},
	}))
	dns := requireGenerationResult(t, policies.CreateDNS(ctx, DNSDraft{Policy: resources.DNSPolicy{
		Name: "Synthetic DNS", DefaultResolverID: "https",
		Requirements: []resources.DNSRequirement{{ID: "local", Name: "Local bootstrap"}, {ID: "proxy", Name: "Proxy DNS"}},
		Resolvers: []resources.DNSResolver{
			{ID: "udp", Name: "UDP bootstrap", Protocol: "udp", Address: "127.0.0.1:5300", RequirementID: "local"},
			{ID: "https", Name: "HTTPS", Protocol: "https", Address: "resolver.fixture.example/dns-query", BootstrapID: "udp", RequirementID: "local"},
			{ID: "proxied", Name: "Proxied HTTPS", Protocol: "https", Address: "127.0.0.1:8543/dns-query", RequirementID: "proxy"},
		},
		Matches: []resources.DNSMatch{{RuleSetID: localSet.ID, ResolverID: "proxied"}},
	}}))
	for _, tc := range []struct {
		format, remoteFormat, groupKey, memberKey, nodeKey string
		decode                                             func([]byte, any) error
	}{
		{"mihomo", "mihomo_yaml", "proxy-groups", "proxies", "proxies", yaml.Unmarshal},
		{"singbox", "singbox_source", "outbounds", "outbounds", "outbounds", json.Unmarshal},
	} {
		t.Run(tc.format, func(t *testing.T) {
			remote := requireGenerationResult(t, library.SaveRuleNode(ctx, RuleNodeDraft{
				Name: "Remote " + tc.format, SourceKind: "remote", Remote: &resources.RemoteRule{
					URL: "http://127.0.0.1:8765/rules", Format: tc.remoteFormat, MatchKind: "domain",
				},
			}))
			remoteSet := requireGenerationResult(t, library.SaveRuleSet(ctx, RuleSetDraft{
				Name: "Remote set " + tc.format, Members: []resources.Ref{{Kind: "rule_node", ID: remote.ID}},
			}))
			routing := requireGenerationResult(t, policies.CreateRouting(ctx, RoutingDraft{
				Name: "Policy " + tc.format, Classifications: []resources.Classification{
					{Name: "Remote", RuleSetIDs: []string{remoteSet.ID}},
					{Name: "Inline", RuleSetIDs: []string{localSet.ID}},
					{Name: "Final", Final: true},
				},
			}))
			cfg := requireGenerationResult(t, configs.Create(ctx, ConfigDraft{Definition: resources.Configuration{
				Name: "Full " + tc.format, Scope: []resources.Ref{fixedRef}, RoutingPolicyID: routing.ID, DNSPolicyID: dns.ID,
				Targets: []resources.Target{{Format: tc.format}},
				RoutingBindings: []resources.Binding{
					{RequirementID: routing.Classifications[0].ID, Outbound: loopback},
					{RequirementID: routing.Classifications[1].ID, Outbound: fixedRef},
					{RequirementID: routing.Classifications[2].ID, Outbound: reject},
				},
				DNSBindings: []resources.Binding{
					{RequirementID: dns.Requirements[0].ID, Outbound: loopback},
					{RequirementID: dns.Requirements[1].ID, Outbound: fixedRef},
				},
			}}))
			target := cfg.Targets[0]
			check := requireGenerationResult(t, configs.PreflightTarget(ctx, GroupRequest{ID: target.ID}))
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
			for id, item := range nodes {
				if strings.HasPrefix(id, "node-") {
					protocols[item["type"].(string)] = true
				}
			}
			if !reflect.DeepEqual(protocols, map[string]bool{ss: true, "vless": true, "trojan": true, "hysteria2": true}) {
				t.Fatalf("protocols missing from generated target: %v", protocols)
			}
			groups := byName(tc.groupKey)
			wantMembers := []any{"node-" + node.ID}
			for _, id := range nodeIDs[:len(nodeIDs)-1] {
				wantMembers = append(wantMembers, "node-"+id)
			}
			wantMembers = append(wantMembers, "group-"+auto.ID)
			if !reflect.DeepEqual(groups["group-"+selected.ID][tc.memberKey], wantMembers) ||
				!reflect.DeepEqual(groups["group-"+fixed.ID][tc.memberKey], []any{"group-" + selected.ID}) {
				t.Fatal("dynamic expansion, deduplication or fixed group changed")
			}
			assertFullTargetPolicies(t, tc.format, artifact, fixed.ID, remote.ID, dns)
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

func assertFullTargetPolicies(t *testing.T, format string, artifact map[string]any, groupID, remoteID string, dns *resources.DNSPolicy) {
	t.Helper()
	groupTag, remoteTag := "group-"+groupID, "rule-"+remoteID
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
	if !reflect.DeepEqual(rules[2].(map[string]any)["rule_set"], []any{remoteTag}) ||
		rules[3].(map[string]any)["outbound"] != groupTag || rules[len(rules)-1].(map[string]any)["action"] != "reject" ||
		provider["http_client"] == nil || proxied["detour"] != groupTag ||
		https["domain_resolver"] != "dns-"+dns.Resolvers[0].ID || dnsConfig["final"] != "dns-"+dns.DefaultResolverID {
		t.Fatal("sing-box provider, route order, or DNS bootstrap/detour changed")
	}
}
