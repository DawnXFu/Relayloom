package configurations_test

import (
	"errors"
	"testing"

	"relayloom/internal/application/configurations"
	"relayloom/internal/domain/resources"
)

// These tests pin the two copy shapes: a snapshot-owned configuration gets a
// fresh private identity for every object it holds, while a legacy configuration
// keeps the workspace-level references it shares and only clones its own slices.

const copyTimestamp = "2026-12-08T00:00:00Z"

func ownedCopyFixture() resources.Configuration {
	nodeRef := resources.Ref{Kind: "node", ID: "node-old"}
	groupRef := resources.Ref{Kind: "group", ID: "group-old"}
	group := resources.Group{ID: "group-old", Name: "Group", Mode: "select", Members: []resources.Ref{nodeRef}, Selected: &groupRef}
	return resources.Configuration{
		ID: "cfg-old", Name: "Original", Revision: "7",
		Scope:            []resources.Ref{{Kind: "source", ID: "src-old"}},
		Groups:           []resources.Group{group},
		RoutingPolicyRef: "rp-old",
		DnsPolicyRef:     "dns-old",
		Targets:          []resources.Target{{ID: "target-old", Format: "uri_base64"}},
		ConnectionPreferences: []resources.ConnectionPreference{
			{TargetID: "target-old", NodeID: "node-old", DefinitionID: "definition-old"},
		},
		RuleSetDownloads: []resources.RuleSetDownloadBinding{{RuleSetID: "set-shared", Outbound: groupRef}},
		Snapshot: &resources.ConfigurationSnapshot{
			Origin: &resources.InputOrigin{ID: "origin-old", URL: "https://example.com/profile"},
			Sources: []resources.OwnedSource{{
				ID: "src-old",
				Nodes: []resources.OwnedNode{
					{ID: "node-old", DefinitionID: "definition-old"},
				},
			}},
			Bindings: []resources.UpstreamBinding{{Kind: "group", LocalID: "group-old"}},
			Edges: []resources.MemberEdge{
				{ID: "edge-old", GroupID: "group-old", Target: nodeRef},
			},
		},
	}
}

func ownedPolicyFixture() resources.RoutingPolicy {
	return resources.RoutingPolicy{
		ID: "rp-old", ConfigID: "cfg-old", Revision: "3",
		LocalRules: []resources.RoutingRule{{ID: "rule", Name: "Rule", Outbound: resources.Ref{Kind: "group", ID: "group-old"}}},
	}
}

func ownedDnsFixture() resources.DnsPolicy {
	outbound := resources.Ref{Kind: "group", ID: "group-old"}
	return resources.DnsPolicy{
		ID: "dns-old", ConfigID: "cfg-old", Revision: "4",
		LocalDNS: resources.DNSDefinition{Resolvers: []resources.DNSResolver{{ID: "resolver", Outbound: &outbound}}},
	}
}

func mustBeFresh(t *testing.T, field, got, want string) {
	t.Helper()
	if got == "" || got == want {
		t.Fatalf("%s = %q, want a fresh identity distinct from %q", field, got, want)
	}
}

