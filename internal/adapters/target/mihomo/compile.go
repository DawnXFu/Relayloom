package mihomo

import (
	"errors"
	"net/netip"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
	"relayloom/internal/adapters/target/shared"
	"relayloom/internal/application/generation"
	"relayloom/internal/domain/resources"
	"relayloom/internal/domain/source"
)

func Compatible(c source.Connection) bool {
	if !shared.ValidConnection(c) {
		return false
	}
	if c.Protocol == "hysteria2" && c.UDP != nil && !*c.UDP {
		return false
	}
	if c.Protocol == "vless" && c.TLS.ALPN != nil {
		// Mihomo's Reality handshake uses the fingerprint's ALPN. Its
		// regular WebSocket and gRPC transports set their own ALPN.
		if c.TLS.Reality != nil {
			return false
		}
		switch c.Transport.Kind {
		case "ws":
			return slices.Equal(c.TLS.ALPN, []string{"http/1.1"})
		case "grpc":
			return slices.Equal(c.TLS.ALPN, []string{"h2"})
		}
	}
	return true
}

func proxy(node generation.Selection, name string) map[string]any {
	c := node.Definition.Connection
	p := map[string]any{
		"name": name,
		"type": c.Protocol, "server": c.Server, "port": c.Port,
	}
	if c.Protocol != "vless" {
		p["password"] = c.Credential
	}
	if c.Protocol != "hysteria2" {
		// Mihomo defaults proxy UDP to false when omitted, unlike sing-box
		// which enables TCP+UDP by default. Emit udp: true unless the node
		// explicitly disabled UDP so both targets take over TCP and UDP
		// consistently and never leak UDP past matching rules.
		udp := true
		if c.UDP != nil {
			udp = *c.UDP
		}
		p["udp"] = udp
	}
	if c.Protocol == "ss" {
		p["cipher"] = c.Cipher
		return p
	}
	tls := c.TLS
	if tls.Insecure {
		p["skip-cert-verify"] = true
	}
	if tls.ALPN != nil {
		p["alpn"] = tls.ALPN
	}
	if c.Protocol != "vless" {
		if tls.ServerName != "" {
			p["sni"] = tls.ServerName
		}
		if fp := shared.TLSFingerprint(*tls); fp != "" {
			p["client-fingerprint"] = fp
		}
		if c.Obfs != "" {
			p["obfs"], p["obfs-password"] = c.Obfs, c.ObfsSecret
		}
		if c.Protocol == "anytls" {
			// Mihomo parses these as integer seconds, not duration strings.
			if c.IdleSessionCheckInterval != nil {
				p["idle-session-check-interval"] = *c.IdleSessionCheckInterval
			}
			if c.IdleSessionTimeout != nil {
				p["idle-session-timeout"] = *c.IdleSessionTimeout
			}
			if c.MinIdleSession != nil {
				p["min-idle-session"] = *c.MinIdleSession
			}
		}
		return p
	}
	p["uuid"], p["tls"] = c.Credential, true
	if tls.ServerName != "" {
		p["servername"] = tls.ServerName
	}
	if c.Flow != "" {
		p["flow"] = c.Flow
	}
	if fp := shared.TLSFingerprint(*tls); fp != "" {
		p["client-fingerprint"] = fp
	}
	if r := tls.Reality; r != nil {
		p["reality-opts"] = map[string]string{"public-key": shared.RealityKey(r.PublicKey), "short-id": r.ShortID}
	}
	switch c.Transport.Kind {
	case "ws":
		opts := map[string]any{"path": c.Transport.Path}
		if c.Transport.Host != "" {
			opts["headers"] = map[string]string{"Host": c.Transport.Host}
		}
		p["network"], p["ws-opts"] = "ws", opts
	case "grpc":
		p["network"], p["grpc-opts"] = "grpc", map[string]string{"grpc-service-name": c.Transport.ServiceName}
	}
	return p
}

