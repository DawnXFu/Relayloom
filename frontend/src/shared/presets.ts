import { ResourcesService } from '../bindings/relayloom/internal/desktop';
import type { RuleLibrary } from '../bindings/relayloom/internal/desktop/models';
import type { RuleAtom } from '../bindings/relayloom/internal/domain/resources/models';
import { read } from './api';

export interface PresetRulePack {
  id: string;
  name: string;
  description: string;
  matchKind: 'domain' | 'ip' | 'mixed';
  atoms: RuleAtom[];
}

export const presetRulePacks: PresetRulePack[] = [
  {
    id: 'lan',
    name: '局域网与私有地址（LAN）',
    description: 'RFC 私有网段、本地回环及 .local / .localhost 域名',
    matchKind: 'mixed',
    atoms: [
      { kind: 'suffix', value: 'local' },
      { kind: 'suffix', value: 'localhost' },
      { kind: 'cidr', value: '10.0.0.0/8' },
      { kind: 'cidr', value: '100.64.0.0/10' },
      { kind: 'cidr', value: '127.0.0.0/8' },
      { kind: 'cidr', value: '169.254.0.0/16' },
      { kind: 'cidr', value: '172.16.0.0/12' },
      { kind: 'cidr', value: '192.168.0.0/16' },
      { kind: 'cidr', value: '::1/128' },
      { kind: 'cidr', value: 'fc00::/7' },
      { kind: 'cidr', value: 'fe80::/10' },
    ],
  },
  {
    id: 'cn_domains',
    name: '常用国内直连域名（基础）',
    description: '.cn 域名及国内常用站点后缀（适用于分流与 DNS 策略）',
    matchKind: 'domain',
    atoms: [
      { kind: 'suffix', value: 'cn' },
      { kind: 'suffix', value: 'baidu.com' },
      { kind: 'suffix', value: 'qq.com' },
      { kind: 'suffix', value: 'wechat.com' },
      { kind: 'suffix', value: 'weixin.qq.com' },
      { kind: 'suffix', value: 'taobao.com' },
      { kind: 'suffix', value: 'tmall.com' },
      { kind: 'suffix', value: 'jd.com' },
      { kind: 'suffix', value: 'bilibili.com' },
      { kind: 'suffix', value: 'zhihu.com' },
      { kind: 'suffix', value: '163.com' },
      { kind: 'suffix', value: '126.com' },
      { kind: 'suffix', value: 'alipay.com' },
      { kind: 'suffix', value: 'meituan.com' },
      { kind: 'suffix', value: 'douyin.com' },
      { kind: 'suffix', value: 'bytedance.com' },
      { kind: 'suffix', value: 'xiaomi.com' },
      { kind: 'suffix', value: 'mi.com' },
      { kind: 'suffix', value: 'huawei.com' },
      { kind: 'suffix', value: '12306.cn' },
    ],
  },
  {
    id: 'ai_services',
    name: '常用 AI 服务域名',
    description: 'OpenAI / Claude / Gemini / Cursor / Perplexity 等常见 AI 服务域名',
    matchKind: 'domain',
    atoms: [
      { kind: 'suffix', value: 'openai.com' },
      { kind: 'suffix', value: 'chatgpt.com' },
      { kind: 'suffix', value: 'oaistatic.com' },
      { kind: 'suffix', value: 'oaiusercontent.com' },
      { kind: 'suffix', value: 'anthropic.com' },
      { kind: 'suffix', value: 'claude.ai' },
      { kind: 'suffix', value: 'gemini.google.com' },
      { kind: 'suffix', value: 'generativelanguage.googleapis.com' },
      { kind: 'suffix', value: 'aistudio.google.com' },
      { kind: 'suffix', value: 'perplexity.ai' },
      { kind: 'suffix', value: 'cursor.sh' },
      { kind: 'suffix', value: 'cursor.com' },
      { kind: 'suffix', value: 'poe.com' },
    ],
  },
  {
    id: 'overseas_dev',
    name: '常用海外与开发平台',
    description: 'Google / YouTube / GitHub / Telegram / X / Wikipedia / Docker / npm',
    matchKind: 'domain',
    atoms: [
      { kind: 'suffix', value: 'google.com' },
      { kind: 'suffix', value: 'googleapis.com' },
      { kind: 'suffix', value: 'gstatic.com' },
      { kind: 'suffix', value: 'youtube.com' },
      { kind: 'suffix', value: 'googlevideo.com' },
      { kind: 'suffix', value: 'ytimg.com' },
      { kind: 'suffix', value: 'github.com' },
      { kind: 'suffix', value: 'githubusercontent.com' },
      { kind: 'suffix', value: 'githubassets.com' },
      { kind: 'suffix', value: 'telegram.org' },
      { kind: 'suffix', value: 't.me' },
      { kind: 'suffix', value: 'x.com' },
      { kind: 'suffix', value: 'twitter.com' },
      { kind: 'suffix', value: 'wikipedia.org' },
      { kind: 'suffix', value: 'docker.com' },
      { kind: 'suffix', value: 'npmjs.org' },
      { kind: 'suffix', value: 'cloudflare.com' },
    ],
  },
  {
    id: 'ads_basic',
    name: '常见广告与追踪（基础）',
    description: '常见广告与追踪域名基础列表',
    matchKind: 'domain',
    atoms: [
      { kind: 'suffix', value: 'doubleclick.net' },
      { kind: 'suffix', value: 'googlesyndication.com' },
      { kind: 'suffix', value: 'googleadservices.com' },
      { kind: 'suffix', value: 'adservice.google.com' },
      { kind: 'suffix', value: 'ads.twitter.com' },
      { kind: 'suffix', value: 'analytics.tiktok.com' },
    ],
  },
];

