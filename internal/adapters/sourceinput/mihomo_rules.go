package sourceinput

import (
	"strings"

	"go.yaml.in/yaml/v3"
	"relayloom/internal/domain/resources"
)

func (doc *mihomoDocument) policies(fields map[string]*yaml.Node) *MihomoIssue {
	if issue := doc.ruleProviders(fields["rule-providers"]); issue != nil {
		return issue
	}
	if issue := doc.routes(fields["rules"]); issue != nil {
		return issue
	}
	return doc.dns(fields["dns"])
}

func (doc *mihomoDocument) ruleProviders(node *yaml.Node) *MihomoIssue {
	if node == nil {
		return nil
	}
	if node.Kind != yaml.MappingNode || len(node.Content)/2 > 1000 {
		return mihomoIssue("INVALID_RULE_PROVIDERS", "rule-providers")
	}
	for i := 0; i < len(node.Content); i += 2 {
		name, data := node.Content[i].Value, node.Content[i+1]
		path := indexedPath("rule-providers", i/2)
		if !validMihomoName(name) {
			return mihomoIssue("INVALID_MIHOMO_NAME", path)
		}
		fields, issue := mihomoFields(data, path, "type", "behavior", "format", "url", "path", "interval", "proxy", "payload")
		if issue != nil {
			return issue
		}
		matchKind := map[string]string{"domain": "domain", "ipcidr": "ip", "classical": "mixed"}[fieldText(fields, "behavior")]
		if matchKind == "" {
			return mihomoIssue("UNSUPPORTED_RULE_PROVIDER_BEHAVIOR", path+".behavior")
		}
		set := resources.RuleSet{Name: name}
		switch fieldText(fields, "type") {
		case "http":
			if fields["payload"] != nil {
				return mihomoIssue("UNSUPPORTED_MIHOMO_FIELD", path+".payload")
			}
			if fields["path"] != nil {
				if _, ok := mihomoString(fields["path"]); !ok {
					return mihomoIssue("INVALID_MIHOMO_VALUE", path+".path")
				}
			}
			interval := 0
			if field := fields["interval"]; field != nil {
				var ok bool
				interval, ok = mihomoInteger(field)
				if !ok || interval < 0 || interval > 2147483647 {
					return mihomoIssue("INVALID_MIHOMO_VALUE", path+".interval")
				}
			}
			outbound := resources.Ref{Kind: "builtin", ID: "DIRECT"}
			if field := fields["proxy"]; field != nil {
				name, ok := mihomoString(field)
				if !ok {
					return mihomoIssue("INVALID_MIHOMO_VALUE", path+".proxy")
				}
				if name != "" {
					var issue *MihomoIssue
					outbound, issue = doc.outbound(name, path+".proxy")
					if issue != nil {
						return issue
					}
					if outbound.Kind == "builtin" && outbound.ID != "DIRECT" {
						return mihomoIssue("INVALID_BINDING", path+".proxy")
					}
				}
			}
			format := "yaml"
			if fields["format"] != nil {
				format = fieldText(fields, "format")
			}
			if format != "yaml" && format != "text" && format != "mrs" {
				return mihomoIssue("UNSUPPORTED_RULE_PROVIDER_FORMAT", path+".format")
			}
			set.SourceKind = "remote"
			set.Remote = &resources.RemoteRule{URL: fieldText(fields, "url"), Format: "mihomo_" + format, MatchKind: matchKind}
			set.RefreshSeconds, set.DownloadOutbound = &interval, &outbound
		case "inline":
			if issue := parseInlineRuleProvider(fields, path, matchKind, &set); issue != nil {
				return issue
			}
		default:
			return mihomoIssue("UNSUPPORTED_RULE_PROVIDER_TYPE", path+".type")
		}
		if code := resources.ValidateRuleSet(set).Code(); code != "" {
			return mihomoIssue(code, path)
		}
		set.ID = doc.addRuleSet(set, "provider:"+name)
		doc.ruleSets[name] = set
	}
	return nil
}

func parseInlineRuleProvider(fields map[string]*yaml.Node, path, kind string, set *resources.RuleSet) *MihomoIssue {
	for _, field := range []string{"format", "url", "path", "interval", "proxy"} {
		if fields[field] != nil {
			return mihomoIssue("UNSUPPORTED_MIHOMO_FIELD", path+"."+field)
		}
	}
	values, issue := optionalMihomoList(fields["payload"], path+".payload", 10000)
	if issue != nil {
		return issue
	}
	if len(values) == 0 {
		return mihomoIssue("INVALID_MIHOMO_LIST", path+".payload")
	}
	set.SourceKind = "manual"
	for i, raw := range values {
		path := indexedPath(path+".payload", i)
		var atom resources.RuleAtom
		switch kind {
		case "mixed":
			atoms, err := resources.ParseRuleFile(raw)
			if err != nil || len(atoms) != 1 || strings.ContainsAny(raw, "\r\n") {
				return mihomoIssue("UNSUPPORTED_MIHOMO_RULE", path)
			}
			atom = atoms[0]
		case "domain":
			atom = mihomoDomainAtom(raw)
		case "ip":
			atom = resources.RuleAtom{Kind: "cidr", Value: raw}
		}
		if !resources.ValidRuleAtom(atom) {
			return mihomoIssue("UNSUPPORTED_MIHOMO_RULE", path)
		}
		set.Atoms = append(set.Atoms, atom)
	}
	return nil
}

