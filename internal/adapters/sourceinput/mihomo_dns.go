package sourceinput

import (
	"net/netip"
	"net/url"
	"sort"
	"strings"

	"go.yaml.in/yaml/v3"
	"relayloom/internal/domain/resources"
)

type mihomoDNS struct {
	doc        *mihomoDocument
	bootstrap  string
	byEndpoint map[dnsEndpoint]string
}

type dnsEndpoint struct {
	protocol string
	address  string
	outbound resources.Ref
}

func (doc *mihomoDocument) dns(node *yaml.Node) *MihomoIssue {
	if node == nil {
		return nil
	}
	doc.draft.DNSDeclared = true
	fields, issue := mihomoFields(node, "dns", "enable", "enhanced-mode", "ipv6", "use-hosts", "use-system-hosts", "respect-rules", "default-nameserver", "nameserver", "proxy-server-nameserver", "nameserver-policy")
	if issue != nil {
		return issue
	}
	enabled, ok := mihomoBoolean(fields["enable"])
	if fields["enable"] != nil && !ok {
		return mihomoIssue("INVALID_MIHOMO_VALUE", "dns.enable")
	}
	if !enabled {
		return nil
	}
	if field := fields["enhanced-mode"]; field != nil && fieldText(fields, "enhanced-mode") != "redir-host" {
		return mihomoIssue("UNSUPPORTED_MIHOMO_FIELD", "dns.enhanced-mode")
	}
	for _, field := range []struct {
		name  string
		value bool
	}{{"ipv6", true}, {"use-hosts", false}, {"use-system-hosts", false}, {"respect-rules", false}} {
		if raw := fields[field.name]; raw != nil {
			if value, ok := mihomoBoolean(raw); !ok || value != field.value {
				return mihomoIssue("UNSUPPORTED_MIHOMO_FIELD", "dns."+field.name)
			}
		}
	}
	parser := mihomoDNS{doc: doc, byEndpoint: make(map[dnsEndpoint]string)}
	field := "dns.default-nameserver"
	if item := fields["default-nameserver"]; item != nil {
		address, issue := dnsMihomoValue(item, field, false)
		if issue != nil {
			return issue
		}
		id, issue := parser.resolver(address, field)
		if issue != nil {
			return issue
		}
		parser.bootstrap = id
	}
	field = "dns.nameserver"
	address, issue := dnsMihomoValue(fields["nameserver"], field, false)
	if issue != nil {
		return issue
	}
	defaultID, issue := parser.resolver(address, field)
	if issue != nil {
		return issue
	}
	defaultResolver := parser.resolverByID(defaultID)
	nodeResolver := defaultID
	if defaultResolver.BootstrapID != "" {
		nodeResolver = defaultResolver.BootstrapID
	} else if parser.bootstrap != "" && parser.bootstrap != defaultID {
		// Mihomo's compiler chooses the default IP-literal resolver for
		// both roles when no hostname uses the explicit bootstrap.
		return mihomoIssue("UNSUPPORTED_MIHOMO_FIELD", "dns.default-nameserver")
	}
	if field := fields["proxy-server-nameserver"]; field != nil {
		path := "dns.proxy-server-nameserver"
		address, issue := dnsMihomoValue(field, path, false)
		if issue != nil {
			return issue
		}
		resolver, _, issue := parser.endpoint(address, path)
		if issue != nil {
			return issue
		}
		if parser.byEndpoint[resolver] != nodeResolver {
			return mihomoIssue("UNSUPPORTED_MIHOMO_FIELD", path)
		}
	}
	doc.draft.DNS.Enabled, doc.draft.DNS.DefaultResolverID = true, defaultID
	return parser.policy(fields["nameserver-policy"])
}

func (parser *mihomoDNS) endpoint(raw, path string) (dnsEndpoint, bool, *MihomoIssue) {
	value, outboundName, explicit := strings.Cut(raw, "#")
	outbound := resources.Ref{Kind: "builtin", ID: "DIRECT"}
	if explicit {
		var issue *MihomoIssue
		outbound, issue = parser.doc.outbound(outboundName, path+".outbound")
		if issue != nil {
			return dnsEndpoint{}, false, issue
		}
		if outbound == (resources.Ref{Kind: "builtin", ID: "REJECT"}) {
			return dnsEndpoint{}, false, mihomoIssue("INVALID_DNS_OUTBOUND", path+".outbound")
		}
	}
	if ip, err := netip.ParseAddr(value); err == nil && ip.Is6() {
		value = "[" + ip.String() + "]"
	}
	if !strings.Contains(value, "://") {
		value = "udp://" + value
	}
	address, err := url.Parse(value)
	if err != nil || address.Hostname() == "" {
		return dnsEndpoint{}, false, mihomoIssue("INVALID_DNS_ADDRESS", path)
	}
	_, isIP := netip.ParseAddr(address.Hostname())
	const mark = "://"
	return dnsEndpoint{protocol: address.Scheme, address: value[strings.Index(value, mark)+len(mark):], outbound: outbound}, isIP == nil, nil
}

