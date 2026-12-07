package desktop

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"

	"go.yaml.in/yaml/v3"
	"relayloom/internal/domain/resources"
)

// ruleProviderDownloadFixture declares a remote rule provider whose payload is
// downloaded over a proxy group. Upstream mihomo keeps that decision in the
// rule-provider's proxy field.
func ruleProviderDownloadFixture(ruleURL, proxy string) string {
	return fmt.Sprintf(`mixed-port: 17890
mode: rule
proxies:
  - {name: InlineA, type: ss, server: 127.0.0.1, port: 8301, cipher: aes-128-gcm, password: pass-a}
proxy-groups:
  - {name: SelectGroup, type: select, proxies: [InlineA]}
rule-providers:
  RemoteDomains:
    type: http
    behavior: domain
    format: yaml
    url: %s
    interval: 3600
    proxy: %s
rules:
  - RULE-SET,RemoteDomains,SelectGroup
  - MATCH,SelectGroup
`, ruleURL, proxy)
}

// TestMihomoRuleProviderDownloadLivesOnTheConfiguration proves the ownership
// inversion is gone: an imported download path becomes a configuration-private
// binding, the workspace-global rule set keeps none, a refresh replaces only
// what upstream still controls, and a copy remaps the private outbound.
func TestMihomoRuleProviderDownloadLivesOnTheConfiguration(t *testing.T) {
	ctx := t.Context()
	var body atomic.Value
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, body.Load().(string))
	}))
	defer server.Close()
	body.Store(ruleProviderDownloadFixture("http://127.0.0.1:1/rules", "SelectGroup"))

	dir := filepath.Join(t.TempDir(), "workspace")
	_, host, configs, _ := open0039Workspace(t, dir)
	policies := NewPolicyService(host)
	imported := requireGenerationResult(t, configs.ImportConfiguration(ctx, ConfigurationImportRequest{
		Name: "Download owner", URL: server.URL + "/config",
	}))
	config := imported.Configuration
	set := findRuleSetByName(t, ctx, policies, "RemoteDomains")
	group := findGroupByName(t, config, "SelectGroup")

	if len(config.RuleSetDownloads) != 1 {
		t.Fatalf("configuration-private downloads = %+v", config.RuleSetDownloads)
	}
	binding := config.RuleSetDownloads[0]
	if binding.RuleSetID != set.ID || binding.Outbound != (resources.Ref{Kind: "group", ID: group.ID}) {
		t.Fatalf("binding = %+v, want rule set %q over group %q", binding, set.ID, group.ID)
	}
	if set.DownloadOutbound != nil {
		t.Fatalf("workspace-global rule set kept the download override: %+v", set.DownloadOutbound)
	}
	broken := requireGenerationResult(t, configs.GetBrokenReferences(ctx, ConfigurationBrokenRefsRequest{ConfigID: config.ID}))
	if len(broken.Groups) != 0 {
		t.Fatalf("imported bindings report broken references: %+v", broken.Groups)
	}
	assertImportedProviderProxy(t, configs, config, "RemoteDomains", "SelectGroup")

	// A refresh follows upstream: the download path moves to DIRECT without
	// touching the workspace-global rule set.
	body.Store(ruleProviderDownloadFixture("http://127.0.0.1:1/rules", "DIRECT"))
	refreshed := requireGenerationResult(t, configs.RefreshConfiguration(ctx, ConfigurationRefreshRequest{ConfigID: config.ID}))
	if len(refreshed.RuleSetDownloads) != 1 || refreshed.RuleSetDownloads[0].Outbound != (resources.Ref{Kind: "builtin", ID: "DIRECT"}) {
		t.Fatalf("refreshed downloads = %+v", refreshed.RuleSetDownloads)
	}
	if refreshedSet := findRuleSetByName(t, ctx, policies, "RemoteDomains"); refreshedSet.DownloadOutbound != nil {
		t.Fatalf("refresh restored the legacy workspace-global field: %+v", refreshedSet.DownloadOutbound)
	}
	assertImportedProviderProxy(t, configs, *refreshed, "RemoteDomains", "DIRECT")

	// A copy owns its own bindings and the copied group identity.
	body.Store(ruleProviderDownloadFixture("http://127.0.0.1:1/rules", "SelectGroup"))
	reset := requireGenerationResult(t, configs.RefreshConfiguration(ctx, ConfigurationRefreshRequest{ConfigID: config.ID}))
	copied := requireGenerationResult(t, configs.Copy(ctx, GroupEdit{ID: reset.ID, Name: "Copy", ExpectedRevision: reset.Revision}))
	copiedGroup := findGroupByName(t, *copied, "SelectGroup")
	copiedSet := findRuleSetByName(t, ctx, policies, "RemoteDomains")
	if len(copied.RuleSetDownloads) != 1 || copied.RuleSetDownloads[0].RuleSetID != copiedSet.ID ||
		copied.RuleSetDownloads[0].Outbound != (resources.Ref{Kind: "group", ID: copiedGroup.ID}) {
		t.Fatalf("copied downloads = %+v, want rule set %q over the copied group %q", copied.RuleSetDownloads, copiedSet.ID, copiedGroup.ID)
	}
	if copiedGroup.ID == group.ID {
		t.Fatal("copy reused the source configuration's private group identity")
	}
	assertImportedProviderProxy(t, configs, *copied, "RemoteDomains", "SelectGroup")
}

// assertImportedProviderProxy compiles the imported mihomo target and reads the
// rule-provider download path back from the emitted profile.
func assertImportedProviderProxy(t *testing.T, configs *ConfigService, config resources.Configuration, provider, proxy string) {
	t.Helper()
	if len(config.Targets) != 1 {
		t.Fatalf("expected one target, got %+v", config.Targets)
	}
	_, data, issues, err := configs.compileTarget(t.Context(), config, config.Targets[0], nil)
	if err != nil || len(issues) != 0 {
		t.Fatalf("compile failed: %v %v", issues, err)
	}
	var profile map[string]any
	if err := yaml.Unmarshal(data, &profile); err != nil {
		t.Fatal(err)
	}
	providers, ok := profile["rule-providers"].(map[string]any)
	if !ok {
		t.Fatalf("rule-providers missing: %v", profile)
	}
	item, ok := providers[provider].(map[string]any)
	if !ok {
		t.Fatalf("provider %q missing: %v", provider, providers)
	}
	if item["proxy"] != proxy {
		t.Fatalf("%s download path = %v, want %q", provider, item["proxy"], proxy)
	}
}
