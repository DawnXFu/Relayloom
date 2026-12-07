package singbox

import (
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"

	"relayloom/internal/adapters/target/shared"
	"relayloom/internal/application/generation"
	"relayloom/internal/domain/resources"
	"relayloom/internal/domain/source"
)

func Compatible(c source.Connection) bool {
	if !shared.ValidConnection(c) {
		return false
	}
	if c.Protocol == "vless" && c.Transport.Kind == "grpc" && c.TLS.ALPN != nil {
		return slices.Equal(c.TLS.ALPN, []string{"h2"})
	}
	return true
}

func proxy(node generation.Selection, tag string) map[string]any {
	c := node.Definition.Connection
	p := map[string]any{
		"tag":  tag,
		"type": c.Protocol, "server": c.Server, "server_port": c.Port,
	}
	if c.UDP != nil && !*c.UDP {
		p["network"] = "tcp"
	}
	switch c.Protocol {
	case "ss":
		p["type"], p["method"], p["password"] = "shadowsocks", c.Cipher, c.Credential
		return p
	case "vless":
		p["uuid"] = c.Credential
		if c.Flow != "" {
			p["flow"] = c.Flow
		}
		switch c.Transport.Kind {
		case "ws":
			opts := map[string]any{"type": "ws", "path": c.Transport.Path}
			if c.Transport.Host != "" {
				opts["headers"] = map[string]string{"Host": c.Transport.Host}
			}
			p["transport"] = opts
		case "grpc":
			p["transport"] = map[string]string{"type": "grpc", "service_name": c.Transport.ServiceName}
		}
	default:
		p["password"] = c.Credential
		if c.Obfs != "" {
			p["obfs"] = map[string]string{"type": c.Obfs, "password": c.ObfsSecret}
		}
		if c.Protocol == "anytls" {
			if c.IdleSessionCheckInterval != nil {
				p["idle_session_check_interval"] = strconv.Itoa(*c.IdleSessionCheckInterval) + "s"
			}
			if c.IdleSessionTimeout != nil {
				p["idle_session_timeout"] = strconv.Itoa(*c.IdleSessionTimeout) + "s"
			}
			if c.MinIdleSession != nil {
				p["min_idle_session"] = *c.MinIdleSession
			}
		}
	}
	tls := map[string]any{"enabled": true}
	if c.TLS.ServerName != "" {
		tls["server_name"] = c.TLS.ServerName
	}
	if c.TLS.Insecure {
		tls["insecure"] = true
	}
	if c.TLS.ALPN != nil {
		tls["alpn"] = c.TLS.ALPN
	}
	if fp := shared.TLSFingerprint(*c.TLS); fp != "" {
		tls["utls"] = map[string]any{"enabled": true, "fingerprint": fp}
	}
	if r := c.TLS.Reality; r != nil {
		tls["reality"] = map[string]any{"enabled": true, "public_key": shared.RealityKey(r.PublicKey), "short_id": r.ShortID}
	}
	p["tls"] = tls
	return p
}

