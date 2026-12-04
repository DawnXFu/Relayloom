package sourceinput

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"unicode"

	"go.yaml.in/yaml/v3"
	"relayloom/internal/domain/resources"
)

type mihomoDocument struct {
	draft       MihomoDraft
	outbounds   map[string][]resources.Ref
	providerUse map[string][]string
	ruleSets    map[string]resources.RuleSet
	nodeCount   int
}

func ImportMihomo(ctx context.Context, raw []byte, fetch MihomoFetch) (MihomoDraft, *MihomoIssue) {
	return ImportMihomoWithProviders(ctx, raw, fetch, nil)
}

// ImportMihomoWithProviders can reuse a committed provider snapshot when its
// management was taken over locally. The new declaration is still validated.
func ImportMihomoWithProviders(ctx context.Context, raw []byte, fetch MihomoFetch, reuse func(upstreamKey string) ([]byte, bool)) (MihomoDraft, *MihomoIssue) {
	root, issue := parseMihomoDocument(raw)
	if issue != nil {
		return MihomoDraft{}, issue
	}
	doc := mihomoDocument{
		draft: MihomoDraft{
			CategoryBindings:         make(map[string]resources.Ref),
			ResolverOutboundBindings: make(map[string]resources.Ref),
			Bindings:                 make(map[string]string),
		},
		outbounds: map[string][]resources.Ref{
			"DIRECT": {{Kind: "builtin", ID: "DIRECT"}},
			"REJECT": {{Kind: "builtin", ID: "REJECT"}},
		},
		providerUse: make(map[string][]string),
		ruleSets:    make(map[string]resources.RuleSet),
	}
	fields, issue := doc.fields(root)
	if issue != nil {
		return MihomoDraft{}, issue
	}
	if issue := doc.inline(fields["proxies"]); issue != nil {
		return MihomoDraft{}, issue
	}
	if issue := doc.groups(fields["proxy-groups"]); issue != nil {
		return MihomoDraft{}, issue
	}
	if issue := doc.policies(fields); issue != nil {
		return MihomoDraft{}, issue
	}
	if issue := doc.providers(ctx, fields["proxy-providers"], fetch, reuse); issue != nil {
		return MihomoDraft{}, issue
	}
	if issue := doc.validate(); issue != nil {
		return MihomoDraft{}, issue
	}
	return doc.draft, nil
}

func (doc *mihomoDocument) fields(root *yaml.Node) (map[string]*yaml.Node, *MihomoIssue) {
	fields := make(map[string]*yaml.Node)
	for i := 0; i < len(root.Content); i += 2 {
		key, value := root.Content[i].Value, root.Content[i+1]
		switch key {
		case "proxies", "proxy-providers", "proxy-groups", "rule-providers", "rules", "dns":
			fields[key] = value
		case "mode":
			if mode, _ := mihomoString(value); !strings.EqualFold(mode, "rule") {
				return nil, mihomoIssue("UNSUPPORTED_MIHOMO_FIELD", "mode")
			}
		case "hosts", "sub-rules", "geox-url", "geodata-mode", "geo-auto-update", "geo-update-interval", "geodata-loader", "sniffer", "routing-mark", "interface-name":
			return nil, mihomoIssue("UNSUPPORTED_MIHOMO_FIELD", key)
		default:
			// Client runtime options are outside the configuration graph. The
			// sealed upstream document keeps them available for inspection.
			doc.draft.Issues = append(doc.draft.Issues, MihomoIssue{Code: "MIHOMO_TOP_LEVEL_FIELD_RETAINED", Path: indexedPath("$", i/2)})
		}
	}
	return fields, nil
}

func (doc *mihomoDocument) inline(field *yaml.Node) *MihomoIssue {
	if field == nil {
		return nil
	}
	nodes, issue := parseMihomoProxies(field, "proxies")
	if issue != nil {
		return issue
	}
	if len(nodes) == 0 {
		return nil
	}
	for _, node := range nodes {
		name := node.Record.Name
		if isReservedOutbound(name) {
			return mihomoIssue("AMBIGUOUS_MIHOMO_REFERENCE", indexedPath("proxies", node.Record.Index-1)+".name")
		}
		doc.outbounds[name] = append(doc.outbounds[name], resources.Ref{Kind: "node", ID: node.ID})
	}
	inline, err := yaml.Marshal(map[string]*yaml.Node{"proxies": field})
	if err != nil {
		return mihomoIssue("INVALID_NODE_LIST", "proxies")
	}
	doc.nodeCount = len(nodes)
	doc.draft.Sources = append(doc.draft.Sources, MihomoSource{
		ID: "source:inline", UpstreamKey: "inline", Name: "Inline proxies", Raw: inline, Nodes: nodes,
	})
	return nil
}

