package desktop

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"go.yaml.in/yaml/v3"
	"relayloom/internal/application/generation"
	"relayloom/internal/domain/resources"
	"relayloom/internal/infrastructure/sqlite"
)

func open0039Workspace(t *testing.T, dir string) (*sqlite.Workspace, *WorkspaceService, *ConfigService, func()) {
	t.Helper()
	w, err := sqlite.OpenWorkspace(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	host := NewWorkspaceService(w)
	configs := NewConfigService(host)
	var once sync.Once
	closeFn := func() {
		once.Do(func() {
			_ = configs.ServiceShutdown()
			_ = host.ServiceShutdown()
			_ = w.Close()
		})
	}
	t.Cleanup(closeFn)
	return w, host, configs, closeFn
}

func countObjectIdentities(t *testing.T, dir string) int {
	t.Helper()
	db, err := sqlite.OpenRaw(dir, true)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var count int
	if err := db.QueryRowContext(t.Context(), `SELECT COUNT(*) FROM object_identity`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count
}

func importMihomoFromFile(t *testing.T, configs *ConfigService, name, content string) Result[ConfigurationImportResult] {
	t.Helper()
	yamlPath := filepath.Join(t.TempDir(), "import.yaml")
	if err := os.WriteFile(yamlPath, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	handle, err := configs.importFiles.AddSelection(yamlPath, configurationImportPurpose)
	if err != nil {
		t.Fatal(err)
	}
	return configs.ImportConfiguration(t.Context(), ConfigurationImportRequest{Name: name, FileHandle: handle})
}

func assertNoMissingReference(t *testing.T, configs *ConfigService, configID string) {
	t.Helper()
	diags := requireGenerationResult(t, configs.ListDiagnostics(t.Context(), DiagnosticQuery{SubjectID: configID}))
	for _, d := range *diags {
		if d.Code == "MISSING_REFERENCE" {
			t.Fatalf("unexpected MISSING_REFERENCE diagnostic: %+v", d)
		}
	}
}

func findTreeSourceByName(t *testing.T, tree ConfigurationTree, name string) ConfigurationTreeSource {
	t.Helper()
	for _, src := range tree.Sources {
		if src.Name == name {
			return src
		}
	}
	t.Fatalf("source %q not found in tree: %+v", name, tree.Sources)
	return ConfigurationTreeSource{}
}

func findTreeNodeByName(t *testing.T, src ConfigurationTreeSource, name string) ConfigurationTreeNode {
	t.Helper()
	for _, node := range src.Nodes {
		if node.Name == name {
			return node
		}
	}
	t.Fatalf("node %q not found in source %q: %+v", name, src.Name, src.Nodes)
	return ConfigurationTreeNode{}
}

func findGroupByName(t *testing.T, cfg resources.Configuration, name string) resources.Group {
	t.Helper()
	for _, g := range cfg.Groups {
		if g.Name == name {
			return g
		}
	}
	t.Fatalf("group %q not found in config %s", name, cfg.ID)
	return resources.Group{}
}

func findRuleSetByName(t *testing.T, ctx context.Context, policies *PolicyService, name string) resources.RuleSet {
	t.Helper()
	sets := requireGenerationResult(t, policies.ListRuleSets(ctx))
	for _, rs := range *sets {
		if rs.Name == name {
			return rs
		}
	}
	t.Fatalf("rule set %q not found in workspace", name)
	return resources.RuleSet{}
}

func full0039MihomoYAML(baseURL string) string {
	return fmt.Sprintf(`mixed-port: 17890
mode: rule
proxies:
  - {name: InlineA, type: ss, server: 127.0.0.1, port: 8301, cipher: aes-128-gcm, password: pass-a}
  - {name: InlineB, type: ss, server: 127.0.0.1, port: 8302, cipher: aes-128-gcm, password: pass-b}
proxy-providers:
  ProviderOne:
    type: http
    url: %s/provider
    interval: 3600
proxy-groups:
  - {name: AutoGroup, type: url-test, proxies: [InlineA, InlineB], url: https://www.gstatic.com/generate_204, interval: 300, tolerance: 50}
  - {name: SelectGroup, type: select, proxies: [AutoGroup, InlineA], use: [ProviderOne]}
rule-providers:
  RemoteDomains:
    type: http
    behavior: domain
    format: yaml
    url: %s/rule-provider
    interval: 3600
    proxy: DIRECT
  InlineRules:
    type: inline
    behavior: classical
    payload:
      - 'DOMAIN-SUFFIX,inline-rule.example'
rules:
  - DOMAIN,cond.example,SelectGroup
  - RULE-SET,RemoteDomains,SelectGroup
  - RULE-SET,InlineRules,AutoGroup
  - MATCH,SelectGroup
dns:
  enable: true
  enhanced-mode: redir-host
  default-nameserver: [1.1.1.1]
  nameserver: ['https://dns.fixture.example/dns-query']
  proxy-server-nameserver: [1.1.1.1]
  nameserver-policy:
    'rule-set:InlineRules': '1.1.1.1#DIRECT'
    '+.policy.example': 1.0.0.1
`, baseURL, baseURL)
}

func Test0039AC01FullImportTreeAndAtomicRollback(t *testing.T) {
	ctx := t.Context()
	var mu sync.Mutex
	providerStatus := http.StatusOK
	providerBody := "proxies:\n  - {name: ProvA, type: ss, server: 127.0.0.1, port: 8311, cipher: aes-128-gcm, password: pa}\n  - {name: ProvB, type: ss, server: 127.0.0.1, port: 8312, cipher: aes-128-gcm, password: pb}\n"
	var configBody string

	mux := http.NewServeMux()
	mux.HandleFunc("/config", func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		body := configBody
		mu.Unlock()
		_, _ = fmt.Fprint(w, body)
	})
	mux.HandleFunc("/provider", func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		status, body := providerStatus, providerBody
		mu.Unlock()
		if status != http.StatusOK {
			w.WriteHeader(status)
			return
		}
		_, _ = fmt.Fprint(w, body)
	})
	mux.HandleFunc("/rule-provider", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprintln(w, "payload:\n  - '+.remote-rule.example'")
	})
	server := httptest.NewServer(mux)
	defer server.Close()
	configBody = full0039MihomoYAML(server.URL)

	// 1. Full URL import + reopen + tree path scoping + diagnostics.
	dir := filepath.Join(t.TempDir(), "workspace")
	_, host1, configs, close1 := open0039Workspace(t, dir)
	policies1 := NewPolicyService(host1)
	imported := requireGenerationResult(t, configs.ImportConfiguration(ctx, ConfigurationImportRequest{
		Name: "URL Full", URL: server.URL + "/config",
	}))
	if imported.SourceCount != 2 || imported.NodeCount != 4 ||
		len(imported.Configuration.Groups) != 2 ||
		imported.Configuration.RoutingPolicyRef == "" || imported.Configuration.DnsPolicyRef == "" {
		t.Fatalf("unexpected full import summary: %+v", imported)
	}
	rp0 := requireGenerationResult(t, policies1.GetRoutingPolicy(ctx, imported.Configuration.RoutingPolicyRef))
	dp0 := requireGenerationResult(t, policies1.GetDnsPolicy(ctx, imported.Configuration.DnsPolicyRef))
	if len(rp0.SubscriptionRules) != 4 || !dp0.SubscriptionDNS.Enabled || len(dp0.SubscriptionDNS.Matches) != 2 {
		t.Fatalf("unexpected imported policy content: rp=%+v dp=%+v", rp0, dp0)
	}
	cfgID := imported.Configuration.ID
	assertNoMissingReference(t, configs, cfgID)
	close1()

	_, host2, configs, _ := open0039Workspace(t, dir)
	policies2 := NewPolicyService(host2)
	listed := requireGenerationResult(t, configs.List(ctx))
	listedSets := requireGenerationResult(t, policies2.ListRuleSets(ctx))
	if len(*listed) != 1 || (*listed)[0].ID != cfgID || len(*listedSets) != 4 {
		t.Fatalf("reopen readback mismatch: configs=%+v sets=%+v", *listed, *listedSets)
	}
	reopenedCfg := (*listed)[0]
	assertNoMissingReference(t, configs, cfgID)

	tree := requireGenerationResult(t, configs.GetConfigurationTree(ctx, ConfigurationTreeRequest{ConfigID: cfgID}))
	if !tree.Remote || !tree.HasOrigin || len(tree.Sources) != 2 || len(tree.ManagedGroups) != 2 {
		t.Fatalf("unexpected full tree metadata: %+v", tree)
	}
	inlineSrc := findTreeSourceByName(t, *tree, "Inline proxies")
	provSrc := findTreeSourceByName(t, *tree, "ProviderOne")
	inlineA := findTreeNodeByName(t, inlineSrc, "InlineA")
	provA := findTreeNodeByName(t, provSrc, "ProvA")
	selectGrp := findGroupByName(t, reopenedCfg, "SelectGroup")
	autoGrp := findGroupByName(t, reopenedCfg, "AutoGroup")

	// Layered Path queries: source, source->node, group.
	scopedSource := requireGenerationResult(t, configs.GetConfigurationTree(ctx, ConfigurationTreeRequest{
		ConfigID: cfgID, Path: []resources.Ref{{Kind: "source", ID: inlineSrc.ID}},
	}))
	if len(scopedSource.Sources) != 1 || scopedSource.Sources[0].ID != inlineSrc.ID || len(scopedSource.Members) != 0 {
		t.Fatalf("source path scoping failed: %+v", scopedSource)
	}
	scopedNode := requireGenerationResult(t, configs.GetConfigurationTree(ctx, ConfigurationTreeRequest{
		ConfigID: cfgID, Path: []resources.Ref{{Kind: "source", ID: inlineSrc.ID}, {Kind: "node", ID: inlineA.ID}},
	}))
	if len(scopedNode.Sources) != 1 || len(scopedNode.Sources[0].Nodes) != 1 || scopedNode.Sources[0].Nodes[0].ID != inlineA.ID {
		t.Fatalf("source->node path scoping failed: %+v", scopedNode)
	}
	scopedGroup := requireGenerationResult(t, configs.GetConfigurationTree(ctx, ConfigurationTreeRequest{
		ConfigID: cfgID, Path: []resources.Ref{{Kind: "group", ID: selectGrp.ID}},
	}))
	if len(scopedGroup.Members) == 0 || len(scopedGroup.Sources) != 2 {
		t.Fatalf("group path scoping failed: %+v", scopedGroup)
	}

	// Invalid paths return OBJECT_OUT_OF_SCOPE.
	for _, bad := range [][]resources.Ref{
		{{Kind: "source", ID: inlineSrc.ID}, {Kind: "node", ID: provA.ID}},
		{{Kind: "group", ID: autoGrp.ID}, {Kind: "node", ID: provA.ID}},
		{{Kind: "source", ID: "nonexistent"}},
	} {
		res := configs.GetConfigurationTree(ctx, ConfigurationTreeRequest{ConfigID: cfgID, Path: bad})
		if res.OK || res.Error.Code != "OBJECT_OUT_OF_SCOPE" {
			t.Fatalf("expected OBJECT_OUT_OF_SCOPE for path %+v, got %+v", bad, res)
		}
	}

	// Suppressed node path returns OBJECT_OUT_OF_SCOPE.
	afterDel := requireGenerationResult(t, configs.ApplyConfigurationChange(ctx, ConfigurationChange{
		ConfigID: cfgID, ExpectedRevision: reopenedCfg.Revision, Kind: "delete-resource",
		Resource: resources.Ref{Kind: "node", ID: provA.ID}, Confirmed: true,
	}))
	supPath := configs.GetConfigurationTree(ctx, ConfigurationTreeRequest{
		ConfigID: cfgID, Path: []resources.Ref{{Kind: "source", ID: provSrc.ID}, {Kind: "node", ID: provA.ID}},
	})
	if supPath.OK || supPath.Error.Code != "OBJECT_OUT_OF_SCOPE" {
		t.Fatalf("expected OBJECT_OUT_OF_SCOPE for suppressed node path, got %+v", supPath)
	}
	_ = afterDel

	// 2. Full FileHandle import + reopen readback.
	fileDir := filepath.Join(t.TempDir(), "file-workspace")
	_, _, configs2, close2 := open0039Workspace(t, fileDir)
	fileImported := requireGenerationResult(t, importMihomoFromFile(t, configs2, "File Full", full0039MihomoYAML(server.URL)))
	if fileImported.SourceCount != 2 || fileImported.NodeCount != 4 {
		t.Fatalf("unexpected file import summary: %+v", fileImported)
	}
	fileTree := requireGenerationResult(t, configs2.GetConfigurationTree(ctx, ConfigurationTreeRequest{ConfigID: fileImported.Configuration.ID}))
	if fileTree.Remote || !fileTree.HasOrigin {
		t.Fatalf("expected file import Remote=false, HasOrigin=true, got %+v", fileTree)
	}
	assertNoMissingReference(t, configs2, fileImported.Configuration.ID)
	close2()

	w2, _, configs2, _ := open0039Workspace(t, fileDir)
	fileListed := requireGenerationResult(t, configs2.List(ctx))
	if len(*fileListed) != 1 || (*fileListed)[0].ID != fileImported.Configuration.ID {
		t.Fatalf("file workspace reopen readback mismatch: %+v", *fileListed)
	}

	// 3. Atomic rollback on provider failure, parse error, ambiguity, and cycle.
	cfgsBefore, err := w2.Configurations(ctx)
	if err != nil {
		t.Fatal(err)
	}
	identitiesBefore := countObjectIdentities(t, fileDir)

	// 3a. Required proxy-provider HTTP 500.
	mu.Lock()
	providerStatus = http.StatusInternalServerError
	mu.Unlock()
	if res := configs2.ImportConfiguration(ctx, ConfigurationImportRequest{
		Name: "Fail Provider URL", URL: server.URL + "/config",
	}); res.OK || res.Error.Code != "SOURCE_HTTP_FAILED" {
		t.Fatalf("expected SOURCE_HTTP_FAILED on provider 500, got %+v", res)
	}
	if res := importMihomoFromFile(t, configs2, "Fail Provider File", full0039MihomoYAML(server.URL)); res.OK || res.Error.Code != "SOURCE_HTTP_FAILED" {
		t.Fatalf("expected SOURCE_HTTP_FAILED on file import provider 500, got %+v", res)
	}
	mu.Lock()
	providerStatus = http.StatusOK
	mu.Unlock()

	// 3b. Parse error, ambiguity error, and group cycle error.
	badCases := []struct {
		name string
		yaml string
		want string
	}{
		{
			name: "Parse error",
			yaml: "proxies: [unclosed",
			want: "INVALID_MIHOMO_DOCUMENT",
		},
		{
			name: "Ambiguous group",
			yaml: "proxies:\n  - {name: N1, type: ss, server: 127.0.0.1, port: 8301, cipher: aes-128-gcm, password: p}\nproxy-groups:\n  - {name: G, type: select, proxies: [N1]}\n  - {name: G, type: select, proxies: [N1]}\nrules:\n  - MATCH,G\n",
			want: "AMBIGUOUS_MIHOMO_REFERENCE",
		},
		{
			name: "Cycle error",
			yaml: "proxies:\n  - {name: N1, type: ss, server: 127.0.0.1, port: 8301, cipher: aes-128-gcm, password: p}\nproxy-groups:\n  - {name: GA, type: select, proxies: [GB, N1]}\n  - {name: GB, type: select, proxies: [GA, N1]}\nrules:\n  - MATCH,GA\n",
			want: "CYCLE_DETECTED",
		},
	}
	for _, tc := range badCases {
		mu.Lock()
		configBody = tc.yaml
		mu.Unlock()
		res := configs2.ImportConfiguration(ctx, ConfigurationImportRequest{Name: tc.name, URL: server.URL + "/config"})
		if res.OK || res.Error.Code != tc.want {
			t.Fatalf("%s: got %+v, want %s", tc.name, res, tc.want)
		}
		resFile := importMihomoFromFile(t, configs2, tc.name+" file", tc.yaml)
		if resFile.OK || resFile.Error.Code != tc.want {
			t.Fatalf("%s file: got %+v, want %s", tc.name, resFile, tc.want)
		}
	}

	cfgsAfter, err := w2.Configurations(ctx)
	if err != nil {
		t.Fatal(err)
	}
	identitiesAfter := countObjectIdentities(t, fileDir)
	if len(cfgsAfter) != len(cfgsBefore) || identitiesAfter != identitiesBefore {
		t.Fatalf("atomic rollback leaked records: configs %d->%d, identities %d->%d",
			len(cfgsBefore), len(cfgsAfter), identitiesBefore, identitiesAfter)
	}
}