// BuildConfigMap assembles the sing-box configuration as structured data.
// Compile serializes it; probe uses the map directly to avoid a redundant
// marshal/unmarshal round trip.
func BuildConfigMap(s generation.FullSnapshot) (map[string]any, []generation.Diagnostic, error) {
	if !shared.ValidRoutes(s, "singbox") {
		return nil, nil, errors.New("invalid sing-box snapshot")
	}
	issues := []generation.Diagnostic{}
	report := func(code, id, field string) {
		issues = append(issues, generation.Diagnostic{Code: code, SubjectID: id, TargetID: s.Target.ID, Field: field})
	}
	plan := shared.BuildTargetPlan(s, shared.TargetPlanOptions{
		Names:       outboundNameOptions,
		AllowReject: false,
		DefaultUDP:  func(source.Connection) bool { return true },
		Providers: shared.ProviderSpec{
			Target:  "singbox",
			Formats: singboxProviderFormats,
			// sing-box materializes Geo entries as remote .srs sets. Its own
			// resolver registry pins each remote download's domain_resolver, so
			// it has no DIRECT nameserver-policy loop to guard against.
			MaterializeGeo: true,
		},
	}, report)
	out, dns, providers := plan.Outbounds, plan.DNS, plan.Providers
	providerTags := providerNames(providers)
	resolverTags := resolverNames(s.Resolvers)
	outbounds := []map[string]any{{"type": "direct", "tag": "DIRECT"}}
	for _, node := range s.Nodes {
		if !Compatible(node.Definition.Connection) {
			report("TARGET_INCOMPATIBLE", node.Definition.ID, "scope")
			continue
		}
		outbounds = append(outbounds, proxy(node, out.Tag(resources.Ref{Kind: "node", ID: node.NodeID})))
	}
	for _, group := range s.Groups {
		g := map[string]any{"type": "selector", "tag": out.Tag(resources.Ref{Kind: "group", ID: group.ID}), "outbounds": out.Tags(group.ID)}
		if group.Mode == "urltest" {
			g["type"], g["url"] = "urltest", shared.ProbeURL
			g["interval"], g["tolerance"] = strconv.Itoa(shared.ProbeIntervalSeconds)+"s", shared.ProbeToleranceMS
		}
		outbounds = append(outbounds, g)
	}
	route := compileRoutes(s, out, providerTags, report)
	config := map[string]any{
		"inbounds":  []map[string]any{{"type": "mixed", "tag": "local", "listen": "127.0.0.1", "listen_port": 7891}},
		"outbounds": outbounds, "route": route,
	}
	if len(providers) > 0 {
		sets := make([]map[string]any, 0, len(providers))
		for _, provider := range providers {
			node := provider.Set
			// An explicitly instantiated HTTP client uses its own dialer.
			// Empty direct outbounds are rejected as detours by sing-box.
			client := map[string]any{"version": 2}
			if provider.Outbound != shared.Direct {
				client["detour"] = out.Tag(provider.Outbound)
			}
			if resolver := dns.DownloadResolverFor(provider.Outbound, out); resolver != "" && !shared.IPLiteral(provider.Address.Hostname()) {
				// Pin a transport so the download cannot enter the DNS
				// matching rules that may depend on this very rule set. A
				// direct download uses the direct resolver, never a proxied
				// default resolver that could loop back into those rules.
				client["domain_resolver"] = resolverTags[resolver]
			}
			format, rawURL := "binary", ""
			if provider.Geo != nil {
				rawURL = s.Geo.SingboxGeoURL(provider.Geo)
			} else {
				format, rawURL = singboxProviderFormats[provider.Rule.Format], provider.Rule.URL
			}
			sets = append(sets, map[string]any{
				"type": "remote", "tag": providerTags[node.ID], "format": format,
				"url": rawURL, "http_client": client,
			})
		}
		route["rule_set"] = sets
		config["experimental"] = map[string]any{"cache_file": map[string]any{
			"enabled": true, "path": generation.StableTag("relayloom-rules", s.Target.ID) + ".db",
		}}
	}
	if len(s.Resolvers) > 0 {
		config["dns"] = compileDNS(s, dns, out, providerTags, resolverTags, report)
		route["default_domain_resolver"] = resolverTags[dns.NodeResolverID]
	}
	return config, issues, nil
}