func (doc *mihomoDocument) groups(items *yaml.Node) *MihomoIssue {
	if items == nil {
		return nil
	}
	if items.Kind != yaml.SequenceNode || len(items.Content) > 1000 {
		return mihomoIssue("INVALID_PROXY_GROUPS", "proxy-groups")
	}
	declarations := make([]map[string]*yaml.Node, 0, len(items.Content))
	for index, item := range items.Content {
		path := indexedPath("proxy-groups", index)
		fields, issue := mihomoFields(item, path, "name", "type", "proxies", "use", "url", "interval", "tolerance", "empty-fallback")
		if issue != nil {
			return issue
		}
		name, ok := mihomoString(fields["name"])
		if !ok || !validMihomoName(name) {
			return mihomoIssue("INVALID_MIHOMO_NAME", path+".name")
		}
		if isReservedOutbound(name) || len(doc.outbounds[name]) != 0 {
			return mihomoIssue("AMBIGUOUS_MIHOMO_REFERENCE", path+".name")
		}
		groupID := indexedPath("group", index)
		doc.outbounds[name] = []resources.Ref{{Kind: "group", ID: groupID}}
		doc.draft.Groups = append(doc.draft.Groups, resources.Group{ID: groupID, Name: name})
		doc.draft.Bindings[groupID] = "group:" + name
		declarations = append(declarations, fields)
	}
	for index, fields := range declarations {
		path := indexedPath("proxy-groups", index)
		group := &doc.draft.Groups[index]
		groupType, _ := mihomoString(fields["type"])
		switch groupType {
		case "select":
			group.Mode = "select"
			for _, field := range []string{"url", "interval", "tolerance"} {
				if fields[field] != nil {
					return mihomoIssue("UNSUPPORTED_MIHOMO_FIELD", path+"."+field)
				}
			}
		case "url-test":
			group.Mode = "urltest"
			if issue := validateProbe(fields, path); issue != nil {
				return issue
			}
		default:
			return mihomoIssue("UNSUPPORTED_PROXY_GROUP_TYPE", path+".type")
		}
		if fallback := fields["empty-fallback"]; fallback != nil && fallback.Value != "REJECT" {
			return mihomoIssue("UNSUPPORTED_MIHOMO_FIELD", path+".empty-fallback")
		}
		for _, field := range []string{"proxies", "use"} {
			values, issue := optionalMihomoList(fields[field], path+"."+field, 1000)
			if issue != nil {
				return issue
			}
			for i, name := range values {
				memberPath := indexedPath(path+"."+field, i)
				ref := resources.Ref{Kind: "source", ID: "source:provider:" + name}
				if field == "proxies" {
					ref, issue = doc.outbound(name, memberPath)
					if issue != nil {
						return issue
					}
				} else {
					doc.providerUse[name] = append(doc.providerUse[name], path)
				}
				if slices.Contains(group.Members, ref) {
					return mihomoIssue("DUPLICATE_MIHOMO_MEMBER", memberPath)
				}
				group.Members = append(group.Members, ref)
			}
		}
		if len(group.Members) == 0 {
			return mihomoIssue("EMPTY_GROUP", path)
		}
	}
	return nil
}

func (doc *mihomoDocument) outbound(name, path string) (resources.Ref, *MihomoIssue) {
	choices := doc.outbounds[name]
	if len(choices) == 1 {
		return choices[0], nil
	}
	code := "INVALID_REFERENCE"
	if len(choices) > 1 {
		code = "AMBIGUOUS_MIHOMO_REFERENCE"
	} else if isReservedOutbound(name) {
		code = "UNSUPPORTED_MIHOMO_OUTBOUND"
	}
	return resources.Ref{}, mihomoIssue(code, path)
}