func (parser *mihomoDNS) resolver(raw, path string) (string, *MihomoIssue) {
	endpoint, literal, issue := parser.endpoint(raw, path)
	if issue != nil {
		return "", issue
	}
	if id := parser.byEndpoint[endpoint]; id != "" {
		return id, nil
	}
	dns := &parser.doc.draft.DNS
	if len(dns.Resolvers) == 100 {
		return "", mihomoIssue("MIHOMO_DNS_RESOLVER_LIMIT", path)
	}
	id := indexedPath("resolver", len(dns.Resolvers))
	outboundCopy := endpoint.outbound
	item := resources.DNSResolver{
		ID:          id,
		Name:        "DNS " + id,
		Protocol:    endpoint.protocol,
		Address:     endpoint.address,
		Outbound:    &outboundCopy,
		OutboundReq: resources.DNSOutboundReqForRef(endpoint.outbound),
	}
	if !literal {
		if endpoint.outbound.Kind != "builtin" {
			return "", mihomoIssue("TARGET_DNS_BOOTSTRAP_INCOMPATIBLE", path)
		}
		item.BootstrapID = parser.bootstrap
	}
	if _, result := resources.ParseDNSResolverAddress(item); !result.OK() {
		return "", mihomoIssue(result.Code(), path)
	}
	if path == "dns.default-nameserver" && (!literal || endpoint.outbound.Kind != "builtin") {
		return "", mihomoIssue("UNSUPPORTED_MIHOMO_FIELD", path)
	}
	dns.Resolvers = append(dns.Resolvers, item)
	parser.byEndpoint[endpoint] = id
	// The literal address is the upstream identity, since Mihomo has no
	// named DNS declarations. The download route can change independently.
	parser.doc.draft.Bindings[id] = "dns:" + item.Protocol + "://" + item.Address
	parser.doc.draft.ResolverOutboundBindings[id] = endpoint.outbound
	return id, nil
}

func (parser *mihomoDNS) resolverByID(id string) resources.DNSResolver {
	for _, resolver := range parser.doc.draft.DNS.Resolvers {
		if resolver.ID == id {
			return resolver
		}
	}
	return resources.DNSResolver{}
}

type mihomoDNSPolicy struct {
	literal string
	match   resources.DNSMatch
}

func (parser *mihomoDNS) policy(item *yaml.Node) *MihomoIssue {
	if item == nil {
		return nil
	}
	if item.Kind != yaml.MappingNode || len(item.Content)/2 > 1000 {
		return mihomoIssue("INVALID_MIHOMO_MAPPING", "dns.nameserver-policy")
	}
	doc := parser.doc
	var literals []mihomoDNSPolicy
	flush := func() {
		// Mihomo builds adjacent literal keys into a specificity trie. A
		// rule-set or GeoSite key ends that segment and keeps its position.
		sort.SliceStable(literals, func(i, j int) bool { return len(literals[i].literal) > len(literals[j].literal) })
		for _, item := range literals {
			doc.draft.DNS.Matches = append(doc.draft.DNS.Matches, item.match)
		}
		literals = literals[:0]
	}
	for i := 0; i < len(item.Content); i += 2 {
		path := indexedPath("dns.nameserver-policy", i/2)
		key := item.Content[i].Value
		value, issue := dnsMihomoValue(item.Content[i+1], path, true)
		if issue != nil {
			return issue
		}
		resolverID, issue := parser.resolver(value, path)
		if issue != nil {
			return issue
		}
		var setID string
		if name, ok := strings.CutPrefix(key, "rule-set:"); ok {
			set, ok := doc.ruleSets[name]
			if !ok {
				return mihomoIssue("INVALID_REFERENCE", path)
			}
			if !set.DNSApplicable() {
				return mihomoIssue("DNS_RULE_INAPPLICABLE", path)
			}
			setID = set.ID
		} else if geo, ok := strings.CutPrefix(key, "geosite:"); ok {
			if !resources.ValidGeoCode(geo) {
				return mihomoIssue("UNSUPPORTED_MIHOMO_DNS_MATCH", path)
			}
			setID = doc.addRuleSet(resources.RuleSet{Name: "DNS GeoSite", SourceKind: "geo", Geo: &resources.GeoRule{Kind: "geosite", Code: geo}}, "dns:"+key)
		} else {
			atom := mihomoDomainAtom(key)
			if !resources.ValidRuleAtom(atom) {
				return mihomoIssue("UNSUPPORTED_MIHOMO_DNS_MATCH", path)
			}
			setID = doc.addRuleSet(resources.RuleSet{Name: "DNS domain match", SourceKind: "manual", Atoms: []resources.RuleAtom{atom}}, "dns:"+key)
			orderKey := atom.Value
			if atom.Kind == "domain" {
				orderKey += "."
			}
			literals = append(literals, mihomoDNSPolicy{literal: orderKey, match: resources.DNSMatch{ID: indexedPath("dns-match", i/2), RuleSetIDs: []string{setID}, ResolverID: resolverID}})
			continue
		}
		flush()
		doc.draft.DNS.Matches = append(doc.draft.DNS.Matches, resources.DNSMatch{ID: indexedPath("dns-match", i/2), RuleSetIDs: []string{setID}, ResolverID: resolverID})
	}
	flush()
	return nil
}

func dnsMihomoValue(node *yaml.Node, path string, allowScalar bool) (string, *MihomoIssue) {
	if allowScalar {
		if value, ok := mihomoString(node); ok && value != "" {
			return value, nil
		}
	}
	values, issue := optionalMihomoList(node, path, 1)
	if issue != nil {
		return "", issue
	}
	if len(values) != 1 {
		return "", mihomoIssue("MIHOMO_DNS_RESOLVER_REQUIRED", path)
	}
	return values[0], nil
}
