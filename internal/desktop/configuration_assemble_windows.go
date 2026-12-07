package desktop

import (
	"bytes"
	"reflect"
	"slices"

	"github.com/google/uuid"

	"relayloom/internal/adapters/sourceinput"
	"relayloom/internal/domain/resources"
)

type assembledMihomoImport struct {
	Configuration    resources.Configuration
	RoutingPolicy    *resources.RoutingPolicy
	DnsPolicy        *resources.DnsPolicy
	RuleSets         []resources.RuleSet
	PrevRuleSets     map[string]*resources.RuleSet
	DeleteRuleSetIDs []string
	IncomingSubRules []resources.RoutingRule
	IncomingSubDNS   resources.DNSDefinition
	// IncomingSubDNSDeclared distinguishes an upstream dns block that
	// explicitly disables DNS from an upstream that has no dns block at all.
	IncomingSubDNSDeclared bool
	BindingMap             map[resources.Ref]resources.UpstreamBinding
	Origin                 *resources.PolicyOrigin
}

// mihomoAssembly carries the working state shared by the steps that turn an
// upstream mihomo draft into a persisted configuration import.
type mihomoAssembly struct {
	previous     *resources.Configuration
	next         resources.Configuration
	snapshot     *resources.ConfigurationSnapshot
	ids          map[string]string
	saveSetOrig  map[string]bool
	seenRuleSets map[string]bool
	prevRuleSets map[string]*resources.RuleSet
}

// assembleMihomo turns a parsed upstream mihomo draft into the persisted
// configuration, rule-set, policy and binding graph for a fresh import
// (previous == nil) or a refresh of an existing configuration.
func assembleMihomo(draft sourceinput.MihomoDraft, name string, origin *resources.InputOrigin, key []byte, previous *resources.Configuration, existingRuleSets map[string]resources.RuleSet) (assembledMihomoImport, resources.SourceChanges, error) {
	assembly := newMihomoAssembly(draft, name, origin, previous)
	if err := assembly.reconcileSources(draft, key); err != nil {
		return assembledMihomoImport{}, resources.SourceChanges{}, err
	}
	assembly.bindDraft(draft, existingRuleSets)
	saveSets, subRules, subDNS := assembly.reconnectPayload(draft)
	deleteRuleSetIDs := assembly.mergePreviousScope()
	assembly.snapshot.SyncMemberEdges(assembly.next.Groups, "", uuid.NewString)
	result := assembly.finish(draft, subRules, subDNS, saveSets, deleteRuleSetIDs, origin)
	return result, resources.SourceChanges{}, nil
}

func newMihomoAssembly(draft sourceinput.MihomoDraft, name string, origin *resources.InputOrigin, previous *resources.Configuration) *mihomoAssembly {
	snapshot := &resources.ConfigurationSnapshot{Origin: origin}
	configID := uuid.NewString()
	if previous != nil {
		configID = previous.ID
	}
	next := resources.Configuration{
		ID:       configID,
		Name:     name,
		Snapshot: snapshot,
		Groups:   draft.Groups,
		Targets:  []resources.Target{{ID: uuid.NewString(), Format: "mihomo"}},
	}
	if previous != nil {
		snapshot.Bindings = slices.Clone(previous.Snapshot.Bindings)
		for _, item := range previous.Snapshot.Sources {
			if item.UpstreamKey == "" {
				snapshot.Sources = append(snapshot.Sources, item)
			}
		}
		// Rule-set download overrides are configuration-private. Start from the
		// saved ones; the rule sets upstream still controls overwrite theirs
		// below, while user-owned rule sets keep their private owner.
		next.RuleSetDownloads = slices.Clone(previous.RuleSetDownloads)
	}
	return &mihomoAssembly{
		previous:     previous,
		next:         next,
		snapshot:     snapshot,
		ids:          make(map[string]string),
		saveSetOrig:  make(map[string]bool),
		seenRuleSets: make(map[string]bool),
		prevRuleSets: make(map[string]*resources.RuleSet),
	}
}