func (doc *mihomoDocument) validate() *MihomoIssue {
	catalog := resources.WorkspaceCatalog{Identities: make(map[string]resources.Identity), SourceNodes: make(map[string][]string)}
	var scope []resources.Ref
	for _, item := range doc.draft.Sources {
		catalog.Identities[item.ID] = resources.Identity{Kind: "source"}
		scope = append(scope, resources.Ref{Kind: "source", ID: item.ID})
		for _, node := range item.Nodes {
			catalog.Identities[node.ID] = resources.Identity{Kind: "proxy_node", Owner: item.ID}
			catalog.SourceNodes[item.ID] = append(catalog.SourceNodes[item.ID], node.ID)
		}
	}
	if result := resources.ValidateEmbeddedGroups(catalog, doc.draft.Groups, resources.GroupOptions{}); !result.OK() {
		issue, _ := result.First()
		return mihomoIssue(issue.Code, mihomoGroupPath(issue.Path))
	}
	ruleSetMap := make(map[string]resources.RuleSet, len(doc.draft.RuleSets))
	for _, set := range doc.draft.RuleSets {
		if set.ID == "" || ruleSetMap[set.ID].ID != "" {
			return mihomoIssue("INVALID_INPUT", "$")
		}
		if code := resources.ValidateRuleSet(set).Code(); code != "" && code != "INVALID_BINDING" {
			return mihomoIssue(code, "$")
		}
		ruleSetMap[set.ID] = set
	}
	rp := resources.RoutingPolicy{
		Name:              "Mihomo routing",
		Mode:              resources.PolicyFollow,
		Origin:            &resources.PolicyOrigin{SourceConfigID: "draft"},
		SubscriptionRules: doc.draft.Routing,
	}
	if code := resources.ValidateRoutingPolicy(rp, ruleSetMap, resources.RoutingPolicyOptions{}).Code(); code != "" {
		return mihomoIssue(code, "rules")
	}
	if doc.draft.DNS.Enabled {
		if code := resources.ValidateDNSDefinition(doc.draft.DNS, ruleSetMap, resources.DNSDefinitionOptions{}).Code(); code != "" {
			return mihomoIssue(code, "dns")
		}
	}
	configuration := resources.Configuration{
		Name:                     "Mihomo import",
		Scope:                    scope,
		Groups:                   doc.draft.Groups,
		CategoryBindings:         doc.draft.CategoryBindings,
		ResolverOutboundBindings: doc.draft.ResolverOutboundBindings,
	}
	if code := resources.ValidateConfiguration(catalog, configuration, resources.ConfigurationOptions{}).Code(); code != "" {
		// Empty sources can legitimately be committed by a subsequent
		// refresh. Scope/dispatch applies the effective dependency checks.
		if code == "INVALID_BINDING" {
			return nil
		}
		return mihomoIssue(code, "$")
	}
	return nil
}

// mihomoGroupPath maps a domain path such as "groups[2].members[1]" onto the
// mihomo document's path ("proxy-groups[2]"); the group index is what the
// import error points at.
func mihomoGroupPath(domainPath string) string {
	start := strings.Index(domainPath, "groups[")
	if start < 0 {
		return "proxy-groups"
	}
	end := strings.Index(domainPath[start:], "]")
	if end < 0 {
		return "proxy-groups"
	}
	return "proxy-groups" + domainPath[start+len("groups"):start+end+1]
}

func isReservedOutbound(name string) bool {
	return slices.Contains([]string{"DIRECT", "REJECT", "REJECT-DROP", "PASS", "COMPATIBLE", "GLOBAL"}, name)
}

func validMihomoName(value string) bool {
	return value != "" && len(value) <= 160 && strings.TrimSpace(value) == value && !strings.ContainsFunc(value, unicode.IsControl)
}

func mihomoString(value *yaml.Node) (string, bool) {
	if value == nil || value.Kind != yaml.ScalarNode || value.Tag != "!!str" {
		return "", false
	}
	return value.Value, true
}

func mihomoInteger(value *yaml.Node) (int, bool) {
	var parsed int
	if value == nil || value.Tag != "!!int" || value.Decode(&parsed) != nil {
		return 0, false
	}
	return parsed, true
}

func mihomoBoolean(value *yaml.Node) (bool, bool) {
	var parsed bool
	if value == nil || value.Tag != "!!bool" || value.Decode(&parsed) != nil {
		return false, false
	}
	return parsed, true
}

func mihomoFields(item *yaml.Node, path string, allowed ...string) (map[string]*yaml.Node, *MihomoIssue) {
	if item == nil || item.Kind != yaml.MappingNode {
		return nil, mihomoIssue("INVALID_MIHOMO_MAPPING", path)
	}
	fields := make(map[string]*yaml.Node, len(item.Content)/2)
	for i := 0; i < len(item.Content); i += 2 {
		name := item.Content[i].Value
		if allowed != nil && !slices.Contains(allowed, name) {
			field := fmt.Sprintf("%s.field[%d]", path, i/2)
			if safeFieldName(name) {
				field = path + "." + name
			}
			return nil, mihomoIssue("UNSUPPORTED_MIHOMO_FIELD", field)
		}
		fields[name] = item.Content[i+1]
	}
	return fields, nil
}

func safeFieldName(name string) bool {
	return name != "" && len(name) <= 40 && !strings.ContainsFunc(name, func(c rune) bool {
		return !(c >= 'a' && c <= 'z' || c == '-')
	})
}

func optionalMihomoList(node *yaml.Node, path string, limit int) ([]string, *MihomoIssue) {
	if node == nil {
		return nil, nil
	}
	if node.Kind != yaml.SequenceNode || len(node.Content) > limit {
		return nil, mihomoIssue("INVALID_MIHOMO_LIST", path)
	}
	values := make([]string, 0, len(node.Content))
	for index, item := range node.Content {
		value, ok := mihomoString(item)
		if !ok || value == "" {
			return nil, mihomoIssue("INVALID_MIHOMO_VALUE", indexedPath(path, index))
		}
		values = append(values, value)
	}
	return values, nil
}