func Test0039AC02IndependentImportAndCopyIsolation(t *testing.T) {
	ctx := t.Context()
	var server *httptest.Server
	mux := http.NewServeMux()
	mux.HandleFunc("/config", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintf(w, `proxies:
  - {name: DupA, type: ss, server: 127.0.0.1, port: 8331, cipher: aes-128-gcm, password: same-pass}
  - {name: DupB, type: ss, server: 127.0.0.1, port: 8331, cipher: aes-128-gcm, password: same-pass}
proxy-providers:
  Prov:
    type: http
    url: %s/prov
proxy-groups:
  - {name: Main, type: select, proxies: [DupA, DupB], use: [Prov]}
rule-providers:
  LocalRS:
    type: inline
    behavior: domain
    payload: ['example.com']
rules:
  - RULE-SET,LocalRS,Main
  - MATCH,Main
dns:
  enable: true
  default-nameserver: [1.1.1.1]
  nameserver: [1.1.1.1]
  proxy-server-nameserver: [1.1.1.1]
`, server.URL)
	})
	mux.HandleFunc("/prov", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprintln(w, "proxies:\n  - {name: ProvNode, type: ss, server: 127.0.0.1, port: 8332, cipher: aes-128-gcm, password: p2}")
	})
	server = httptest.NewServer(mux)
	defer server.Close()

	_, _, configs, _ := open0039Workspace(t, filepath.Join(t.TempDir(), "workspace"))

	imp1 := requireGenerationResult(t, configs.ImportConfiguration(ctx, ConfigurationImportRequest{Name: "First", URL: server.URL + "/config"}))
	imp2 := requireGenerationResult(t, configs.ImportConfiguration(ctx, ConfigurationImportRequest{Name: "Second", URL: server.URL + "/config"}))
	c1, c2 := imp1.Configuration, imp2.Configuration
	if c1.RoutingPolicyRef == c2.RoutingPolicyRef {
		t.Fatalf("duplicate imports shared RoutingPolicyRef %q", c1.RoutingPolicyRef)
	}

	collectSnapshotIDs := func(cfg resources.Configuration) map[string]bool {
		ids := map[string]bool{cfg.ID: true}
		if cfg.Snapshot.Origin != nil {
			ids[string(cfg.Snapshot.Origin.ID)] = true
		}
		for _, s := range cfg.Snapshot.Sources {
			ids[string(s.ID)] = true
			for _, n := range s.Nodes {
				ids[string(n.ID)] = true
				ids[n.DefinitionID] = true
			}
		}
		for _, g := range cfg.Groups {
			ids[g.ID] = true
		}
		for _, r := range cfg.Snapshot.Bindings {
			if r.Kind == "group" || r.Kind == "source" || r.Kind == "node" {
				ids[r.LocalID] = true
			}
		}
		for _, tgt := range cfg.Targets {
			ids[tgt.ID] = true
		}
		for _, e := range cfg.Snapshot.Edges {
			ids[string(e.ID)] = true
		}
		return ids
	}

	ids1 := collectSnapshotIDs(c1)
	ids2 := collectSnapshotIDs(c2)
	for id := range ids1 {
		if ids2[id] {
			t.Fatalf("duplicate URL imports shared entity ID %q", id)
		}
	}

	// Duplicate identical proxy definitions in the same YAML get distinct Node.IDs & DefinitionIDs.
	inline1 := c1.Snapshot.Sources[0]
	if len(inline1.Nodes) != 2 || inline1.Nodes[0].ID == inline1.Nodes[1].ID || inline1.Nodes[0].DefinitionID == inline1.Nodes[1].DefinitionID {
		t.Fatalf("duplicate proxies in one YAML did not get distinct IDs: %+v", inline1.Nodes)
	}

	// ImportNodeLinks (plain URI list AND overall Base64-encoded URI list) attach to c1 with Managed=false.
	plainLinks := "ss://aes-128-gcm:p3@127.0.0.1:8333#Plain1\nss://aes-128-gcm:p4@127.0.0.1:8334#Plain2"
	plainRes := requireGenerationResult(t, configs.ImportNodeLinks(ctx, ConfigurationResourceImport{
		ConfigID: c1.ID, ExpectedRevision: c1.Revision, Name: "Plain Manual", Text: plainLinks,
	}))
	b64Payload := base64.StdEncoding.EncodeToString([]byte("ss://aes-128-gcm:p5@127.0.0.1:8335#B64_1\nss://aes-128-gcm:p6@127.0.0.1:8336#B64_2"))
	b64Res := requireGenerationResult(t, configs.ImportNodeLinks(ctx, ConfigurationResourceImport{
		ConfigID: c1.ID, ExpectedRevision: plainRes.Revision, Name: "Base64 Manual", Text: b64Payload,
	}))

	// ImportRuleSet attaches to c1 and is manually managed.
	rsRes := requireGenerationResult(t, configs.ImportRuleSet(ctx, ConfigurationResourceImport{
		ConfigID: c1.ID, ExpectedRevision: b64Res.Revision, Name: "ManualSet", Text: "DOMAIN-SUFFIX,manual-rs.example",
	}))

	tree1 := requireGenerationResult(t, configs.GetConfigurationTree(ctx, ConfigurationTreeRequest{ConfigID: c1.ID}))
	for _, srcName := range []string{"Plain Manual", "Base64 Manual"} {
		src := findTreeSourceByName(t, *tree1, srcName)
		if src.Managed || len(src.Nodes) != 2 {
			t.Fatalf("manual node link source %q expected Managed=false and 2 nodes, got %+v", srcName, src)
		}
		for _, n := range src.Nodes {
			if n.Managed {
				t.Fatalf("manual node %q expected Managed=false", n.Name)
			}
		}
	}
	if slices.Contains(tree1.ManagedRuleSets, rsRes.ID) {
		t.Fatalf("imported rule set %q was incorrectly marked managed", rsRes.ID)
	}
	tree2 := requireGenerationResult(t, configs.GetConfigurationTree(ctx, ConfigurationTreeRequest{ConfigID: c2.ID}))
	if len(tree2.Sources) != 2 {
		t.Fatalf("c1 imports leaked into c2: %+v", tree2.Sources)
	}

	// Copy allocates brand-new private IDs for every entity, and deleting copy leaves original intact.
	c1Latest := requireGenerationResult(t, configs.getConfiguration(ctx, GroupRequest{ID: c1.ID}))
	copied := requireGenerationResult(t, configs.Copy(ctx, GroupEdit{
		ID: c1.ID, Name: "Copied Config", ExpectedRevision: c1Latest.Revision,
	}))
	origIDs := collectSnapshotIDs(*c1Latest)
	copyIDs := collectSnapshotIDs(*copied)
	if len(copyIDs) != len(origIDs) {
		t.Fatalf("copy entity count mismatch: orig=%d copy=%d", len(origIDs), len(copyIDs))
	}
	for id := range copyIDs {
		if origIDs[id] {
			t.Fatalf("copy reused entity ID %q from original", id)
		}
	}
	for _, b := range copied.Snapshot.Bindings {
		if (b.Kind == "group" || b.Kind == "source" || b.Kind == "node") && origIDs[b.LocalID] {
			t.Fatalf("copy binding reused LocalID %q", b.LocalID)
		}
	}
	if copied.RoutingPolicyRef != c1Latest.RoutingPolicyRef || copied.DnsPolicyRef != c1Latest.DnsPolicyRef {
		t.Fatalf("copy did not share workspace policy refs")
	}
	for _, e := range copied.Snapshot.Edges {
		if origIDs[e.GroupID] || (e.Target.Kind != "builtin" && origIDs[e.Target.ID]) {
			t.Fatalf("copy edge referenced original entity: %+v", e)
		}
	}

	requireGenerationResult(t, configs.DeleteConfiguration(ctx, ConfigurationDeleteRequest{
		ConfigID: copied.ID, ExpectedRevision: copied.Revision, Confirmed: true,
	}))
	afterDeleteList := requireGenerationResult(t, configs.List(ctx))
	if len(*afterDeleteList) != 2 {
		t.Fatalf("expected 2 configs remaining after deleting copy, got %d", len(*afterDeleteList))
	}
	c1After := requireGenerationResult(t, configs.getConfiguration(ctx, GroupRequest{ID: c1.ID}))
	if !reflect.DeepEqual(c1After.Groups, c1Latest.Groups) ||
		c1After.RoutingPolicyRef != c1Latest.RoutingPolicyRef || c1After.DnsPolicyRef != c1Latest.DnsPolicyRef ||
		len(c1After.Snapshot.Sources) != len(c1Latest.Snapshot.Sources) {
		t.Fatal("deleting copy mutated original configuration")
	}
}