func TestCopyRemapsEveryPrivateIdentity(t *testing.T) {
	ports := newFakeDraftPorts()
	ports.policies["rp-old"] = ownedPolicyFixture()
	ports.dns["dns-old"] = ownedDnsFixture()
	service := newDraftService(ports, nil)
	original := ownedCopyFixture()
	sourceSnapshot := original.Snapshot

	copied, failed := service.Copy(t.Context(), original, "  Copied  ", copyTimestamp)
	if failed != nil {
		t.Fatalf("copy refused: %+v", failed)
	}
	if copied.Name != "Copied" {
		t.Fatalf("copy name = %q, want the trimmed request name", copied.Name)
	}
	mustBeFresh(t, "configuration id", copied.ID, "cfg-old")
	mustBeFresh(t, "scope source", copied.Scope[0].ID, "src-old")
	mustBeFresh(t, "group", copied.Groups[0].ID, "group-old")
	mustBeFresh(t, "group member", copied.Groups[0].Members[0].ID, "node-old")
	mustBeFresh(t, "target", copied.Targets[0].ID, "target-old")
	mustBeFresh(t, "snapshot source", string(copied.Snapshot.Sources[0].ID), "src-old")
	mustBeFresh(t, "snapshot node", string(copied.Snapshot.Sources[0].Nodes[0].ID), "node-old")
	mustBeFresh(t, "snapshot definition", copied.Snapshot.Sources[0].Nodes[0].DefinitionID, "definition-old")
	mustBeFresh(t, "snapshot origin", string(copied.Snapshot.Origin.ID), "origin-old")
	mustBeFresh(t, "member edge", string(copied.Snapshot.Edges[0].ID), "edge-old")

	nodeID := string(copied.Snapshot.Sources[0].Nodes[0].ID)
	if got := copied.Snapshot.Edges[0].GroupID; got != copied.Groups[0].ID {
		t.Fatalf("edge group = %q, want the copied group %q", got, copied.Groups[0].ID)
	}
	if got := copied.Snapshot.Edges[0].Target.ID; got != nodeID {
		t.Fatalf("edge target = %q, want the copied node %q", got, nodeID)
	}
	if got := copied.Snapshot.Bindings[0].LocalID; got != copied.Groups[0].ID {
		t.Fatalf("binding = %q, want the copied group %q", got, copied.Groups[0].ID)
	}
	if got := copied.Groups[0].Members[0].ID; got != nodeID {
		t.Fatalf("group member = %q, want the copied node %q", got, nodeID)
	}
	if got := copied.ConnectionPreferences[0]; got.TargetID != copied.Targets[0].ID || got.NodeID != nodeID ||
		got.DefinitionID != copied.Snapshot.Sources[0].Nodes[0].DefinitionID {
		t.Fatalf("connection preference = %+v, not remapped onto the copy", got)
	}
	// Rule sets are workspace-shared; only the download outbound moves.
	if got := copied.RuleSetDownloads[0]; got.RuleSetID != "set-shared" || got.Outbound.ID != copied.Groups[0].ID {
		t.Fatalf("rule-set download = %+v, want the shared set and the copied group", got)
	}

	if len(ports.committed) != 1 {
		t.Fatalf("copy wrote %d commits, want one atomic commit", len(ports.committed))
	}
	commit := ports.committed[0]
	if commit.Configuration.ID != copied.ID {
		t.Fatalf("commit wrote %q, want the copied configuration %q", commit.Configuration.ID, copied.ID)
	}
	if commit.RoutingPolicy == nil || commit.DnsPolicy == nil {
		t.Fatalf("copy lost a cloned policy: %+v", commit)
	}
	if got := commit.RoutingPolicy; got.ID != copied.RoutingPolicyRef || got.ID == "rp-old" ||
		got.ConfigID != copied.ID || got.Revision != "" || got.UpdatedAt != copyTimestamp {
		t.Fatalf("routing policy clone = %+v", got)
	}
	if got := commit.RoutingPolicy.LocalRules[0].Outbound.ID; got != copied.Groups[0].ID {
		t.Fatalf("routing rule outbound = %q, want the copied group %q", got, copied.Groups[0].ID)
	}
	if got := commit.DnsPolicy; got.ID != copied.DnsPolicyRef || got.ID == "dns-old" ||
		got.ConfigID != copied.ID || got.Revision != "" || got.UpdatedAt != copyTimestamp {
		t.Fatalf("dns policy clone = %+v", got)
	}
	if got := *commit.DnsPolicy.LocalDNS.Resolvers[0].Outbound; got.ID != copied.Groups[0].ID {
		t.Fatalf("dns resolver outbound = %+v, want the copied group", got)
	}
	if len(ports.saved) != 0 {
		t.Fatalf("copy with policies also took the plain save path")
	}

	// The stored configuration the copy was built from stays untouched.
	if original.ID != "cfg-old" || original.Snapshot != sourceSnapshot {
		t.Fatal("copy replaced the source configuration value")
	}
	if original.Snapshot.Sources[0].ID != "src-old" || original.Targets[0].ID != "target-old" ||
		original.Groups[0].ID != "group-old" || original.Snapshot.Edges[0].GroupID != "group-old" {
		t.Fatal("copy rewrote the source configuration in place")
	}
}

