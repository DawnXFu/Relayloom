package targetconfig

import (
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"relayloom/internal/application/generation"
	"relayloom/internal/domain/protocol"
	"relayloom/internal/domain/resources"
	"relayloom/internal/domain/source"
)

type Report func(code, id, field string)

const (
	ProbeURL             = protocol.ProbeURL
	ProbeIntervalSeconds = protocol.ProbeIntervalSeconds
	ProbeToleranceMS     = protocol.ProbeToleranceMS
)

var Direct = resources.Ref{Kind: "builtin", ID: "DIRECT"}
var Reject = resources.Ref{Kind: "builtin", ID: "REJECT"}

type Outbounds struct {
	nodes  map[string]source.Connection
	groups map[string][]resources.Ref
	tags   map[resources.Ref]string
}

func ResolveOutbounds(s generation.FullSnapshot, allowReject bool, report Report) Outbounds {
	out := Outbounds{
		nodes:  make(map[string]source.Connection),
		groups: make(map[string][]resources.Ref),
		tags:   make(map[resources.Ref]string, len(s.Groups)+len(s.Nodes)),
	}
	used := map[string]bool{
		"direct":      true,
		"reject":      true,
		"reject-drop": true,
		"compatible":  true,
		"pass":        true,
		"global":      true,
		"local":       true,
	}
	claim := func(raw, fallback string) string {
		base := sanitizeOutboundName(raw, fallback)
		candidate := base
		for n := 2; used[strings.ToLower(candidate)]; n++ {
			candidate = base + " (" + strconv.Itoa(n) + ")"
		}
		used[strings.ToLower(candidate)] = true
		return candidate
	}
	for _, group := range s.Groups {
		if _, exists := out.groups[group.ID]; exists || group.ID == "" {
			report("TARGET_OUTBOUND_ID_CONFLICT", group.ID, "scope")
		}
		out.groups[group.ID] = effectiveMembers(group, report)
		if group.ID != "" {
			ref := groupRef(group.ID)
			if _, exists := out.tags[ref]; !exists {
				out.tags[ref] = claim(group.Name, generation.StableTag("group", group.ID))
			}
		}
	}
	for _, node := range s.Nodes {
		if _, exists := out.nodes[node.NodeID]; exists || node.NodeID == "" {
			report("TARGET_OUTBOUND_ID_CONFLICT", node.NodeID, "scope")
		}
		out.nodes[node.NodeID] = node.Definition.Connection
		if node.NodeID != "" {
			ref := resources.Ref{Kind: "node", ID: node.NodeID}
			if _, exists := out.tags[ref]; !exists {
				out.tags[ref] = claim(node.Definition.Name, generation.StableTag("node", node.NodeID))
			}
		}
	}
	visited := make(map[string]uint8)
	var visit func(id string)
	visit = func(id string) {
		if visited[id] == 1 {
			report("TARGET_GROUP_CYCLE", id, "scope")
		}
		if visited[id] != 0 {
			return
		}
		visited[id] = 1
		for _, ref := range out.groups[id] {
			switch {
			case ref.Kind == "source":
				report("EMPTY_SOURCE", ref.ID, "scope")
			case !out.Contains(ref) || ref == Reject && !allowReject:
				report("TARGET_GROUP_MEMBER_INCOMPATIBLE", id, "scope")
			case ref.Kind == "group":
				visit(ref.ID)
			}
		}
		visited[id] = 2
	}
	for _, group := range s.Groups {
		visit(group.ID)
		if group.Mode == "urltest" && !out.Any(groupRef(group.ID), func(ref resources.Ref, _ source.Connection) bool { return ref != Reject }) {
			report("TARGET_GROUP_MEMBER_INCOMPATIBLE", group.ID, "scope")
		}
	}
	for _, route := range s.Routes {
		if !out.Contains(route.Outbound) {
			report("BINDING_MISSING", route.ID, "routingBindings")
		}
		if !route.Final && len(route.Atoms)+len(route.Remote)+len(route.Geo) == 0 {
			report("EMPTY_RULE_SCOPE", route.ID, "rules")
		}
	}
	return out
}

