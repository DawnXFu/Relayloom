package shared

import (
	"slices"
	"testing"

	"relayloom/internal/application/generation"
	"relayloom/internal/domain/resources"
	"relayloom/internal/domain/source"
)

// planRecorder collects the diagnostics a plan reports so one test can assert
// both the assigned roles and the exact rejection codes.
type planRecorder []generation.Diagnostic

func (r *planRecorder) report(code, id, field string) {
	*r = append(*r, generation.Diagnostic{Code: code, SubjectID: id, TargetID: "target", Field: field})
}

func (r planRecorder) has(code string) bool {
	return slices.ContainsFunc([]generation.Diagnostic(r), func(item generation.Diagnostic) bool { return item.Code == code })
}

func (r planRecorder) codes() []string {
	codes := make([]string, 0, len(r))
	for _, item := range r {
		codes = append(codes, item.Code)
	}
	return codes
}

func ssConnection(server string) source.Connection {
	return source.Connection{Protocol: "ss", Server: server, Port: 443, Cipher: "aes-128-gcm", Credential: "fixture", UDP: new(true)}
}

// domainNodeFixture is one proxied group whose only node needs DNS, which is
// what forces the node resolver away from a proxied default.
func domainNodeFixture() generation.FullSnapshot {
	node := resources.Ref{Kind: "node", ID: "n1"}
	return generation.FullSnapshot{
		Snapshot: generation.Snapshot{
			Target: resources.Target{ID: "target", Format: "singbox"},
			Nodes: []generation.Selection{{
				NodeID: node.ID, Definition: generation.Definition{ID: "d1", Name: "Domain Node", Connection: ssConnection("proxy.example")},
			}},
		},
		Groups: []resources.Group{{ID: "auto", Name: "Auto", Mode: "select", Members: []resources.Ref{node}}},
	}
}

func settle(s generation.FullSnapshot) (Outbounds, planRecorder) {
	var recorder planRecorder
	out := ResolveOutbounds(s, false, NameOptions{MaxRunes: 120}, recorder.report)
	return out, recorder
}

func TestResolveDNSPlanAssignsFourRoles(t *testing.T) {
	t.Run("proxied default falls back to a direct resolver for node and download DNS", func(t *testing.T) {
		s := domainNodeFixture()
		auto := resources.Ref{Kind: "group", ID: "auto"}
		s.Resolvers = []generation.Resolver{
			{DNSResolver: resources.DNSResolver{ID: "direct-dns", Name: "Direct DNS", Protocol: "https", Address: "223.5.5.5/dns-query"}, Outbound: Direct},
			{DNSResolver: resources.DNSResolver{ID: "proxy-dns", Name: "Proxied DNS", Protocol: "https", Address: "1.1.1.1/dns-query"}, Outbound: auto},
		}
		s.DefaultResolverID = "proxy-dns"
		out, recorder := settle(s)
		dns := ResolveDNSPlan(s, out, func(source.Connection) bool { return true }, recorder.report)
		if len(recorder) != 0 {
			t.Fatalf("unexpected diagnostics: %v", recorder.codes())
		}
		if dns.DefaultResolverID != "proxy-dns" || dns.NodeResolverID != "direct-dns" || dns.BootstrapResolverID != "direct-dns" {
			t.Fatalf("roles = default %q node %q bootstrap %q", dns.DefaultResolverID, dns.NodeResolverID, dns.BootstrapResolverID)
		}
		if got := dns.DownloadResolverFor(Direct, out); got != "direct-dns" {
			t.Fatalf("direct download resolver = %q, want the direct node resolver", got)
		}
		if got := dns.DownloadResolverFor(auto, out); got != "proxy-dns" {
			t.Fatalf("proxied download resolver = %q, want the default resolver", got)
		}
		if dns.DownloadResolverID != "direct-dns" {
			t.Fatalf("download role = %q, want the direct resolver", dns.DownloadResolverID)
		}
	})

	t.Run("domain resolver bootstrap names the bootstrap pool", func(t *testing.T) {
		s := domainNodeFixture()
		s.Nodes = nil
		s.Groups = nil
		s.Resolvers = []generation.Resolver{
			{DNSResolver: resources.DNSResolver{ID: "boot", Protocol: "udp", Address: "127.0.0.1:5300"}, Outbound: Direct},
			{DNSResolver: resources.DNSResolver{ID: "doh", Protocol: "https", Address: "dns.example/dns-query", BootstrapID: "boot"}, Outbound: Direct},
		}
		s.DefaultResolverID = "doh"
		out, recorder := settle(s)
		dns := ResolveDNSPlan(s, out, func(source.Connection) bool { return true }, recorder.report)
		if len(recorder) != 0 {
			t.Fatalf("unexpected diagnostics: %v", recorder.codes())
		}
		if dns.NodeResolverID != "boot" || dns.BootstrapResolverID != "boot" {
			t.Fatalf("node %q bootstrap %q, want both to be the declared bootstrap", dns.NodeResolverID, dns.BootstrapResolverID)
		}
		if got := dns.DownloadResolverFor(Direct, out); got != "doh" {
			t.Fatalf("direct download resolver = %q, want the unproxied default", got)
		}
	})

	t.Run("bootstrap cycles stay visible", func(t *testing.T) {
		s := domainNodeFixture()
		s.Nodes = nil
		s.Groups = nil
		s.Resolvers = []generation.Resolver{
			{DNSResolver: resources.DNSResolver{ID: "boot", Protocol: "udp", Address: "127.0.0.1:5300", BootstrapID: "doh"}, Outbound: Direct},
			{DNSResolver: resources.DNSResolver{ID: "doh", Protocol: "https", Address: "dns.example/dns-query", BootstrapID: "boot"}, Outbound: Direct},
		}
		s.DefaultResolverID = "doh"
		out, recorder := settle(s)
		ResolveDNSPlan(s, out, func(source.Connection) bool { return true }, recorder.report)
		if !recorder.has("DNS_BOOTSTRAP_CYCLE") {
			t.Fatalf("cycle not reported: %v", recorder.codes())
		}
	})

	t.Run("empty dns policy leaves every role unset", func(t *testing.T) {
		s := domainNodeFixture()
		out, recorder := settle(s)
		dns := ResolveDNSPlan(s, out, func(source.Connection) bool { return true }, recorder.report)
		if len(dns.Resolvers) != 0 || dns.DefaultResolverID != "" || dns.NodeResolverID != "" || dns.BootstrapResolverID != "" || dns.DownloadResolverID != "" {
			t.Fatalf("unexpected non-empty plan: %+v", dns)
		}
	})
}