func TestCopyKeepsSharedWorkspaceReferences(t *testing.T) {
	ports := newFakeDraftPorts()
	ports.catalog.Identities["node-shared"] = resources.Identity{Kind: "proxy_node"}
	ports.policies["rp-shared"] = resources.RoutingPolicy{
		ID: "rp-shared", ConfigID: "cfg-legacy", Revision: "5",
		LocalRules: []resources.RoutingRule{{ID: "rule", Name: "Rule", Outbound: resources.Ref{Kind: "node", ID: "node-shared"}}},
	}
	service := newDraftService(ports, nil)
	legacy := resources.Configuration{
		ID: "cfg-legacy", Name: "Legacy", Revision: "2",
		Scope:            []resources.Ref{{Kind: "node", ID: "node-shared"}},
		RoutingPolicyRef: "rp-shared",
		Targets:          []resources.Target{{ID: "target-shared", Format: "uri_base64"}},
	}
	copied, failed := service.Copy(t.Context(), legacy, "Copy", copyTimestamp)
	if failed != nil {
		t.Fatalf("copy refused: %+v", failed)
	}
	if copied.Scope[0].ID != "node-shared" {
		t.Fatalf("legacy copy moved a shared node: %+v", copied.Scope)
	}
	mustBeFresh(t, "configuration id", copied.ID, "cfg-legacy")
	mustBeFresh(t, "target", copied.Targets[0].ID, "target-shared")
	if len(ports.committed) != 1 || ports.committed[0].RoutingPolicy == nil {
		t.Fatalf("legacy copy did not clone its policy: %+v", ports.committed)
	}
	if got := ports.committed[0].RoutingPolicy; got.ID != copied.RoutingPolicyRef || got.ID == "rp-shared" ||
		got.ConfigID != copied.ID || got.UpdatedAt != copyTimestamp {
		t.Fatalf("legacy policy clone = %+v", got)
	}
	if got := ports.committed[0].RoutingPolicy.LocalRules[0].Outbound.ID; got != "node-shared" {
		t.Fatalf("legacy policy lost the shared outbound: %q", got)
	}
	if legacy.ID != "cfg-legacy" || legacy.Targets[0].ID != "target-shared" {
		t.Fatal("legacy copy rewrote the source configuration")
	}
}

func TestCopyWithoutPoliciesTakesOneSave(t *testing.T) {
	ports := newFakeDraftPorts()
	ports.catalog.Identities["node-shared"] = resources.Identity{Kind: "proxy_node"}
	service := newDraftService(ports, nil)
	legacy := resources.Configuration{
		ID: "cfg-legacy", Name: "Legacy", Revision: "2",
		Scope:   []resources.Ref{{Kind: "node", ID: "node-shared"}},
		Targets: []resources.Target{{ID: "target-shared", Format: "uri_base64"}},
	}
	if _, failed := service.Copy(t.Context(), legacy, "Copy", copyTimestamp); failed != nil {
		t.Fatalf("copy refused: %+v", failed)
	}
	if len(ports.committed) != 0 {
		t.Fatalf("copy without policies committed an import: %+v", ports.committed)
	}
	if len(ports.saved) != 1 || ports.saved[0].previous != nil {
		t.Fatalf("copy without policies saved %+v, want one plain save", ports.saved)
	}
}

func TestCopyReportsIdentityAllocationFailures(t *testing.T) {
	ports := newFakeDraftPorts()
	ports.catalog.Identities["node-shared"] = resources.Identity{Kind: "proxy_node"}
	// The configuration identity is minted, then the target identity fails.
	calls := 0
	service := newFailingDraftService(ports, func() (string, error) {
		calls++
		if calls > 1 {
			return "", errors.New("no identity")
		}
		return "id-config", nil
	})
	legacy := resources.Configuration{
		ID: "cfg-legacy", Name: "Legacy", Revision: "2",
		Scope:   []resources.Ref{{Kind: "node", ID: "node-shared"}},
		Targets: []resources.Target{{ID: "target-shared", Format: "uri_base64"}},
	}
	_, failed := service.Copy(t.Context(), legacy, "Copy", copyTimestamp)
	if failed == nil || failed.Kind != configurations.FailureTargetAllocate {
		t.Fatalf("target allocation failure reported %+v", failed)
	}
	if len(ports.saved) != 0 {
		t.Fatal("a failed copy still wrote")
	}
}

// TestCopyReportsAWorkspaceCatalogFailure keeps the legacy shape's read failure
// on its own dictionary key instead of folding it into a config read.
func TestCopyReportsAWorkspaceCatalogFailure(t *testing.T) {
	ports := newFakeDraftPorts()
	ports.catalogErr = errors.New("catalog unavailable")
	service := newDraftService(ports, nil)
	legacy := resources.Configuration{ID: "cfg-legacy", Name: "Legacy", Revision: "2"}
	_, failed := service.Copy(t.Context(), legacy, "Copy", copyTimestamp)
	if failed == nil || failed.Kind != configurations.FailureConfigResourceRead {
		t.Fatalf("catalog read failure reported %+v", failed)
	}
	if len(ports.saved) != 0 || len(ports.committed) != 0 {
		t.Fatal("a failed copy still wrote")
	}
}

// newFailingDraftService wires the lifecycle with a caller-supplied identity
// source, so a test can stop allocation at the step it wants to observe.
func newFailingDraftService(ports *fakeDraftPorts, newID func() (string, error)) *configurations.DraftService {
	return configurations.NewDraftService(ports, newID, nil)
}
