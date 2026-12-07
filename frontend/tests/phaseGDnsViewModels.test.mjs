import { deepEqual, equal, ok } from 'node:assert/strict';
import { test } from 'node:test';
import { setLocale } from '../src/shared/i18nCore.ts';
import {
  addDnsMatchRuleSets,
  bootstrapCandidates,
  buildDnsCatalogItem,
  cloneDnsDefinitionWithNewIDs,
  countDnsReferences,
  dnsAddressNeedsBootstrap,
  dnsMatchRuleSetIds,
  dnsModeLabel,
  dnsOutboundRequirementLabel,
  dnsUpstreamMissing,
  filterDnsCatalogItems,
  formatDnsIssues,
  insertDnsMatch,
  insertDnsResolver,
  makeDnsMatch,
  makeDnsResolver,
  moveDnsMatch,
  moveDnsMatchRuleSet,
  moveDnsResolver,
  projectDnsDefinition,
  removeDnsMatch,
  removeDnsMatchRuleSet,
  removeDnsResolver,
  resolveDnsScope,
  setDnsDefaultResolver,
  switchDnsMode,
  updateDnsMatch,
  updateDnsResolver,
  utf8ByteLength,
  validateDnsAddress,
  validateDnsCopyName,
  validateDnsDraft,
} from '../src/features/dns/presentation/dnsViewModels.ts';

function resolver(id, overrides = {}) {
  return {
    id,
    name: id ? id.toUpperCase() : '',
    protocol: 'udp',
    address: '1.1.1.1',
    bootstrapId: '',
    outboundReq: '',
    ...overrides,
  };
}

function definition(overrides = {}) {
  return {
    enabled: true,
    resolvers: [],
    matches: [],
    defaultResolverId: '',
    ...overrides,
  };
}

function policy(overrides = {}) {
  return {
    id: 'dns-1',
    name: 'DNS 策略',
    mode: 'local',
    localDns: definition(),
    subscriptionDns: definition({ enabled: false }),
    origin: null,
    ...overrides,
  };
}

const validLocalDns = definition({
  resolvers: [resolver('a')],
  defaultResolverId: 'a',
});

function localPolicy(overrides = {}) {
  return policy({ localDns: validLocalDns, ...overrides });
}

const validFollowPolicy = policy({
  mode: 'follow',
  origin: { sourceConfigId: 'cfg-1' },
  localDns: definition({ enabled: false }),
  subscriptionDns: definition({
    enabled: true,
    resolvers: [resolver('s1')],
    defaultResolverId: 's1',
  }),
});

const domainSet = {
  id: 'rs-domain',
  name: '域名规则集',
  sourceKind: 'manual',
  atoms: [{ kind: 'domain', value: 'example.com' }],
};

const cidrSet = {
  id: 'rs-cidr',
  name: 'CIDR 规则集',
  sourceKind: 'manual',
  atoms: [{ kind: 'cidr', value: '10.0.0.0/8' }],
};

function codesFor(overrides, options) {
  return validateDnsDraft(localPolicy(overrides), options).map((issue) => issue.code);
}

test('DNS mode labels and effective projection distinguish follow from local', () => {
  setLocale('zh-CN');
  equal(dnsModeLabel('follow', true), '跟随订阅');
  equal(dnsModeLabel('follow', false), '跟随订阅（无上游）');
  equal(dnsModeLabel('local', true), '使用我的 DNS');
  equal(dnsModeLabel('unknown', true), '尚未选择 DNS 模式');

  const follow = projectDnsDefinition(validFollowPolicy);
  equal(follow.layer, 'subscription');
  equal(follow.readonly, true);
  equal(follow.editable, false);
  deepEqual(follow.definition.resolvers.map((item) => item.id), ['s1']);

  const local = projectDnsDefinition(localPolicy());
  equal(local.layer, 'local');
  equal(local.readonly, false);
  equal(local.editable, true);
  deepEqual(local.definition.resolvers.map((item) => item.id), ['a']);

  ok(dnsUpstreamMissing(policy({
    mode: 'follow',
    origin: null,
    subscriptionDns: validFollowPolicy.subscriptionDns,
  })));
  ok(dnsUpstreamMissing(policy({
    mode: 'follow',
    origin: { sourceConfigId: 'cfg-1' },
    subscriptionDns: definition({
      enabled: false,
      resolvers: [resolver('s1')],
      defaultResolverId: 's1',
    }),
  })));
  ok(dnsUpstreamMissing(policy({
    mode: 'follow',
    origin: { sourceConfigId: 'cfg-1' },
    subscriptionDns: definition({ enabled: true, resolvers: [], defaultResolverId: '' }),
  })));
  ok(dnsUpstreamMissing(policy({
    mode: 'follow',
    origin: { sourceConfigId: 'cfg-1' },
    subscriptionDns: definition({
      enabled: true,
      resolvers: [resolver('s1')],
      defaultResolverId: '',
    }),
  })));
  equal(dnsUpstreamMissing(validFollowPolicy), false);
  equal(dnsUpstreamMissing(localPolicy()), false);
});