export interface RoutingTemplate {
  id: string;
  name: string;
  description: string;
  classifications: { name: string; packIds: string[]; isFinal: boolean }[];
}

export const routingTemplates: RoutingTemplate[] = [
  {
    id: 'standard_split',
    name: '标准国内外分流',
    description: '局域网直连 → 广告拦截 → AI 服务 → 海外开发平台 → 国内直连 → 兜底（新建后在配置工作台绑定各自出口）',
    classifications: [
      { name: '局域网直连', packIds: ['lan'], isFinal: false },
      { name: '广告拦截', packIds: ['ads_basic'], isFinal: false },
      { name: 'AI 服务', packIds: ['ai_services'], isFinal: false },
      { name: '海外与开发', packIds: ['overseas_dev'], isFinal: false },
      { name: '国内直连', packIds: ['cn_domains'], isFinal: false },
      { name: '兜底流量', packIds: [], isFinal: true },
    ],
  },
  {
    id: 'global_proxy',
    name: '全局代理（仅局域网直连）',
    description: '仅局域网与私有地址直连，其余流量全部走兜底出口',
    classifications: [
      { name: '局域网直连', packIds: ['lan'], isFinal: false },
      { name: '兜底流量', packIds: [], isFinal: true },
    ],
  },
];

const atomTextKind: Record<string, string> = {
  domain: 'DOMAIN',
  suffix: 'DOMAIN-SUFFIX',
  keyword: 'DOMAIN-KEYWORD',
  cidr: 'IP-CIDR',
};

export function formatRuleAtoms(atoms: RuleAtom[]): string {
  return atoms
    .map((item) => (item.kind === 'cidr' && item.value.includes(':') ? 'IP-CIDR6' : atomTextKind[item.kind]) + ',' + item.value)
    .join('\n');
}

export async function ensurePresetRuleSets(library?: RuleLibrary): Promise<{
  setIds: Map<string, string>;
  createdNodes: number;
  createdSets: number;
}> {
  const current = library ?? await read(ResourcesService.ListRules());
  const nodeByName = new Map((current.nodes ?? []).map((n) => [n.name, n.id]));
  const setByName = new Map((current.sets ?? []).filter((s) => !s.owner).map((s) => [s.name, s.id]));
  const setIds = new Map<string, string>();
  let createdNodes = 0;
  let createdSets = 0;
  for (const pack of presetRulePacks) {
    let nodeId = nodeByName.get(pack.name);
    if (!nodeId) {
      const saved = await read(ResourcesService.SaveRuleNode({
        name: pack.name,
        sourceKind: 'preset',
        atoms: pack.atoms,
      }));
      nodeId = saved.id;
      nodeByName.set(pack.name, nodeId);
      createdNodes++;
    }
    let setId = setByName.get(pack.name);
    if (!setId) {
      const savedSet = await read(ResourcesService.SaveRuleSet({
        name: pack.name,
        members: [{ kind: 'rule_node', id: nodeId }],
      }));
      setId = savedSet.id;
      setByName.set(pack.name, setId);
      createdSets++;
    }
    setIds.set(pack.id, setId);
  }
  return { setIds, createdNodes, createdSets };
}

export async function restorePresetRuleSets(
  library: RuleLibrary | undefined,
  mode: 'missing' | 'reset',
): Promise<{
  setIds: Map<string, string>;
  createdNodes: number;
  updatedNodes: number;
  createdSets: number;
}> {
  const current = library ?? await read(ResourcesService.ListRules());
  const nodes = current.nodes ?? [];
  const nodeByName = new Map(nodes.map((n) => [n.name, n]));
  const setByName = new Map((current.sets ?? []).filter((s) => !s.owner).map((s) => [s.name, s]));
  const setIds = new Map<string, string>();
  let createdNodes = 0;
  let updatedNodes = 0;
  let createdSets = 0;
  for (const pack of presetRulePacks) {
    const existing = nodeByName.get(pack.name);
    let nodeId = existing?.id;
    if (!nodeId) {
      const saved = await read(ResourcesService.SaveRuleNode({
        name: pack.name,
        sourceKind: 'preset',
        atoms: pack.atoms,
      }));
      nodeId = saved.id;
      nodeByName.set(pack.name, saved);
      createdNodes++;
    } else if (mode === 'reset' && existing) {
      const saved = await read(ResourcesService.SaveRuleNode({
        id: existing.id,
        name: pack.name,
        sourceKind: 'preset',
        atoms: pack.atoms,
        expectedRevision: existing.revision,
      }));
      nodeByName.set(pack.name, saved);
      updatedNodes++;
    }
    let setId = setByName.get(pack.name)?.id;
    if (!setId) {
      const savedSet = await read(ResourcesService.SaveRuleSet({
        name: pack.name,
        members: [{ kind: 'rule_node', id: nodeId }],
      }));
      setId = savedSet.id;
      setByName.set(pack.name, savedSet);
      createdSets++;
    }
    setIds.set(pack.id, setId);
  }
  return { setIds, createdNodes, updatedNodes, createdSets };
}
