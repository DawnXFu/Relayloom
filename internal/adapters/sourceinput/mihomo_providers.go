package sourceinput

import (
	"bytes"
	"context"
	"strings"

	"go.yaml.in/yaml/v3"
	"relayloom/internal/adapters/targetconfig"
)

type mihomoProvider struct {
	source MihomoSource
	path   string
	groups []string
}

func (doc *mihomoDocument) providers(ctx context.Context, node *yaml.Node, fetch MihomoFetch, reuse func(upstreamKey string) ([]byte, bool)) *MihomoIssue {
	if node != nil && node.Kind != yaml.MappingNode {
		return mihomoIssue("INVALID_MIHOMO_MAPPING", "proxy-providers")
	}
	var entries []mihomoProvider
	seen := make(map[string]bool)
	if node != nil {
		for i := 0; i < len(node.Content); i += 2 {
			name := node.Content[i].Value
			path := indexedPath("proxy-providers", i/2)
			groups := doc.providerUse[name]
			if len(groups) == 0 {
				doc.draft.Issues = append(doc.draft.Issues, MihomoIssue{Code: "MIHOMO_UNUSED_PROVIDER", Path: path, Provider: path})
				continue
			}
			if !validMihomoName(name) {
				return providerIssue(mihomoIssue("INVALID_MIHOMO_NAME", path), path, groups)
			}
			for _, group := range doc.draft.Groups {
				if group.Name == name {
					return providerIssue(mihomoIssue("AMBIGUOUS_MIHOMO_REFERENCE", path), path, groups)
				}
			}
			if len(entries) == 64 {
				return providerIssue(mihomoIssue("MIHOMO_PROVIDER_LIMIT", path), path, groups)
			}
			profile, refreshSeconds, issue := mihomoProviderProfile(node.Content[i+1], path)
			if issue != nil {
				return providerIssue(issue, path, groups)
			}
			seen[name] = true
			entries = append(entries, mihomoProvider{path: path, groups: groups, source: MihomoSource{
				ID: "source:provider:" + name, UpstreamKey: "provider:" + name, Name: name,
				Profile: profile, RefreshSeconds: refreshSeconds,
			}})
		}
	}
	for i := range doc.draft.Groups {
		group := doc.draft.Groups[i]
		for _, member := range group.Members {
			if member.Kind != "source" {
				continue
			}
			name := strings.TrimPrefix(member.ID, "source:provider:")
			if !seen[name] {
				groups := doc.providerUse[name]
				return providerIssue(mihomoIssue("INVALID_REFERENCE", groups[0]+".use"), "proxy-providers", groups)
			}
		}
	}
	total := 0
	for _, entry := range entries {
		var raw []byte
		var reused bool
		if reuse != nil {
			raw, reused = reuse(entry.source.UpstreamKey)
		}
		if !reused {
			if fetch == nil {
				return providerIssue(mihomoIssue("MIHOMO_PROVIDER_FETCH_REQUIRED", entry.path), entry.path, entry.groups)
			}
			var code string
			raw, code = fetch(ctx, entry.source.Profile)
			if code != "" {
				return providerIssue(mihomoIssue(code, entry.path+".url"), entry.path, entry.groups)
			}
		}
		total += len(raw)
		if total > 4*MaxInputBytes {
			return providerIssue(mihomoIssue("INPUT_LIMIT", entry.path), entry.path, entry.groups)
		}
		nodes, issue := ParseMihomoProvider(raw)
		if issue != nil {
			issue.Path = entry.path + ".body." + issue.Path
			return providerIssue(issue, entry.path, entry.groups)
		}
		if doc.nodeCount+len(nodes) > maxRecords {
			return providerIssue(mihomoIssue("RECORD_LIMIT", entry.path), entry.path, entry.groups)
		}
		for i := range nodes {
			nodes[i].ID = indexedPath("node", doc.nodeCount+i)
		}
		doc.nodeCount += len(nodes)
		entry.source.Nodes, entry.source.Raw = nodes, bytes.Clone(raw)
		doc.draft.Sources = append(doc.draft.Sources, entry.source)
	}
	return nil
}

func providerIssue(issue *MihomoIssue, path string, groups []string) *MihomoIssue {
	issue.Provider, issue.Groups = path, groups
	return issue
}