test('catalog items summarize mode, default resolver and references', () => {
  setLocale('zh-CN');
  const item = buildDnsCatalogItem(policy({
    localDns: definition({
      resolvers: [resolver('a', { name: '阿里 DNS' }), resolver('b')],
      defaultResolverId: 'a',
      matches: [
        { ruleSetId: 'rs-a', resolverId: 'a' },
        { ruleSetId: 'rs-gone', resolverId: 'a' },
      ],
    }),
  }), 3, new Set(['rs-a']));

  equal(item.referenceCount, 3);
  equal(item.defaultResolverName, '阿里 DNS');
  equal(item.defaultResolverMissing, false);
  equal(item.resolverCount, 2);
  equal(item.matchCount, 2);
  equal(item.missingRuleSetCount, 1);
  equal(item.modeLabel, '使用我的 DNS');
  equal(item.upstreamMissing, false);

  const dangling = buildDnsCatalogItem(policy({
    localDns: definition({
      resolvers: [resolver('a')],
      defaultResolverId: 'gone',
    }),
  }));
  equal(dangling.defaultResolverName, '引用缺失');
  equal(dangling.defaultResolverMissing, true);

  const unset = buildDnsCatalogItem(policy({
    localDns: definition({ resolvers: [resolver('a')] }),
  }));
  equal(unset.defaultResolverName, '未设置');
  equal(unset.defaultResolverMissing, false);

  deepEqual(
    filterDnsCatalogItems([
      { ...item, name: '办公 DNS' },
      { ...item, name: '订阅 DNS', modeLabel: '跟随订阅' },
    ], '办公').map((entry) => entry.name),
    ['办公 DNS'],
  );
  deepEqual(
    filterDnsCatalogItems([
      { ...item, name: '办公 DNS' },
      { ...item, name: '订阅 DNS', modeLabel: '跟随订阅' },
    ], '跟随订阅').map((entry) => entry.name),
    ['订阅 DNS'],
  );

  equal(countDnsReferences('dns-1', [
    { dnsPolicyRef: 'dns-1' },
    { dnsPolicyRef: 'dns-2' },
    { dnsPolicyRef: 'dns-1' },
    {},
  ]), 2);
});

test('a complete local policy validates and follow mode accepts a valid upstream', () => {
  setLocale('zh-CN');
  deepEqual(validateDnsDraft(localPolicy()).map((issue) => issue.code), []);
  deepEqual(validateDnsDraft(validFollowPolicy).map((issue) => issue.code), []);
});

test('policy names use trimmed UTF-8 bytes and copy names reject schemes', () => {
  setLocale('zh-CN');
  equal(utf8ByteLength('分'.repeat(53)), 159);
  deepEqual(codesFor({ name: '分'.repeat(53) }), []);
  ok(codesFor({ name: '分'.repeat(54) }).includes('name_too_long'));
  ok(!codesFor({ name: `${'x'.repeat(160)}  ` }).includes('name_too_long'));
  ok(codesFor({ name: '  ' }).includes('name_required'));

  deepEqual(validateDnsCopyName('x://bad').map((issue) => issue.code), ['copy_name_invalid']);
  ok(validateDnsCopyName('x'.repeat(161)).some((issue) => issue.code === 'name_too_long'));
  deepEqual(validateDnsCopyName(' 合法名称 ').map((issue) => issue.code), []);
});