func groupRef(id string) resources.Ref { return resources.Ref{Kind: "group", ID: id} }

func effectiveMembers(g resources.Group, report Report) []resources.Ref {
	if len(g.Members) == 0 {
		report("EMPTY_GROUP", g.ID, "scope")
		return nil
	}
	switch g.Mode {
	case "fixed":
		if g.Selected == nil || !slices.Contains(g.Members, *g.Selected) ||
			slices.Contains(g.Members[slices.Index(g.Members, *g.Selected)+1:], *g.Selected) {
			report("AMBIGUOUS_FIXED_MEMBER", g.ID, "scope")
			return nil
		}
		return []resources.Ref{*g.Selected}
	case "select", "urltest":
		return g.Members
	default:
		report("TARGET_GROUP_MODE_INCOMPATIBLE", g.ID, "scope")
		return nil
	}
}

func (o Outbounds) Contains(ref resources.Ref) bool {
	switch ref.Kind {
	case "node":
		_, exists := o.nodes[ref.ID]
		return exists
	case "group":
		_, exists := o.groups[ref.ID]
		return exists
	case "builtin":
		return ref == Direct || ref == Reject
	}
	return false
}

func sanitizeOutboundName(raw, fallback string) string {
	cleaned := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		switch r {
		case ',', '#', '&', '"':
			return ' '
		}
		return r
	}, raw)
	collapsed := strings.Join(strings.Fields(cleaned), " ")
	if collapsed == "" {
		return fallback
	}
	const maxRunes = 120
	if runes := []rune(collapsed); len(runes) > maxRunes {
		collapsed = strings.TrimSpace(string(runes[:maxRunes]))
	}
	if collapsed == "" {
		return fallback
	}
	return collapsed
}

func (o Outbounds) Tag(ref resources.Ref) string {
	if ref.Kind == "builtin" {
		return ref.ID
	}
	if tag, ok := o.tags[ref]; ok && tag != "" {
		return tag
	}
	return generation.OutboundTag(ref)
}

func (o Outbounds) Tags(groupID string) []string {
	members := o.groups[groupID]
	tags := make([]string, 0, len(members))
	seen := make(map[resources.Ref]bool)
	for _, ref := range members {
		if !seen[ref] {
			seen[ref] = true
			tags = append(tags, o.Tag(ref))
		}
	}
	return tags
}

func (o Outbounds) Any(root resources.Ref, predicate func(resources.Ref, source.Connection) bool) bool {
	seen := make(map[resources.Ref]bool)
	var visit func(resources.Ref) bool
	visit = func(ref resources.Ref) bool {
		if seen[ref] {
			return false
		}
		seen[ref] = true
		if ref.Kind == "group" {
			return slices.ContainsFunc(o.groups[ref.ID], visit)
		}
		return predicate(ref, o.nodes[ref.ID])
	}
	return visit(root)
}

func (o Outbounds) NeedsNodeDNS(ref resources.Ref) bool {
	return o.Any(ref, func(ref resources.Ref, c source.Connection) bool {
		return ref.Kind == "node" && !IPLiteral(c.Server)
	})
}

func IPLiteral(host string) bool {
	ip, err := netip.ParseAddr(host)
	return err == nil && ip.Zone() == ""
}

func (o Outbounds) CanDial(ref resources.Ref, udp bool, defaultUDP func(source.Connection) bool) bool {
	return o.Contains(ref) && !o.Any(ref, func(out resources.Ref, c source.Connection) bool {
		return out == Reject || out.Kind == "node" && udp && !SupportsUDP(c, defaultUDP)
	})
}

func (o Outbounds) MaySkipUDP(ref resources.Ref, defaultUDP func(source.Connection) bool) bool {
	return o.Any(ref, func(out resources.Ref, c source.Connection) bool {
		return out.Kind == "node" && !SupportsUDP(c, defaultUDP)
	})
}

func SupportsUDP(c source.Connection, defaultUDP func(source.Connection) bool) bool {
	if c.UDP != nil {
		return *c.UDP
	}
	return defaultUDP(c)
}
