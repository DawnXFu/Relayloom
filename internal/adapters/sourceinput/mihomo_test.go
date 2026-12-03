package sourceinput

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"relayloom/internal/domain/resources"
)

const mihomoFixture = `mixed-port: 17890
mode: rule
proxies:
  - {name: Local, type: ss, server: inline.example, port: 443, cipher: aes-128-gcm, password: test}
  - {name: Copy1, type: ss, server: inline.example, port: 443, cipher: aes-128-gcm, password: test}
  - {name: Copy1, type: ss, server: inline.example, port: 443, cipher: aes-128-gcm, password: test}
proxy-providers:
  Primary:
    type: http
    url: https://provider.example/proxies
    interval: 3600
    path: ./provider-cache.yaml
    header:
      User-Agent: [fixture-agent]
      Authorization: [Bearer fixture]
    health-check: {enable: false, url: https://health.example/check}
  Unused:
    type: file
    path: ./unused.yaml
proxy-groups:
  - {name: Choice, type: select, proxies: [Local], use: [Primary]}
  - {name: Outer, type: select, proxies: [Choice, DIRECT], use: [Primary]}
rule-providers:
  Remote:
    type: http
    behavior: domain
    format: text
    url: https://rules.example/rules
    proxy: DIRECT
    interval: 7200
  LocalRules:
    type: inline
    behavior: classical
    payload: ['DOMAIN-SUFFIX,local.example']
rules:
  - DOMAIN,dns.example,DIRECT
  - RULE-SET,Remote,Choice
  - RULE-SET,LocalRules,Outer
  - MATCH,Choice
dns:
  enable: true
  enhanced-mode: redir-host
  ipv6: true
  use-hosts: false
  use-system-hosts: false
  nameserver: [1.0.0.1]
  default-nameserver: [1.0.0.1]
  proxy-server-nameserver: [1.0.0.1]
  nameserver-policy:
    '+.local.example': 1.1.1.1
    'one.local.example': 1.0.0.1
`

const mihomoProviderFixture = `proxies:
- {name: RemoteA, type: ss, server: remote.example, port: 443, cipher: aes-128-gcm, password: test}
- {name: RemoteB, type: ss, server: remote.example, port: 443, cipher: aes-128-gcm, password: test}
`

func TestImportMihomoAssemblesFullGraph(t *testing.T) {
	var fetched []RequestProfile
	draft, issue := ImportMihomo(t.Context(), []byte(mihomoFixture), func(_ context.Context, profile RequestProfile) ([]byte, string) {
		fetched = append(fetched, profile)
		return []byte(mihomoProviderFixture), ""
	})
	if issue != nil {
		t.Fatal(issue)
	}
	if len(fetched) != 1 || fetched[0].URL != "https://provider.example/proxies" || fetched[0].UserAgent != "fixture-agent" || fetched[0].Authorization != "Bearer fixture" {
		t.Fatalf("expected one used provider request with its configured headers")
	}
	if len(draft.Sources) != 2 || len(draft.Groups) != 2 || len(draft.RuleSets) != 5 || len(draft.Routing.Rules) != 4 || len(draft.DNS.Matches) != 2 {
		t.Fatalf("incorrect object counts")
	}
	inline, provider := draft.Sources[0], draft.Sources[1]
	if len(inline.Nodes) != 3 || len(provider.Nodes) != 2 || provider.RefreshSeconds != 3600 || provider.UpstreamKey != "provider:Primary" {
		t.Fatalf("expected separate inline and remote source declarations")
	}
	ids := make(map[string]bool)
	for _, item := range draft.Sources {
		for _, node := range item.Nodes {
			if ids[node.ID] || node.UpstreamKey != node.Record.Name {
				t.Fatalf("repeated draft identity or missing YAML matching key")
			}
			ids[node.ID] = true
		}
	}
	choice, outer := draft.Groups[0], draft.Groups[1]
	if !reflect.DeepEqual(choice.Members, []resources.Ref{{Kind: "node", ID: inline.Nodes[0].ID}, {Kind: "source", ID: provider.ID}}) ||
		!reflect.DeepEqual(outer.Members, []resources.Ref{{Kind: "group", ID: choice.ID}, {Kind: "builtin", ID: "DIRECT"}, {Kind: "source", ID: provider.ID}}) {
		t.Fatalf("group declarations lost reference kinds or order")
	}
	last := draft.Routing.Rules[3]
	remote := draft.RuleSets[0]
	if !last.Final || last.Outbound.ID != choice.ID || draft.Routing.Rules[1].RuleSetIDs[0] != remote.ID ||
		remote.DownloadOutbound == nil || remote.DownloadOutbound.ID != "DIRECT" || remote.RefreshSeconds == nil || *remote.RefreshSeconds != 7200 {
		t.Fatal("routing or client-side remote provider semantics lost")
	}
	if draft.DNS.Matches[0].ResolverID != draft.DNS.DefaultResolverID || len(draft.Bindings) != 13 {
		t.Fatal("DNS match precedence or upstream bindings lost")
	}
	if len(draft.Issues) != 2 || draft.Issues[1].Code != "MIHOMO_UNUSED_PROVIDER" {
		t.Fatal("unused provider and runtime option should be diagnosed")
	}
}