// BuildConfigMap assembles the Mihomo configuration as structured data.
// Compile serializes it; probe uses the map directly to avoid a redundant
// marshal/unmarshal round trip.
func BuildConfigMap(s generation.FullSnapshot) (map[string]any, []generation.Diagnostic, error) {
	if !shared.ValidRoutes(s, "mihomo") {
		return nil, nil, errors.New("invalid Mihomo snapshot")
	}
	issues := []generation.Diagnostic{}
	report := func(code, id, field string) {
		issues = append(issues, generation.Diagnostic{Code: code, SubjectID: id, TargetID: s.Target.ID, Field: field})
	}
	plan := shared.BuildTargetPlan(s, shared.TargetPlanOptions{
		Names:       outboundNameOptions,
		AllowReject: true,
		DefaultUDP:  defaultUDP,
		Providers: shared.ProviderSpec{
			Target:  "mihomo",
			Formats: mihomoProviderFormats,
			// Mihomo renders Geo entries as native GEOSITE/GEOIP rules, and a
			// DIRECT rule-provider download goes through nameserver-policy, so a
			// remote DNS match on the same hostname would loop.
			CheckDirectDNSMatchLoop: true,
		},
	}, report)
	out, dns, providers := plan.Outbounds, plan.DNS, plan.Providers
	providerTags := remoteProviderTags(providers)
	proxies := make([]map[string]any, 0, len(s.Nodes))
	for _, node := range s.Nodes {
		if !Compatible(node.Definition.Connection) {
			report("TARGET_INCOMPATIBLE", node.Definition.ID, "scope")
			continue
		}
		proxies = append(proxies, proxy(node, out.Tag(resources.Ref{Kind: "node", ID: node.NodeID})))
	}
	groups := make([]map[string]any, 0, len(s.Groups))
	for _, group := range s.Groups {
		g := map[string]any{"name": out.Tag(resources.Ref{Kind: "group", ID: group.ID}), "type": "select", "proxies": out.Tags(group.ID), "empty-fallback": "REJECT"}
		if group.Mode == "urltest" {
			g["type"], g["url"] = "url-test", shared.ProbeURL
			g["interval"], g["tolerance"] = shared.ProbeIntervalSeconds, shared.ProbeToleranceMS
		}
		groups = append(groups, g)
	}
	rules, hasGeo := compileRoutes(s, out, providerTags, report)
	config := map[string]any{
		"mode": "rule", "bind-address": "127.0.0.1", "allow-lan": false, "mixed-port": 7890,
		"sniffer": defaultSniffer(),
		"proxies": proxies, "proxy-groups": groups, "rules": rules,
	}
	if hasGeo {
		config["geodata-mode"] = true
		config["geo-auto-update"] = s.Geo.MihomoGeoAutoUpdate
		config["geo-update-interval"] = s.Geo.Normalized().MihomoGeoUpdateInterval
		if urls := s.Geo.MihomoGeoURLs(); len(urls) > 0 {
			config["geox-url"] = urls
		}
	}
	ruleProviders := make(map[string]any, len(providers))
	if len(providers) > 0 {
		for _, provider := range providers {
			node := provider.Set
			tag := providerTags[node.ID]
			format := mihomoProviderFormats[provider.Rule.Format]
			behavior := map[string]string{"domain": "domain", "ip": "ipcidr", "mixed": "classical"}[provider.Rule.MatchKind]
			interval := 86400
			if node.RefreshSeconds != nil {
				interval = *node.RefreshSeconds
			}
			ruleProviders[tag] = map[string]any{
				"type": "http", "behavior": behavior, "format": format, "url": provider.Rule.URL,
				"proxy":    out.Tag(provider.Outbound),
				"interval": interval,
			}
		}
	}
	if len(s.Resolvers) > 0 {
		config["dns"] = compileDNS(s, dns, out, providerTags, ruleProviders, report)
	}
	if len(ruleProviders) > 0 {
		config["rule-providers"] = ruleProviders
	}
	return config, issues, nil
}

func Compile(s generation.FullSnapshot) ([]byte, []generation.Diagnostic, error) {
	config, issues, err := BuildConfigMap(s)
	if err != nil || len(issues) > 0 {
		return nil, issues, err
	}
	proxies, _ := config["proxies"].([]map[string]any)
	groups, _ := config["proxy-groups"].([]map[string]any)
	data, err := yaml.Marshal(config)
	if err != nil || len(data) > generation.MaxArtifactBytes {
		return data, issues, err
	}
	var parsed struct {
		Mode    string `yaml:"mode"`
		Sniffer struct {
			Enable bool `yaml:"enable"`
		} `yaml:"sniffer"`
		Proxies *[]struct {
			Name string `yaml:"name"`
			Type string `yaml:"type"`
		} `yaml:"proxies"`
		Groups *[]struct {
			Name    string   `yaml:"name"`
			Proxies []string `yaml:"proxies"`
		} `yaml:"proxy-groups"`
		Rules []string `yaml:"rules"`
	}
	if err := yaml.Unmarshal(data, &parsed); err != nil || parsed.Mode != "rule" || !parsed.Sniffer.Enable ||
		parsed.Proxies == nil || len(*parsed.Proxies) != len(proxies) || parsed.Groups == nil ||
		len(*parsed.Groups) != len(groups) ||
		(len(parsed.Rules) > 0 && !strings.HasPrefix(parsed.Rules[len(parsed.Rules)-1], "MATCH,")) {
		clear(data)
		return nil, nil, errors.New("invalid compiled Mihomo structure")
	}
	for _, item := range *parsed.Proxies {
		if item.Name == "" || item.Type == "" {
			clear(data)
			return nil, nil, errors.New("invalid compiled Mihomo proxy")
		}
	}
	for _, item := range *parsed.Groups {
		if item.Name == "" || len(item.Proxies) == 0 {
			clear(data)
			return nil, nil, errors.New("invalid compiled Mihomo group")
		}
	}
	return data, issues, nil
}

