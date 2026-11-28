import type { MockDatabase, PresetKey } from '../types/domain';

function createDefaultDb(): MockDatabase {
  return {
    presetName: '标准综合场景（默认）',
    sources: [
      {
        id: 'src-yuanshan',
        name: '远山订阅',
        kind: 'subscription',
        entries: [
          {
            id: 'ent-ys-a',
            label: '入口 A（主线路）',
            inputType: 'url',
            addressMasked: 'https://example.invalid/sub/••••a1',
            refreshStatus: 'updated',
            lastRefreshTime: '14:28',
            lastSuccessTime: '14:28',
            nodeCount: 4,
            rawRecords: [
              {
                id: 'raw-1',
                label: '记录 001 · 东京 A',
                kind: 'node',
                parseStatus: 'full',
                maskedPreview: 'type: example-a\nserver: jp-a.example.invalid\nport: 443\ncredential: ••••••••',
              },
              {
                id: 'raw-2',
                label: '记录 002 · 新加坡 B',
                kind: 'node',
                parseStatus: 'partial',
                reason: '示例扩展字段未识别，已按基础定义保留',
                maskedPreview: 'type: example-b\nserver: sg-b.example.invalid\nextra: [unsupported]\ncredential: ••••••••',
              },
              {
                id: 'raw-3',
                label: '记录 003 · 流量提示头',
                kind: 'non_node',
                parseStatus: 'ignored',
                reason: '非节点元信息，不进入逻辑节点清单',
                maskedPreview: 'subscription-userinfo: upload=••••; download=••••; total=••••',
              },
            ],
          },
          {
            id: 'ent-ys-b',
            label: '入口 B（备用线路）',
            inputType: 'url',
            addressMasked: 'https://example.invalid/sub/••••b2',
            refreshStatus: 'failed',
            lastRefreshTime: '14:28',
            lastSuccessTime: '13:42',
            errorReason: '请求超时（模拟：入口 B 未响应，继续使用 13:42 有效快照）',
            nodeCount: 2,
            rawRecords: [
              {
                id: 'raw-4',
                label: '快照记录 · 洛杉矶 C',
                kind: 'node',
                parseStatus: 'full',
                maskedPreview: 'type: example-a\nserver: us-c.example.invalid\ncredential: ••••••••',
              },
            ],
          },
        ],
        logicalNodes: [
          {
            id: 'node-tokyo-a',
            sourceId: 'src-yuanshan',
            name: '东京 A',
            lastDetectTime: '14:21',
            connectionDefs: [
              {
                id: 'cd-tokyo-1',
                protocol: '示例协议 A · TLS',
                endpointMasked: 'jp-a.example.invalid:443',
                tcpStatus: 'passed',
                tcpLatencyMs: 86,
                udpStatus: 'passed',
                exitIp: '192.0.2.10',
                geoRef: '日本（示例）',
                detectTime: '14:21',
              },
              {
                id: 'cd-tokyo-2',
                protocol: '示例协议 B · QUIC',
                endpointMasked: 'jp-a2.example.invalid:8443',
                tcpStatus: 'failed',
                udpStatus: 'unconfirmed',
                errorReason: '检测目标未响应',
                detectTime: '14:21',
              },
            ],
          },
          {
            id: 'node-sg-b',
            sourceId: 'src-yuanshan',
            name: '新加坡 B',
            lastDetectTime: '14:20',
            connectionDefs: [
              {
                id: 'cd-sg-1',
                protocol: '示例协议 A',
                endpointMasked: 'sg-b.example.invalid:443',
                tcpStatus: 'failed',
                udpStatus: 'unconfirmed',
                errorReason: '连接被重置（示例）',
                detectTime: '14:20',
              },
            ],
          },
          {
            id: 'node-la-c',
            sourceId: 'src-yuanshan',
            name: '洛杉矶 C',
            connectionDefs: [
              {
                id: 'cd-la-1',
                protocol: '示例协议 A',
                endpointMasked: 'us-c.example.invalid:443',
                tcpStatus: 'untested',
                udpStatus: 'untested',
              },
            ],
          },
          {
            id: 'node-tokyo-d',
            sourceId: 'src-yuanshan',
            name: '东京 D（新增）',
            lastDetectTime: '14:28',
            connectionDefs: [
              {
                id: 'cd-tokyod-1',
                protocol: '示例协议 A',
                endpointMasked: 'jp-d.example.invalid:443',
                tcpStatus: 'passed',
                tcpLatencyMs: 92,
                udpStatus: 'passed',
                exitIp: '192.0.2.24',
                geoRef: '日本（示例）',
                detectTime: '14:28',
              },
            ],
          },
        ],
        refreshChanges: [
          {
            id: 'chg-1',
            kind: 'added',
            targetName: '东京 D（新增）',
            impact: '动态来源组自动包含该节点',
          },
          {
            id: 'chg-2',
            kind: 'removed',
            targetName: '香港旧节点',
            impact: '若存在固定引用将保留缺失提示，不自动替换',
          },
          {
            id: 'chg-3',
            kind: 'modified',
            targetName: '新加坡 B',
            impact: '连接定义变化；节点独立检测结果未自动覆盖',
          },
          {
            id: 'chg-4',
            kind: 'meta',
            targetName: '订阅流量元信息',
            impact: '可信示例元信息更新；不代表连通性检测结果',
          },
        ],
      },
      {
        id: 'src-haian',
        name: '海岸订阅',
        kind: 'subscription',
        entries: [
          {
            id: 'ent-ha-1',
            label: '默认入口',
            inputType: 'url',
            addressMasked: 'https://coast.example.invalid/••••9f',
            refreshStatus: 'updated',
            lastRefreshTime: '14:28',
            lastSuccessTime: '14:28',
            nodeCount: 2,
            rawRecords: [
              {
                id: 'raw-ha-1',
                label: '记录 001 · 首尔 01',
                kind: 'node',
                parseStatus: 'full',
                maskedPreview: 'type: example-a\nserver: kr-1.example.invalid\ncredential: ••••••••',
              },
            ],
          },
        ],
        logicalNodes: [
          {
            id: 'node-kr-1',
            sourceId: 'src-haian',
            name: '首尔 01',
            lastDetectTime: '14:25',
            connectionDefs: [
              {
                id: 'cd-kr-1',
                protocol: '示例协议 A',
                endpointMasked: 'kr-1.example.invalid:443',
                tcpStatus: 'passed',
                tcpLatencyMs: 64,
                udpStatus: 'passed',
                exitIp: '192.0.2.88',
                geoRef: '韩国（示例）',
                detectTime: '14:25',
              },
            ],
          },
          {
            id: 'node-tw-1',
            sourceId: 'src-haian',
            name: '台北 01',
            lastDetectTime: '14:25',
            connectionDefs: [
              {
                id: 'cd-tw-1',
                protocol: '示例协议 A',
                endpointMasked: 'tw-1.example.invalid:443',
                tcpStatus: 'passed',
                tcpLatencyMs: 52,
                udpStatus: 'passed',
                exitIp: '192.0.2.99',
                geoRef: '中国台湾（示例）',
                detectTime: '14:25',
              },
            ],
          },
        ],
        refreshChanges: [],
      },
      {
        id: 'src-manual',
        name: '自建节点',
        kind: 'manual',
        entries: [
          {
            id: 'ent-man-1',
            label: '手工维护列表',
            inputType: 'uri_base64',
            addressMasked: 'uri://manual-entries/••••',
            refreshStatus: 'static',
            lastSuccessTime: '11:10',
            nodeCount: 2,
            rawRecords: [
              {
                id: 'raw-man-1',
                label: '手工记录 · 自建节点 A',
                kind: 'node',
                parseStatus: 'full',
                maskedPreview: 'type: manual\nserver: home.example.invalid\ncredential: ••••••••',
              },
            ],
          },
        ],
        logicalNodes: [
          {
            id: 'node-self-a',
            sourceId: 'src-manual',
            name: '自建节点 A',
            lastDetectTime: '14:15',
            connectionDefs: [
              {
                id: 'cd-self-a',
                protocol: '示例协议 A',
                endpointMasked: 'home-a.example.invalid:443',
                tcpStatus: 'failed',
                udpStatus: 'failed',
                errorReason: '握手超时（模拟检测失败，仍可被选择）',
                detectTime: '14:15',
              },
            ],
          },
          {
            id: 'node-self-b',
            sourceId: 'src-manual',
            name: '自建节点 B',
            lastDetectTime: '14:15',
            connectionDefs: [
              {
                id: 'cd-self-b',
                protocol: '示例协议 A',
                endpointMasked: 'home-b.example.invalid:443',
                tcpStatus: 'passed',
                tcpLatencyMs: 41,
                udpStatus: 'passed',
                exitIp: '192.0.2.150',
                geoRef: '本地机房（示例）',
                detectTime: '14:15',
              },
            ],
          },
        ],
        refreshChanges: [],
      },
    ],
    publicGroups: [
      {
        id: 'grp-ai',
        name: 'AI 出口',
        ownership: 'public',
        mode: 'urltest',
        members: [
          { id: 'gm-1', kind: 'dynamic_source', refId: 'src-yuanshan' },
          { id: 'gm-2', kind: 'fixed_node', refId: 'node-self-a' },
          { id: 'gm-3', kind: 'subgroup', refId: 'grp-manual' },
        ],
      },
      {
        id: 'grp-manual',
        name: '手动选择',
        ownership: 'public',
        mode: 'select',
        members: [
          { id: 'gm-4', kind: 'dynamic_source', refId: 'src-yuanshan' },
          { id: 'gm-5', kind: 'dynamic_source', refId: 'src-haian' },
          { id: 'gm-6', kind: 'fixed_node', refId: 'node-self-b' },
        ],
      },
      {
        id: 'grp-empty',
        name: '待完善组',
        ownership: 'public',
        mode: 'fixed',
        members: [],
      },
      {
        id: 'grp-backup',
        name: '备用出口（范围外）',
        ownership: 'public',
        mode: 'select',
        members: [{ id: 'gm-7', kind: 'dynamic_source', refId: 'src-haian' }],
      },
    ],
    ruleNodes: [
      {
        id: 'rn-ai-domain',
        name: 'AI 域名',
        originType: 'remote',
        remoteUrl: 'https://example.invalid/rules/ai.txt',
        matchType: '域名 / 后缀',
        contentSummary: '远程引用（客户端负责更新）',
        compatNote: '保留远程更新语义；若目标不支持远程规则集将阻断对应目标',
      },
      {
        id: 'rn-lan',
        name: '本地网络',
        originType: 'manual',
        matchType: 'IPv4 / IPv6 CIDR',
        contentSummary: '192.168.0.0/16, 10.0.0.0/8, fc00::/7',
      },
      {
        id: 'rn-custom-domain',
        name: '自定义域名',
        originType: 'file',
        matchType: '域名',
        contentSummary: '本地导入 · 12 条域名规则',
      },
      {
        id: 'rn-media',
        name: '流媒体域名',
        originType: 'preset',
        matchType: '域名 / 关键字',
        contentSummary: '许可核验后预置规则集节点',
      },
      {
        id: 'rn-ads',
        name: '广告规则',
        originType: 'remote',
        remoteUrl: 'https://example.invalid/rules/ads.txt',
        matchType: '域名 / 拒绝列表',
        contentSummary: '远程引用',
      },
    ],
    publicRuleSets: [
      {
        id: 'rs-ai',
        name: 'AI 服务',
        ownership: 'public',
        items: [
          { id: 'rsi-1', kind: 'rule_node', refId: 'rn-ai-domain' },
          { id: 'rsi-2', kind: 'rule_node', refId: 'rn-custom-domain' },
        ],
      },
      {
        id: 'rs-lan',
        name: '局域网',
        ownership: 'public',
        items: [{ id: 'rsi-3', kind: 'rule_node', refId: 'rn-lan' }],
      },
      {
        id: 'rs-media',
        name: '流媒体',
        ownership: 'public',
        items: [{ id: 'rsi-4', kind: 'rule_node', refId: 'rn-media' }],
      },
    ],
    privateRuleSets: [
      {
        id: 'prs-ai-extra',
        name: '自定义 AI 规则',
        ownership: 'private',
        ownerPolicyId: 'pol-daily',
        items: [{ id: 'prsi-1', kind: 'rule_node', refId: 'rn-custom-domain' }],
      },
    ],
    routingPolicies: [
      {
        id: 'pol-daily',
        name: '日常分流',
        categories: [
          { id: 'cat-lan', name: '局域网', ruleRefs: [{ kind: 'rule_set', refId: 'rs-lan' }] },
          {
            id: 'cat-ai',
            name: 'AI 服务',
            ruleRefs: [
              { kind: 'rule_set', refId: 'rs-ai' },
              { kind: 'rule_set', refId: 'prs-ai-extra' },
            ],
          },
          { id: 'cat-video', name: '视频', ruleRefs: [{ kind: 'rule_set', refId: 'rs-media' }] },
          { id: 'cat-ads', name: '广告', ruleRefs: [{ kind: 'rule_node', refId: 'rn-ads' }] },
          { id: 'cat-fallback', name: '其他流量', ruleRefs: [], isFallback: true },
        ],
      },
      {
        id: 'pol-lite',
        name: '轻量分流',
        categories: [
          { id: 'cat-lite-lan', name: '局域网', ruleRefs: [{ kind: 'rule_set', refId: 'rs-lan' }] },
          { id: 'cat-lite-ai', name: 'AI 服务', ruleRefs: [{ kind: 'rule_set', refId: 'rs-ai' }] },
          { id: 'cat-lite-fallback', name: '其他流量', ruleRefs: [], isFallback: true },
        ],
      },
    ],
    dnsPolicies: [
      {
        id: 'dns-basic',
        name: '基础 DNS',
        resolvers: [
          {
            id: 'res-sys',
            name: '系统解析器',
            protocol: 'system',
            address: 'system://local',
            logicalOutboundNeedId: 'need-local',
            logicalOutboundNeedLabel: '本地解析',
          },
          {
            id: 'res-doh',
            name: 'DoH 解析器',
            protocol: 'doh',
            address: 'https://dns.example.invalid/dns-query',
            logicalOutboundNeedId: 'need-remote',
            logicalOutboundNeedLabel: '远端解析',
          },
        ],
        rules: [
          { id: 'dr-1', matchLabel: '局域网规则', resolverId: 'res-sys' },
          { id: 'dr-2', matchLabel: 'AI 域名', resolverId: 'res-doh' },
          { id: 'dr-def', matchLabel: '默认未命中', resolverId: 'res-doh', isDefault: true },
        ],
      },
      {
        id: 'dns-local',
        name: '纯本地解析',
        resolvers: [
          {
            id: 'res-sys-only',
            name: '系统解析器',
            protocol: 'system',
            address: 'system://local',
            logicalOutboundNeedId: 'need-local-only',
            logicalOutboundNeedLabel: '本地解析',
          },
        ],
        rules: [{ id: 'dr-only-def', matchLabel: '默认未命中', resolverId: 'res-sys-only', isDefault: true }],
      },
    ],
    configs: [
      {
        id: 'cfg-daily',
        name: '日常工作',
        description: '主工作台配置 · 两个公共策略共享自建与订阅资源',
        scope: [
          { id: 'sc-1', kind: 'dynamic_source', refId: 'src-yuanshan' },
          { id: 'sc-2', kind: 'dynamic_source', refId: 'src-haian' },
          { id: 'sc-3', kind: 'fixed_node', refId: 'node-self-a' },
          { id: 'sc-4', kind: 'fixed_node', refId: 'node-self-b' },
          { id: 'sc-5', kind: 'public_group', refId: 'grp-ai' },
          { id: 'sc-6', kind: 'public_group', refId: 'grp-manual' },
        ],
        privateGroups: [
          {
            id: 'pgrp-video',
            name: '视频出口',
            ownership: 'private',
            ownerConfigId: 'cfg-daily',
            mode: 'select',
            members: [
              { id: 'pgm-1', kind: 'dynamic_source', refId: 'src-haian' },
              { id: 'pgm-2', kind: 'fixed_node', refId: 'node-self-b' },
            ],
          },
        ],
        routingPolicyId: 'pol-daily',
        routeBindings: {
          'cat-lan': { kind: 'builtin', refId: 'DIRECT' },
          'cat-ai': { kind: 'group', refId: 'grp-ai' },
          'cat-video': { kind: 'group', refId: 'pgrp-video' },
          'cat-ads': { kind: 'builtin', refId: 'REJECT' },
          'cat-fallback': { kind: 'group', refId: 'grp-manual' },
        },
        dnsPolicyId: 'dns-basic',
        dnsBindings: {
          'need-local': { kind: 'builtin', refId: 'DIRECT' },
          'need-remote': null, // Intentionally unbound to demonstrate sing-box stale artifact + independent mihomo/uri!
        },
        targets: [
          {
            id: 'tgt-daily-mihomo',
            format: 'mihomo',
            name: 'Mihomo',
            extLabel: 'YAML',
            lastAttemptStatus: 'success',
            lastAttemptTime: '14:28',
            hasValidArtifact: true,
            isStale: false,
            lastValidTime: '14:28',
            accessEnabled: true,
            tokenVersion: 1,
            urlTokenMasked: 'http://127.0.0.1:18080/sub/mihomo/••••k9',
          },
          {
            id: 'tgt-daily-singbox',
            format: 'singbox',
            name: 'sing-box',
            extLabel: 'JSON',
            lastAttemptStatus: 'failed',
            lastAttemptTime: '14:28',
            lastError: 'DNS 逻辑出口需求「远端解析」未绑定实际出口；保留 13:42 的旧产物。',
            hasValidArtifact: true,
            isStale: true,
            lastValidTime: '13:42',
            accessEnabled: true,
            tokenVersion: 1,
            urlTokenMasked: 'http://127.0.0.1:18080/sub/singbox/••••m2',
          },
          {
            id: 'tgt-daily-uri',
            format: 'uri',
            name: '节点订阅',
            extLabel: 'URI / Base64',
            lastAttemptStatus: 'success',
            lastAttemptTime: '14:28',
            hasValidArtifact: true,
            isStale: false,
            lastValidTime: '14:28',
            accessEnabled: false,
            tokenVersion: 1,
            urlTokenMasked: 'http://127.0.0.1:18080/sub/uri/••••p4',
          },
        ],
      },
      {
        id: 'cfg-personal',
        name: '个人配置',
        description: '共享「日常分流」策略，但绑定不同出口',
        scope: [
          { id: 'sc-p1', kind: 'dynamic_source', refId: 'src-haian' },
          { id: 'sc-p2', kind: 'public_group', refId: 'grp-manual' },
        ],
        privateGroups: [],
        routingPolicyId: 'pol-daily',
        routeBindings: {
          'cat-lan': { kind: 'builtin', refId: 'DIRECT' },
          'cat-ai': { kind: 'group', refId: 'grp-manual' },
          'cat-video': { kind: 'group', refId: 'grp-manual' },
          'cat-ads': { kind: 'builtin', refId: 'REJECT' },
          'cat-fallback': { kind: 'builtin', refId: 'DIRECT' },
        },
        dnsPolicyId: 'dns-local',
        dnsBindings: {
          'need-local-only': { kind: 'builtin', refId: 'DIRECT' },
        },
        targets: [
          {
            id: 'tgt-p-mihomo',
            format: 'mihomo',
            name: 'Mihomo',
            extLabel: 'YAML',
            lastAttemptStatus: 'success',
            lastAttemptTime: '14:28',
            hasValidArtifact: true,
            isStale: false,
            lastValidTime: '14:28',
            accessEnabled: true,
            tokenVersion: 1,
            urlTokenMasked: 'http://127.0.0.1:18080/sub/mihomo/••••x7',
          },
          {
            id: 'tgt-p-singbox',
            format: 'singbox',
            name: 'sing-box',
            extLabel: 'JSON',
            lastAttemptStatus: 'success',
            lastAttemptTime: '14:28',
            hasValidArtifact: true,
            isStale: false,
            lastValidTime: '14:28',
            accessEnabled: false,
            tokenVersion: 1,
            urlTokenMasked: 'http://127.0.0.1:18080/sub/singbox/••••q1',
          },
          {
            id: 'tgt-p-uri',
            format: 'uri',
            name: '节点订阅',
            extLabel: 'URI / Base64',
            lastAttemptStatus: 'success',
            lastAttemptTime: '14:28',
            hasValidArtifact: true,
            isStale: false,
            lastValidTime: '14:28',
            accessEnabled: false,
            tokenVersion: 1,
            urlTokenMasked: 'http://127.0.0.1:18080/sub/uri/••••z3',
          },
        ],
      },
      {
        id: 'cfg-mobile',
        name: '移动设备',
        description: '轻量分流 + 无 DNS 策略',
        scope: [
          { id: 'sc-m1', kind: 'dynamic_source', refId: 'src-yuanshan' },
          { id: 'sc-m2', kind: 'public_group', refId: 'grp-manual' },
        ],
        privateGroups: [],
        routingPolicyId: 'pol-lite',
        routeBindings: {
          'cat-lite-lan': { kind: 'builtin', refId: 'DIRECT' },
          'cat-lite-ai': { kind: 'group', refId: 'grp-manual' },
          'cat-lite-fallback': { kind: 'group', refId: 'grp-manual' },
        },
        dnsBindings: {},
        targets: [
          {
            id: 'tgt-m-mihomo',
            format: 'mihomo',
            name: 'Mihomo',
            extLabel: 'YAML',
            lastAttemptStatus: 'success',
            lastAttemptTime: '14:10',
            hasValidArtifact: true,
            isStale: false,
            lastValidTime: '14:10',
            accessEnabled: false,
            tokenVersion: 1,
            urlTokenMasked: 'http://127.0.0.1:18080/sub/mihomo/••••m8',
          },
          {
            id: 'tgt-m-uri',
            format: 'uri',
            name: '节点订阅',
            extLabel: 'URI / Base64',
            lastAttemptStatus: 'success',
            lastAttemptTime: '14:10',
            hasValidArtifact: true,
            isStale: false,
            lastValidTime: '14:10',
            accessEnabled: false,
            tokenVersion: 1,
            urlTokenMasked: 'http://127.0.0.1:18080/sub/uri/••••m9',
          },
        ],
      },
    ],
    settings: {
      closeAction: 'ask',
      autoDetectOnImport: false,
      maskSensitive: true,
    },
  };
}

