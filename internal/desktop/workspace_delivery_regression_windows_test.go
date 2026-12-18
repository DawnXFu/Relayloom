package desktop

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"go.yaml.in/yaml/v3"

	"relayloom/internal/application/generation"
	"relayloom/internal/domain/resources"
	"relayloom/internal/infrastructure/sqlite"
)

func TestI18SyntheticMVPDeliveryAndReopen(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
	defer cancel()
	root := filepath.Join(t.TempDir(), "workspace")
	workspace, err := sqlite.OpenWorkspace(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	host := NewWorkspaceService(workspace)
	configs := NewConfigService(host)
	defer func() {
		if configs != nil {
			_ = configs.ServiceShutdown()
		}
		if workspace != nil {
			_ = workspace.Close()
		}
	}()
	i18SetFreeSubscriptionPort(t, ctx, host)
	sources := NewSourceService(host)
	var alphaPort atomic.Int32
	alphaPort.Store(12001)
	feed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ports := map[string]int{"/a-two": 12002, "/b-one": 12003, "/b-two": 12004}
		port := ports[r.URL.Path]
		if r.URL.Path == "/a-one" {
			port = int(alphaPort.Load())
		}
		if port == 0 {
			http.Error(w, "synthetic failure", http.StatusServiceUnavailable)
			return
		}
		fmt.Fprintf(w, "ss://aes-128-gcm:fixture@127.0.0.1:%d#%s\n", port, r.URL.Path[1:])
	}))
	defer feed.Close()
	importSource := func(name, path string) ImportedSourceChange {
		t.Helper()
		first := requireGenerationResult(t, sources.PreviewImport(ctx, ImportDraft{Name: name, Kind: "url", URL: feed.URL + path}))
		return *requireGenerationResult(t, sources.CommitImport(ctx, ImportConfirmation{Token: first.Token}))
	}
	alphaOne := importSource("Synthetic provider A one", "/a-one")
	alphaTwo := importSource("Synthetic provider A two", "/a-two")
	bravoOne := importSource("Synthetic provider B one", "/b-one")
	bravoTwo := importSource("Synthetic provider B two", "/b-two")
	manual := requireGenerationResult(t, sources.CreateManualDefinition(ctx, ManualDefinitionDraft{
		Name: "Synthetic self-hosted", URI: "ss://aes-128-gcm:fixture@127.0.0.1:12005#self-hosted",
	}))
	first, second, outboundA, outboundB := i18Configure(t, ctx, host, configs,
		[]string{alphaOne.SourceID, alphaTwo.SourceID}, []string{bravoOne.SourceID, bravoTwo.SourceID}, manual.NodeID)

	start := time.Now()
	if err := configs.ServiceStartup(ctx, application.ServiceOptions{}); err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Timeout: 4 * time.Second, Transport: &http.Transport{MaxIdleConnsPerHost: 8}}
	defer client.CloseIdleConnections()
	type delivery struct {
		url  string
		body []byte
	}
	deliveries := make(map[string]delivery)
	for index, cfg := range []resources.Configuration{first, second} {
		ports, outbound, final := []int{12001, 12002, 12003, 12004, 12005}, outboundA, "REJECT"
		if index == 1 {
			ports, outbound, final = []int{12003, 12004, 12005}, outboundB, "DIRECT"
		}
		for _, target := range cfg.Targets {
			req := GroupRequest{ID: target.ID}
			i18WaitArtifact(t, ctx, configs, target.ID, func(status ArtifactStatus) bool { return status.State == "current" })
			if status := requireGenerationResult(t, configs.GetSubscriptionStatus(ctx, req)); status.State != "disabled" {
				t.Fatal("subscriptions must start disabled")
			}
			requireGenerationResult(t, configs.SetSubscriptionEnabled(ctx, SubscriptionChange{ID: target.ID, Enabled: true}))
			link := *requireGenerationResult(t, configs.GetSubscriptionURL(ctx, req))
			data, err := i18GET(ctx, client, link)
			if err != nil {
				t.Fatal(err)
			}
			i18AssertFormat(t, target.Format, data, outbound, final, ports)
			deliveries[target.ID] = delivery{link, data}
		}
	}
	t.Logf("initial scheduler + six deliveries: %v", time.Since(start))
	alphaPort.Store(0)
	failed := requireGenerationResult(t, sources.RefreshEntry(ctx, EntryRequest{EntryID: alphaOne.EntryID}))
	if failed.Result.State != "failed" || failed.Result.Code == "" || failed.Result.LastSuccess == "" {
		t.Fatal("failed refresh did not preserve last-success state with a reason")
	}
	for _, item := range deliveries {
		i18CheckDelivery(t, ctx, client, item.url, item.body)
	}

	uriID := first.Targets[0].ID
	oldURI := deliveries[uriID]
	readerCtx, stopReaders := context.WithCancel(ctx)
	defer stopReaders()
	readers := i18ReadConcurrently(t, readerCtx, workspace, client, oldURI.url, oldURI.body)
	refreshStart := time.Now()
	alphaPort.Store(12011)
	refreshed := requireGenerationResult(t, sources.RefreshEntry(ctx, EntryRequest{EntryID: alphaOne.EntryID}))
	if refreshed.Result.State != "updated" || refreshed.Result.Changed != 1 {
		t.Fatalf("expected one changed connection after recovery: %+v", refreshed.Result)
	}
	for _, target := range first.Targets {
		item := deliveries[target.ID]
		oldDigest := fmt.Sprintf("%x", sha256.Sum256(item.body))
		i18WaitArtifact(t, ctx, configs, target.ID, func(s ArtifactStatus) bool {
			return s.State == "current" && s.Digest != oldDigest
		})
		item.body, err = i18GET(ctx, client, item.url)
		if err != nil {
			t.Fatal(err)
		}
		i18AssertFormat(t, target.Format, item.body, outboundA, "REJECT", []int{12002, 12003, 12004, 12005, 12011})
		deliveries[target.ID] = item
	}
	var latencies []time.Duration
	for range 4 {
		select {
		case sample := <-readers:
			if sample.err != nil || !bytes.Equal(sample.body, deliveries[uriID].body) {
				t.Fatalf("concurrent GET returned neither complete old nor complete new bytes: %v", sample.err)
			}
			latencies = append(latencies, sample.latencies...)
		case <-ctx.Done():
			t.Fatal("concurrent readers did not see the complete new artifact")
		}
	}
	slices.Sort(latencies)
	t.Logf("refresh to three current targets: %v; four readers, %d GETs, p95 %v",
		time.Since(refreshStart), len(latencies), latencies[(len(latencies)*95+99)/100-1])

	// An empty group only invalidates the two full targets of this config.
	broken := first
	broken.Groups = slices.Clone(first.Groups)
	broken.Groups[0].Members = nil
	broken.Groups[0].Selected = nil
	broken.Groups[0].Mode = "select"
	broken = *requireGenerationResult(t, configs.Update(ctx, ConfigDraft{Definition: broken, ExpectedRevision: first.Revision}))
	for _, target := range broken.Targets {
		if target.Format == "uri_base64" {
			continue
		}
		i18WaitArtifact(t, ctx, configs, target.ID, func(s ArtifactStatus) bool {
			return s.State == "stale" && slices.ContainsFunc(s.Diagnostics, func(d generation.Diagnostic) bool {
				return d.Code == "EMPTY_GROUP"
			})
		})
	}
	for _, target := range append(slices.Clone(second.Targets), first.Targets[0]) {
		if s := requireGenerationResult(t, configs.GetArtifactStatus(ctx, GroupRequest{ID: target.ID})); s.State != "current" {
			t.Fatal("a routing binding failure affected an independent target")
		}
	}
	for _, item := range deliveries {
		i18CheckDelivery(t, ctx, client, item.url, item.body)
	}
	first = *requireGenerationResult(t, configs.Update(ctx, ConfigDraft{Definition: first, ExpectedRevision: broken.Revision}))
	for _, target := range first.Targets {
		i18WaitArtifact(t, ctx, configs, target.ID, func(s ArtifactStatus) bool { return s.State == "current" })
	}

	if err := configs.ServiceShutdown(); err != nil {
		t.Fatal(err)
	}
	if _, err := i18GET(ctx, client, oldURI.url); err == nil {
		t.Fatal("subscription listener still served the previous workspace after shutdown")
	}
	configs = nil
	if err := workspace.Close(); err != nil {
		t.Fatal(err)
	}
	workspace, err = sqlite.OpenWorkspace(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	host = NewWorkspaceService(workspace)
	configs = NewConfigService(host)
	if s := requireGenerationResult(t, configs.RebindSubscriptionServer(ctx)); s.State != "enabled" {
		t.Fatal("subscription listener did not reopen")
	}
	sources = NewSourceService(host)
	for _, source := range []ImportedSourceChange{alphaOne, alphaTwo, bravoOne, bravoTwo} {
		if rows := requireGenerationResult(t, sources.ListEntries(ctx, SourceRequest{SourceID: source.SourceID})); len(*rows) != 1 {
			t.Fatal("source entry was lost on reopen")
		}
	}
	if node := requireGenerationResult(t, sources.GetNode(ctx, GroupRequest{ID: manual.NodeID})); len(node.Definitions) != 1 || !node.Definitions[0].Manual {
		t.Fatal("manual definition was lost on reopen")
	}
	for _, cfg := range []resources.Configuration{first, second} {
		got := requireGenerationResult(t, configs.getConfiguration(ctx, GroupRequest{ID: cfg.ID}))
		if got.RoutingPolicyRef != cfg.RoutingPolicyRef || got.DnsPolicyRef != cfg.DnsPolicyRef || !slices.Equal(got.Targets, cfg.Targets) {
			t.Fatal("policies, bindings or target IDs changed on reopen")
		}
		for _, target := range got.Targets {
			item := deliveries[target.ID]
			link := *requireGenerationResult(t, configs.GetSubscriptionURL(ctx, GroupRequest{ID: target.ID}))
			if link != item.url {
				t.Fatal("subscription credential or port changed on reopen")
			}
			i18CheckDelivery(t, ctx, client, link, item.body)
		}
	}
}