test('resolver counts, empty IDs and duplicates are rejected', () => {
  setLocale('zh-CN');
  const many = Array.from({ length: 101 }, (_, index) => resolver(`r${index}`));
  ok(codesFor({
    localDns: definition({ resolvers: many, defaultResolverId: 'r0' }),
  }).includes('resolver_limit'));

  const manyMatches = Array.from({ length: 1001 }, () => ({
    ruleSetId: 'rs-domain',
    resolverId: 'a',
  }));
  ok(codesFor({
    localDns: definition({
      resolvers: [resolver('a')],
      defaultResolverId: 'a',
      matches: manyMatches,
    }),
  }, { ruleSets: [domainSet] }).includes('match_limit'));

  ok(codesFor({
    localDns: definition({ resolvers: [resolver('')], defaultResolverId: '' }),
  }).includes('resolver_id_required'));

  ok(codesFor({
    localDns: definition({
      resolvers: [resolver('dup'), resolver('dup')],
      defaultResolverId: 'dup',
    }),
  }).includes('duplicate_resolver_id'));

  ok(codesFor({
    localDns: definition({
      resolvers: [resolver('same')],
      defaultResolverId: 'same',
    }),
    subscriptionDns: definition({
      enabled: false,
      resolvers: [resolver('same')],
      defaultResolverId: 'same',
    }),
  }).includes('duplicate_resolver_id'));
});

test('resolver names and outbound requirements are validated', () => {
  setLocale('zh-CN');
  ok(codesFor({
    localDns: definition({ resolvers: [resolver('a', { name: '  ' })], defaultResolverId: 'a' }),
  }).includes('resolver_name_required'));
  ok(codesFor({
    localDns: definition({
      resolvers: [resolver('a', { name: 'x'.repeat(161) })],
      defaultResolverId: 'a',
    }),
  }).includes('resolver_name_too_long'));
  ok(codesFor({
    localDns: definition({
      resolvers: [resolver('a', { outboundReq: 'proxy' })],
      defaultResolverId: 'a',
    }),
  }).includes('outbound_requirement_invalid'));
});

test('resolver addresses mirror protocol, path, port, credential and zone rules', () => {
  setLocale('zh-CN');
  equal(validateDnsAddress('quic', '1.1.1.1'), 'unsupported_protocol');
  equal(validateDnsAddress('udp', ''), 'address_required');
  equal(validateDnsAddress('udp', '1.1.1.1:53'), '');
  equal(validateDnsAddress('udp', '1.1.1.1:0'), 'address_port_invalid');
  equal(validateDnsAddress('udp', '[2606:4700:4700::1111]:53'), '');
  equal(validateDnsAddress('udp', '[fe80::1%25eth0]:53'), 'address_zone_not_allowed');
  equal(validateDnsAddress('udp', 'user@1.1.1.1'), 'address_userinfo_not_allowed');
  equal(validateDnsAddress('udp', '1.1.1.1?x'), 'address_query_not_allowed');
  equal(validateDnsAddress('udp', '1.1.1.1#x'), 'address_fragment_not_allowed');
  equal(validateDnsAddress('udp', '1.1.1.1/'), 'address_path_not_allowed');
  equal(validateDnsAddress('https', 'dns.google'), 'address_path_required');
  equal(validateDnsAddress('https', 'dns.google/dns-query'), 'bootstrap_required');
  equal(validateDnsAddress('https', 'dns.google/dns-query', 'bootstrap'), '');
  equal(validateDnsAddress('udp', '-bad.com', 'bootstrap'), 'address_domain_invalid');
  equal(validateDnsAddress('udp', 'a'.repeat(254), 'bootstrap'), 'address_domain_invalid');
  ok(validateDnsAddress('udp', '8.8.8.8:70000') !== '');
  ok(codesFor({
    localDns: definition({
      resolvers: [resolver('a', { address: 'dns.google' })],
      defaultResolverId: 'a',
    }),
  }).includes('bootstrap_required'));
});

test('address hosts follow backend domain and strict IPv4 boundaries', () => {
  setLocale('zh-CN');
  equal(validateDnsAddress('udp', '_dns.example.com', 'bootstrap'), 'address_domain_invalid');
  equal(validateDnsAddress('udp', 'example.com.', 'bootstrap'), 'address_domain_invalid');
  equal(validateDnsAddress('udp', '例子.测试', 'bootstrap'), 'address_domain_invalid');

  // `netip` rejects leading zeros, so the backend takes the domain path.
  equal(validateDnsAddress('udp', '010.0.0.1'), 'bootstrap_required');
  equal(validateDnsAddress('udp', '010.0.0.1', 'bootstrap'), '');
  equal(validateDnsAddress('udp', '8.8.8.8:53'), '');

  // A percent-escape in the path is legal; only the host is checked for zones.
  equal(validateDnsAddress('https', 'dns.google/dns-query%20x', 'bootstrap'), '');
  equal(validateDnsAddress('https', 'dns.google/dns-query%20x'), 'bootstrap_required');
});