// reconcileSources maps each upstream source (and its nodes) onto the existing
// managed source when one is already owned by this configuration, and keeps
// upstreams that disappeared as missing instead of dropping them.
func (a *mihomoAssembly) reconcileSources(draft sourceinput.MihomoDraft, key []byte) error {
	priorSources := make(map[string]resources.OwnedSource)
	if a.previous != nil {
		for _, item := range a.previous.Snapshot.Sources {
			if item.UpstreamKey != "" {
				priorSources[item.UpstreamKey] = item
			}
		}
	}
	for _, input := range draft.Sources {
		item, err := ownedSource(input, key, true)
		if err != nil {
			return err
		}
		item.Managed = true
		if prior, found := priorSources[input.UpstreamKey]; found {
			delete(priorSources, input.UpstreamKey)
			resolved, delta, err := resources.ReconcileOwnedSource(prior, item, allocateConfigurationID)
			if err != nil {
				return err
			}
			for i, node := range input.Nodes {
				local := item.Nodes[i].ID
				if id := delta.NodeIDs[local]; id != "" {
					local = id
				}
				a.ids[node.ID] = string(local)
			}
			item = resolved
		} else {
			for i, node := range input.Nodes {
				a.ids[node.ID] = string(item.Nodes[i].ID)
			}
		}
		a.ids[input.ID] = string(item.ID)
		a.snapshot.Sources = append(a.snapshot.Sources, item)
	}
	if a.previous == nil {
		return nil
	}
	for _, old := range a.previous.Snapshot.Sources {
		item, absent := priorSources[old.UpstreamKey]
		if !absent {
			continue
		}
		if item.Managed {
			item.Missing = true
			item.Nodes = slices.Clone(item.Nodes)
			for i := range item.Nodes {
				if item.Nodes[i].Managed {
					item.Nodes[i].Missing = true
				}
			}
		}
		a.snapshot.Sources = append(a.snapshot.Sources, item)
	}
	return nil
}

type templateBindingKey struct{ kind, key string }

// draftBinder resolves an upstream identity (temporary ID) onto a local
// binding, reusing an existing binding when it is unambiguous.
type draftBinder struct {
	assembly *mihomoAssembly
	bindings map[string]string
	index    map[templateBindingKey][]string
	slot     map[string]int
	incoming map[string]int
}

func newDraftBinder(a *mihomoAssembly, draft sourceinput.MihomoDraft) *draftBinder {
	b := &draftBinder{
		assembly: a,
		bindings: draft.Bindings,
		index:    make(map[templateBindingKey][]string, len(a.snapshot.Bindings)),
		slot:     make(map[string]int, len(a.snapshot.Bindings)),
		incoming: make(map[string]int, len(draft.Bindings)),
	}
	for i, item := range a.snapshot.Bindings {
		k := templateBindingKey{item.Kind, item.UpstreamKey}
		b.index[k] = append(b.index[k], item.LocalID)
		b.slot[item.Kind+"\x00"+item.LocalID] = i
	}
	for _, k := range draft.Bindings {
		b.incoming[k]++
	}
	return b
}

func (b *draftBinder) bind(kind, temporary string) (string, *resources.UpstreamBinding) {
	upstream := b.bindings[temporary]
	k := templateBindingKey{kind, upstream}
	id := ""
	if prior := b.index[k]; len(prior) == 1 && upstream != "" && b.incoming[upstream] == 1 {
		id = prior[0]
	}
	if id == "" {
		id = uuid.NewString()
		b.assembly.snapshot.Bindings = append(b.assembly.snapshot.Bindings, resources.UpstreamBinding{
			Kind: kind, LocalID: id, UpstreamKey: upstream, Managed: true,
		})
		b.slot[kind+"\x00"+id] = len(b.assembly.snapshot.Bindings) - 1
	}
	b.assembly.ids[temporary] = id
	return id, &b.assembly.snapshot.Bindings[b.slot[kind+"\x00"+id]]
}