func Compile(s generation.FullSnapshot) ([]byte, []generation.Diagnostic, error) {
	config, issues, err := BuildConfigMap(s)
	if err != nil || len(issues) > 0 {
		return nil, issues, err
	}
	outbounds, _ := config["outbounds"].([]map[string]any)
	data, err := json.MarshalIndent(config, "", "  ")
	if err != nil || len(data) > generation.MaxArtifactBytes {
		return data, issues, err
	}
	var parsed struct {
		Inbounds []struct {
			Type   string `json:"type"`
			Listen string `json:"listen"`
		} `json:"inbounds"`
		Outbounds []struct {
			Type string `json:"type"`
			Tag  string `json:"tag"`
		} `json:"outbounds"`
		Route struct {
			Final string `json:"final"`
			Rules []struct {
				Action string `json:"action"`
			} `json:"rules"`
		} `json:"route"`
	}
	if err := json.Unmarshal(data, &parsed); err != nil {
		clear(data)
		return nil, nil, errors.New("invalid compiled sing-box structure")
	}
	// Without any routing rules sing-box falls back to the first outbound
	// (DIRECT), which is the native default for an unbound routing policy.
	// Only a policy that produced route rows must supply a final route or a
	// trailing reject.
	invalidFallback := len(s.Routes) > 0 &&
		(len(parsed.Route.Rules) == 0 ||
			(parsed.Route.Final == "" && parsed.Route.Rules[len(parsed.Route.Rules)-1].Action != "reject"))
	if len(parsed.Inbounds) != 1 ||
		parsed.Inbounds[0].Type != "mixed" || parsed.Inbounds[0].Listen != "127.0.0.1" ||
		len(parsed.Outbounds) != len(outbounds) || invalidFallback {
		clear(data)
		return nil, nil, errors.New("invalid compiled sing-box structure")
	}
	finalFound := parsed.Route.Final == ""
	for _, item := range parsed.Outbounds {
		if item.Tag == "" || item.Type == "" {
			clear(data)
			return nil, nil, errors.New("invalid compiled sing-box outbound")
		}
		finalFound = finalFound || item.Tag == parsed.Route.Final
	}
	if !finalFound {
		clear(data)
		return nil, nil, errors.New("invalid compiled sing-box final route")
	}
	return data, issues, nil
}

func compileRoutes(s generation.FullSnapshot, out shared.Outbounds, providerTags map[string]string, report shared.Report) map[string]any {
	rules := []map[string]any{{"action": "sniff"}}
	if len(s.Resolvers) > 0 {
		rules = append(rules, map[string]any{"protocol": "dns", "action": "hijack-dns"})
	}
	route := map[string]any{}
	for _, row := range s.Routes {
		reject := row.Outbound == shared.Reject
		tag := out.Tag(row.Outbound)
		add := func(field, value string) {
			rule := map[string]any{"action": "reject"}
			if field != "" {
				rule[field] = []string{value}
			}
			if !reject {
				rule["action"], rule["outbound"] = "route", tag
			}
			rules = append(rules, rule)
		}
		if row.Final {
			if reject {
				add("", "")
			} else {
				route["final"] = tag
			}
			continue
		}
		for _, condition := range row.Conditions {
			switch condition.Kind {
			case generation.ConditionAtom:
				atom := *condition.Atom
				if !resources.ValidRuleAtom(atom) {
					report("TARGET_RULE_INCOMPATIBLE", row.ID, "rules")
					continue
				}
				add(ruleField(atom.Kind), strings.ToLower(atom.Value))
			case generation.ConditionRemote:
				node := *condition.Set
				tag, available := providerTags[node.ID]
				if node.RemoteFor("singbox") == nil || !available {
					report("REMOTE_RULE_INCOMPATIBLE", node.ID, "rules")
					continue
				}
				add("rule_set", tag)
			case generation.ConditionGeo:
				node := *condition.Set
				tag, available := providerTags[node.ID]
				if node.Geo == nil || !available {
					report("TARGET_RULE_INCOMPATIBLE", node.ID, "rules")
					continue
				}
				add("rule_set", tag)
			}
		}
	}
	route["rules"] = rules
	return route
}