test('IPv6 hosts accept only strict embedded IPv4 tails', () => {
  setLocale('zh-CN');
  equal(validateDnsAddress('udp', '[::ffff:192.168.1.1]:53'), '');
  equal(validateDnsAddress('udp', '[64:ff9b::192.0.2.1]'), '');
  equal(validateDnsAddress('udp', '[1:2:3:4:5:6:192.0.2.1]'), '');
  ok(validateDnsAddress('udp', '[::ffff:999.1.1.1]:53') !== '');
});

test('empty userinfo is rejected from the raw authority', () => {
  setLocale('zh-CN');
  equal(validateDnsAddress('udp', '@1.1.1.1'), 'address_userinfo_not_allowed');
  equal(validateDnsAddress('udp', ':@1.1.1.1'), 'address_userinfo_not_allowed');
  equal(
    validateDnsAddress('https', `user:${'x'}@dns.google/dns-query`),
    'address_userinfo_not_allowed',
  );
});

test('address limits count UTF-8 bytes', () => {
  setLocale('zh-CN');
  const address = `dns.google/${'汉'.repeat(700)}`;
  ok(utf8ByteLength(address) > 2048);
  equal(validateDnsAddress('https', address, 'bootstrap'), 'address_too_long');
});

test('address length issues interpolate the configured maximum', () => {
  setLocale('zh-CN');
  const issues = validateDnsDraft(localPolicy({
    localDns: definition({
      resolvers: [resolver('a', { address: 'x'.repeat(2049) })],
      defaultResolverId: 'a',
    }),
  }));
  ok(issues.some((issue) => issue.code === 'address_too_long'));
  const messages = formatDnsIssues(issues);
  ok(messages.some((message) => message.includes('2048')));
  ok(messages.every((message) => !message.includes('{max}')));
});

test('the default resolver is required and dangling references are reported', () => {
  setLocale('zh-CN');
  ok(codesFor({
    localDns: definition({ resolvers: [resolver('a')], defaultResolverId: '' }),
  }).includes('default_resolver_required'));
  ok(codesFor({
    localDns: definition({ resolvers: [resolver('a')], defaultResolverId: 'gone' }),
  }).includes('default_resolver_missing'));
  ok(codesFor({
    localDns: definition({ enabled: false, resolvers: [resolver('a')], defaultResolverId: 'a' }),
  }).includes('local_disabled'));

  ok(codesFor({
    mode: 'follow',
    origin: { sourceConfigId: 'cfg-1' },
    localDns: definition({ enabled: false }),
    subscriptionDns: definition({
      enabled: true,
      resolvers: [resolver('s1')],
      defaultResolverId: '',
    }),
  }).includes('default_resolver_required'));
});

test('bootstrap self-references, missing targets and cycles are rejected', () => {
  setLocale('zh-CN');
  ok(codesFor({
    localDns: definition({
      resolvers: [resolver('a', { bootstrapId: 'a' })],
      defaultResolverId: 'a',
    }),
  }).includes('bootstrap_cycle'));

  ok(codesFor({
    localDns: definition({
      resolvers: [
        resolver('a', { bootstrapId: 'b' }),
        resolver('b', { bootstrapId: 'a' }),
      ],
      defaultResolverId: 'a',
    }),
  }).includes('bootstrap_cycle'));

  ok(codesFor({
    localDns: definition({
      resolvers: [resolver('a', { bootstrapId: 'gone' })],
      defaultResolverId: 'a',
    }),
  }).includes('bootstrap_missing'));
});