// bindDraft resolves every upstream group, rule set, routing rule and DNS
// resolver onto a local binding, allocating fresh identities where needed.
func (a *mihomoAssembly) bindDraft(draft sourceinput.MihomoDraft, existingRuleSets map[string]resources.RuleSet) {
	binder := newDraftBinder(a, draft)
	for _, group := range a.next.Groups {
		binder.bind("group", group.ID)
	}
	for _, set := range draft.RuleSets {
		localID, binding := binder.bind("rule_set", set.ID)
		a.seenRuleSets[localID] = true
		a.assignRuleSetBinding(set, localID, binding, existingRuleSets)
	}
	for _, rule := range draft.Routing {
		binder.bind("routing_rule", rule.ID)
	}
	for _, resolver := range draft.DNS.Resolvers {
		binder.bind("dns_resolver", resolver.ID)
	}
}

// assignRuleSetBinding decides whether an upstream rule set keeps its local
// identity, is preserved because the user took it over, or is re-identified
// because the managed workspace copy no longer exists.
func (a *mihomoAssembly) assignRuleSetBinding(set resources.RuleSet, localID string, binding *resources.UpstreamBinding, existingRuleSets map[string]resources.RuleSet) {
	if a.previous != nil && (!binding.Managed || binding.Suppressed) {
		// User took over or suppressed this RuleSet: preserve workspace version.
		return
	}
	if a.previous != nil {
		if prev, ok := existingRuleSets[localID]; ok {
			a.prevRuleSets[localID] = &prev
		} else {
			// Managed rule set was removed from workspace: allocate fresh identity for refresh.
			newID := uuid.NewString()
			delete(a.seenRuleSets, localID)
			binding.LocalID = newID
			a.ids[set.ID] = newID
			a.seenRuleSets[newID] = true
		}
	}
	a.saveSetOrig[set.ID] = true
}

// draftRefMapper rewrites draft-local identities onto workspace identities.
type draftRefMapper struct{ ids map[string]string }

func (m draftRefMapper) mapID(id string) string {
	if mapped := m.ids[id]; mapped != "" {
		return mapped
	}
	return id
}

func (m draftRefMapper) mapRef(ref resources.Ref) resources.Ref {
	if ref.Kind != "builtin" {
		ref.ID = m.mapID(ref.ID)
	}
	return ref
}

func (a *mihomoAssembly) reconnectPayload(draft sourceinput.MihomoDraft) ([]resources.RuleSet, []resources.RoutingRule, resources.DNSDefinition) {
	mapper := draftRefMapper{ids: a.ids}
	saveSets := a.reconnectRuleSets(draft, mapper)
	subRules := a.reconnectRoutingRules(draft, mapper)
	subDNS := a.reconnectDNS(draft, mapper)
	a.next.Reconnect(a.ids)
	return saveSets, subRules, subDNS
}

// reconnectRuleSets rebuilds the rule sets that need persisting. An upstream
// download path becomes a configuration-private override instead of staying on
// the workspace-global rule set, so the same remote set can be downloaded
// differently by each configuration that references it.
func (a *mihomoAssembly) reconnectRuleSets(draft sourceinput.MihomoDraft, mapper draftRefMapper) []resources.RuleSet {
	var saveSets []resources.RuleSet
	for _, set := range draft.RuleSets {
		if !a.saveSetOrig[set.ID] {
			continue
		}
		set.ID = mapper.mapID(set.ID)
		a.next.RuleSetDownloads = removeRuleSetDownload(a.next.RuleSetDownloads, set.ID)
		if set.DownloadOutbound != nil {
			a.next.RuleSetDownloads = append(a.next.RuleSetDownloads, resources.RuleSetDownloadBinding{
				RuleSetID: set.ID, Outbound: mapper.mapRef(*set.DownloadOutbound),
			})
			set.DownloadOutbound = nil
		}
		saveSets = append(saveSets, set)
	}
	return saveSets
}

// removeRuleSetDownload drops the binding for one rule set so a rebuilt
// override never appears twice.
func removeRuleSetDownload(bindings []resources.RuleSetDownloadBinding, ruleSetID string) []resources.RuleSetDownloadBinding {
	result := make([]resources.RuleSetDownloadBinding, 0, len(bindings))
	for _, binding := range bindings {
		if binding.RuleSetID != ruleSetID {
			result = append(result, binding)
		}
	}
	return result
}