export function buildPresetDb(key: PresetKey): MockDatabase {
  const db = createDefaultDb();
  if (key === 'default') return db;

  if (key === 'first_fail') {
    db.presetName = '首次失败与无快照场景';
    // Source B entry failed on first try with no snapshot
    db.sources[0].entries[1] = {
      ...db.sources[0].entries[1],
      refreshStatus: 'failed',
      lastRefreshTime: '14:30',
      lastSuccessTime: undefined,
      errorReason: '首次获取失败：远端连接被拒绝，尚无最近有效快照',
      nodeCount: 0,
      rawRecords: [],
    };
    // sing-box target in daily config failed on first try with no valid artifact
    const sb = db.configs[0].targets.find((t) => t.format === 'singbox');
    if (sb) {
      sb.hasValidArtifact = false;
      sb.isStale = false;
      sb.lastValidTime = undefined;
      sb.accessEnabled = false;
      sb.lastAttemptStatus = 'failed';
      sb.lastError = '首次生成失败：DNS「远端解析」未绑定出口，且尚无有效产物，不能交付伪内容。';
    }
    return db;
  }

  if (key === 'empty') {
    db.presetName = '空配置工作台场景';
    db.configs = [];
    return db;
  }

  // long_text
  db.presetName = '长文本与窄窗压力测试场景';
  db.configs[0].name = '跨区域多团队研发与流媒体分流超长测试配置名称（2026 基准验证版）';
  db.configs[0].description =
    '用于验证在 1280×800、1100×800、900×720 及 800×700 窄窗下中文长标题、长描述、多状态标签与表格横向滚动不发生文档溢出或操作按钮遮挡';
  db.sources[0].logicalNodes[0].name =
    '日本东京高带宽多线融合中继测试节点（超长名称省略与完整可读性验证 001）';
  return db;
}