test('domain matches require an existing resolver and an applicable rule set', () => {
  setLocale('zh-CN');
  const withMatches = (ruleSetId, resolverId = 'a') => localPolicy({
    localDns: definition({
      resolvers: [resolver('a')],
      defaultResolverId: 'a',
      matches: [{ ruleSetId, resolverId }],
    }),
  });

  ok(validateDnsDraft(withMatches('rs-domain', 'gone'), { ruleSets: [domainSet] })
    .some((issue) => issue.code === 'match_resolver_missing'));
  ok(validateDnsDraft(withMatches('rs-domain'), { ruleSets: [domainSet] })
    .every((issue) => issue.code !== 'rule_set_missing'));
  ok(validateDnsDraft(withMatches('rs-gone'), { ruleSets: [domainSet] })
    .some((issue) => issue.code === 'rule_set_missing'));
  ok(validateDnsDraft(withMatches('rs-cidr'), { ruleSets: [domainSet, cidrSet] })
    .some((issue) => issue.code === 'rule_set_inapplicable'));
  deepEqual(validateDnsDraft(withMatches('rs-domain'), { ruleSets: [domainSet] })
    .map((issue) => issue.code), []);
  // No rule-set context (query still loading) intentionally skips existence.
  deepEqual(validateDnsDraft(withMatches('rs-domain')).map((issue) => issue.code), []);
});

test('missing rule sets tolerate only an unchanged prior match', () => {
  setLocale('zh-CN');
  const persisted = localPolicy({
    localDns: definition({
      resolvers: [resolver('a')],
      defaultResolverId: 'a',
      matches: [{ ruleSetId: 'rs-gone', resolverId: 'a' }],
    }),
  });

  ok(!validateDnsDraft(
    { ...persisted, name: '仅改名' },
    { ruleSets: [domainSet], prior: persisted },
  ).some((issue) => issue.code === 'rule_set_missing'));

  const changedResolver = policy({
    localDns: definition({
      resolvers: [resolver('a'), resolver('b')],
      defaultResolverId: 'a',
      matches: [{ ruleSetId: 'rs-gone', resolverId: 'b' }],
    }),
  });
  ok(validateDnsDraft(
    changedResolver,
    { ruleSets: [domainSet], prior: persisted },
  ).some((issue) => issue.code === 'rule_set_missing'));

  // Creating from scratch (no prior) still reports the missing rule set.
  ok(validateDnsDraft(
    policy({
      localDns: definition({
        resolvers: [resolver('a')],
        defaultResolverId: 'a',
        matches: [{ ruleSetId: 'rs-gone', resolverId: 'a' }],
      }),
    }),
    { ruleSets: [domainSet] },
  ).some((issue) => issue.code === 'rule_set_missing'));

  // Follow mode maps the prior subscription layer, not the local layer.
  const follow = policy({
    mode: 'follow',
    origin: { sourceConfigId: 'cfg-1' },
    localDns: definition({ enabled: false }),
    subscriptionDns: definition({
      enabled: true,
      resolvers: [resolver('s1')],
      defaultResolverId: 's1',
      matches: [{ ruleSetId: 'rs-gone', resolverId: 's1' }],
    }),
  });
  ok(!validateDnsDraft(
    { ...follow, name: '订阅改名' },
    { ruleSets: [domainSet], prior: follow },
  ).some((issue) => issue.code === 'rule_set_missing'));
});

test('follow mode requires a usable upstream and validates a dormant local layer', () => {
  setLocale('zh-CN');
  const missingOrigin = policy({
    mode: 'follow',
    origin: null,
    localDns: definition({ enabled: false }),
    subscriptionDns: validFollowPolicy.subscriptionDns,
  });
  ok(validateDnsDraft(missingOrigin).some((issue) => issue.code === 'upstream_required'));

  const dormant = policy({
    mode: 'follow',
    origin: { sourceConfigId: 'cfg-1' },
    localDns: definition({
      enabled: true,
      resolvers: [resolver('dormant', { address: '' })],
      defaultResolverId: 'dormant',
    }),
    subscriptionDns: validFollowPolicy.subscriptionDns,
  });
  ok(validateDnsDraft(dormant).some((issue) => issue.code === 'address_required'));
  ok(!validateDnsDraft(dormant).some((issue) => issue.code === 'default_resolver_required'));
});

