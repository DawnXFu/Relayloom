package resources

import (
	"errors"
	"slices"
	"strconv"
	"testing"

	"relayloom/internal/domain/source"
)

func TestMatchUpstreamRequiresUniqueEvidence(t *testing.T) {
	old := []UpstreamIdentity{
		{Key: "stable", Fingerprint: "original"},
		{Fingerprint: "original"},
		{Fingerprint: "ambiguous"}, {Fingerprint: "ambiguous"},
		{Fingerprint: "multiple-new"},
		{Key: "key-only"},
		{Key: "duplicated"}, {Key: "duplicated"},
	}
	next := []UpstreamIdentity{
		{Fingerprint: "original"},
		{Key: "stable", Fingerprint: "changed"},
		{Fingerprint: "ambiguous"},
		{Fingerprint: "multiple-new"}, {Fingerprint: "multiple-new"},
		{Key: "key-only"}, {Key: "key-only"},
		{Key: "duplicated"}, {},
	}
	if got, want := MatchUpstream(old, next), []int{1, 0, -1, -1, -1, -1, -1, -1, -1}; !slices.Equal(got, want) {
		t.Fatalf("matching %v, want %v", got, want)
	}
}

func TestOwnedSourceRefreshKeepsMatchesAndStickyInvalidation(t *testing.T) {
	allocate := testIDAllocator()
	prior := OwnedSource{ID: "provider", Managed: true, Nodes: []OwnedNode{
		{ID: "stable", DefinitionID: "def-1", UpstreamKey: "provider-id", Fingerprint: "old", Managed: true,
			Connection: source.Connection{Port: 81}},
		{ID: "renamed", DefinitionID: "def-2", Fingerprint: "same", Managed: true},
		{ID: "removed", DefinitionID: "def-3", Fingerprint: "gone", Managed: true},
		{ID: "suppressed", DefinitionID: "def-4", UpstreamKey: "suppressed-key", Fingerprint: "original", Managed: true, Suppressed: true},
		{ID: "manual", DefinitionID: "def-5", UpstreamKey: "manual-key", Fingerprint: "manual", Connection: source.Connection{Port: 80}},
	}}
	incoming := OwnedSource{ID: "draft-provider", Managed: true, Nodes: []OwnedNode{
		{ID: "draft-1", UpstreamKey: "provider-id", Fingerprint: "updated", Connection: source.Connection{Port: 82}},
		{ID: "draft-2", Fingerprint: "same", Name: "Renamed"},
		{ID: "draft-3", UpstreamKey: "suppressed-key", Fingerprint: "changes", Connection: source.Connection{Port: 443}},
		{ID: "draft-4", UpstreamKey: "manual-key", Fingerprint: "different", Connection: source.Connection{Port: 443}},
	}}
	updated, result, err := ReconcileOwnedSource(prior, incoming, allocate)
	if err != nil || updated.ID != prior.ID || result.Changed != 2 || result.Removed != 1 || result.Suppressed != 1 {
		t.Fatalf("refresh result %+v, %v", result, err)
	}
	if updated.Nodes[0].DefinitionID == prior.Nodes[0].DefinitionID || updated.Nodes[0].ID != prior.Nodes[0].ID || updated.Nodes[0].Connection.Port != 82 ||
		updated.Nodes[1].DefinitionID != prior.Nodes[1].DefinitionID || updated.Nodes[1].ID != prior.Nodes[1].ID ||
		!updated.Nodes[2].Suppressed || updated.Nodes[3].Connection.Port != 80 || !updated.Nodes[4].Missing {
		t.Fatalf("unexpected committed nodes %+v", updated.Nodes)
	}
	if result.NodeIDs["draft-3"] != "suppressed" || result.NodeIDs["draft-2"] != "renamed" {
		t.Fatalf("incorrect incoming reference mapping: %+v", result.NodeIDs)
	}
	ref := Ref{Kind: "node", ID: "removed"}
	config := Configuration{Groups: []Group{{ID: "manual-group", Members: []Ref{ref}}}, Snapshot: &ConfigurationSnapshot{
		Sources: []OwnedSource{updated}, Edges: []MemberEdge{{ID: "edge", GroupID: "manual-group", Target: ref}},
	}}
	config.InvalidateMembers("at-first-removal")
	incoming.Nodes = append(incoming.Nodes, OwnedNode{Fingerprint: "gone"})
	returned, _, err := ReconcileOwnedSource(updated, incoming, allocate)
	if err != nil || returned.Nodes[4].ID != "removed" || returned.Nodes[4].Missing {
		t.Fatalf("node did not return with its prior identity: %+v, %v", returned.Nodes, err)
	}
	config.Snapshot.Sources = []OwnedSource{returned}
	config.InvalidateMembers("at-return")
	if edge := config.Snapshot.Edges[0]; edge.InvalidatedAt != "at-first-removal" || edge.ID != "edge" {
		t.Fatalf("return revived a stale edge: %+v", edge)
	}
	config.Snapshot.SyncMemberEdges(config.Groups, "manual-group", func() string { return "reselected" })
	if edge := config.Snapshot.Edges[0]; edge.InvalidatedAt != "" || edge.ID != "reselected" {
		t.Fatalf("explicitly reselected member still invalid: %+v", edge)
	}
	_, _, err = RestoreOwnedNode(returned, OwnedSource{}, "suppressed", allocate)
	if !errors.Is(err, ErrUpstreamNodeUnavailable) || !returned.Nodes[2].Suppressed {
		t.Fatalf("unsuccessful restore cleared suppression: %v", err)
	}
	restored, _, err := RestoreOwnedNode(returned, incoming, "suppressed", allocate)
	if err != nil || restored.Nodes[2].Suppressed || !restored.Nodes[2].Managed || restored.Nodes[2].Connection.Port != 443 {
		t.Fatalf("successful restore did not restore subscription definition: %+v, %v", restored.Nodes[2], err)
	}
}