func Test0039AC03WriteLockEpochAndFailurePreservation(t *testing.T) {
	ctx := t.Context()
	var mu sync.Mutex
	blockConfig := false
	blockProvider := false
	var startedCh chan struct{}
	var releaseCh chan struct{}
	configStatus := http.StatusOK
	providerStatus := http.StatusOK
	nodeName := "ProvV1"

	var server *httptest.Server
	mux := http.NewServeMux()
	mux.HandleFunc("/config", func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		block, status, name := blockConfig, configStatus, nodeName
		sCh, rCh := startedCh, releaseCh
		mu.Unlock()
		if block {
			close(sCh)
			<-rCh
			mu.Lock()
			status, name = configStatus, nodeName
			mu.Unlock()
		}
		if status != http.StatusOK {
			w.WriteHeader(status)
			return
		}
		fmt.Fprintf(w, `proxies:
  - {name: Inline1, type: ss, server: 127.0.0.1, port: 8340, cipher: aes-128-gcm, password: p1}
proxy-providers:
  Prov:
    type: http
    url: %s/prov
proxy-groups:
  - {name: %s, type: select, proxies: [Inline1, DIRECT], use: [Prov]}
rules:
  - MATCH,%s
`, server.URL, name, name)
	})
	mux.HandleFunc("/prov", func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		block, status, name := blockProvider, providerStatus, nodeName
		sCh, rCh := startedCh, releaseCh
		mu.Unlock()
		if block {
			close(sCh)
			<-rCh
			mu.Lock()
			status, name = providerStatus, nodeName
			mu.Unlock()
		}
		if status != http.StatusOK {
			w.WriteHeader(status)
			return
		}
		fmt.Fprintf(w, "proxies:\n  - {name: %s, type: ss, server: 127.0.0.1, port: 8341, cipher: aes-128-gcm, password: p2}\n", name)
	})
	server = httptest.NewServer(mux)
	defer server.Close()

	w, host, configs, _ := open0039Workspace(t, filepath.Join(t.TempDir(), "workspace"))
	policies := NewPolicyService(host)

	imp1 := requireGenerationResult(t, configs.ImportConfiguration(ctx, ConfigurationImportRequest{Name: "Locked", URL: server.URL + "/config"}))
	cfg1 := imp1.Configuration
	cfg1Group := cfg1.Groups[0]
	provSourceID := string(cfg1.Snapshot.Sources[1].ID)

	direct := resources.Ref{Kind: "builtin", ID: "DIRECT"}
	peerRP := requireGenerationResult(t, policies.CreateRoutingPolicy(ctx, RoutingPolicyDraft{Definition: resources.RoutingPolicy{
		Name: "Peer Routing", Mode: resources.RoutingReplace,
		LocalRules: []resources.RoutingRule{{ID: "peer-f", Name: "Final", Final: true}},
	}}))
	cfg2 := *requireGenerationResult(t, configs.Create(ctx, ConfigDraft{Definition: resources.Configuration{
		Name:             "Writable Peer",
		Groups:           []resources.Group{{ID: "peer-g", Name: "PeerGroup", Mode: "select", Members: []resources.Ref{direct}}},
		RoutingPolicyRef: peerRP.ID,
		CategoryBindings: map[string]resources.Ref{"peer-f": direct},
	}}))

	// Create a backup before modifications so Phase C can restore while a refresh is in-flight.
	backupFile, err := os.CreateTemp(t.TempDir(), "ac03-*.rlbk")
	if err != nil {
		t.Fatal(err)
	}
	defer backupFile.Close()
	if err := w.Backup(ctx, backupFile); err != nil {
		t.Fatal(err)
	}

	builtinPacks := requireGenerationResult(t, configs.ListBuiltinPacks())
	if len(*builtinPacks) == 0 {
		t.Fatal("expected at least one builtin rule pack")
	}
	builtinPackID := (*builtinPacks)[0].Pack.ID

	// Phase A: block RefreshConfiguration in HTTP I/O.
	mu.Lock()
	blockConfig = true
	configStatus = http.StatusInternalServerError
	startedCh = make(chan struct{})
	releaseCh = make(chan struct{})
	mu.Unlock()

	refreshDone := make(chan Result[resources.Configuration], 1)
	go func() {
		refreshDone <- configs.RefreshConfiguration(ctx, ConfigurationRefreshRequest{ConfigID: cfg1.ID})
	}()
	<-startedCh

	assertUpdating := func(name string, err *Problem, ok bool) {
		t.Helper()
		if ok || err == nil || err.Code != "CONFIGURATION_UPDATING" {
			t.Fatalf("%s: expected CONFIGURATION_UPDATING, got ok=%t err=%+v", name, ok, err)
		}
	}

	r1 := configs.ApplyConfigurationChange(ctx, ConfigurationChange{
		ConfigID: cfg1.ID, ExpectedRevision: cfg1.Revision, Kind: "set-members",
		Resource: resources.Ref{Kind: "group", ID: cfg1Group.ID}, Members: []resources.Ref{direct},
	})
	assertUpdating("ApplyConfigurationChange(set-members)", r1.Error, r1.OK)

	r2 := configs.ApplyConfigurationChange(ctx, ConfigurationChange{
		ConfigID: cfg1.ID, ExpectedRevision: cfg1.Revision, Kind: "set-scope", Scope: cfg1.Scope,
	})
	assertUpdating("ApplyConfigurationChange(set-scope)", r2.Error, r2.OK)

	r3 := configs.ApplyConfigurationChange(ctx, ConfigurationChange{
		ConfigID: cfg1.ID, ExpectedRevision: cfg1.Revision, Kind: "set-category-bindings",
		CategoryBindings: cfg1.CategoryBindings,
	})
	assertUpdating("ApplyConfigurationChange(set-category-bindings)", r3.Error, r3.OK)

	r4 := configs.Update(ctx, ConfigDraft{Definition: cfg1, ExpectedRevision: cfg1.Revision})
	assertUpdating("Update", r4.Error, r4.OK)

	r6 := configs.DeleteConfiguration(ctx, ConfigurationDeleteRequest{
		ConfigID: cfg1.ID, ExpectedRevision: cfg1.Revision, Confirmed: true,
	})
	assertUpdating("DeleteConfiguration", r6.Error, r6.OK)

	r7 := configs.ImportNodeLinks(ctx, ConfigurationResourceImport{
		ConfigID: cfg1.ID, ExpectedRevision: cfg1.Revision, Name: "Extra", Text: "ss://aes-128-gcm:p@127.0.0.1:8349#X",
	})
	assertUpdating("ImportNodeLinks", r7.Error, r7.OK)

	r8 := configs.ImportRuleSet(ctx, ConfigurationResourceImport{
		ConfigID: cfg1.ID, ExpectedRevision: cfg1.Revision, Name: "ExtraRS", Text: "DOMAIN,x.example",
	})
	assertUpdating("ImportRuleSet", r8.Error, r8.OK)
	_ = builtinPackID

	r10 := configs.SetSubscriptionEnabled(ctx, SubscriptionChange{ID: cfg1.Targets[0].ID, Enabled: true})
	assertUpdating("SetSubscriptionEnabled", r10.Error, r10.OK)

	r11 := configs.ResetSubscriptionCredential(ctx, GroupRequest{ID: cfg1.Targets[0].ID})
	assertUpdating("ResetSubscriptionCredential", r11.Error, r11.OK)

	r12 := configs.RefreshConfiguration(ctx, ConfigurationRefreshRequest{ConfigID: cfg1.ID})
	assertUpdating("RefreshConfiguration", r12.Error, r12.OK)

	r13 := configs.RefreshSource(ctx, ConfigurationRefreshRequest{ConfigID: cfg1.ID, SourceID: provSourceID})
	assertUpdating("RefreshSource", r13.Error, r13.OK)

	// Unrelated second configuration remains writable.
	cfg2 = *requireGenerationResult(t, configs.ApplyConfigurationChange(ctx, ConfigurationChange{
		ConfigID: cfg2.ID, ExpectedRevision: cfg2.Revision, Kind: "set-category-bindings",
		CategoryBindings: map[string]resources.Ref{"peer-f": direct},
	}))
	cfg2Draft := cfg2
	cfg2Draft.Name = "Writable Peer Renamed"
	cfg2 = *requireGenerationResult(t, configs.Update(ctx, ConfigDraft{Definition: cfg2Draft, ExpectedRevision: cfg2.Revision}))

	// PreviewImpact after peer writes, then ConfirmImpact while locked; token must survive CONFIGURATION_UPDATING.
	impactDraft := cfg1
	impactDraft.Name = "Updated After Failure"
	impactPreview := requireGenerationResult(t, configs.PreviewImpact(ctx, ConfigDraft{
		Definition: impactDraft, ExpectedRevision: cfg1.Revision,
	}))
	r5 := configs.ConfirmImpact(ctx, GroupConfirmation{Token: impactPreview.Token})
	assertUpdating("ConfirmImpact", r5.Error, r5.OK)

	// Reads still see complete previous version of cfg1.
	treeWhileLocked := requireGenerationResult(t, configs.GetConfigurationTree(ctx, ConfigurationTreeRequest{ConfigID: cfg1.ID}))
	if treeWhileLocked.Revision != cfg1.Revision || len(treeWhileLocked.Sources) != 2 {
		t.Fatalf("read during refresh did not return complete previous version: %+v", treeWhileLocked)
	}

	// Release server with HTTP 500 failure.
	close(releaseCh)
	failedRefresh := <-refreshDone
	if failedRefresh.OK || failedRefresh.Error.Code != "SOURCE_HTTP_FAILED" {
		t.Fatalf("expected SOURCE_HTTP_FAILED, got %+v", failedRefresh)
	}
	preserved := requireGenerationResult(t, configs.getConfiguration(ctx, GroupRequest{ID: cfg1.ID}))
	if preserved.Revision != cfg1.Revision || !reflect.DeepEqual(preserved.Snapshot.Sources, cfg1.Snapshot.Sources) {
		t.Fatal("failed refresh did not preserve previous revision and snapshot")
	}

	// Previously previewed ConfirmImpact token now succeeds.
	cfg1 = *requireGenerationResult(t, configs.ConfirmImpact(ctx, GroupConfirmation{Token: impactPreview.Token}))
	if cfg1.Name != "Updated After Failure" {
		t.Fatalf("ConfirmImpact did not apply after failed refresh: %+v", cfg1)
	}

	// Phase B: RefreshSource lock + PreviewDelete/Delete token preservation + failure preservation.
	delCfg1Preview := requireGenerationResult(t, configs.PreviewDelete(ctx, RuleImpactRequest{
		ID: cfg1.ID, ExpectedRevision: cfg1.Revision,
	}))

	mu.Lock()
	blockConfig = false
	configStatus = http.StatusOK
	blockProvider = true
	providerStatus = http.StatusInternalServerError
	startedCh = make(chan struct{})
	releaseCh = make(chan struct{})
	mu.Unlock()

	srcDone := make(chan Result[resources.Configuration], 1)
	go func() {
		srcDone <- configs.RefreshSource(ctx, ConfigurationRefreshRequest{ConfigID: cfg1.ID, SourceID: provSourceID})
	}()
	<-startedCh

	assertUpdating("Delete(PreviewDelete token)", configs.Delete(ctx, GroupConfirmation{Token: delCfg1Preview.Token}).Error, false)
	assertUpdating("RefreshSource->ApplyConfigurationChange", configs.ApplyConfigurationChange(ctx, ConfigurationChange{
		ConfigID: cfg1.ID, ExpectedRevision: cfg1.Revision, Kind: "set-scope", Scope: cfg1.Scope,
	}).Error, false)

	close(releaseCh)
	failedSrc := <-srcDone
	if failedSrc.OK || failedSrc.Error.Code != "SOURCE_HTTP_FAILED" {
		t.Fatalf("expected SOURCE_HTTP_FAILED on RefreshSource, got %+v", failedSrc)
	}
	// Delete token preserved across CONFIGURATION_UPDATING and succeeds after RefreshSource fails.
	requireGenerationResult(t, configs.Delete(ctx, GroupConfirmation{Token: delCfg1Preview.Token}))

	// Phase C: Workspace epoch protection on restore during in-flight refresh.
	// Re-import cfg1 so we can verify backup restore + late refresh rejection.
	if _, err := backupFile.Seek(0, 0); err != nil {
		t.Fatal(err)
	}
	restorePreview := requireGenerationResult(t, host.prepareRestore(ctx, backupFile))
	requireGenerationResult(t, host.RestoreConfirm(ctx, RestoreConfirmation{Token: restorePreview.Token}))

	restoredCfg := requireGenerationResult(t, configs.getConfiguration(ctx, GroupRequest{ID: cfg1.ID}))
	if restoredCfg.Name != "Locked" {
		t.Fatalf("expected restored config name 'Locked', got %q", restoredCfg.Name)
	}
	// Create a second backup of this restored state, then edit name to "EditedBeforeLateRefresh".
	backup2, err := os.CreateTemp(t.TempDir(), "ac03-restore2-*.rlbk")
	if err != nil {
		t.Fatal(err)
	}
	defer backup2.Close()
	if err := w.Backup(ctx, backup2); err != nil {
		t.Fatal(err)
	}
	edited := restoredCfg
	edited.Name = "EditedBeforeLateRefresh"
	editedRes := requireGenerationResult(t, configs.Update(ctx, ConfigDraft{Definition: *edited, ExpectedRevision: edited.Revision}))

	mu.Lock()
	blockConfig = true
	blockProvider = false
	configStatus = http.StatusOK
	providerStatus = http.StatusOK
	nodeName = "LateGroup"
	startedCh = make(chan struct{})
	releaseCh = make(chan struct{})
	mu.Unlock()

	lateDone := make(chan Result[resources.Configuration], 1)
	go func() {
		lateDone <- configs.RefreshConfiguration(ctx, ConfigurationRefreshRequest{ConfigID: editedRes.ID})
	}()
	<-startedCh

	if _, err := backup2.Seek(0, 0); err != nil {
		t.Fatal(err)
	}
	rp2 := requireGenerationResult(t, host.prepareRestore(ctx, backup2))
	requireGenerationResult(t, host.RestoreConfirm(ctx, RestoreConfirmation{Token: rp2.Token}))

	close(releaseCh)
	lateRes := <-lateDone
	if lateRes.OK || (lateRes.Error.Code != "WORKSPACE_CHANGED" && lateRes.Error.Code != "SOURCE_REQUEST_CANCELLED") {
		t.Fatalf("expected late refresh to be rejected on workspace restore, got %+v", lateRes)
	}

	// Also verify finishConfigurationRefresh rejects stale workspace epoch with WORKSPACE_CHANGED.
	afterRestoreCfg := requireGenerationResult(t, configs.getConfiguration(ctx, GroupRequest{ID: cfg1.ID}))
	staleWork := &configurationRefresh{ctx: ctx, cancel: func() {}, epoch: host.generation - 1}
	staleRes := configs.finishConfigurationRefresh(ctx, afterRestoreCfg, assembledMihomoImport{Configuration: *afterRestoreCfg}, staleWork)
	if staleRes.OK || staleRes.Error.Code != "WORKSPACE_CHANGED" {
		t.Fatalf("expected WORKSPACE_CHANGED for stale epoch, got %+v", staleRes)
	}

	finalCfg := requireGenerationResult(t, configs.getConfiguration(ctx, GroupRequest{ID: cfg1.ID}))
	if finalCfg.Name != "Locked" || finalCfg.Groups[0].Name == "LateGroup" {
		t.Fatalf("late refresh overwrote restored workspace: %+v", finalCfg)
	}
}