func i18Configure(t *testing.T, ctx context.Context, host *WorkspaceService, configs *ConfigService, alpha, bravo []string, manual string) (resources.Configuration, resources.Configuration, string, string) {
	t.Helper()
	policies := NewPolicyService(host)
	rs := requireGenerationResult(t, policies.CreateRuleSet(ctx, RuleSetDraft{Definition: resources.RuleSet{
		Name: "Example domain", SourceKind: "manual",
		Atoms: []resources.RuleAtom{{Kind: "suffix", Value: "fixture.example"}},
	}}))
	self := resources.Ref{Kind: "node", ID: manual}
	sourceRefs := func(ids []string) []resources.Ref {
		refs := make([]resources.Ref, 0, len(ids))
		for _, id := range ids {
			refs = append(refs, resources.Ref{Kind: "source", ID: id})
		}
		return refs
	}
	makeConfig := func(name string, sources []string, final string) (resources.Configuration, string) {
		t.Helper()
		const pubID, privID = "pub", "priv"
		pubRef := resources.Ref{Kind: "group", ID: pubID}
		privRef := resources.Ref{Kind: "group", ID: privID}
		directRef := resources.Ref{Kind: "builtin", ID: "DIRECT"}
		rp := requireGenerationResult(t, policies.CreateRoutingPolicy(ctx, RoutingPolicyDraft{Definition: resources.RoutingPolicy{
			Name: name + " Routing", Mode: resources.RoutingReplace,
			LocalRules: []resources.RoutingRule{
				{ID: "r-match", Name: "Match", RuleSetIDs: []string{rs.ID}, Outbound: privRef},
				{ID: "r-final", Name: "Final", Final: true, Outbound: resources.Ref{Kind: "builtin", ID: final}},
			},
		}}))
		dp := requireGenerationResult(t, policies.CreateDnsPolicy(ctx, DnsPolicyDraft{Definition: resources.DnsPolicy{
			Name: name + " DNS", Mode: resources.DNSLocal,
			LocalDNS: resources.DNSDefinition{
				Enabled:           true,
				DefaultResolverID: "local",
				Resolvers: []resources.DNSResolver{
					{ID: "local", Name: "Local", Protocol: "udp", Address: "127.0.0.1:5300", Outbound: &directRef},
					{ID: "matched", Name: "Matched", Protocol: "https", Address: "127.0.0.1:8543/dns-query", Outbound: &privRef},
				},
				Matches: []resources.DNSMatch{{RuleSetIDs: []string{rs.ID}, ResolverID: "matched"}},
			},
		}}))
		members := append(sourceRefs(sources), self)
		cfg := requireGenerationResult(t, configs.Create(ctx, ConfigDraft{Definition: resources.Configuration{
			Name:  name,
			Scope: members,
			Groups: []resources.Group{
				{ID: pubID, Name: name + " public", Mode: "select", Members: members},
				{ID: privID, Name: name + " private", Mode: "fixed", Members: []resources.Ref{pubRef, self}, Selected: &pubRef},
			},
			RoutingPolicyRef: rp.ID,
			DnsPolicyRef:     dp.ID,
			Targets:          []resources.Target{{Format: "uri_base64"}, {Format: "mihomo"}, {Format: "singbox"}},
		}}))
		return *cfg, name + " private"
	}
	first, outboundA := makeConfig("Config A", append(slices.Clone(alpha), bravo...), "REJECT")
	second, outboundB := makeConfig("Config B", bravo, "DIRECT")
	return first, second, outboundA, outboundB
}