func TestImportMihomoRejectsUnrepresentableOrBrokenContents(t *testing.T) {
	for _, row := range []struct {
		name, old, new, body, code, path string
	}{
		{"ambiguous node reference", "proxies: [Local]", "proxies: [Copy1]", "", "AMBIGUOUS_MIHOMO_REFERENCE", "proxy-groups[0].proxies[0]"},
		{"cyclic groups", "proxies: [Local]", "proxies: [Outer]", "", "CYCLE_DETECTED", "proxy-groups[0]"},
		{"provider filter", "    interval: 3600", "    filter: 'Hong Kong'", "", "UNSUPPORTED_MIHOMO_FIELD", "proxy-providers[0].filter"},
		{"active provider check", "enable: false", "enable: true", "", "UNSUPPORTED_MIHOMO_FIELD", "proxy-providers[0].health-check.enable"},
		{"invalid provider node", "", "", "proxies: [{type: ss}]", "INVALID_ENDPOINT", "proxy-providers[0].body.proxies[0]"},
		{"provider no response", "", "", "network error", "SOURCE_NETWORK_FAILED", "proxy-providers[0].url"},
		{"no implicit fallback", "MATCH,Choice", "DOMAIN,test.example,Choice", "", "MIHOMO_FINAL_RULE_REQUIRED", "rules[3]"},
		{"DNS fallback list", "nameserver: [1.0.0.1]", "nameserver: [1.0.0.1, 8.8.8.8]", "", "INVALID_MIHOMO_LIST", "dns.nameserver"},
		{"distinct DNS mode", "redir-host", "fake-ip", "", "UNSUPPORTED_MIHOMO_FIELD", "dns.enhanced-mode"},
	} {
		t.Run(row.name, func(t *testing.T) {
			document := mihomoFixture
			if row.old != "" {
				document = strings.Replace(document, row.old, row.new, 1)
			}
			draft, issue := ImportMihomo(t.Context(), []byte(document), func(context.Context, RequestProfile) ([]byte, string) {
				if row.body == "network error" {
					return nil, "SOURCE_NETWORK_FAILED"
				}
				if row.body != "" {
					return []byte(row.body), ""
				}
				return []byte(mihomoProviderFixture), ""
			})
			if issue == nil || issue.Code != row.code || issue.Path != row.path {
				t.Fatalf("expected %s at %s, got %v", row.code, row.path, issue)
			}
			if len(draft.Sources)+len(draft.Groups)+len(draft.Routing.Rules) != 0 {
				t.Fatal("partial draft escaped failed import")
			}
			if strings.HasPrefix(row.path, "proxy-providers") &&
				(issue.Provider != "proxy-providers[0]" || !reflect.DeepEqual(issue.Groups, []string{"proxy-groups[0]", "proxy-groups[1]"})) {
				t.Fatalf("missing provider and affected group paths")
			}
		})
	}
}

func TestNodeLinkImportsAreSeparatedFromFullDocuments(t *testing.T) {
	text := "# comment\n" + ssURI + "\n" + ssURI
	for _, input := range []string{text, base64.RawStdEncoding.EncodeToString([]byte(text))} {
		nodes, issue := ParseNodeLinks([]byte(input))
		if issue != nil || len(nodes) != 2 || nodes[0].ID == nodes[1].ID || nodes[0].UpstreamKey != "" || nodes[1].UpstreamKey != "" {
			t.Fatalf("URI duplicates or identity fallback mishandled: %v", issue)
		}
		nodes, issue = ParseMihomoProvider([]byte(input))
		if issue != nil || len(nodes) != 2 {
			t.Fatalf("provider Node URI list rejected: %v", issue)
		}
		if _, issue := ImportMihomo(t.Context(), []byte(input), nil); issue == nil {
			t.Fatal("URI list accepted as a complete configuration")
		}
	}
	if _, issue := ImportMihomo(t.Context(), []byte(mihomoProviderFixture), nil); issue == nil || issue.Code != "MIHOMO_RULES_REQUIRED" {
		t.Fatalf("YAML node list accepted as full configuration: %v", issue)
	}
}

func TestFullImportReusesConfiguredProviderByDeclaration(t *testing.T) {
	const document = `proxy-providers:
  First: {type: http, url: https://provider.example/snapshot}
  Second: {type: http, url: https://provider.example/snapshot}
proxy-groups:
  - {name: Choice, type: select, use: [First, Second]}
rules: ['MATCH,Choice']
`
	fetched := 0
	draft, issue := ImportMihomoWithProviders(t.Context(), []byte(document), func(context.Context, RequestProfile) ([]byte, string) {
		fetched++
		return []byte(mihomoProviderFixture), ""
	}, func(upstreamKey string) ([]byte, bool) {
		return []byte("proxies: []\n"), upstreamKey == "provider:First"
	})
	if issue != nil || fetched != 1 || len(draft.Sources) != 2 || len(draft.Sources[0].Nodes) != 0 || len(draft.Sources[1].Nodes) != 2 {
		t.Fatalf("committed provider snapshot was not reused by declaration: %v", issue)
	}
}

func TestFetcherReadsFullConfigurationWithProviderOnly(t *testing.T) {
	const document = `proxy-providers:
  First: {type: http, url: https://provider.example/snapshot}
proxy-groups:
  - {name: Choice, type: select, use: [First]}
rules: ['MATCH,Choice']
`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(document))
	}))
	defer server.Close()
	fetcher := NewFetcher()
	key := make([]byte, 32)
	profile := RequestProfile{URL: server.URL}
	raw, code := fetcher.FetchRaw(t.Context(), key, profile)
	if code != "" || string(raw) != document {
		t.Fatalf("full document was rejected by transport: %s", code)
	}
	if result := fetcher.Fetch(t.Context(), key, profile, Validators{}); result.Input.Usable {
		t.Fatal("provider-only configuration was interpreted as a node list")
	}
}