func (doc *mihomoDocument) routes(node *yaml.Node) *MihomoIssue {
	values, issue := optionalMihomoList(node, "rules", 1000)
	if issue != nil {
		return issue
	}
	if len(values) == 0 {
		return mihomoIssue("MIHOMO_RULES_REQUIRED", "rules")
	}
	for index, raw := range values {
		path := indexedPath("rules", index)
		parts := strings.Split(raw, ",")
		for i := range parts {
			parts[i] = strings.TrimSpace(parts[i])
		}
		final := parts[0] == "MATCH"
		if final != (index == len(values)-1) {
			return mihomoIssue("MIHOMO_FINAL_RULE_REQUIRED", path)
		}
		conditionFields := 2
		if final {
			conditionFields = 1
		}
		if len(parts) < conditionFields+1 || len(parts) > conditionFields+2 || (final && len(parts) != 2) {
			return mihomoIssue("UNSUPPORTED_MIHOMO_RULE", path)
		}
		options := parts[conditionFields+1:]
		outbound, issue := doc.outbound(parts[conditionFields], path+".outbound")
		if issue != nil {
			return issue
		}
		id := indexedPath("rule", index)
		rule := resources.RoutingRule{
			ID:           id,
			Name:         parts[0],
			Outbound:     outbound,
			OutboundHint: resources.OutboundHintForRef(outbound),
			Final:        final,
		}
		key := "route:" + strings.Join(parts[:conditionFields], ",")
		if !final {
			setID, issue := doc.routeCondition(parts[0], parts[1], options, key, path)
			if issue != nil {
				return issue
			}
			rule.RuleSetIDs = []string{setID}
		}
		doc.draft.Bindings[id] = key
		doc.draft.CategoryBindings[id] = outbound
		doc.draft.Routing = append(doc.draft.Routing, rule)
	}
	return nil
}

func (doc *mihomoDocument) routeCondition(kind, value string, options []string, key, path string) (string, *MihomoIssue) {
	if kind == "RULE-SET" {
		set, ok := doc.ruleSets[value]
		if !ok {
			return "", mihomoIssue("INVALID_REFERENCE", path+".rule-set")
		}
		if !equivalentRuleOptions(options, set.Remote != nil && set.Remote.MatchKind != "domain" || hasCIDR(set.Atoms)) {
			return "", mihomoIssue("UNSUPPORTED_MIHOMO_RULE_OPTIONS", path)
		}
		return set.ID, nil
	}
	if !equivalentRuleOptions(options, kind == "IP-CIDR" || kind == "IP-CIDR6" || kind == "GEOIP") {
		return "", mihomoIssue("UNSUPPORTED_MIHOMO_RULE_OPTIONS", path)
	}
	if kind == "GEOSITE" || kind == "GEOIP" {
		if !resources.ValidGeoCode(value) {
			return "", mihomoIssue("UNSUPPORTED_MIHOMO_RULE", path)
		}
		return doc.addRuleSet(resources.RuleSet{
			Name: kind + "," + value, SourceKind: "geo", Geo: &resources.GeoRule{Kind: strings.ToLower(kind), Code: value},
		}, key), nil
	}
	atoms, err := resources.ParseRuleFile(kind + "," + value)
	if err != nil || len(atoms) != 1 {
		return "", mihomoIssue("UNSUPPORTED_MIHOMO_RULE", path)
	}
	return doc.addRuleSet(resources.RuleSet{Name: kind, SourceKind: "manual", Atoms: atoms}, key), nil
}

func (doc *mihomoDocument) addRuleSet(set resources.RuleSet, key string) string {
	set.ID = indexedPath("rule-set", len(doc.draft.RuleSets))
	doc.draft.RuleSets = append(doc.draft.RuleSets, set)
	doc.draft.Bindings[set.ID] = "set:" + key
	return set.ID
}

func hasCIDR(atoms []resources.RuleAtom) bool {
	for _, atom := range atoms {
		if atom.Kind == "cidr" {
			return true
		}
	}
	return false
}

func equivalentRuleOptions(options []string, noResolve bool) bool {
	if noResolve {
		return len(options) == 1 && options[0] == "no-resolve"
	}
	return len(options) == 0
}

func fieldText(fields map[string]*yaml.Node, field string) string {
	value, _ := mihomoString(fields[field])
	return value
}

func mihomoDomainAtom(text string) resources.RuleAtom {
	if suffix, ok := strings.CutPrefix(text, "+."); ok {
		return resources.RuleAtom{Kind: "suffix", Value: strings.ToLower(suffix)}
	}
	return resources.RuleAtom{Kind: "domain", Value: strings.ToLower(text)}
}