func TestAmbiguousRefreshAllocatesDistinctNodes(t *testing.T) {
	prior := OwnedSource{ID: "provider", Nodes: []OwnedNode{{ID: "previous", DefinitionID: "previous-conn", Managed: true, Fingerprint: "same"}}}
	incoming := OwnedSource{Nodes: []OwnedNode{{ID: "a", Fingerprint: "same"}, {ID: "b", Fingerprint: "same"}}}
	updated, result, err := ReconcileOwnedSource(prior, incoming, testIDAllocator())
	if err != nil || result.Added != 2 || result.Removed != 1 || result.NodeIDs["a"] == result.NodeIDs["b"] ||
		len(updated.Nodes) != 3 || updated.Nodes[2].ID != "previous" || !updated.Nodes[2].Missing {
		t.Fatalf("ambiguous refresh merged or reused a node: %+v, %+v, %v", updated.Nodes, result, err)
	}
}

func TestSubscriptionRefreshPreservesManualPolicyAndTargets(t *testing.T) {
	groupRef := Ref{Kind: "group", ID: "manual-group"}
	missingRef := Ref{Kind: "node", ID: "old-node"}
	manualRule := RoutingRule{ID: "manual", RuleSetIDs: []string{"manual-set"}, Outbound: missingRef}
	oldRule := RoutingRule{ID: "old", RuleSetIDs: []string{"old-set"}}
	newRule := RoutingRule{ID: "new", RuleSetIDs: []string{"new-set"}, Outbound: groupRef}
	finalRule := RoutingRule{ID: "final", Final: true, Outbound: groupRef}
	oldDNS := DNSDefinition{Enabled: true, DefaultResolverID: "old-dns", Resolvers: []DNSResolver{{ID: "old-dns", Name: "Old", Protocol: "udp", Address: "1.1.1.1"}}}
	newDNS := DNSDefinition{Enabled: true, DefaultResolverID: "new-dns", Resolvers: []DNSResolver{{ID: "new-dns", Name: "New", Protocol: "udp", Address: "8.8.8.8"}}}
	customDNS := DNSDefinition{Enabled: true, DefaultResolverID: "local-dns", Resolvers: []DNSResolver{{ID: "local-dns", Name: "Local", Protocol: "udp", Address: "9.9.9.9"}}}

	bindings := []UpstreamBinding{
		{Kind: "rule_set", LocalID: "old-set", Managed: true},
		{Kind: "routing_rule", LocalID: "old", Managed: true},
		{Kind: "rule_set", LocalID: "suppressed-set", Managed: true, Suppressed: true},
		{Kind: "group", LocalID: "manual-group"},
		{Kind: "group", LocalID: "deleted-group", Managed: true},
	}
	bindingMap := map[Ref]UpstreamBinding{
		{Kind: "routing_rule", ID: "old"}:   {Kind: "routing_rule", LocalID: "old", Managed: true},
		{Kind: "routing_rule", ID: "new"}:   {Kind: "routing_rule", LocalID: "new", Managed: true},
		{Kind: "routing_rule", ID: "final"}: {Kind: "routing_rule", LocalID: "final", Managed: true},
	}

	prior := Configuration{
		ID:               "config",
		Targets:          []Target{{ID: "target", Format: "mihomo"}},
		Groups:           []Group{{ID: "manual-group", Members: []Ref{missingRef}}, {ID: "deleted-group"}},
		RoutingPolicyRef: "rp-1",
		DnsPolicyRef:     "dp-1",
		RuleSetDownloads: []RuleSetDownloadBinding{{RuleSetID: "old-set", Outbound: Ref{Kind: "node", ID: "old-node"}}},
		Snapshot: &ConfigurationSnapshot{
			Bindings: bindings,
			Edges:    []MemberEdge{{ID: "preserved-edge", GroupID: "manual-group", Target: missingRef}},
		},
	}
	incoming := Configuration{
		ID:      "draft",
		Targets: []Target{{ID: "draft-target"}},
		Groups:  []Group{{ID: "manual-group"}},
		// The assembly already reconciled private download overrides: an
		// upstream-controlled set moved to DIRECT, an owned one keeps its node.
		RuleSetDownloads: []RuleSetDownloadBinding{
			{RuleSetID: "new-set", Outbound: Ref{Kind: "builtin", ID: "DIRECT"}},
			{RuleSetID: "owned-set", Outbound: Ref{Kind: "node", ID: "old-node"}},
		},
		Snapshot: &ConfigurationSnapshot{
			Bindings: bindings,
			Sources:  []OwnedSource{{ID: "source", Nodes: []OwnedNode{{ID: "old-node", Missing: true}}}},
		},
	}
	merged, err := MergeUpstreamDefinitions(prior, incoming, "now")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(merged.RuleSetDownloads, incoming.RuleSetDownloads) {
		t.Fatalf("refresh did not adopt the reconciled download overrides: %+v", merged.RuleSetDownloads)
	}
	if merged.ID != prior.ID || !slices.Equal(merged.Targets, prior.Targets) || len(merged.Groups) != 1 ||
		merged.RoutingPolicyRef != "rp-1" || merged.DnsPolicyRef != "dp-1" ||
		merged.Snapshot.Edges[0].ID != "preserved-edge" || merged.Snapshot.Edges[0].InvalidatedAt != "now" {
		t.Fatalf("refresh changed independent definitions or bindings: %+v", merged)
	}

	rpPrior := RoutingPolicy{
		ID: "rp-1", Name: "Policy", Mode: RoutingOverlay,
		Origin:            &PolicyOrigin{SourceConfigID: "config"},
		SubscriptionRules: []RoutingRule{oldRule, finalRule},
		LocalRules:        []RoutingRule{manualRule},
	}
	rpMerged, err := MergeRoutingPolicySubscription(rpPrior, []RoutingRule{newRule, finalRule}, bindingMap, rpPrior.Origin, "now")
	if err != nil {
		t.Fatal(err)
	}
	rules, err := rpMerged.EffectiveRules()
	if err != nil || len(rules) != 3 || rules[0].ID != "manual" || rules[1].ID != "new" || !rules[2].Final {
		t.Fatalf("refresh lost custom rule precedence or fallback: %+v, %v", rules, err)
	}

	dpPrior := DnsPolicy{
		ID: "dp-1", Name: "DNS", Mode: DNSLocal,
		Origin:          &PolicyOrigin{SourceConfigID: "config"},
		SubscriptionDNS: oldDNS,
		LocalDNS:        customDNS,
	}
	dpMerged, err := MergeDnsPolicySubscription(dpPrior, newDNS, dpPrior.Origin, "now")
	if err != nil {
		t.Fatal(err)
	}
	effDNS, err := dpMerged.EffectiveDNS()
	if err != nil || effDNS.DefaultResolverID != customDNS.DefaultResolverID || dpMerged.SubscriptionDNS.DefaultResolverID != newDNS.DefaultResolverID {
		t.Fatalf("refresh mixed DNS layers: %+v, %v", dpMerged, err)
	}
	dpMerged.Mode = PolicyFollow
	follow, err := dpMerged.EffectiveDNS()
	if err != nil || follow.DefaultResolverID != newDNS.DefaultResolverID {
		t.Fatalf("follow did not select the current DNS snapshot: %+v, %v", follow, err)
	}
	rpMerged.LocalRules = append(rpMerged.LocalRules, RoutingRule{ID: "local-final", Final: true})
	if _, err := rpMerged.EffectiveRules(); !errors.Is(err, ErrRoutingRule) {
		t.Fatalf("overlay allowed a second fallback: %v", err)
	}
	rpMerged.Mode = RoutingReplace
	replaced, err := rpMerged.EffectiveRules()
	if err != nil || len(replaced) != 2 || replaced[0].ID != "manual" || !replaced[1].Final {
		t.Fatalf("replace did not choose the complete local policy: %+v, %v", replaced, err)
	}
}