// reconnectRoutingRules rebuilds the routing rules to persist upstream.
func (a *mihomoAssembly) reconnectRoutingRules(draft sourceinput.MihomoDraft, mapper draftRefMapper) []resources.RoutingRule {
	subRules := make([]resources.RoutingRule, 0, len(draft.Routing))
	for _, r := range draft.Routing {
		origID := r.ID
		r.ID = mapper.mapID(r.ID)
		if r.Outbound.Kind != "" {
			r.Outbound = mapper.mapRef(r.Outbound)
		} else if ref, ok := draft.CategoryBindings[origID]; ok {
			r.Outbound = mapper.mapRef(ref)
		}
		if len(r.RuleSetIDs) > 0 {
			mappedSetIDs := make([]string, len(r.RuleSetIDs))
			for i, sid := range r.RuleSetIDs {
				mappedSetIDs[i] = mapper.mapID(sid)
			}
			r.RuleSetIDs = mappedSetIDs
		}
		subRules = append(subRules, r)
	}
	return subRules
}

// reconnectDNS rebuilds the upstream DNS definition and resolver bindings.
func (a *mihomoAssembly) reconnectDNS(draft sourceinput.MihomoDraft, mapper draftRefMapper) resources.DNSDefinition {
	subDNS := draft.DNS
	if !subDNS.Enabled {
		return subDNS
	}
	subDNS.DefaultResolverID = mapper.mapID(subDNS.DefaultResolverID)
	subDNS.Resolvers = make([]resources.DNSResolver, len(draft.DNS.Resolvers))
	for i, res := range draft.DNS.Resolvers {
		origID := res.ID
		res.ID = mapper.mapID(res.ID)
		res.BootstrapID = mapper.mapID(res.BootstrapID)
		if res.Outbound != nil {
			mapped := mapper.mapRef(*res.Outbound)
			res.Outbound = &mapped
		} else if ref, ok := draft.ResolverOutboundBindings[origID]; ok {
			mapped := mapper.mapRef(ref)
			res.Outbound = &mapped
		}
		subDNS.Resolvers[i] = res
	}
	subDNS.Matches = make([]resources.DNSMatch, len(draft.DNS.Matches))
	for i, m := range draft.DNS.Matches {
		mapped := make([]string, len(m.RuleSetIDs))
		for j, id := range m.RuleSetIDs {
			mapped[j] = mapper.mapID(id)
		}
		m.RuleSetIDs = mapped
		m.ResolverID = mapper.mapID(m.ResolverID)
		subDNS.Matches[i] = m
	}
	return subDNS
}

// mergePreviousScope keeps the previous scope, user bindings and managed rule
// sets that upstream still references, and reports managed rule-set bindings
// upstream removed. Returns nil for a fresh import.
func (a *mihomoAssembly) mergePreviousScope() []string {
	var deleteRuleSetIDs []string
	previous := a.previous
	if previous == nil {
		for _, item := range a.snapshot.Sources {
			a.next.Scope = append(a.next.Scope, resources.Ref{Kind: "source", ID: string(item.ID)})
		}
		return nil
	}
	catalog := a.snapshot.Catalog()
	for _, ref := range previous.Scope {
		if item, ok := catalog.Identities[ref.ID]; ok && !item.Missing {
			a.next.Scope = append(a.next.Scope, ref)
		}
	}
	for _, item := range a.snapshot.Sources {
		if previous.Snapshot.SourceIndex(item.ID) < 0 {
			a.next.Scope = append(a.next.Scope, resources.Ref{Kind: "source", ID: string(item.ID)})
		}
		if item.Missing {
			for _, node := range item.Nodes {
				if !node.Managed && !node.Missing && !node.Suppressed {
					ref := resources.Ref{Kind: "node", ID: string(node.ID)}
					if !slices.Contains(a.next.Scope, ref) {
						a.next.Scope = append(a.next.Scope, ref)
					}
				}
			}
		}
	}
	var keptBindings []resources.UpstreamBinding
	for _, b := range a.snapshot.Bindings {
		if b.Kind == "rule_set" && !a.seenRuleSets[b.LocalID] && b.Managed && !b.Suppressed {
			deleteRuleSetIDs = append(deleteRuleSetIDs, b.LocalID)
			continue
		}
		keptBindings = append(keptBindings, b)
	}
	// A download override for a rule set upstream removed would be a dangling
	// reference in the refreshed configuration.
	for _, id := range deleteRuleSetIDs {
		a.next.RuleSetDownloads = removeRuleSetDownload(a.next.RuleSetDownloads, id)
	}
	a.snapshot.Bindings = keptBindings
	return deleteRuleSetIDs
}