func mihomoProviderProfile(item *yaml.Node, path string) (RequestProfile, int, *MihomoIssue) {
	fields, issue := mihomoFields(item, path, "type", "url", "path", "interval", "proxy", "size-limit", "header", "health-check")
	if issue != nil {
		return RequestProfile{}, 0, issue
	}
	if kind, _ := mihomoString(fields["type"]); kind != "http" {
		return RequestProfile{}, 0, mihomoIssue("UNSUPPORTED_PROXY_PROVIDER_TYPE", path+".type")
	}
	url, _ := mihomoString(fields["url"])
	profile := RequestProfile{URL: url}
	if !ValidRequestProfile(profile) {
		return RequestProfile{}, 0, mihomoIssue("INVALID_REQUEST_PROFILE", path+".url")
	}
	if cachePath := fields["path"]; cachePath != nil {
		if _, ok := mihomoString(cachePath); !ok {
			return RequestProfile{}, 0, mihomoIssue("INVALID_MIHOMO_VALUE", path+".path")
		}
	}
	if proxy := fields["proxy"]; proxy != nil {
		if value, ok := mihomoString(proxy); !ok || (value != "" && value != "DIRECT") {
			return RequestProfile{}, 0, mihomoIssue("UNSUPPORTED_MIHOMO_FIELD", path+".proxy")
		}
	}
	if limit := fields["size-limit"]; limit != nil {
		if value, ok := mihomoInteger(limit); !ok || value != 0 {
			return RequestProfile{}, 0, mihomoIssue("UNSUPPORTED_MIHOMO_FIELD", path+".size-limit")
		}
	}
	interval := 0
	if field := fields["interval"]; field != nil {
		var ok bool
		interval, ok = mihomoInteger(field)
		if !ok || interval < 0 || interval > 2147483647 {
			return RequestProfile{}, 0, mihomoIssue("INVALID_MIHOMO_VALUE", path+".interval")
		}
	}
	if headers := fields["header"]; headers != nil {
		if issue := mihomoRequestHeaders(headers, path+".header", &profile); issue != nil {
			return RequestProfile{}, 0, issue
		}
	}
	if check := fields["health-check"]; check != nil {
		fields, issue := mihomoFields(check, path+".health-check", "enable", "url", "interval", "timeout", "lazy", "expected-status")
		if issue != nil {
			return RequestProfile{}, 0, issue
		}
		if enabled := fields["enable"]; enabled != nil {
			if value, ok := mihomoBoolean(enabled); !ok || value {
				return RequestProfile{}, 0, mihomoIssue("UNSUPPORTED_MIHOMO_FIELD", path+".health-check.enable")
			}
		}
	}
	return profile, interval, nil
}

func mihomoRequestHeaders(headers *yaml.Node, path string, profile *RequestProfile) *MihomoIssue {
	if headers.Kind != yaml.MappingNode {
		return mihomoIssue("INVALID_MIHOMO_MAPPING", path)
	}
	seen := make(map[string]bool)
	for i := 0; i < len(headers.Content); i += 2 {
		name := strings.ToLower(headers.Content[i].Value)
		fieldPath := indexedPath(path, i/2)
		values, issue := optionalMihomoList(headers.Content[i+1], fieldPath, 1)
		if issue != nil {
			return issue
		}
		if len(values) != 1 || seen[name] {
			return mihomoIssue("INVALID_REQUEST_PROFILE", fieldPath)
		}
		seen[name] = true
		switch name {
		case "authorization":
			profile.Authorization = values[0]
		case "user-agent":
			profile.UserAgent = values[0]
		case "accept":
			profile.Accept = values[0]
		default:
			return mihomoIssue("UNSUPPORTED_MIHOMO_FIELD", fieldPath)
		}
		if !ValidRequestProfile(*profile) {
			return mihomoIssue("INVALID_REQUEST_PROFILE", fieldPath)
		}
	}
	return nil
}

func validateProbe(fields map[string]*yaml.Node, path string) *MihomoIssue {
	if field := fields["use"]; field != nil {
		if field.Kind != yaml.SequenceNode || len(field.Content) != 0 {
			return mihomoIssue("UNSUPPORTED_MIHOMO_FIELD", path+".use")
		}
	}
	if field := fields["url"]; field != nil && fieldText(fields, "url") != targetconfig.ProbeURL {
		return mihomoIssue("UNSUPPORTED_MIHOMO_FIELD", path+".url")
	}
	if field := fields["interval"]; field != nil {
		if interval, ok := mihomoInteger(field); !ok || (interval != 0 && interval != targetconfig.ProbeIntervalSeconds) {
			return mihomoIssue("UNSUPPORTED_MIHOMO_FIELD", path+".interval")
		}
	}
	if tolerance, _ := mihomoInteger(fields["tolerance"]); tolerance != targetconfig.ProbeToleranceMS {
		return mihomoIssue("UNSUPPORTED_MIHOMO_FIELD", path+".tolerance")
	}
	return nil
}
