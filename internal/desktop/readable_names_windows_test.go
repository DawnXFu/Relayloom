package desktop

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"

	"relayloom/internal/application/generation"
	"relayloom/internal/domain/resources"
	"relayloom/internal/domain/uriwire"
	"relayloom/internal/infrastructure/sqlite"
)

// TestReadableNamesUpgradeRepublishesStoredArtifacts proves that a stored
// artifact produced before readable names keeps its subscription address while
// the next generation publishes readable names into the same target.
func TestReadableNamesUpgradeRepublishesStoredArtifacts(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
	defer cancel()
	workspace, err := sqlite.OpenWorkspace(ctx, filepath.Join(t.TempDir(), "workspace"))
	if err != nil {
		t.Fatal(err)
	}
	host := NewWorkspaceService(workspace)
	configs := NewConfigService(host)
	defer func() {
		if configs != nil {
			_ = configs.ServiceShutdown()
		}
		_ = workspace.Close()
	}()
	i18SetFreeSubscriptionPort(t, ctx, host)
	sources := NewSourceService(host)
	draft := requireGenerationResult(t, sources.PreviewImport(ctx, ImportDraft{
		Name: "Readable", Kind: "text",
		Text: "ss://aes-128-gcm:fixture@127.0.0.1:12001#香港%2001",
	}))
	imported := requireGenerationResult(t, sources.CommitImport(ctx, ImportConfirmation{Token: draft.Token}))
	catalog, err := workspace.WorkspaceCatalog(ctx)
	if err != nil {
		t.Fatal(err)
	}
	nodeIDs := catalog.SourceNodes[imported.SourceID]
	if len(nodeIDs) != 1 {
		t.Fatalf("expected one imported node, got %v", nodeIDs)
	}
	nodeID := nodeIDs[0]
	cfg := requireGenerationResult(t, configs.Create(ctx, ConfigDraft{Definition: resources.Configuration{
		Name:    "Readable",
		Scope:   []resources.Ref{{Kind: "source", ID: imported.SourceID}},
		Targets: []resources.Target{{Format: "uri_base64"}, {Format: "mihomo"}, {Format: "singbox"}},
	}}))
	settings, err := workspace.Settings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	legacy := make(map[string]string, len(cfg.Targets))
	for _, target := range cfg.Targets {
		plan, err := workspace.PlanGeneration(ctx, target.ID, settings.Revision, "pre-readable-names-hash", time.Now().UnixMilli())
		if err != nil {
			t.Fatal(err)
		}
		bytes := []byte("legacy-" + target.Format)
		digest := fmt.Sprintf("%x", sha256.Sum256(bytes))
		legacy[target.ID] = digest
		if err := workspace.SaveGeneration(ctx, target.ID, plan, generation.State{
			Artifact: bytes, Digest: digest, LastSuccess: "2020-01-01T00:00:00Z",
		}); err != nil {
			t.Fatal(err)
		}
	}

	if err := configs.ServiceStartup(ctx, application.ServiceOptions{}); err != nil {
		t.Fatal(err)
	}
	uriTarget := targetByFormat(t, cfg.Targets, "uri_base64")
	if !*requireGenerationResult(t, configs.SetSubscriptionEnabled(ctx, SubscriptionChange{ID: uriTarget.ID, Enabled: true})) {
		t.Fatal("subscription was not enabled")
	}
	link := *requireGenerationResult(t, configs.GetSubscriptionURL(ctx, GroupRequest{ID: uriTarget.ID}))
	client := &http.Client{Timeout: 4 * time.Second}
	defer client.CloseIdleConnections()

	for _, target := range cfg.Targets {
		id := target.ID
		i18WaitArtifact(t, ctx, configs, id, func(status ArtifactStatus) bool {
			return status.State == "current" && status.Digest != "" && status.Digest != legacy[id]
		})
		state, err := workspace.GenerationState(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		defer clear(state.Artifact)
		switch target.Format {
		case "mihomo":
			if !strings.Contains(string(state.Artifact), "香港 01") {
				t.Fatal("mihomo artifact did not publish the readable node name")
			}
		case "singbox":
			if !strings.Contains(string(state.Artifact), "香港 01") {
				t.Fatal("sing-box artifact did not publish the readable node name")
			}
		case "uri_base64":
			decoded, err := base64.StdEncoding.DecodeString(string(state.Artifact))
			names := uriNames(decoded)
			if err != nil || len(names) != 1 || names[0] != "香港 01" || strings.Contains(names[0], nodeID) {
				t.Fatalf("URI artifact kept the internal ID or lost the display name: %v %v", names, err)
			}
		}
	}
	if again := *requireGenerationResult(t, configs.GetSubscriptionURL(ctx, GroupRequest{ID: uriTarget.ID})); again != link {
		t.Fatal("recompilation changed the subscription address")
	}
	body, err := i18GET(ctx, client, link)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := base64.StdEncoding.DecodeString(string(body))
	if names := uriNames(decoded); err != nil || len(names) != 1 || names[0] != "香港 01" {
		t.Fatalf("subscription did not serve the republished readable artifact: %v %v", names, err)
	}
}

func uriNames(decoded []byte) []string {
	var names []string
	for line := range strings.Lines(string(decoded)) {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		names = append(names, uriwire.Parse(line).Name)
	}
	return names
}

// TestReadableNameRenameInvalidatesOnlyAffectedTargets renames a group, a
// remote rule set and a resolver, checks every reference follows, and proves
// unrelated targets keep their applied artifact.
func TestReadableNameRenameInvalidatesOnlyAffectedTargets(t *testing.T) {
	ctx := t.Context()
	workspace, err := sqlite.OpenWorkspace(ctx, filepath.Join(t.TempDir(), "workspace"))
	if err != nil {
		t.Fatal(err)
	}
	defer workspace.Close()
	host := NewWorkspaceService(workspace)
	configs, sources, policies := NewConfigService(host), NewSourceService(host), NewPolicyService(host)
	draft := requireGenerationResult(t, sources.PreviewImport(ctx, ImportDraft{
		Name: "Rename", Kind: "text",
		Text: "ss://aes-128-gcm:fixture@127.0.0.1:12002#香港%2001",
	}))
	imported := requireGenerationResult(t, sources.CommitImport(ctx, ImportConfirmation{Token: draft.Token}))
	remote := requireGenerationResult(t, policies.CreateRuleSet(ctx, RuleSetDraft{Definition: resources.RuleSet{
		Name: "Set A", SourceKind: "remote",
		RemoteVariants: &resources.RemoteVariants{
			Mihomo:  &resources.RemoteRule{URL: "http://127.0.0.1:8765/mihomo", Format: "mihomo_text", MatchKind: "domain"},
			Singbox: &resources.RemoteRule{URL: "http://127.0.0.1:8765/singbox", Format: "singbox_source", MatchKind: "domain"},
		},
	}}))
	groupRef := resources.Ref{Kind: "group", ID: "group"}
	rp := requireGenerationResult(t, policies.CreateRoutingPolicy(ctx, RoutingPolicyDraft{Definition: resources.RoutingPolicy{
		Name: "Rename routing", Mode: resources.RoutingReplace,
		LocalRules: []resources.RoutingRule{
			{ID: "r-match", Name: "Match", RuleSetIDs: []string{remote.ID}, Outbound: groupRef},
			{ID: "r-final", Name: "Final", Final: true, Outbound: groupRef},
		},
	}}))
	dp := requireGenerationResult(t, policies.CreateDnsPolicy(ctx, DnsPolicyDraft{Definition: resources.DnsPolicy{
		Name: "Rename DNS", Mode: resources.DNSLocal,
		LocalDNS: resources.DNSDefinition{
			Enabled:           true,
			DefaultResolverID: "res",
			Resolvers: []resources.DNSResolver{
				{ID: "res", Name: "Resolver A", Protocol: "tcp", Address: "127.0.0.1:5301", Outbound: &groupRef},
			},
			Matches: []resources.DNSMatch{{RuleSetIDs: []string{remote.ID}, ResolverID: "res"}},
		},
	}}))
	cfg := requireGenerationResult(t, configs.Create(ctx, ConfigDraft{Definition: resources.Configuration{
		Name:  "Rename",
		Scope: []resources.Ref{{Kind: "source", ID: imported.SourceID}},
		Groups: []resources.Group{
			{ID: "group", Name: "Group A", Mode: "select", Members: []resources.Ref{{Kind: "source", ID: imported.SourceID}}},
		},
		RoutingPolicyRef: rp.ID,
		DnsPolicyRef:     dp.ID,
		Targets:          []resources.Target{{Format: "uri_base64"}, {Format: "mihomo"}, {Format: "singbox"}},
	}}))
	configs.generatePending(ctx)
	baseline := snapshotTargets(t, ctx, workspace, cfg.Targets)
	for _, target := range cfg.Targets {
		want := map[string]string{"uri_base64": "香港 01", "mihomo": "Group A", "singbox": "Group A"}[target.Format]
		assertContains(t, target.Format, baseline[target.Format].artifact, want)
	}

	// Renaming a group changes outbound tags and every reference in the full
	// targets but not the URI subscription.
	updated := *cfg
	updated.Groups = slices.Clone(cfg.Groups)
	updated.Groups[0].Name = "Group B"
	cfg = requireGenerationResult(t, configs.Update(ctx, ConfigDraft{Definition: updated, ExpectedRevision: cfg.Revision}))
	configs.generatePending(ctx)
	afterGroup := snapshotTargets(t, ctx, workspace, cfg.Targets)
	assertRecompiled(t, afterGroup, baseline, "mihomo", "singbox")
	assertNotRecompiled(t, afterGroup, baseline, "uri_base64")
	for _, format := range []string{"mihomo", "singbox"} {
		assertContains(t, format, afterGroup[format].artifact, "Group B")
		assertMissing(t, format, afterGroup[format].artifact, "Group A")
	}
	assertContains(t, "mihomo", afterGroup["mihomo"].artifact, "#Group B")

	// Renaming the remote rule set changes provider tags in both full targets.
	remote.Name = "Set B"
	remote = requireGenerationResult(t, policies.UpdateRuleSet(ctx, RuleSetDraft{Definition: *remote, ExpectedRevision: remote.Revision}))
	configs.generatePending(ctx)
	afterSet := snapshotTargets(t, ctx, workspace, cfg.Targets)
	assertRecompiled(t, afterSet, afterGroup, "mihomo", "singbox")
	assertNotRecompiled(t, afterSet, afterGroup, "uri_base64")
	for _, format := range []string{"mihomo", "singbox"} {
		assertContains(t, format, afterSet[format].artifact, "Set B")
		assertMissing(t, format, afterSet[format].artifact, "Set A")
	}

	// Only sing-box emits resolver names, so only it recompiles here.
	dp.LocalDNS.Resolvers[0].Name = "Resolver B"
	dp = requireGenerationResult(t, policies.UpdateDnsPolicy(ctx, DnsPolicyDraft{Definition: *dp, ExpectedRevision: dp.Revision}))
	configs.generatePending(ctx)
	afterResolver := snapshotTargets(t, ctx, workspace, cfg.Targets)
	assertRecompiled(t, afterResolver, afterSet, "singbox")
	assertNotRecompiled(t, afterResolver, afterSet, "mihomo", "uri_base64")
	assertContains(t, "singbox", afterResolver["singbox"].artifact, "Resolver B")

	// A failing generation keeps the last valid bytes even after a name change.
	broken := *cfg
	broken.Groups = slices.Clone(cfg.Groups)
	broken.Groups[0].Members = nil
	broken.Groups[0].Mode = "select"
	cfg = requireGenerationResult(t, configs.Update(ctx, ConfigDraft{Definition: broken, ExpectedRevision: cfg.Revision}))
	configs.generatePending(ctx)
	for _, format := range []string{"mihomo", "singbox"} {
		target := targetByFormat(t, cfg.Targets, format)
		status := requireGenerationResult(t, configs.GetArtifactStatus(ctx, GroupRequest{ID: target.ID}))
		if status.State != "stale" || status.Digest != afterResolver[format].digest ||
			!slices.ContainsFunc(status.Diagnostics, func(d generation.Diagnostic) bool { return d.Code == "EMPTY_GROUP" }) {
			t.Fatalf("%s did not keep its last valid artifact on failure: %+v", format, status)
		}
	}
	assertNotRecompiled(t, snapshotTargets(t, ctx, workspace, cfg.Targets), afterResolver, "uri_base64")
}

type targetSnapshot struct {
	artifact []byte
	digest   string
	hash     string
	desired  int64
	applied  int64
}

func snapshotTargets(t *testing.T, ctx context.Context, workspace *sqlite.Workspace, targets []resources.Target) map[string]targetSnapshot {
	t.Helper()
	snapshots := make(map[string]targetSnapshot, len(targets))
	for _, target := range targets {
		state, err := workspace.GenerationState(ctx, target.ID)
		if err != nil {
			t.Fatal(err)
		}
		plan, err := workspace.ReadGenerationPlan(ctx, target.ID)
		if err != nil {
			t.Fatal(err)
		}
		snapshots[target.Format] = targetSnapshot{
			artifact: state.Artifact, digest: state.Digest,
			hash: plan.DependencyHash, desired: plan.DesiredEpoch, applied: plan.AppliedEpoch,
		}
	}
	return snapshots
}

func assertRecompiled(t *testing.T, next, previous map[string]targetSnapshot, formats ...string) {
	t.Helper()
	for _, format := range formats {
		before, after := previous[format], next[format]
		if before.hash == after.hash || before.digest == after.digest || after.applied != after.desired {
			t.Fatalf("%s was not recompiled after its input name changed", format)
		}
	}
}

func assertNotRecompiled(t *testing.T, next, previous map[string]targetSnapshot, formats ...string) {
	t.Helper()
	for _, format := range formats {
		before, after := previous[format], next[format]
		if before.hash != after.hash || before.digest != after.digest || after.applied != after.desired {
			t.Fatalf("%s recompiled for an input it does not emit", format)
		}
	}
}

func assertContains(t *testing.T, format string, artifact []byte, want string) {
	t.Helper()
	if !strings.Contains(string(readableArtifact(format, artifact)), want) {
		t.Fatalf("%s artifact is missing %q", format, want)
	}
}

func assertMissing(t *testing.T, format string, artifact []byte, want string) {
	t.Helper()
	if strings.Contains(string(readableArtifact(format, artifact)), want) {
		t.Fatalf("%s artifact still references %q", format, want)
	}
}

// readableArtifact decodes a base64 subscription and exposes each parsed name
// so assertions see the display text the client receives.
func readableArtifact(format string, artifact []byte) []byte {
	if format != "uri_base64" {
		return artifact
	}
	decoded, err := base64.StdEncoding.DecodeString(string(artifact))
	if err != nil {
		return artifact
	}
	var text strings.Builder
	for line := range strings.Lines(string(decoded)) {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		text.WriteString(uriwire.Parse(trimmed).Name)
		text.WriteByte('\n')
		text.WriteString(trimmed)
		text.WriteByte('\n')
	}
	return []byte(text.String())
}

func targetByFormat(t *testing.T, targets []resources.Target, format string) resources.Target {
	t.Helper()
	for _, target := range targets {
		if target.Format == format {
			return target
		}
	}
	t.Fatalf("target %s missing", format)
	return resources.Target{}
}