func TestI18ArtifactSizeGuardPreservesLastValidBytes(t *testing.T) {
	ctx := t.Context()
	workspace, err := sqlite.OpenWorkspace(ctx, filepath.Join(t.TempDir(), "workspace"))
	if err != nil {
		t.Fatal(err)
	}
	defer workspace.Close()
	host := NewWorkspaceService(workspace)
	configs, policies := NewConfigService(host), NewPolicyService(host)
	rp := requireGenerationResult(t, policies.CreateRoutingPolicy(ctx, RoutingPolicyDraft{Definition: resources.RoutingPolicy{
		Name: "Budget Final", Mode: resources.RoutingReplace,
		LocalRules: []resources.RoutingRule{{ID: "final", Name: "Final", Final: true, Outbound: resources.Ref{Kind: "builtin", ID: "DIRECT"}}},
	}}))
	cfg := requireGenerationResult(t, configs.Create(ctx, ConfigDraft{Definition: resources.Configuration{
		Name:             "Budget",
		RoutingPolicyRef: rp.ID,
		Targets:          []resources.Target{{Format: "uri_base64"}},
	}}))
	id := cfg.Targets[0].ID
	settings, err := workspace.Settings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := workspace.PlanGeneration(ctx, id, settings.Revision, "old", time.Now().UnixMilli())
	if err != nil {
		t.Fatal(err)
	}
	original := base64.StdEncoding.EncodeToString([]byte("ss://aes-128-gcm:fixture@127.0.0.1:12000#node\n"))
	old := generation.State{Artifact: []byte(original), Digest: fmt.Sprintf("%x", sha256.Sum256([]byte(original)))}
	if err := workspace.SaveGeneration(ctx, id, plan, old); err != nil {
		t.Fatal(err)
	}
	plan, err = workspace.PlanGeneration(ctx, id, settings.Revision, "new", time.Now().UnixMilli())
	if err != nil {
		t.Fatal(err)
	}
	const max = 64 << 20
	if generation.MaxArtifactBytes != max {
		t.Fatal("64 MiB limit drifted")
	}
	err = workspace.SaveGeneration(ctx, id, plan, generation.State{Artifact: make([]byte, max+1), Digest: "too-large"})
	if err == nil || !strings.Contains(err.Error(), "artifact exceeds size limit") {
		t.Fatalf("oversized artifact did not reach the size guard: %v", err)
	}
	stored, err := workspace.GenerationState(ctx, id)
	if err != nil || stored.Digest != old.Digest || !bytes.Equal(stored.Artifact, old.Artifact) {
		t.Fatalf("size guard replaced the last valid artifact: %v", err)
	}
	pending, err := workspace.ReadGenerationPlan(ctx, id)
	if err != nil || pending.AppliedEpoch != 1 || pending.DesiredEpoch != 2 {
		t.Fatalf("size guard applied the rejected generation: %+v %v", pending, err)
	}
}

