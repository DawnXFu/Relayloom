import { Alert, Input, Select } from 'antd';
import { useQueryClient } from '@tanstack/react-query';
import { PoliciesService } from '../../bindings/relayloom/internal/desktop';
import type { Classification } from '../../bindings/relayloom/internal/domain/resources/models';
import { read } from '../../shared/api';
import { useRuleLibrary } from '../../shared/catalog';
import { ensurePresetRuleSets, routingTemplates } from '../../shared/presets';
import { DetailModal, Field } from '../../shared/workbench';

export function RoutingTemplateModal({ close }: { close: () => void }) {
  const client = useQueryClient();
  const library = useRuleLibrary();
  const initial = { templateId: routingTemplates[0].id, name: routingTemplates[0].name };
  return <DetailModal title="从预置模板创建分流策略" okText="创建策略" initial={initial} close={close} save={async (value) => {
    const template = routingTemplates.find((item) => item.id === value.templateId) ?? routingTemplates[0];
    const { setIds } = await ensurePresetRuleSets(library.data);
    const classifications: Classification[] = template.classifications.map((row) => ({
      id: '',
      name: row.name,
      isFinal: row.isFinal,
      ruleSetIds: row.packIds.map((id) => setIds.get(id)!).filter(Boolean),
    }));
    await read(PoliciesService.CreateRouting({ name: value.name, classifications }));
    await client.invalidateQueries();
  }}>{(value, set) => {
    const selected = routingTemplates.find((item) => item.id === value.templateId) ?? routingTemplates[0];
    return <>
      <Alert showIcon type="info" title="自动导入缺失的内置规则集，并生成独立的分流策略；创建后可在配置工作台为各分类绑定出口。" />
      <Field label="预置模板"><Select value={value.templateId} options={routingTemplates.map((item) => ({ value: item.id, label: item.name }))}
        onChange={(templateId) => {
          const next = routingTemplates.find((item) => item.id === templateId);
          set({ templateId, name: next?.name ?? value.name });
        }} /></Field>
      <p className="muted">{selected.description}</p>
      <Field label="策略名称"><Input value={value.name} onChange={(e) => set({ ...value, name: e.target.value })} /></Field>
    </>;
  }}</DetailModal>;
}

export function DNSTemplateModal({ close }: { close: () => void }) {
  const client = useQueryClient();
  const library = useRuleLibrary();
  return <DetailModal title="从预置模板创建 DNS 策略" okText="创建策略" initial="标准国内外分流 DNS" close={close} save={async (name) => {
    const { setIds } = await ensurePresetRuleSets(library.data);
    const overseasSet = setIds.get('overseas_dev');
    const aiSet = setIds.get('ai_services');
    const matches = [overseasSet, aiSet].filter((id): id is string => Boolean(id)).map((ruleSetId) => ({ ruleSetId, resolverId: 'res-overseas' }));
    await read(PoliciesService.CreateDNS({
      policy: {
        id: '',
        revision: '',
        name,
        requirements: [
          { id: 'req-direct', name: '国内直连' },
          { id: 'req-proxy', name: '代理出口' },
        ],
        resolvers: [
          { id: 'res-cn', name: '阿里 DNS (UDP)', protocol: 'udp', address: '223.5.5.5:53', requirementId: 'req-direct' },
          { id: 'res-overseas', name: 'Cloudflare DoH', protocol: 'https', address: '1.1.1.1/dns-query', requirementId: 'req-proxy' },
        ],
        defaultResolverId: 'res-cn',
        matches,
      },
    }));
    await client.invalidateQueries();
  }}>{(name, set) => <>
    <Alert showIcon type="info" title="海外与 AI 服务域名使用 Cloudflare DoH（1.1.1.1/dns-query，建议绑定代理出口），其余默认与节点引导使用阿里 DNS（223.5.5.5:53，建议绑定 DIRECT），兼容 sing-box 与 Mihomo 且无引导循环。" />
    <Field label="策略名称"><Input value={name} onChange={(e) => set(e.target.value)} /></Field>
  </>}</DetailModal>;
}
