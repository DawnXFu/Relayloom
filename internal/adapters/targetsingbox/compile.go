package targetsingbox

import (
	"encoding/json"
	"errors"
	"net/netip"
	"net/url"
	"strconv"
	"strings"

	"relayloom/internal/application/generation"
	"relayloom/internal/domain/resources"
	"relayloom/internal/domain/source"
)

func Compatible(c source.Connection) bool {
	return c.Protocol == "ss" && c.TLS == nil && c.Transport == (source.Transport{}) && c.Cipher != "" && c.Flow == "" && c.Obfs == "" && c.ObfsSecret == ""
}

func Compile(snapshot generation.FullSnapshot) ([]byte, []generation.Diagnostic, error) {
	if snapshot.Target.Format != "singbox" || len(snapshot.Routes) == 0 || !snapshot.Routes[len(snapshot.Routes)-1].Final {
		return nil, nil, errors.New("invalid sing-box snapshot")
	}
	issues := []generation.Diagnostic{}
	report := func(code, id, field string) {
		issues = append(issues, generation.Diagnostic{Code: code, SubjectID: id, TargetID: snapshot.Target.ID, Field: field})
	}
	outbounds := []map[string]any{{"type": "direct", "tag": "DIRECT"}}
	for _, node := range snapshot.Nodes {
		c := node.Definition.Connection
		if !Compatible(c) {
			report("TARGET_INCOMPATIBLE", node.Definition.ID, "scope")
			continue
		}
		outbound := map[string]any{"type": "shadowsocks", "tag": "node-" + node.NodeID, "server": c.Server, "server_port": c.Port, "method": c.Cipher, "password": c.Credential}
		if c.UDP != nil && !*c.UDP {
			outbound["network"] = "tcp"
		}
		outbounds = append(outbounds, outbound)
	}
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
			if member.ID == "REJECT" {
				report("TARGET_GROUP_MEMBER_INCOMPATIBLE", group.ID, "scope")
				continue
			}
			tags = append(tags, generation.OutboundTag(member))
		}
		outbounds = append(outbounds, map[string]any{"type": "selector", "tag": "group-" + group.ID, "outbounds": tags})
	}
	rules := []map[string]any{{"action": "sniff"}}
	if len(snapshot.Resolvers) > 0 {
		rules = append(rules, map[string]any{"protocol": "dns", "action": "hijack-dns"})
	}
	for _, route := range snapshot.Routes {
		action := map[string]any{"action": "route", "outbound": generation.OutboundTag(route.Outbound)}
		if route.Outbound.ID == "REJECT" {
			action = map[string]any{"action": "reject"}
		}
		if route.Final {
			rules = append(rules, action)
			continue
		}
		for _, remote := range route.Remote {
			report("REMOTE_RULE_BOOTSTRAP_UNVERIFIED", remote.ID, "rules")
		}
		for _, atom := range route.Atoms {
			field := ruleField(atom.Kind)
			if field == "" {
				report("TARGET_RULE_INCOMPATIBLE", route.ID, "rules")
				continue
			}
			rule := map[string]any{field: []string{atom.Value}}
			for key, value := range action {
				rule[key] = value
			}
			rules = append(rules, rule)
		}
	}
	config := map[string]any{"inbounds": []map[string]any{{"type": "mixed", "tag": "local", "listen": "127.0.0.1", "listen_port": 7891}}, "outbounds": outbounds, "route": map[string]any{"rules": rules}}
	if len(snapshot.Resolvers) > 0 {
		servers := make([]map[string]any, 0, len(snapshot.Resolvers))
		for _, resolver := range snapshot.Resolvers {
			address, err := url.Parse(resolver.Protocol + "://" + resolver.Address)
			if err != nil || resolver.Outbound.ID == "REJECT" {
				report("TARGET_DNS_INCOMPATIBLE", resolver.ID, "dnsPolicyId")
				continue
			}
			server := map[string]any{"type": resolver.Protocol, "tag": resolver.ID, "server": address.Hostname()}
			if port := address.Port(); port != "" {
				number, _ := strconv.Atoi(port)
				server["server_port"] = number
			}
			if resolver.Protocol == "https" && address.Path != "" {
				server["path"] = address.Path
			}
			if resolver.Outbound.ID != "DIRECT" {
				server["detour"] = generation.OutboundTag(resolver.Outbound)
			}
			if _, err := netip.ParseAddr(address.Hostname()); err != nil {
				if resolver.BootstrapID == "" || resolver.Outbound.ID != "DIRECT" {
					report("DNS_BOOTSTRAP_UNVERIFIED", resolver.ID, "dnsPolicyId")
					continue
				}
				server["domain_resolver"] = resolver.BootstrapID
			}
			servers = append(servers, server)
		}
		dnsRules := []map[string]any{}
		for _, match := range snapshot.DNSMatches {
			for _, remote := range match.Remote {
				report("TARGET_DNS_INCOMPATIBLE", remote.ID, "dnsPolicyId")
			}
			for _, atom := range match.Atoms {
				field := ruleField(atom.Kind)
				if field == "" || field == "ip_cidr" {
					report("TARGET_DNS_INCOMPATIBLE", match.ResolverID, "dnsPolicyId")
					continue
				}
				dnsRules = append(dnsRules, map[string]any{field: []string{strings.TrimPrefix(atom.Value, ".")}, "action": "route", "server": match.ResolverID})
			}
		}
		config["dns"] = map[string]any{"servers": servers, "rules": dnsRules, "final": snapshot.DefaultResolverID}
	}
	if len(issues) > 0 {
		return nil, issues, nil
	}
	data, err := json.MarshalIndent(config, "", "  ")
	return data, issues, err
}

func ruleField(kind string) string {
	return map[string]string{"domain": "domain", "suffix": "domain_suffix", "keyword": "domain_keyword", "cidr": "ip_cidr"}[kind]
}