func Test0039AC04IdentityMatchingSuppressionStickyInvalidationAndRestore(t *testing.T) {
	ctx := t.Context()
	var mu sync.Mutex
	var cfgBody, provYAMLBody, provURIBody string

	var server *httptest.Server
	mux := http.NewServeMux()
	mux.HandleFunc("/config", func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		body := cfgBody
		mu.Unlock()
		_, _ = fmt.Fprint(w, body)
	})
	mux.HandleFunc("/prov-yaml", func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		body := provYAMLBody
		mu.Unlock()
		_, _ = fmt.Fprint(w, body)
	})
	mux.HandleFunc("/prov-uri", func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		body := provURIBody
		mu.Unlock()
		_, _ = fmt.Fprint(w, body)
	})
	server = httptest.NewServer(mux)
	defer server.Close()

	makeConfig := func(withSuppress, duplicateSuppress, withExtra bool) string {
		var b strings.Builder
		b.WriteString("proxies:\n")
		b.WriteString("  - {name: InlineNode, type: ss, server: 127.0.0.1, port: 8300, cipher: aes-128-gcm, password: p0}\n")
		if withSuppress {
			b.WriteString("  - {name: SuppressNode, type: ss, server: 127.0.0.1, port: 8301, cipher: aes-128-gcm, password: p1}\n")
			if duplicateSuppress {
				b.WriteString("  - {name: SuppressNode, type: ss, server: 127.0.0.1, port: 8301, cipher: aes-128-gcm, password: p1}\n")
			}
		}
		fmt.Fprintf(&b, `proxy-providers:
  ProvYAML:
    type: http
    url: %s/prov-yaml
  ProvURI:
    type: http
    url: %s/prov-uri
proxy-groups:
  - {name: ManualGroup, type: select, proxies: [InlineNode, DIRECT]}
  - {name: URIGroup, type: select, use: [ProvURI]}
`, server.URL, server.URL)
		if withExtra {
			b.WriteString("  - {name: ExtraGroup, type: select, use: [ProvYAML]}\n")
			b.WriteString("rule-providers:\n  ExtraRS:\n    type: inline\n    behavior: domain\n    payload: ['extra.example']\n")
		}
		b.WriteString("rules:\n  - DOMAIN,keep.example,ManualGroup\n  - MATCH,DIRECT\n")
		return b.String()
	}

	mu.Lock()
	cfgBody = makeConfig(true, false, true)
	provYAMLBody = "proxies:\n  - {name: YAMLAlpha, type: ss, server: 127.0.0.1, port: 8310, cipher: aes-128-gcm, password: oldpass}\n"
	provURIBody = "ss://aes-128-gcm:fp-pass@127.0.0.1:8320#URINode\n"
	mu.Unlock()

	_, host, configs, _ := open0039Workspace(t, filepath.Join(t.TempDir(), "workspace"))
	policies := NewPolicyService(host)

	imp := requireGenerationResult(t, configs.ImportConfiguration(ctx, ConfigurationImportRequest{
		Name: "AC04", URL: server.URL + "/config",
	}))
	cfg := imp.Configuration
	tree := requireGenerationResult(t, configs.GetConfigurationTree(ctx, ConfigurationTreeRequest{ConfigID: cfg.ID}))

	inlineSrc := findTreeSourceByName(t, *tree, "Inline proxies")
	yamlSrc := findTreeSourceByName(t, *tree, "ProvYAML")
	uriSrc := findTreeSourceByName(t, *tree, "ProvURI")
	yamlAlpha := findTreeNodeByName(t, yamlSrc, "YAMLAlpha")
	uriNode := findTreeNodeByName(t, uriSrc, "URINode")
	suppressNode := findTreeNodeByName(t, inlineSrc, "SuppressNode")
	manualGroup := findGroupByName(t, cfg, "ManualGroup")
	extraGroup := findGroupByName(t, cfg, "ExtraGroup")
	extraRS := findRuleSetByName(t, ctx, policies, "ExtraRS")

	// 1. UpstreamKey matching preserves Node.ID while updating DefinitionID on port/password change.
	mu.Lock()
	provYAMLBody = "proxies:\n  - {name: YAMLAlpha, type: ss, server: 127.0.0.1, port: 8311, cipher: aes-128-gcm, password: newpass}\n"
	mu.Unlock()
	cfg = *requireGenerationResult(t, configs.RefreshSource(ctx, ConfigurationRefreshRequest{ConfigID: cfg.ID, SourceID: yamlSrc.ID}))
	tree = requireGenerationResult(t, configs.GetConfigurationTree(ctx, ConfigurationTreeRequest{ConfigID: cfg.ID}))
	yamlAlphaAfter := findTreeNodeByName(t, findTreeSourceByName(t, *tree, "ProvYAML"), "YAMLAlpha")
	if yamlAlphaAfter.ID != yamlAlpha.ID || yamlAlphaAfter.DefinitionID == yamlAlpha.DefinitionID {
		t.Fatalf("UpstreamKey refresh did not preserve Node.ID and rotate DefinitionID: before=%+v after=%+v", yamlAlpha, yamlAlphaAfter)
	}

	// 2. Unique Fingerprint fallback preserves Node.ID when UpstreamKey is missing.
	mu.Lock()
	provURIBody = "ss://aes-128-gcm:fp-pass@127.0.0.1:8320#URIRenamed\n"
	mu.Unlock()
	cfg = *requireGenerationResult(t, configs.RefreshSource(ctx, ConfigurationRefreshRequest{ConfigID: cfg.ID, SourceID: uriSrc.ID}))
	tree = requireGenerationResult(t, configs.GetConfigurationTree(ctx, ConfigurationTreeRequest{ConfigID: cfg.ID}))
	uriRenamed := findTreeNodeByName(t, findTreeSourceByName(t, *tree, "ProvURI"), "URIRenamed")
	if uriRenamed.ID != uriNode.ID {
		t.Fatalf("unique Fingerprint fallback did not preserve Node.ID: want %s, got %s", uriNode.ID, uriRenamed.ID)
	}

	// 3. Ambiguous duplicate fingerprints allocate distinct new Node.IDs and mark old node missing.
	mu.Lock()
	provURIBody = "ss://aes-128-gcm:fp-pass@127.0.0.1:8320#DupOne\nss://aes-128-gcm:fp-pass@127.0.0.1:8320#DupTwo\n"
	mu.Unlock()
	cfg = *requireGenerationResult(t, configs.RefreshSource(ctx, ConfigurationRefreshRequest{ConfigID: cfg.ID, SourceID: uriSrc.ID}))
	tree = requireGenerationResult(t, configs.GetConfigurationTree(ctx, ConfigurationTreeRequest{ConfigID: cfg.ID}))
	uriAfterDup := findTreeSourceByName(t, *tree, "ProvURI")
	oldMissing := findTreeNodeByName(t, uriAfterDup, "URIRenamed")
	dup1 := findTreeNodeByName(t, uriAfterDup, "DupOne")
	dup2 := findTreeNodeByName(t, uriAfterDup, "DupTwo")
	if !oldMissing.Missing || dup1.ID == uriNode.ID || dup2.ID == uriNode.ID || dup1.ID == dup2.ID {
		t.Fatalf("ambiguous fingerprint handling failed: old=%+v dup1=%+v dup2=%+v", oldMissing, dup1, dup2)
	}

	// 4. delete-resource suppression on node, group, rule_set survives disappearance and reappearance.
	cfg = *requireGenerationResult(t, configs.ApplyConfigurationChange(ctx, ConfigurationChange{
		ConfigID: cfg.ID, ExpectedRevision: cfg.Revision, Kind: "delete-resource",
		Resource: resources.Ref{Kind: "node", ID: suppressNode.ID}, Confirmed: true,
	}))
	cfg = *requireGenerationResult(t, configs.ApplyConfigurationChange(ctx, ConfigurationChange{
		ConfigID: cfg.ID, ExpectedRevision: cfg.Revision, Kind: "delete-resource",
		Resource: resources.Ref{Kind: "group", ID: extraGroup.ID}, Confirmed: true,
	}))
	cfg = *requireGenerationResult(t, configs.ApplyConfigurationChange(ctx, ConfigurationChange{
		ConfigID: cfg.ID, ExpectedRevision: cfg.Revision, Kind: "delete-resource",
		Resource: resources.Ref{Kind: "rule_set", ID: extraRS.ID}, Confirmed: true,
	}))

	// Disappear upstream then reappear upstream.
	mu.Lock()
	cfgBody = makeConfig(false, false, false)
	mu.Unlock()
	cfg = *requireGenerationResult(t, configs.RefreshConfiguration(ctx, ConfigurationRefreshRequest{ConfigID: cfg.ID}))
	mu.Lock()
	cfgBody = makeConfig(true, false, true)
	mu.Unlock()
	cfg = *requireGenerationResult(t, configs.RefreshConfiguration(ctx, ConfigurationRefreshRequest{ConfigID: cfg.ID}))

	tree = requireGenerationResult(t, configs.GetConfigurationTree(ctx, ConfigurationTreeRequest{ConfigID: cfg.ID}))
	for _, suppressedRef := range []resources.Ref{
		{Kind: "node", ID: suppressNode.ID},
		{Kind: "group", ID: extraGroup.ID},
		{Kind: "rule_set", ID: extraRS.ID},
	} {
		if !slices.Contains(tree.Suppressed, suppressedRef) {
			t.Fatalf("suppression lost across disappear/reappear for %+v", suppressedRef)
		}
	}
	if slices.ContainsFunc(cfg.Groups, func(g resources.Group) bool { return g.ID == extraGroup.ID }) {
		t.Fatal("suppressed group was re-added on refresh")
	}

	// 5. Sticky invalidation on manually managed group across disappearance, return, and explicit Reselect.
	cfg = *requireGenerationResult(t, configs.ApplyConfigurationChange(ctx, ConfigurationChange{
		ConfigID: cfg.ID, ExpectedRevision: cfg.Revision, Kind: "take-over",
		Resource: resources.Ref{Kind: "group", ID: manualGroup.ID}, Confirmed: true,
	}))
	alphaRef := resources.Ref{Kind: "node", ID: yamlAlpha.ID}
	cfg = *requireGenerationResult(t, configs.ApplyConfigurationChange(ctx, ConfigurationChange{
		ConfigID: cfg.ID, ExpectedRevision: cfg.Revision, Kind: "set-members",
		Resource: resources.Ref{Kind: "group", ID: manualGroup.ID},
		Members:  []resources.Ref{alphaRef, {Kind: "builtin", ID: "DIRECT"}},
	}))
	mu.Lock()
	provYAMLBody = "proxies: []\n"
	mu.Unlock()
	cfg = *requireGenerationResult(t, configs.RefreshConfiguration(ctx, ConfigurationRefreshRequest{ConfigID: cfg.ID}))

	tree = requireGenerationResult(t, configs.GetConfigurationTree(ctx, ConfigurationTreeRequest{ConfigID: cfg.ID}))
	findEdge := func(edges []resources.MemberEdge) resources.MemberEdge {
		for _, e := range edges {
			if e.GroupID == manualGroup.ID && e.Target == alphaRef {
				return e
			}
		}
		t.Fatalf("edge for %+v in group %s not found", alphaRef, manualGroup.ID)
		return resources.MemberEdge{}
	}
	if edge := findEdge(tree.Members); edge.InvalidatedAt == "" {
		t.Fatalf("expected InvalidatedAt on missing member edge: %+v", edge)
	}
	_, compiledData, issues, err := configs.compileTarget(ctx, cfg, cfg.Targets[0], nil)
	if err != nil || compiledData != nil || !slices.ContainsFunc(issues, func(d generation.Diagnostic) bool { return d.Code == "MISSING_REFERENCE" }) {
		t.Fatalf("expected MISSING_REFERENCE on invalidated manual group member, got data=%t issues=%+v err=%v", compiledData != nil, issues, err)
	}

	// Return YAMLAlpha upstream with same Node.ID: member edge STAYS invalidated until explicit Reselect!
	mu.Lock()
	provYAMLBody = "proxies:\n  - {name: YAMLAlpha, type: ss, server: 127.0.0.1, port: 8311, cipher: aes-128-gcm, password: newpass}\n"
	mu.Unlock()
	cfg = *requireGenerationResult(t, configs.RefreshConfiguration(ctx, ConfigurationRefreshRequest{ConfigID: cfg.ID}))
	tree = requireGenerationResult(t, configs.GetConfigurationTree(ctx, ConfigurationTreeRequest{ConfigID: cfg.ID}))
	returningAlpha := findTreeNodeByName(t, findTreeSourceByName(t, *tree, "ProvYAML"), "YAMLAlpha")
	if returningAlpha.ID != yamlAlpha.ID || returningAlpha.Missing {
		t.Fatalf("returning node did not recover same ID or remained missing: %+v", returningAlpha)
	}
	if edge := findEdge(tree.Members); edge.InvalidatedAt == "" {
		t.Fatalf("member edge silently un-invalidated when upstream node returned: %+v", edge)
	}
	_, compiledData, issues, err = configs.compileTarget(ctx, cfg, cfg.Targets[0], nil)
	if err != nil || compiledData != nil || len(issues) == 0 || issues[0].Code != "MISSING_REFERENCE" {
		t.Fatalf("expected MISSING_REFERENCE compilation block while edge remains invalidated, got data=%t issues=%+v err=%v", compiledData != nil, issues, err)
	}

	// Explicit Reselect clears invalidation and allows target compilation with the member.
	manualMembers := findGroupByName(t, cfg, "ManualGroup").Members
	cfg = *requireGenerationResult(t, configs.ApplyConfigurationChange(ctx, ConfigurationChange{
		ConfigID: cfg.ID, ExpectedRevision: cfg.Revision, Kind: "set-members",
		Resource: resources.Ref{Kind: "group", ID: manualGroup.ID},
		Members:  manualMembers, Reselect: []resources.Ref{alphaRef},
	}))
	tree = requireGenerationResult(t, configs.GetConfigurationTree(ctx, ConfigurationTreeRequest{ConfigID: cfg.ID}))
	if edge := findEdge(tree.Members); edge.InvalidatedAt != "" {
		t.Fatalf("explicit Reselect did not clear invalidation: %+v", edge)
	}
	_, compiledData, issues, err = configs.compileTarget(ctx, cfg, cfg.Targets[0], nil)
	if err != nil || len(issues) != 0 || !strings.Contains(string(compiledData), "node-"+yamlAlpha.ID) {
		t.Fatalf("target compile after Reselect failed: issues=%+v err=%v", issues, err)
	}

	// 6. restore-management fails with UPSTREAM_OBJECT_NOT_FOUND without lifting suppression when missing or ambiguous,
	// and succeeds when unique match exists.
	mu.Lock()
	cfgBody = makeConfig(false, false, true)
	mu.Unlock()
	missingRestore := configs.ApplyConfigurationChange(ctx, ConfigurationChange{
		ConfigID: cfg.ID, ExpectedRevision: cfg.Revision, Kind: "restore-management",
		Resource: resources.Ref{Kind: "node", ID: suppressNode.ID}, Confirmed: true,
	})
	if missingRestore.OK || missingRestore.Error.Code != "UPSTREAM_OBJECT_NOT_FOUND" {
		t.Fatalf("expected UPSTREAM_OBJECT_NOT_FOUND when missing, got %+v", missingRestore)
	}
	tree = requireGenerationResult(t, configs.GetConfigurationTree(ctx, ConfigurationTreeRequest{ConfigID: cfg.ID}))
	if !slices.Contains(tree.Suppressed, resources.Ref{Kind: "node", ID: suppressNode.ID}) {
		t.Fatal("failed restore-management lifted suppression")
	}

	mu.Lock()
	cfgBody = makeConfig(true, true, true)
	mu.Unlock()
	ambigRestore := configs.ApplyConfigurationChange(ctx, ConfigurationChange{
		ConfigID: cfg.ID, ExpectedRevision: cfg.Revision, Kind: "restore-management",
		Resource: resources.Ref{Kind: "node", ID: suppressNode.ID}, Confirmed: true,
	})
	if ambigRestore.OK || ambigRestore.Error.Code != "UPSTREAM_OBJECT_NOT_FOUND" {
		t.Fatalf("expected UPSTREAM_OBJECT_NOT_FOUND when ambiguous, got %+v", ambigRestore)
	}

	mu.Lock()
	cfgBody = makeConfig(true, false, true)
	mu.Unlock()
	restored := requireGenerationResult(t, configs.ApplyConfigurationChange(ctx, ConfigurationChange{
		ConfigID: cfg.ID, ExpectedRevision: cfg.Revision, Kind: "restore-management",
		Resource: resources.Ref{Kind: "node", ID: suppressNode.ID}, Confirmed: true,
	}))
	tree = requireGenerationResult(t, configs.GetConfigurationTree(ctx, ConfigurationTreeRequest{ConfigID: restored.ID}))
	if slices.Contains(tree.Suppressed, resources.Ref{Kind: "node", ID: suppressNode.ID}) {
		t.Fatal("successful restore-management did not lift suppression")
	}
	if !findTreeNodeByName(t, findTreeSourceByName(t, *tree, "Inline proxies"), "SuppressNode").Managed {
		t.Fatal("restored node was not marked Managed=true")
	}

	// Restore an HTTP provider on a file-imported config.
	fileYAML := fmt.Sprintf("proxy-providers:\n  FileProv:\n    type: http\n    url: %s/prov-yaml\nproxy-groups:\n  - {name: G, type: select, use: [FileProv]}\nrules:\n  - MATCH,G\n", server.URL)
	fileImp := requireGenerationResult(t, importMihomoFromFile(t, configs, "FileProviderRestore", fileYAML))
	fileCfg := fileImp.Configuration
	fileProvID := string(fileCfg.Snapshot.Sources[0].ID)
	fileCfg = *requireGenerationResult(t, configs.ApplyConfigurationChange(ctx, ConfigurationChange{
		ConfigID: fileCfg.ID, ExpectedRevision: fileCfg.Revision, Kind: "take-over",
		Resource: resources.Ref{Kind: "source", ID: fileProvID}, Confirmed: true,
	}))
	fileCfg = *requireGenerationResult(t, configs.ApplyConfigurationChange(ctx, ConfigurationChange{
		ConfigID: fileCfg.ID, ExpectedRevision: fileCfg.Revision, Kind: "restore-management",
		Resource: resources.Ref{Kind: "source", ID: fileProvID}, Confirmed: true,
	}))
	if !fileCfg.Snapshot.Sources[0].Managed {
		t.Fatal("HTTP provider on file-imported config was not restored to Managed=true")
	}
}