func TestOwnedSourceRefreshRespectsSuppressedAndTakenOverSources(t *testing.T) {
	allocate := testIDAllocator()

	// Suppressed source without restore stays untouched and does not append incoming nodes.
	suppressed := OwnedSource{
		ID: "suppressed-src", URL: "https://provider.example/list", UpstreamKey: "provider:Primary",
		Suppressed: true, Managed: false,
		Nodes: []OwnedNode{{ID: "old-node", DefinitionID: "def-1", UpstreamKey: "n1", Suppressed: true}},
	}
	incoming := OwnedSource{
		ID: "draft", Raw: []byte("proxies: [new]\n"),
		Nodes: []OwnedNode{{ID: "d1", UpstreamKey: "n1"}, {ID: "d2", UpstreamKey: "n2"}},
	}
	gotSuppressed, _, err := ReconcileOwnedSource(suppressed, incoming, allocate)
	if err != nil {
		t.Fatal(err)
	}
	if !gotSuppressed.Suppressed || len(gotSuppressed.Nodes) != 1 || gotSuppressed.Nodes[0].ID != "old-node" {
		t.Fatalf("suppressed source was modified or appended new nodes: %+v", gotSuppressed)
	}

	// Taken-over inline source (Managed: false, URL: "") does not append newly appeared upstream nodes.
	inlineTakenOver := OwnedSource{
		ID: "inline-src", UpstreamKey: "inline", Managed: false, URL: "",
		Nodes: []OwnedNode{
			{ID: "keep-managed", DefinitionID: "def-1", UpstreamKey: "n1", Managed: true, Connection: source.Connection{Port: 81}},
			{ID: "keep-manual", DefinitionID: "def-2", UpstreamKey: "n2", Managed: false, Connection: source.Connection{Port: 82}},
		},
	}
	inlineIncoming := OwnedSource{
		ID: "draft-inline",
		Nodes: []OwnedNode{
			{ID: "d1", UpstreamKey: "n1", Connection: source.Connection{Port: 810}},
			{ID: "d2", UpstreamKey: "n2", Connection: source.Connection{Port: 820}},
			{ID: "d3", UpstreamKey: "n3", Connection: source.Connection{Port: 830}},
		},
	}
	gotInline, changes, err := ReconcileOwnedSource(inlineTakenOver, inlineIncoming, allocate)
	if err != nil {
		t.Fatal(err)
	}
	if changes.Added != 0 || len(gotInline.Nodes) != 2 || gotInline.Nodes[0].Connection.Port != 810 || gotInline.Nodes[1].Connection.Port != 82 {
		t.Fatalf("taken-over inline source appended or overwrote unexpected nodes: %+v, %+v", gotInline.Nodes, changes)
	}

	// Manually imported remote source (Managed: false, URL != "") still reconciles Managed nodes and appends new nodes.
	remoteImported := OwnedSource{
		ID: "remote-src", Managed: false, URL: "https://provider.example/sub",
		Nodes: []OwnedNode{
			{ID: "n1", DefinitionID: "def-1", UpstreamKey: "k1", Managed: true, Connection: source.Connection{Port: 90}},
			{ID: "n2", DefinitionID: "def-2", UpstreamKey: "k2", Managed: false, Connection: source.Connection{Port: 91}},
		},
	}
	remoteIncoming := OwnedSource{
		ID: "draft-remote", URL: "https://provider.example/sub",
		Nodes: []OwnedNode{
			{ID: "d1", UpstreamKey: "k1", Connection: source.Connection{Port: 900}},
			{ID: "d2", UpstreamKey: "k2", Connection: source.Connection{Port: 910}},
			{ID: "d3", UpstreamKey: "k3", Connection: source.Connection{Port: 920}},
		},
	}
	gotRemote, changes, err := ReconcileOwnedSource(remoteImported, remoteIncoming, allocate)
	if err != nil {
		t.Fatal(err)
	}
	if changes.Added != 1 || len(gotRemote.Nodes) != 3 || gotRemote.Nodes[0].Connection.Port != 900 ||
		gotRemote.Nodes[1].Connection.Port != 91 || !gotRemote.Nodes[2].Managed {
		t.Fatalf("remote source refresh mishandled nodes: %+v, %+v", gotRemote.Nodes, changes)
	}
}

func testIDAllocator() func() (string, error) {
	var index int
	return func() (string, error) {
		index++
		return "allocated-" + strconv.Itoa(index), nil
	}
}