test('cloneDnsDefinitionWithNewIDs remaps default, bootstrap and match IDs', () => {
  setLocale('zh-CN');
  const source = definition({
    resolvers: [
      resolver('a', { bootstrapId: 'b' }),
      resolver('b'),
    ],
    defaultResolverId: 'a',
    matches: [{ ruleSetId: 'rs', resolverId: 'a' }],
  });
  let next = 0;
  const { definition: cloned, idMap } = cloneDnsDefinitionWithNewIDs(source, () => `new-${++next}`);

  deepEqual(idMap, { a: 'new-1', b: 'new-2' });
  equal(cloned.resolvers[0].id, 'new-1');
  equal(cloned.resolvers[0].bootstrapId, 'new-2');
  equal(cloned.resolvers[1].id, 'new-2');
  equal(cloned.defaultResolverId, 'new-1');
  equal(cloned.matches[0].resolverId, 'new-1');
  equal(cloned.enabled, true);

  equal(source.resolvers[0].id, 'a');
  equal(source.resolvers[0].bootstrapId, 'b');
  equal(source.defaultResolverId, 'a');
  equal(source.matches[0].resolverId, 'a');

  const selfBootstrap = definition({
    resolvers: [resolver('x', { bootstrapId: 'x' })],
    defaultResolverId: 'x',
  });
  const selfClone = cloneDnsDefinitionWithNewIDs(selfBootstrap, () => 'fresh');
  equal(selfClone.definition.resolvers[0].bootstrapId, 'fresh');

  const danglingDefault = cloneDnsDefinitionWithNewIDs(definition({
    resolvers: [resolver('y')],
    defaultResolverId: 'gone',
  }), () => 'z');
  equal(danglingDefault.definition.defaultResolverId, '');
});

test('switching DNS mode only changes the mode and preserves both layers', () => {
  setLocale('zh-CN');
  const original = policy({
    mode: 'follow',
    localDns: definition({
      enabled: true,
      resolvers: [resolver('l')],
      defaultResolverId: 'l',
    }),
    subscriptionDns: definition({
      enabled: true,
      resolvers: [resolver('s')],
      defaultResolverId: 's',
    }),
  });

  const local = switchDnsMode(original, 'local');
  equal(local.mode, 'local');
  deepEqual(local.localDns.resolvers.map((item) => item.id), ['l']);
  deepEqual(local.subscriptionDns.resolvers.map((item) => item.id), ['s']);
  equal(local.localDns.resolvers[0], original.localDns.resolvers[0]);
  equal(original.mode, 'follow');

  const follow = switchDnsMode(local, 'follow');
  equal(follow.mode, 'follow');
  deepEqual(follow.localDns.resolvers.map((item) => item.id), ['l']);
  equal(switchDnsMode(follow, 'follow'), follow);
});

test('resolver and match editor helpers keep references coherent', () => {
  setLocale('zh-CN');
  let ids = 0;
  const allocate = () => `id-${++ids}`;
  const created = makeDnsResolver(allocate);
  equal(created.id, 'id-1');
  equal(created.protocol, 'udp');
  equal(created.address, '');
  deepEqual(makeDnsMatch(), { id: '', ruleSetIds: [], resolverId: '' });

  const base = definition({
    resolvers: [
      resolver('a'),
      resolver('b', { bootstrapId: 'a' }),
      resolver('c'),
    ],
    defaultResolverId: 'a',
    matches: [
      { ruleSetId: 'rs1', resolverId: 'a' },
      { ruleSetId: 'rs2', resolverId: 'c' },
    ],
  });

  const removed = removeDnsResolver(base, 'a');
  deepEqual(removed.resolvers.map((item) => item.id), ['b', 'c']);
  equal(removed.resolvers[0].bootstrapId, '');
  equal(removed.defaultResolverId, '');
  deepEqual(removed.matches.map((match) => match.resolverId), ['c']);
  equal(base.resolvers.length, 3);
  equal(base.matches.length, 2);

  deepEqual(moveDnsResolver(base, 0, 2).resolvers.map((item) => item.id), ['b', 'c', 'a']);
  deepEqual(moveDnsResolver(base, 2, 0).resolvers.map((item) => item.id), ['c', 'a', 'b']);
  deepEqual(moveDnsResolver(base, 0, 3).resolvers.map((item) => item.id), ['a', 'b', 'c']);

  deepEqual(insertDnsResolver(base, resolver('d')).resolvers.map((item) => item.id), ['a', 'b', 'c', 'd']);
  equal(updateDnsResolver(base, 'b', { name: 'B2' }).resolvers[1].name, 'B2');
  equal(setDnsDefaultResolver(base, 'c').defaultResolverId, 'c');

  deepEqual(moveDnsMatch(base, 0, 1).matches.map((match) => match.ruleSetId), ['rs2', 'rs1']);
  deepEqual(removeDnsMatch(base, 0).matches.map((match) => match.ruleSetId), ['rs2']);
  deepEqual(
    insertDnsMatch(base, { ruleSetId: 'rs3', resolverId: 'a' }, 1).matches.map((match) => match.ruleSetId),
    ['rs1', 'rs3', 'rs2'],
  );
  equal(updateDnsMatch(base, 0, { resolverId: 'b' }).matches[0].resolverId, 'b');
  deepEqual(
    insertDnsMatch(base, { ruleSetId: 'rs3', resolverId: 'a' }).matches.map((match) => match.ruleSetId),
    ['rs1', 'rs2', 'rs3'],
  );
});