func remoteSet(id string) resources.RuleSet {
	return resources.RuleSet{
		ID: id, Name: id, SourceKind: "remote",
		Remote: &resources.RemoteRule{URL: "https://rules.example/" + id, Format: "singbox_binary", MatchKind: "domain"},
	}
}

var singboxProviderSpec = ProviderSpec{
	Target:         "singbox",
	Formats:        map[string]string{"singbox_source": "source", "singbox_binary": "binary"},
	MaterializeGeo: true,
}

var mihomoProviderSpec = ProviderSpec{
	Target:                  "mihomo",
	Formats:                 map[string]string{"mihomo_yaml": "yaml", "mihomo_text": "text", "mihomo_mrs": "mrs"},
	CheckDirectDNSMatchLoop: true,
}

// providerFixture routes one remote set over the given outbound and keeps a
// dialog-free final route.
func providerFixture(route resources.Ref, set resources.RuleSet) generation.FullSnapshot {
	return generation.FullSnapshot{
		Snapshot: generation.Snapshot{
			Target: resources.Target{ID: "target", Format: "singbox"},
			Nodes: []generation.Selection{{
				NodeID: "n1", Definition: generation.Definition{ID: "d1", Connection: ssConnection("127.0.0.1")},
			}},
		},
		Routes: []generation.Route{
			{ID: "remote", Outbound: route, Conditions: []generation.RouteCondition{generation.RemoteCondition(set)}},
			{ID: "final", Outbound: Direct, Final: true},
		},
	}
}