type i18Sample struct {
	body      []byte
	latencies []time.Duration
	err       error
}

func i18ReadConcurrently(t *testing.T, ctx context.Context, workspace *sqlite.Workspace, client *http.Client, url string, old []byte) <-chan i18Sample {
	t.Helper()
	const workers = 4
	ready, done := make(chan error, workers), make(chan i18Sample, workers)
	for range workers {
		go func() {
			var result i18Sample
			for i := 0; ctx.Err() == nil; i++ {
				// Perform real SQLite reads without the host lock while refresh
				// and generation commit through their normal transactions.
				_, dbErr := workspace.Settings(ctx)
				start := time.Now()
				data, err := i18GET(ctx, client, url)
				result.latencies = append(result.latencies, time.Since(start))
				result.err = err
				if dbErr != nil {
					result.err = fmt.Errorf("concurrent SQLite read: %w", dbErr)
				}
				if i == 0 {
					if result.err == nil && !bytes.Equal(data, old) {
						result.err = fmt.Errorf("initial GET did not return complete old bytes")
					}
					ready <- result.err
				}
				if result.err != nil || !bytes.Equal(data, old) {
					result.body = data
					break
				}
				time.Sleep(5 * time.Millisecond)
			}
			done <- result
		}()
	}
	for range workers {
		select {
		case err := <-ready:
			if err != nil {
				t.Fatal(err)
			}
		case <-ctx.Done():
			t.Fatal("concurrent readers did not start")
		}
	}
	return done
}