func compileDNS(s generation.FullSnapshot, d shared.DNSPlan, out shared.Outbounds, providerTags, resolverTags map[string]string, report shared.Report) map[string]any {
	servers := make([]map[string]any, 0, len(s.Resolvers))
	for _, r := range s.Resolvers {
		address := d.Resolvers[r.ID].Address
		if address == nil {
			continue
		}
		server := map[string]any{"type": r.Protocol, "tag": resolverTags[r.ID], "server": address.Hostname()}
		if port := address.Port(); port != "" {
			server["server_port"], _ = strconv.Atoi(port)
		}
		if r.Protocol == "https" {
			server["path"] = address.EscapedPath()
		}
		// A typed server without a detour uses its own direct dialer.
		if r.Outbound != shared.Direct {
			server["detour"] = out.Tag(r.Outbound)
		}
		if r.BootstrapID != "" {
			server["domain_resolver"] = resolverTags[r.BootstrapID]
		}
		servers = append(servers, server)
	}
	rules := []map[string]any{}
	for _, match := range s.DNSMatches {
		add := func(field, value string) {
			rules = append(rules, map[string]any{field: []string{value}, "action": "route", "server": resolverTags[match.ResolverID]})
		}
		for _, condition := range match.Conditions {
			switch condition.Kind {
			case generation.ConditionAtom:
				atom := *condition.Atom
				if !shared.ValidDNSAtom(atom) {
					report("TARGET_DNS_INCOMPATIBLE", match.ResolverID, "dnsPolicyId")
					continue
				}
				add(ruleField(atom.Kind), strings.ToLower(atom.Value))
			case generation.ConditionRemote:
				node := *condition.Set
				tag, available := providerTags[node.ID]
				if node.RemoteFor("singbox") == nil || !available {
					report("REMOTE_RULE_INCOMPATIBLE", node.ID, "dnsPolicyId")
					continue
				}
				add("rule_set", tag)
			case generation.ConditionGeo:
				node := *condition.Set
				tag, available := providerTags[node.ID]
				if node.Geo == nil || node.Geo.Kind != "geosite" || !available {
					report("TARGET_DNS_INCOMPATIBLE", node.ID, "dnsPolicyId")
					continue
				}
				add("rule_set", tag)
			}
		}
	}
	return map[string]any{"servers": servers, "rules": rules, "final": resolverTags[d.DefaultResolverID]}
}

// outboundNameOptions keeps every JSON-safe character, including Chinese,
// spaces and punctuation. Only control runes are removed by the allocator.
var outboundNameOptions = shared.NameOptions{MaxRunes: 120}

// singboxProviderFormats maps the remote formats sing-box can materialize to
// their rule-set wire name.
var singboxProviderFormats = map[string]string{"singbox_source": "source", "singbox_binary": "binary"}

// providerNames allocates readable tags for remote and Geo rule sets. A remote
// rule-set tag is also its cache key in the per-target cache DB, and entries
// written by older builds may not carry a URL hash. Every tag therefore ends
// with a digest of the workspace identity: a name reused by another object, or
// the historical rule-<id> fallback, can never address existing cached bytes.
// Changing a tag makes sing-box download the set again into this target's DB;
// the tag never names a different target or a user's own cache file.
func providerNames(providers []shared.Provider) map[string]string {
	requests := make([]shared.NameRequest, 0, len(providers))
	for _, provider := range providers {
		requests = append(requests, shared.NameRequest{
			// Fall back outside the historical rule-<id> namespace as well.
			Key: provider.Set.ID, Raw: provider.Set.Name, Fallback: generation.StableTag("ruleset", provider.Set.ID),
		})
	}
	return shared.AllocateNames(requests, shared.NameOptions{
		MaxRunes: 120, AlwaysSuffix: true, Suffix: shared.IdentitySuffix,
	})
}

// resolverNames allocates readable DNS server tags. All references (final,
// rules, bootstrap and remote download clients) use this one map.
func resolverNames(resolvers []generation.Resolver) map[string]string {
	requests := make([]shared.NameRequest, 0, len(resolvers))
	for _, resolver := range resolvers {
		requests = append(requests, shared.NameRequest{
			Key: resolver.ID, Raw: resolver.Name, Fallback: generation.StableTag("dns", resolver.ID),
		})
	}
	return shared.AllocateNames(requests, shared.NameOptions{MaxRunes: 120})
}

func ruleField(kind string) string {
	return map[string]string{"domain": "domain", "suffix": "domain_suffix", "keyword": "domain_keyword", "cidr": "ip_cidr"}[kind]
}