func TestResolveProviderPlanHonorsDownloadOverrides(t *testing.T) {
	auto := resources.Ref{Kind: "group", ID: "auto"}
	t.Run("configuration binding wins over the route outbound", func(t *testing.T) {
		s := providerFixture(Direct, remoteSet("rs"))
		s.Groups = []resources.Group{{ID: auto.ID, Name: "Auto", Mode: "select", Members: []resources.Ref{{Kind: "node", ID: "n1"}}}}
		s.RuleSetDownloads = map[string]resources.Ref{"rs": auto}
		out, recorder := settle(s)
		dns := ResolveDNSPlan(s, out, func(source.Connection) bool { return true }, recorder.report)
		providers := ResolveProviderPlan(s, out, dns, singboxProviderSpec, recorder.report)
		if len(recorder) != 0 {
			t.Fatalf("unexpected diagnostics: %v", recorder.codes())
		}
		if len(providers) != 1 || providers[0].Outbound != auto {
			t.Fatalf("providers = %+v, want the configuration-private group", providers)
		}
	})

	t.Run("configuration binding wins over the legacy field", func(t *testing.T) {
		set := remoteSet("rs")
		set.DownloadOutbound = &Direct
		s := providerFixture(Direct, set)
		s.Groups = []resources.Group{{ID: auto.ID, Name: "Auto", Mode: "select", Members: []resources.Ref{{Kind: "node", ID: "n1"}}}}
		s.RuleSetDownloads = map[string]resources.Ref{"rs": auto}
		out, recorder := settle(s)
		dns := ResolveDNSPlan(s, out, func(source.Connection) bool { return true }, recorder.report)
		providers := ResolveProviderPlan(s, out, dns, singboxProviderSpec, recorder.report)
		if len(providers) != 1 || providers[0].Outbound != auto {
			t.Fatalf("providers = %+v, want the configuration-private group", providers)
		}
	})

	t.Run("legacy field is still a read-only fallback", func(t *testing.T) {
		set := remoteSet("rs")
		set.DownloadOutbound = &Direct
		s := providerFixture(auto, set)
		s.Groups = []resources.Group{{ID: auto.ID, Name: "Auto", Mode: "select", Members: []resources.Ref{{Kind: "node", ID: "n1"}}}}
		out, recorder := settle(s)
		dns := ResolveDNSPlan(s, out, func(source.Connection) bool { return true }, recorder.report)
		providers := ResolveProviderPlan(s, out, dns, singboxProviderSpec, recorder.report)
		if len(providers) != 1 || providers[0].Outbound != Direct {
			t.Fatalf("legacy override ignored: %+v", providers)
		}
	})

	t.Run("missing override outbound blocks the download", func(t *testing.T) {
		s := providerFixture(Direct, remoteSet("rs"))
		s.RuleSetDownloads = map[string]resources.Ref{"rs": {Kind: "group", ID: "gone"}}
		out, recorder := settle(s)
		dns := ResolveDNSPlan(s, out, func(source.Connection) bool { return true }, recorder.report)
		if providers := ResolveProviderPlan(s, out, dns, singboxProviderSpec, recorder.report); len(providers) != 0 {
			t.Fatalf("providers = %+v, want none", providers)
		}
		if !recorder.has("REMOTE_RULE_DOWNLOAD_OUTBOUND_REQUIRED") {
			t.Fatalf("missing download path not reported: %v", recorder.codes())
		}
	})
}

func TestResolveProviderPlanBreaksDirectDNSMatchLoops(t *testing.T) {
	set := remoteSet("rs")
	auto := resources.Ref{Kind: "group", ID: "auto"}

	t.Run("automatic cycle break prefers a pure-proxy outbound", func(t *testing.T) {
		s := providerFixture(Direct, set)
		s.Groups = []resources.Group{{ID: auto.ID, Name: "Auto", Mode: "select", Members: []resources.Ref{{Kind: "node", ID: "n1"}}}}
		s.DNSMatches = []generation.DNSMatch{{
			ResolverID: "r1",
			Conditions: []generation.RouteCondition{generation.RemoteCondition(remoteSet("dns-rs"))},
		}}
		out, recorder := settle(s)
		dns := ResolveDNSPlan(s, out, func(source.Connection) bool { return true }, recorder.report)
		providers := ResolveProviderPlan(s, out, dns, singboxProviderSpec, recorder.report)
		if len(providers) != 1 || providers[0].Outbound != auto {
			t.Fatalf("providers = %+v, want the proxy group", providers)
		}
	})

	t.Run("mihomo reports the direct DNS match loop", func(t *testing.T) {
		set := remoteSet("rs")
		set.Remote = &resources.RemoteRule{URL: "https://rules.example/rs", Format: "mihomo_text", MatchKind: "domain"}
		s := providerFixture(Direct, set)
		// No proxy outbound exists, so the automatic cycle break cannot move the
		// download off DIRECT; Mihomo rejects that loop instead.
		s.Nodes = nil
		dnsSet := remoteSet("dns-rs")
		dnsSet.Remote = &resources.RemoteRule{URL: "https://rules.example/dns-rs", Format: "mihomo_text", MatchKind: "domain"}
		s.DNSMatches = []generation.DNSMatch{{
			ResolverID: "r1",
			Conditions: []generation.RouteCondition{generation.RemoteCondition(dnsSet)},
		}}
		out, recorder := settle(s)
		dns := ResolveDNSPlan(s, out, func(source.Connection) bool { return true }, recorder.report)
		if providers := ResolveProviderPlan(s, out, dns, mihomoProviderSpec, recorder.report); len(providers) != 0 {
			t.Fatalf("providers = %+v, want none", providers)
		}
		if !recorder.has("REMOTE_RULE_BOOTSTRAP_CYCLE") {
			t.Fatalf("direct DNS match loop not reported: %v", recorder.codes())
		}
	})
}

