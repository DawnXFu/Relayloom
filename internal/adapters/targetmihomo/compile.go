package targetmihomo

import (
	"errors"
	"net/netip"
	"net/url"
	"strings"

	"go.yaml.in/yaml/v3"
	"relayloom/internal/application/generation"
	"relayloom/internal/domain/resources"
	"relayloom/internal/domain/source"
)

func Compatible(c source.Connection) bool {
	switch c.Protocol {
	case "ss":
		return c.TLS == nil && c.Transport == (source.Transport{}) && c.Cipher != "" && c.Flow == "" && c.Obfs == "" && c.ObfsSecret == ""
	default:
		return false
	}
}

func Compile(snapshot generation.FullSnapshot) ([]byte, []generation.Diagnostic, error) {
	if snapshot.Target.Format != "mihomo" || len(snapshot.Routes) == 0 || !snapshot.Routes[len(snapshot.Routes)-1].Final {
		return nil, nil, errors.New("invalid Mihomo snapshot")
	}
	issues := []generation.Diagnostic{}
	report := func(code, id, field string) {
		issues = append(issues, generation.Diagnostic{Code: code, SubjectID: id, TargetID: snapshot.Target.ID, Field: field})
	}
	proxies := make([]map[string]any, 0, len(snapshot.Nodes))
	for _, item := range snapshot.Nodes {
		connection := item.Definition.Connection
		if !Compatible(connection) {
			report("TARGET_INCOMPATIBLE", item.Definition.ID, "scope")
			continue
		}
		proxy := map[string]any{"name": "node-" + item.NodeID, "type": "ss", "server": connection.Server, "port": connection.Port, "cipher": connection.Cipher, "password": connection.Credential}
		if connection.UDP != nil {
			proxy["udp"] = *connection.UDP
		}
		proxies = append(proxies, proxy)
	}
	groups := make([]map[string]any, 0, len(snapshot.Groups))
	for _, group := range snapshot.Groups {
		members := group.Members
		if group.Mode == "fixed" && group.Selected != nil {
			members = []resources.Ref{*group.Selected}
		} else if group.Mode != "select" {
			report("TARGET_GROUP_MODE_UNVERIFIED", group.ID, "scope")
			continue
		}
		tags := make([]string, 0, len(members))
		for _, member := range members {
			tags = append(tags, generation.OutboundTag(member))
		}
		groups = append(groups, map[string]any{"name": "group-" + group.ID, "type": "select", "proxies": tags})
	}
	rules := []string{}
	for _, route := range snapshot.Routes {
		outbound := generation.OutboundTag(route.Outbound)
		if route.Final {
			rules = append(rules, "MATCH,"+outbound)
			continue
		}
		for _, remote := range route.Remote {
			report("REMOTE_RULE_BOOTSTRAP_UNVERIFIED", remote.ID, "rules")
		}
		for _, atom := range route.Atoms {
			kind := map[string]string{"domain": "DOMAIN", "suffix": "DOMAIN-SUFFIX", "keyword": "DOMAIN-KEYWORD", "cidr": "IP-CIDR"}[atom.Kind]
			if kind == "" {
				report("TARGET_RULE_INCOMPATIBLE", route.ID, "rules")
				continue
			}
			if atom.Kind == "cidr" {
				prefix, err := netip.ParsePrefix(atom.Value)
				if err != nil {
					report("TARGET_RULE_INCOMPATIBLE", route.ID, "rules")
					continue
				}
				if prefix.Addr().Is6() {
					kind = "IP-CIDR6"
				}
			}
			rules = append(rules, kind+","+atom.Value+","+outbound)
		}
	}
	config := map[string]any{"mode": "rule", "bind-address": "127.0.0.1", "allow-lan": false, "mixed-port": 7890, "proxies": proxies, "proxy-groups": groups, "rules": rules}
	if len(snapshot.Resolvers) > 0 {
		if len(snapshot.DNSMatches) > 1 {
			report("DNS_MATCH_ORDER_UNVERIFIED", snapshot.DefaultResolverID, "dnsPolicyId")
		}
		endpoints := make(map[string]string)
		for _, resolver := range snapshot.Resolvers {
			address, err := url.Parse(resolver.Protocol + "://" + resolver.Address)
			if err != nil || resolver.BootstrapID != "" || resolver.Outbound.ID == "REJECT" {
				report("TARGET_DNS_INCOMPATIBLE", resolver.ID, "dnsPolicyId")
				continue
			}
			if _, err := netip.ParseAddr(address.Hostname()); err != nil {
				report("DNS_BOOTSTRAP_UNVERIFIED", resolver.ID, "dnsPolicyId")
				continue
			}
			endpoints[resolver.ID] = address.String() + "#" + generation.OutboundTag(resolver.Outbound)
		}
		policy := map[string]string{}
		for _, match := range snapshot.DNSMatches {
			for _, remote := range match.Remote {
				report("TARGET_DNS_INCOMPATIBLE", remote.ID, "dnsPolicyId")
			}
			for _, atom := range match.Atoms {
				key := atom.Value
				switch atom.Kind {
				case "suffix":
					key = "+." + strings.TrimPrefix(key, ".")
				case "domain":
				default:
					report("TARGET_DNS_INCOMPATIBLE", match.ResolverID, "dnsPolicyId")
					continue
				}
				policy[key] = endpoints[match.ResolverID]
			}
		}
		if endpoints[snapshot.DefaultResolverID] == "" {
			report("TARGET_DNS_INCOMPATIBLE", snapshot.DefaultResolverID, "dnsPolicyId")
		}
		config["dns"] = map[string]any{"enable": true, "enhanced-mode": "redir-host", "use-hosts": false, "use-system-hosts": false, "nameserver": []string{endpoints[snapshot.DefaultResolverID]}, "nameserver-policy": policy}
	}
	if len(issues) > 0 {
		return nil, issues, nil
	}
	data, err := yaml.Marshal(config)
	return data, issues, err
}