// finish assembles the import result and, for a fresh import, creates the
// follow-mode routing and DNS policies that track the upstream.
func (a *mihomoAssembly) finish(draft sourceinput.MihomoDraft, subRules []resources.RoutingRule, subDNS resources.DNSDefinition, saveSets []resources.RuleSet, deleteRuleSetIDs []string, origin *resources.InputOrigin) assembledMihomoImport {
	now := timestamp()
	originID := ""
	if origin != nil {
		originID = string(origin.ID)
		// The assembly is committed with the configuration in the import or
		// refresh transaction. Keep a private copy before exposing the policy.
		a.snapshot.Routing = &resources.ImportedRoutingSnapshot{
			OriginID: origin.ID,
			Revision: uuid.NewString(),
			Rules:    cloneRoutingRules(subRules),
		}
		if a.previous != nil && a.previous.Snapshot.Routing != nil && a.previous.Snapshot.Origin != nil &&
			bytes.Equal(a.previous.Snapshot.Origin.Raw, origin.Raw) &&
			reflect.DeepEqual(a.previous.Snapshot.Routing.Rules, a.snapshot.Routing.Rules) {
			a.snapshot.Routing.Revision = a.previous.Snapshot.Routing.Revision
		}
	}
	policyOrigin := &resources.PolicyOrigin{
		SourceConfigID: a.next.ID,
		OriginID:       originID,
		UpdatedAt:      now,
	}
	bindingMap := make(map[resources.Ref]resources.UpstreamBinding, len(a.snapshot.Bindings))
	for _, b := range a.snapshot.Bindings {
		bindingMap[resources.Ref{Kind: b.Kind, ID: b.LocalID}] = b
	}
	result := assembledMihomoImport{
		Configuration:          a.next,
		RuleSets:               saveSets,
		PrevRuleSets:           a.prevRuleSets,
		DeleteRuleSetIDs:       deleteRuleSetIDs,
		IncomingSubRules:       subRules,
		IncomingSubDNS:         subDNS,
		IncomingSubDNSDeclared: draft.DNSDeclared,
		BindingMap:             bindingMap,
		Origin:                 policyOrigin,
	}
	if a.previous != nil {
		return result
	}
	rp := resources.RoutingPolicy{
		ID:                uuid.NewString(),
		ConfigID:          a.next.ID,
		Name:              resources.PolicyName(a.next.Name, " Routing"),
		Mode:              resources.PolicyFollow,
		SubscriptionRules: subRules,
		Origin:            policyOrigin,
		UpdatedAt:         now,
	}
	result.RoutingPolicy = &rp
	result.Configuration.RoutingPolicyRef = rp.ID
	if !subDNS.Enabled {
		return result
	}
	dp := resources.DnsPolicy{
		ID:              uuid.NewString(),
		ConfigID:        a.next.ID,
		Name:            resources.PolicyName(a.next.Name, " DNS"),
		Mode:            resources.PolicyFollow,
		SubscriptionDNS: subDNS,
		Origin:          policyOrigin,
		UpdatedAt:       now,
	}
	result.DnsPolicy = &dp
	result.Configuration.DnsPolicyRef = dp.ID
	return result
}

func allocateConfigurationID() (string, error) {
	id, err := uuid.NewRandom()
	return id.String(), err
}