func i18SetFreeSubscriptionPort(t *testing.T, ctx context.Context, host *WorkspaceService) {
	t.Helper()
	socket, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := socket.Addr().(*net.TCPAddr).Port
	if err := socket.Close(); err != nil {
		t.Fatal(err)
	}
	settings := requireGenerationResult(t, host.GetSettings(ctx))
	requireGenerationResult(t, host.UpdateSettings(ctx, SettingsUpdate{
		RefreshMinutes: settings.RefreshMinutes, SubscriptionPort: &port, ExpectedRevision: settings.Revision,
	}))
}

func i18GET(ctx context.Context, client *http.Client, link string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
	if err != nil {
		return nil, fmt.Errorf("invalid synthetic subscription request")
	}
	res, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("loopback GET failed")
	}
	defer res.Body.Close()
	data, err := io.ReadAll(res.Body)
	if err != nil || res.StatusCode != http.StatusOK || res.ContentLength != int64(len(data)) {
		return nil, fmt.Errorf("incomplete loopback response: HTTP %d, %d bytes, expected %d", res.StatusCode, len(data), res.ContentLength)
	}
	return data, nil
}

func i18CheckDelivery(t *testing.T, ctx context.Context, client *http.Client, link string, want []byte) {
	t.Helper()
	got, err := i18GET(ctx, client, link)
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("loopback payload changed: got %d bytes expected %d: %v", len(got), len(want), err)
	}
}