func TestResolveProviderPlanMaterializesGeoPerTarget(t *testing.T) {
	geo := resources.RuleSet{ID: "geo", Name: "Geo", SourceKind: "geo", Geo: &resources.GeoRule{Kind: "geosite", Code: "cn"}}
	s := generation.FullSnapshot{
		Snapshot: generation.Snapshot{Target: resources.Target{ID: "target", Format: "singbox"}},
		Routes: []generation.Route{
			{ID: "geo", Outbound: Direct, Conditions: []generation.RouteCondition{generation.GeoCondition(geo)}},
			{ID: "final", Outbound: Direct, Final: true},
		},
		Geo: generation.DefaultGeoSettings(),
	}
	out, recorder := settle(s)
	dns := ResolveDNSPlan(s, out, func(source.Connection) bool { return true }, recorder.report)
	if providers := ResolveProviderPlan(s, out, dns, mihomoProviderSpec, recorder.report); len(providers) != 0 {
		t.Fatalf("mihomo renders Geo natively but planned providers: %+v", providers)
	}
	providers := ResolveProviderPlan(s, out, dns, singboxProviderSpec, recorder.report)
	if len(providers) != 1 || providers[0].Geo == nil || providers[0].Address.Hostname() == "" {
		t.Fatalf("sing-box did not materialize the Geo set: %+v", providers)
	}
	if len(recorder) != 0 {
		t.Fatalf("unexpected diagnostics: %v", recorder.codes())
	}
}

func TestBuildTargetPlanRunsTheDagOnce(t *testing.T) {
	s := providerFixture(Direct, remoteSet("rs"))
	s.Resolvers = []generation.Resolver{
		{DNSResolver: resources.DNSResolver{ID: "boot", Name: "Boot", Protocol: "udp", Address: "127.0.0.1:5300"}, Outbound: Direct},
	}
	s.DefaultResolverID = "boot"
	var recorder planRecorder
	plan := BuildTargetPlan(s, TargetPlanOptions{
		Names:      NameOptions{MaxRunes: 120},
		DefaultUDP: func(source.Connection) bool { return true },
		Providers:  singboxProviderSpec,
	}, recorder.report)
	if len(recorder) != 0 {
		t.Fatalf("unexpected diagnostics: %v", recorder.codes())
	}
	if plan.Outbounds.Tag(resources.Ref{Kind: "node", ID: "n1"}) != "node-n1" {
		t.Fatalf("outbounds tag = %q", plan.Outbounds.Tag(resources.Ref{Kind: "node", ID: "n1"}))
	}
	if plan.DNS.DefaultResolverID != "boot" || plan.DNS.NodeResolverID != "boot" || plan.DNS.BootstrapResolverID != "boot" {
		t.Fatalf("dns roles = %+v", plan.DNS)
	}
	if len(plan.Providers) != 1 || plan.Providers[0].Set.ID != "rs" || plan.Providers[0].Outbound != Direct {
		t.Fatalf("providers = %+v", plan.Providers)
	}
}

func TestValidRoutesAndDNSAtoms(t *testing.T) {
	s := generation.FullSnapshot{
		Snapshot: generation.Snapshot{Target: resources.Target{ID: "t", Format: "singbox"}},
		Routes: []generation.Route{
			{ID: "r", Outbound: Direct, Conditions: generation.InlineConditions(resources.RuleAtom{Kind: "suffix", Value: "example"})},
			{ID: "final", Outbound: Direct, Final: true},
		},
	}
	if !ValidRoutes(s, "singbox") || ValidRoutes(s, "mihomo") {
		t.Fatal("route format validation is not target-scoped")
	}
	if !ValidDNSAtom(resources.RuleAtom{Kind: "keyword", Value: "cn"}) ||
		ValidDNSAtom(resources.RuleAtom{Kind: "cidr", Value: "10.0.0.0/8"}) {
		t.Fatal("DNS atom validation changed")
	}
}