test('ordered DNS match rule sets and IP-literal bootstrap hygiene', () => {
  setLocale('zh-CN');
  const def = definition({
    resolvers: [
      resolver('boot', { address: '223.5.5.5', protocol: 'udp' }),
      resolver('doh', { address: 'dns.google/dns-query', protocol: 'https', bootstrapId: 'boot' }),
    ],
    defaultResolverId: 'doh',
    matches: [{ id: 'm1', ruleSetIds: ['rs-a', 'rs-b'], resolverId: 'doh' }],
  });

  const added = addDnsMatchRuleSets(def, 0, ['rs-c', 'rs-a']);
  deepEqual(dnsMatchRuleSetIds(added.matches[0]), ['rs-a', 'rs-b', 'rs-c']);

  const moved = moveDnsMatchRuleSet(added, 0, 2, 0);
  deepEqual(dnsMatchRuleSetIds(moved.matches[0]), ['rs-c', 'rs-a', 'rs-b']);

  const removed = removeDnsMatchRuleSet(moved, 0, 'rs-a');
  deepEqual(dnsMatchRuleSetIds(removed.matches[0]), ['rs-c', 'rs-b']);

  equal(dnsAddressNeedsBootstrap('dns.google/dns-query'), true);
  equal(dnsAddressNeedsBootstrap('1.1.1.1/dns-query'), false);

  // Switching a resolver from a domain address to an IP literal clears bootstrapId.
  const switchedToIp = updateDnsResolver(def, 'doh', { address: '1.1.1.1/dns-query' });
  equal(switchedToIp.resolvers[1].bootstrapId, '');

  // Manually attaching a bootstrapId to an IP-literal resolver fails validation.
  const badIpWithBoot = {
    id: 'dp-1',
    name: 'DNS',
    mode: 'local',
    localDns: definition({
      resolvers: [
        resolver('boot', { address: '223.5.5.5', protocol: 'udp' }),
        resolver('ip-doh', { address: '1.1.1.1/dns-query', protocol: 'https', bootstrapId: 'boot' }),
      ],
      defaultResolverId: 'ip-doh',
      matches: [],
    }),
  };
  const issues = validateDnsDraft(badIpWithBoot);
  equal(issues.some((issue) => issue.code === 'bootstrap_not_allowed'), true);
});

test('bootstrap candidates exclude self and cyclic chains', () => {
  setLocale('zh-CN');
  const chain = [
    resolver('a'),
    resolver('b', { bootstrapId: 'a' }),
    resolver('c', { bootstrapId: 'b' }),
    resolver('d'),
  ];
  deepEqual(bootstrapCandidates(chain, 'a').map((item) => item.id), ['d']);
  deepEqual(bootstrapCandidates(chain, 'b').map((item) => item.id), ['a', 'd']);
  deepEqual(bootstrapCandidates(chain, 'd').map((item) => item.id), ['a', 'b', 'c']);
});

test('outbound requirement labels and config scope resolution', () => {
  setLocale('zh-CN');
  equal(dnsOutboundRequirementLabel(''), '沿用配置绑定');
  equal(dnsOutboundRequirementLabel('required'), '需要配置绑定出口');
  equal(dnsOutboundRequirementLabel('builtin:DIRECT'), '使用内置直连');

  const found = policy({ id: 'dns-1' });
  const bound = resolveDnsScope({ id: 'cfg-1', name: '配置一', dnsPolicyRef: 'dns-1' }, [found]);
  equal(bound.state, 'bound');
  equal(bound.policy.id, 'dns-1');
  equal(bound.config.id, 'cfg-1');

  const unbound = resolveDnsScope({ id: 'cfg-2', name: '配置二' }, [found]);
  equal(unbound.state, 'unbound');

  const missing = resolveDnsScope({ id: 'cfg-3', name: '配置三', dnsPolicyRef: 'dns-gone' }, [found]);
  equal(missing.state, 'missing');
  equal(missing.ref, 'dns-gone');

  equal(resolveDnsScope(undefined, [found]), undefined);
});