func i18WaitArtifact(t *testing.T, ctx context.Context, configs *ConfigService, id string, ok func(ArtifactStatus) bool) {
	t.Helper()
	ticks := time.NewTicker(15 * time.Millisecond)
	defer ticks.Stop()
	for {
		got := requireGenerationResult(t, configs.GetArtifactStatus(ctx, GroupRequest{ID: id}))
		if ok(*got) {
			return
		}
		select {
		case <-ctx.Done():
			t.Fatalf("scheduler did not reach expected status: %+v", got)
		case <-ticks.C:
		}
	}
}

func i18AssertFormat(t *testing.T, format string, data []byte, group, final string, wantPorts []int) {
	t.Helper()
	var ports []int
	switch format {
	case "uri_base64":
		decoded, err := base64.StdEncoding.DecodeString(string(data))
		if err != nil {
			t.Fatal(err)
		}
		for line := range strings.Lines(string(decoded)) {
			var port int
			_, address, found := strings.Cut(line, "@127.0.0.1:")
			if !found {
				t.Fatal("URI delivery was not a loopback node")
			}
			if _, err := fmt.Sscanf(address, "%d", &port); err != nil {
				t.Fatal(err)
			}
			ports = append(ports, port)
		}
	case "mihomo":
		var document struct {
			Sniffer struct {
				Enable bool `yaml:"enable"`
			} `yaml:"sniffer"`
			Proxies []struct {
				Port int
				UDP  bool `yaml:"udp"`
			}
			Rules []string
			DNS   struct {
				Policy map[string]string `yaml:"nameserver-policy"`
			}
		}
		if err := yaml.Unmarshal(data, &document); err != nil {
			t.Fatal(err)
		}
		if !document.Sniffer.Enable {
			t.Fatal("expected Mihomo delivery to enable sniffer")
		}
		for _, node := range document.Proxies {
			if !node.UDP {
				t.Fatalf("expected Mihomo ss proxy on port %d to enable UDP by default", node.Port)
			}
			ports = append(ports, node.Port)
		}
		if !slices.Equal(document.Rules, []string{"DOMAIN-SUFFIX,fixture.example," + group, "MATCH," + final}) ||
			document.DNS.Policy["+.fixture.example"] != "https://127.0.0.1:8543/dns-query#"+group {
			t.Fatalf("expected Mihomo routing/DNS through %s and final %s; rules=%v DNS matches=%v", group, final, document.Rules, document.DNS.Policy)
		}
	case "singbox":
		var document struct {
			Outbounds []struct {
				Port int `json:"server_port"`
			}
			Route struct {
				Final string
				Rules []struct{ Outbound, Action string }
			}
			DNS struct {
				Servers []struct{ Detour string }
			}
		}
		if err := json.Unmarshal(data, &document); err != nil {
			t.Fatal(err)
		}
		for _, node := range document.Outbounds {
			if node.Port != 0 {
				ports = append(ports, node.Port)
			}
		}
		if !slices.ContainsFunc(document.Route.Rules, func(row struct{ Outbound, Action string }) bool { return row.Outbound == group }) ||
			!slices.ContainsFunc(document.DNS.Servers, func(row struct{ Detour string }) bool { return row.Detour == group }) {
			t.Fatal("sing-box routing or DNS binding was not emitted")
		}
		if final == "REJECT" && (len(document.Route.Rules) == 0 || document.Route.Rules[len(document.Route.Rules)-1].Action != "reject") ||
			final == "DIRECT" && document.Route.Final != "DIRECT" {
			t.Fatal("sing-box final binding was not emitted")
		}
	default:
		t.Fatalf("unknown fixture format %q", format)
	}
	slices.Sort(ports)
	if !slices.Equal(ports, wantPorts) {
		t.Fatalf("%s emitted node ports %v, expected %v", format, ports, wantPorts)
	}
}