func Test0039AC05LocalRoutingAndDNSIsolationAndNoDirectFallback(t *testing.T) {
	ctx := t.Context()
	var mu sync.Mutex
	subRuleDomain := "sub-v1.example"
	subDNSServer := "1.1.1.1"
	subDNSPolicyDomain := "+.sub-dns-v1.example"
	subDNSPolicyServer := "1.0.0.1"

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		ruleDom, dnsSrv, polDom, polSrv := subRuleDomain, subDNSServer, subDNSPolicyDomain, subDNSPolicyServer
		mu.Unlock()
		fmt.Fprintf(w, `proxies:
  - {name: Node1, type: ss, server: 127.0.0.1, port: 8350, cipher: aes-128-gcm, password: pass, udp: true}
proxy-groups:
  - {name: MainGroup, type: select, proxies: [Node1, DIRECT]}
  - {name: BackupGroup, type: select, proxies: [Node1, DIRECT]}
rules:
  - DOMAIN-SUFFIX,%s,MainGroup
  - MATCH,MainGroup
dns:
  enable: true
  default-nameserver: [%s]
  nameserver: [%s]
  proxy-server-nameserver: [%s]
  nameserver-policy:
    '%s': '%s'
`, ruleDom, dnsSrv, dnsSrv, dnsSrv, polDom, polSrv)
	}))
	defer server.Close()

	w, host, configs, _ := open0039Workspace(t, filepath.Join(t.TempDir(), "workspace"))
	policies := NewPolicyService(host)

	imp := requireGenerationResult(t, configs.ImportConfiguration(ctx, ConfigurationImportRequest{
		Name: "AC05", URL: server.URL + "/config",
	}))
	cfg := imp.Configuration
	cfg = *requireGenerationResult(t, configs.ApplyConfigurationChange(ctx, ConfigurationChange{
		ConfigID: cfg.ID, ExpectedRevision: cfg.Revision, Kind: "set-targets",
		Targets: []resources.Target{cfg.Targets[0], {Format: "singbox"}},
	}))
	mihomoTarget := cfg.Targets[0]
	singboxTarget := cfg.Targets[1]
	mainGroup := findGroupByName(t, cfg, "MainGroup")
	backupGroup := findGroupByName(t, cfg, "BackupGroup")
	mainGroupRef := resources.Ref{Kind: "group", ID: mainGroup.ID}
	backupGroupRef := resources.Ref{Kind: "group", ID: backupGroup.ID}
	directRef := resources.Ref{Kind: "builtin", ID: "DIRECT"}

	rsManual := requireGenerationResult(t, configs.ImportRuleSet(ctx, ConfigurationResourceImport{
		ConfigID: cfg.ID, ExpectedRevision: cfg.Revision, Name: "ManualDomain", Text: "DOMAIN-SUFFIX,manual.example",
	}))

	readArtifacts := func() (map[string]any, map[string]any) {
		t.Helper()
		configs.generatePending(ctx)
		for _, tgt := range cfg.Targets {
			st := requireGenerationResult(t, configs.GetArtifactStatus(ctx, GroupRequest{ID: tgt.ID}))
			if st.State != "current" || len(st.Diagnostics) != 0 {
				t.Fatalf("target %s status not current: %+v", tgt.Format, st)
			}
		}
		mState, err := w.GenerationState(ctx, mihomoTarget.ID)
		if err != nil {
			t.Fatal(err)
		}
		sState, err := w.GenerationState(ctx, singboxTarget.ID)
		if err != nil {
			t.Fatal(err)
		}
		var mDoc, sDoc map[string]any
		if err := yaml.Unmarshal(mState.Artifact, &mDoc); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(sState.Artifact, &sDoc); err != nil {
			t.Fatal(err)
		}
		return mDoc, sDoc
	}

	// 1. routing overlay + RefreshConfiguration: manual conditional rules precede subscription rules with one trailing MATCH/final.
	rp := requireGenerationResult(t, policies.GetRoutingPolicy(ctx, cfg.RoutingPolicyRef))
	rp.Mode = resources.RoutingOverlay
	rp.LocalRules = []resources.RoutingRule{
		{ID: "manual-1", Name: "ManualRule", RuleSetIDs: []string{rsManual.ID}},
	}
	rp = requireGenerationResult(t, policies.UpdateRoutingPolicy(ctx, RoutingPolicyDraft{
		Definition: *rp, ExpectedRevision: rp.Revision,
	}))
	cfg.CategoryBindings["manual-1"] = backupGroupRef
	cfg = *requireGenerationResult(t, configs.ApplyConfigurationChange(ctx, ConfigurationChange{
		ConfigID: cfg.ID, ExpectedRevision: cfg.Revision, Kind: "set-category-bindings",
		CategoryBindings: cfg.CategoryBindings,
	}))
	mu.Lock()
	subRuleDomain = "sub-v2.example"
	mu.Unlock()
	cfg = *requireGenerationResult(t, configs.RefreshConfiguration(ctx, ConfigurationRefreshRequest{ConfigID: cfg.ID}))

	rp = requireGenerationResult(t, policies.GetRoutingPolicy(ctx, cfg.RoutingPolicyRef))
	effRules, err := rp.EffectiveRules()
	if err != nil || len(effRules) != 3 || effRules[0].ID != "manual-1" || effRules[0].Final ||
		effRules[1].Final || !effRules[2].Final {
		t.Fatalf("unexpected effective routing overlay order: %+v (%v)", effRules, err)
	}
	mDoc, sDoc := readArtifacts()
	mRules := mDoc["rules"].([]any)
	wantManual := "DOMAIN-SUFFIX,manual.example,group-" + backupGroup.ID
	wantSub := "DOMAIN-SUFFIX,sub-v2.example,group-" + mainGroup.ID
	wantMatch := "MATCH,group-" + mainGroup.ID
	if !reflect.DeepEqual(mRules, []any{wantManual, wantSub, wantMatch}) {
		t.Fatalf("Mihomo overlay rules mismatch: got %v", mRules)
	}
	sRoute := sDoc["route"].(map[string]any)
	sRules := sRoute["rules"].([]any)
	manualIdx, subIdx := -1, -1
	for i, entry := range sRules {
		row := entry.(map[string]any)
		if suffixes, ok := row["domain_suffix"].([]any); ok {
			if slices.Contains(suffixes, any("manual.example")) {
				manualIdx = i
			}
			if slices.Contains(suffixes, any("sub-v2.example")) {
				subIdx = i
			}
		}
	}
	if manualIdx < 0 || subIdx <= manualIdx || sRoute["final"] != "group-"+mainGroup.ID {
		t.Fatalf("sing-box overlay route mismatch: manualIdx=%d subIdx=%d route=%+v", manualIdx, subIdx, sRoute)
	}

	// 2. routing replace governs compiled output while SubscriptionRules continue updating.
	rp.Mode = resources.RoutingReplace
	rp.LocalRules = []resources.RoutingRule{
		{ID: "replace-1", Name: "ReplaceCond", RuleSetIDs: []string{rsManual.ID}},
		{ID: "replace-final", Name: "ReplaceFinal", Final: true},
	}
	rp = requireGenerationResult(t, policies.UpdateRoutingPolicy(ctx, RoutingPolicyDraft{
		Definition: *rp, ExpectedRevision: rp.Revision,
	}))
	cfg.CategoryBindings["replace-1"] = backupGroupRef
	cfg.CategoryBindings["replace-final"] = directRef
	cfg = *requireGenerationResult(t, configs.ApplyConfigurationChange(ctx, ConfigurationChange{
		ConfigID: cfg.ID, ExpectedRevision: cfg.Revision, Kind: "set-category-bindings",
		CategoryBindings: cfg.CategoryBindings,
	}))
	mu.Lock()
	subRuleDomain = "sub-v3.example"
	mu.Unlock()
	cfg = *requireGenerationResult(t, configs.RefreshConfiguration(ctx, ConfigurationRefreshRequest{ConfigID: cfg.ID}))

	mDoc, sDoc = readArtifacts()
	mRules = mDoc["rules"].([]any)
	if !reflect.DeepEqual(mRules, []any{wantManual, "MATCH,DIRECT"}) {
		t.Fatalf("Mihomo replace rules mismatch: got %v", mRules)
	}
	sRoute = sDoc["route"].(map[string]any)
	if sRoute["final"] != "DIRECT" || len(sRoute["rules"].([]any)) != 3 {
		t.Fatalf("sing-box replace route mismatch: %+v", sRoute)
	}

	// Switching back to routing follow reveals updated SubscriptionRules.
	rp = requireGenerationResult(t, policies.GetRoutingPolicy(ctx, cfg.RoutingPolicyRef))
	rp.Mode = resources.PolicyFollow
	rp = requireGenerationResult(t, policies.UpdateRoutingPolicy(ctx, RoutingPolicyDraft{
		Definition: *rp, ExpectedRevision: rp.Revision,
	}))
	effFollow, err := rp.EffectiveRules()
	if err != nil || len(effFollow) != 2 || cfg.CategoryBindings[effFollow[1].ID] != mainGroupRef {
		t.Fatalf("routing-follow did not expose updated SubscriptionRules: %+v (%v)", effFollow, err)
	}
	mDoc, _ = readArtifacts()
	if !reflect.DeepEqual(mDoc["rules"].([]any), []any{"DOMAIN-SUFFIX,sub-v3.example,group-" + mainGroup.ID, wantMatch}) {
		t.Fatalf("routing-follow compiled unexpected rules: %v", mDoc["rules"])
	}

	// 3. dns-follow updates DNS on refresh; dns-local retains full manual DNS across upstream changes.
	mu.Lock()
	subDNSServer = "8.8.8.8"
	subDNSPolicyDomain = "+.sub-dns-v2.example"
	subDNSPolicyServer = "8.8.4.4"
	mu.Unlock()
	cfg = *requireGenerationResult(t, configs.RefreshConfiguration(ctx, ConfigurationRefreshRequest{ConfigID: cfg.ID}))
	mDoc, sDoc = readArtifacts()
	if !reflect.DeepEqual(mDoc["dns"].(map[string]any)["nameserver"], []any{"udp://8.8.8.8#DIRECT"}) {
		t.Fatalf("dns-follow did not update Mihomo DNS: %+v", mDoc["dns"])
	}
	if sDoc["dns"].(map[string]any)["servers"].([]any)[0].(map[string]any)["server"] != "8.8.8.8" {
		t.Fatalf("dns-follow did not update sing-box DNS: %+v", sDoc["dns"])
	}

	manualDNS := resources.DNSDefinition{
		Enabled:           true,
		DefaultResolverID: "local-default",
		Resolvers: []resources.DNSResolver{
			{ID: "local-default", Name: "LocalDefault", Protocol: "udp", Address: "9.9.9.9"},
			{ID: "local-policy", Name: "LocalPolicy", Protocol: "udp", Address: "9.9.9.11"},
		},
		Matches: []resources.DNSMatch{{RuleSetID: rsManual.ID, ResolverID: "local-policy"}},
	}
	dp := requireGenerationResult(t, policies.GetDnsPolicy(ctx, cfg.DnsPolicyRef))
	dp.Mode = resources.DNSLocal
	dp.LocalDNS = manualDNS
	dp = requireGenerationResult(t, policies.UpdateDnsPolicy(ctx, DnsPolicyDraft{
		Definition: *dp, ExpectedRevision: dp.Revision,
	}))
	cfg.ResolverOutboundBindings["local-default"] = directRef
	cfg.ResolverOutboundBindings["local-policy"] = backupGroupRef
	cfg = *requireGenerationResult(t, configs.ApplyConfigurationChange(ctx, ConfigurationChange{
		ConfigID: cfg.ID, ExpectedRevision: cfg.Revision, Kind: "set-resolver-bindings",
		ResolverOutboundBindings: cfg.ResolverOutboundBindings,
	}))
	mu.Lock()
	subDNSServer = "4.2.2.1"
	subDNSPolicyDomain = "+.sub-dns-v3.example"
	subDNSPolicyServer = "4.2.2.2"
	mu.Unlock()
	cfg = *requireGenerationResult(t, configs.RefreshConfiguration(ctx, ConfigurationRefreshRequest{ConfigID: cfg.ID}))
	mDoc, sDoc = readArtifacts()
	mDNS := mDoc["dns"].(map[string]any)
	if !reflect.DeepEqual(mDNS["nameserver"], []any{"udp://9.9.9.9#DIRECT"}) ||
		mDNS["nameserver-policy"].(map[string]any)["+.manual.example"] != "udp://9.9.9.11#group-"+backupGroup.ID {
		t.Fatalf("dns-local did not retain manual Mihomo DNS across refresh: %+v", mDNS)
	}
	sDNS := sDoc["dns"].(map[string]any)
	if sDNS["servers"].([]any)[0].(map[string]any)["server"] != "9.9.9.9" ||
		sDNS["servers"].([]any)[1].(map[string]any)["detour"] != "group-"+backupGroup.ID {
		t.Fatalf("dns-local did not retain manual sing-box DNS across refresh: %+v", sDNS)
	}
	dpAfter := requireGenerationResult(t, policies.GetDnsPolicy(ctx, cfg.DnsPolicyRef))
	if dpAfter.SubscriptionDNS.Resolvers[0].Address != "4.2.2.1" {
		t.Fatalf("SubscriptionDNS did not update under dns-local: %+v", dpAfter.SubscriptionDNS)
	}

	// 4. Missing/deleted required outbound blocks generation, retains previous valid digest & marks stale, never falls back to DIRECT.
	rp = requireGenerationResult(t, policies.GetRoutingPolicy(ctx, cfg.RoutingPolicyRef))
	rp.Mode = resources.RoutingOverlay
	rp.LocalRules = []resources.RoutingRule{
		{ID: "manual-1", Name: "ManualRule", RuleSetIDs: []string{rsManual.ID}},
	}
	_ = requireGenerationResult(t, policies.UpdateRoutingPolicy(ctx, RoutingPolicyDraft{
		Definition: *rp, ExpectedRevision: rp.Revision,
	}))
	cfg.CategoryBindings["manual-1"] = backupGroupRef
	cfg = *requireGenerationResult(t, configs.ApplyConfigurationChange(ctx, ConfigurationChange{
		ConfigID: cfg.ID, ExpectedRevision: cfg.Revision, Kind: "set-category-bindings",
		CategoryBindings: cfg.CategoryBindings,
	}))
	readArtifacts()
	prevMihomoStatus := requireGenerationResult(t, configs.GetArtifactStatus(ctx, GroupRequest{ID: mihomoTarget.ID}))
	prevSingboxStatus := requireGenerationResult(t, configs.GetArtifactStatus(ctx, GroupRequest{ID: singboxTarget.ID}))
	prevMihomoState, err := w.GenerationState(ctx, mihomoTarget.ID)
	if err != nil {
		t.Fatal(err)
	}
	prevSingboxState, err := w.GenerationState(ctx, singboxTarget.ID)
	if err != nil {
		t.Fatal(err)
	}

	cfg = *requireGenerationResult(t, configs.ApplyConfigurationChange(ctx, ConfigurationChange{
		ConfigID: cfg.ID, ExpectedRevision: cfg.Revision, Kind: "delete-resource",
		Resource: backupGroupRef, Confirmed: true,
	}))
	configs.generatePending(ctx)

	for _, pair := range []struct {
		target    resources.Target
		prevStat  ArtifactStatus
		prevBytes []byte
	}{
		{mihomoTarget, *prevMihomoStatus, prevMihomoState.Artifact},
		{singboxTarget, *prevSingboxStatus, prevSingboxState.Artifact},
	} {
		st := requireGenerationResult(t, configs.GetArtifactStatus(ctx, GroupRequest{ID: pair.target.ID}))
		if st.State != "stale" || st.Digest != pair.prevStat.Digest || len(st.Diagnostics) == 0 {
			t.Fatalf("%s expected stale with retained digest %s and diagnostics, got %+v", pair.target.Format, pair.prevStat.Digest, st)
		}
		if !slices.ContainsFunc(st.Diagnostics, func(d generation.Diagnostic) bool { return d.Code == "BINDING_MISSING" }) {
			t.Fatalf("%s missing BINDING_MISSING diagnostic: %+v", pair.target.Format, st.Diagnostics)
		}
		curState, err := w.GenerationState(ctx, pair.target.ID)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(curState.Artifact, pair.prevBytes) {
			t.Fatalf("%s modified retained artifact on failed generation", pair.target.Format)
		}
		_, data, issues, err := configs.compileTarget(ctx, cfg, pair.target, nil)
		if err != nil || data != nil || !slices.ContainsFunc(issues, func(d generation.Diagnostic) bool { return d.Code == "BINDING_MISSING" }) {
			t.Fatalf("%s compileTarget should block with BINDING_MISSING instead of falling back to DIRECT: data=%t issues=%+v err=%v",
				pair.target.Format, data != nil, issues, err)
		}
	}

	diags := requireGenerationResult(t, configs.ListDiagnostics(ctx, DiagnosticQuery{SubjectID: cfg.ID}))
	if !slices.ContainsFunc(*diags, func(d Diagnostic) bool { return d.Code == "GENERATION_STALE" }) {
		t.Fatalf("expected GENERATION_STALE diagnostic, got %+v", *diags)
	}
}