func defaultSniffer() map[string]any {
	return map[string]any{
		"enable":               true,
		"force-dns-mapping":    true,
		"parse-pure-ip":        true,
		"override-destination": true,
		"sniff": map[string]any{
			"HTTP": map[string]any{
				"ports":                []any{80, "8080-8880"},
				"override-destination": true,
			},
			"TLS": map[string]any{
				"ports": []int{443, 8443},
			},
			"QUIC": map[string]any{
				"ports": []int{443, 8443},
			},
		},
		"skip-domain": []string{"+.local"},
	}
}

func defaultUDP(source.Connection) bool { return true }

// outboundNameOptions removes the characters Mihomo's rule and DNS syntax
// reserves: commas separate route fields and '#' separates a DNS endpoint from
// its detour name.
var outboundNameOptions = shared.NameOptions{Forbidden: ",#&\"", MaxRunes: 120}

// mihomoProviderFormats maps the remote formats Mihomo can materialize to their
// rule-provider wire name.
var mihomoProviderFormats = map[string]string{"mihomo_yaml": "yaml", "mihomo_text": "text", "mihomo_mrs": "mrs"}

// remoteProviderTags allocates readable rule-provider names. Commas delimit
// RULE-SET fields and colons delimit nameserver-policy rule-set keys. Inline
// dns-keyword-<n> providers share the same namespace, so that exact shape stays
// reserved.
func remoteProviderTags(providers []shared.Provider) map[string]string {
	requests := make([]shared.NameRequest, 0, len(providers))
	for _, provider := range providers {
		requests = append(requests, shared.NameRequest{
			Key: provider.Set.ID, Raw: provider.Set.Name, Fallback: generation.StableTag("rule", provider.Set.ID),
		})
	}
	return shared.AllocateNames(requests, shared.NameOptions{
		Forbidden: ",:", MaxRunes: 120, ReservedFn: inlineProviderName,
	})
}

// inlineProviderName matches the dns-keyword-<n> tags dnsPolicy creates for
// keyword conditions inside the nameserver-policy trie.
func inlineProviderName(name string) bool {
	const prefix = "dns-keyword-"
	lower := strings.ToLower(name)
	if !strings.HasPrefix(lower, prefix) || len(lower) == len(prefix) {
		return false
	}
	for _, r := range lower[len(prefix):] {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func compileRoutes(s generation.FullSnapshot, out shared.Outbounds, providerTags map[string]string, report shared.Report) ([]string, bool) {
	rules := []string{}
	hasGeo := false
	for _, route := range s.Routes {
		tag := out.Tag(route.Outbound)
		maySkipUDP := out.MaySkipUDP(route.Outbound, defaultUDP)
		add := func(condition, options string) {
			rules = append(rules, condition+","+tag+options)
			if maySkipUDP {
				// The tunnel skips an otherwise matching TCP-only outbound
				// for UDP. Keep that traffic inside this classification.
				rules = append(rules, condition+",REJECT"+options)
			}
		}
		if route.Final {
			add("MATCH", "")
			continue
		}
		for _, condition := range route.Conditions {
			switch condition.Kind {
			case generation.ConditionAtom:
				atom := *condition.Atom
				if !resources.ValidRuleAtom(atom) {
					report("TARGET_RULE_INCOMPATIBLE", route.ID, "rules")
					continue
				}
				kind := map[string]string{"domain": "DOMAIN", "suffix": "DOMAIN-SUFFIX", "keyword": "DOMAIN-KEYWORD", "cidr": "IP-CIDR"}[atom.Kind]
				value := strings.ToLower(atom.Value)
				options := ""
				if atom.Kind == "cidr" {
					prefix, _ := netip.ParsePrefix(atom.Value)
					if prefix.Addr().Is6() {
						kind = "IP-CIDR6"
					}
					options = ",no-resolve"
				}
				add(kind+","+value, options)
			case generation.ConditionRemote:
				node := *condition.Set
				rule := node.RemoteFor("mihomo")
				tag := providerTags[node.ID]
				if rule == nil || tag == "" {
					report("REMOTE_RULE_INCOMPATIBLE", node.ID, "rules")
					continue
				}
				options := ""
				if rule.MatchKind != "domain" {
					options = ",no-resolve"
				}
				add("RULE-SET,"+tag, options)
			case generation.ConditionGeo:
				node := *condition.Set
				if node.Geo == nil {
					report("TARGET_RULE_INCOMPATIBLE", node.ID, "rules")
					continue
				}
				switch node.Geo.Kind {
				case "geosite":
					hasGeo = true
					add("GEOSITE,"+node.Geo.Code, "")
				case "geoip":
					hasGeo = true
					add("GEOIP,"+node.Geo.Code, ",no-resolve")
				default:
					report("TARGET_RULE_INCOMPATIBLE", node.ID, "rules")
				}
			}
		}
	}
	return rules, hasGeo
}
