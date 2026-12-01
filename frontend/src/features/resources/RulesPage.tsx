import { useState } from 'react';
import { Alert, Button, Input, Modal, Space, Tabs } from 'antd';
import { CopyOutlined, DeleteOutlined, EditOutlined, ExclamationCircleFilled, ShareAltOutlined } from '@ant-design/icons';
import { useQueryClient } from '@tanstack/react-query';
import { ResourcesService } from '../../bindings/relayloom/internal/desktop';
import type { RuleNodeSummary } from '../../bindings/relayloom/internal/desktop/models';
import type { RuleSet } from '../../bindings/relayloom/internal/domain/resources/models';
import { read } from '../../shared/api';
import { EntityCard, IconAction, Pill } from '../../shared/CardList';
import { useResourceNames, useRuleLibrary } from '../../shared/catalog';
import { PageHeader } from '../../shared/PageHeader';
import { subjectStatus } from '../../shared/presentation';
import { restorePresetRuleSets } from '../../shared/presets';
import { ConfirmCardModal, DataState, DetailModal, Field, ScopeTags, useAction } from '../../shared/workbench';
import type { ConfirmCard } from '../../shared/workbench';
import { SubjectStatusPill, useDiagnostics } from '../diagnostics/Diagnostics';
import { ruleSourceKinds } from './ruleLabels';
import { RuleNodeEditor } from './RuleNodeEditor';
import { RuleSetEditor } from './RuleSetEditor';

export function RulesPage({ owner }: { owner?: string }) {
  const [tab, setTab] = useState(owner ? 'sets' : 'nodes');
  const [search, setSearch] = useState('');
  const [notice, setNotice] = useState('');
  const library = useRuleLibrary();
  const diagnostics = useDiagnostics();
  const names = useResourceNames();
  const query = useQueryClient();
  const action = useAction();
  const [editNode, setEditNode] = useState<RuleNodeSummary | 'new'>();
  const [editSet, setEditSet] = useState<RuleSet | 'new'>();
  const [copy, setCopy] = useState<{ kind: 'node' | 'set'; row: RuleNodeSummary | RuleSet }>();
  const [restoring, setRestoring] = useState(false);
  const [confirm, setConfirm] = useState<ConfirmCard>();
  const contains = (name: string) => name.toLocaleLowerCase().includes(search.toLocaleLowerCase());
  const nodes = (library.data?.nodes ?? []).filter((row) => contains(row.name));
  const sets = (library.data?.sets ?? []).filter((row) => (row.owner ?? '') === (owner ?? '') && contains(row.name));
  function runRestore(mode: 'missing' | 'reset') {
    action.run(async () => {
      const result = await restorePresetRuleSets(library.data, mode);
      setNotice([result.createdNodes && `新增 ${result.createdNodes} 个预置节点`,
        result.updatedNodes && `恢复 ${result.updatedNodes} 个内置规则`,
        result.createdSets && `新增 ${result.createdSets} 个公共规则集`].filter(Boolean).join('，') || '内置规则已是最新状态。');
      setRestoring(false);
    });
  }
  function impact(row: RuleNodeSummary | RuleSet, publish: boolean) {
    action.run(async () => {
      const request = { id: row.id, expectedRevision: row.revision };
      const value = await read(publish ? ResourcesService.PreviewPublicizeRuleSet(request) : ResourcesService.PreviewDeleteRule(request));
      setConfirm({
        title: publish ? '公共化规则集' : '删除规则资源',
        subject: row.name,
        description: publish
          ? '规则集将变为公共资源，可供所有配置引用。'
          : '删除后引用它的策略与配置需要重新选择规则。',
        detail: (value.dependents ?? []).length > 0
          ? <><strong>受影响的直接引用</strong><ScopeTags items={(value.dependents ?? []).map((id) => names.get(id) ?? id)} /></>
          : <span className="muted">没有策略或配置直接引用该规则资源。</span>,
        confirmText: publish ? '确认公共化' : '确认删除',
        tone: publish ? 'warning' : 'danger',
        onConfirm: async () => {
          if (publish) await read(ResourcesService.PublicizeRuleSet({ token: value.token }));
          else await read(ResourcesService.DeleteRule({ token: value.token }));
          await query.invalidateQueries();
        },
      });
    });
  }
  const nodeList = <DataState empty={!nodes.length} text={search ? '没有匹配的规则集节点' : '暂无规则集节点'}
    subtext="规则集节点承载一组可复用的匹配规则。"
    action={!search ? <Button type="primary" onClick={() => setEditNode('new')}>新建规则集节点</Button> : undefined}>
    <div className="card-list">
      {nodes.map((row) => <EntityCard key={row.id} title={row.name}
        status={<>
          <Pill tone="accent">{ruleSourceKinds[row.sourceKind] ?? row.sourceKind}</Pill>
          <Pill>{row.format ?? '内联规则'}</Pill>
        </>}
        actions={<>
          <IconAction title="编辑" icon={<EditOutlined />} onClick={() => setEditNode(row)} />
          <IconAction title="复制" icon={<CopyOutlined />} onClick={() => setCopy({ kind: 'node', row })} />
          <IconAction title="删除" danger icon={<DeleteOutlined />} onClick={() => impact(row, false)} />
        </>} />)}
    </div>
  </DataState>;
  const setList = <DataState empty={!sets.length} text={search ? '没有匹配的规则集' : owner ? '暂无私有规则集' : '暂无公共规则集'}
    subtext="规则集把多个规则集节点组合成一个匹配范围。"
    action={!search ? <Button type="primary" onClick={() => setEditSet('new')}>{owner ? '新建私有规则集' : '新建规则集'}</Button> : undefined}>
    <div className="card-list">
      {sets.map((row) => {
        const status = subjectStatus(row.id, diagnostics.data);
        return <EntityCard key={row.id} title={row.name} count={row.members?.length ?? 0}
          status={<SubjectStatusPill text={status.text} color={status.color} subjectId={row.id} name={row.name} />}
          meta={<span>{row.members?.length ?? 0} 个成员</span>}
          actions={<>
            <IconAction title="编辑" icon={<EditOutlined />} onClick={() => setEditSet(row)} />
            <IconAction title="复制" icon={<CopyOutlined />} onClick={() => setCopy({ kind: 'set', row })} />
            {owner && <IconAction title="公共化" icon={<ShareAltOutlined />} onClick={() => impact(row, true)} />}
            <IconAction title="删除" danger icon={<DeleteOutlined />} onClick={() => impact(row, false)} />
          </>} />;
      })}
    </div>
  </DataState>;
  return <section className="page-grid">
    {owner ? <div className="section-toolbar"><strong>私有规则集</strong><Button onClick={() => setEditSet('new')}>新建私有规则集</Button></div>
      : <PageHeader title="规则资源" actions={<Space wrap>
        <Button onClick={() => setRestoring(true)}>恢复默认规则集</Button>
        <Button type="primary" onClick={() => tab === 'nodes' ? setEditNode('new') : setEditSet('new')}>{tab === 'nodes' ? '新建规则集节点' : '新建规则集'}</Button>
      </Space>} />}
    {!owner && <Input.Search className="search-box" aria-label="搜索规则" placeholder="搜索规则" value={search} onChange={(e) => setSearch(e.target.value)} />}
    {action.notice}
    {notice && <Alert showIcon type="success" title={notice} closable onClose={() => setNotice('')} />}
    <DataState error={library.error} loading={library.isPending}>
      {owner ? setList : <Tabs activeKey={tab} onChange={setTab} animated={false} items={[
        { key: 'nodes', label: '规则集节点', children: nodeList },
        { key: 'sets', label: '公共规则集', children: setList },
      ]} />}
    </DataState>
    {editNode && <RuleNodeEditor existing={editNode === 'new' ? undefined : editNode} close={() => setEditNode(undefined)} />}
    {editSet && <RuleSetEditor existing={editSet === 'new' ? undefined : editSet} owner={owner} close={() => setEditSet(undefined)} />}
    {copy && <DetailModal title={copy.kind === 'node' ? '复制规则集节点' : '复制规则集'} initial={copy.row.name + ' 副本'} close={() => setCopy(undefined)}
      save={async (name) => {
        const input = { id: copy.row.id, expectedRevision: copy.row.revision, name, owner };
        if (copy.kind === 'node') await read(ResourcesService.CopyRuleNode(input));
        else await read(ResourcesService.CopyRuleSet(input));
        await query.invalidateQueries();
      }}>{(name, update) => <Field label="名称"><Input value={name} onChange={(e) => update(e.target.value)} /></Field>}</DetailModal>}
    <ConfirmCardModal card={confirm} close={() => setConfirm(undefined)} />
    <Modal open={restoring} centered width={460} destroyOnHidden mask={{ closable: false }} keyboard={!action.busy}
      onCancel={() => { if (!action.busy) setRestoring(false); }}
      title={<span className="confirm-title"><ExclamationCircleFilled className="confirm-icon warning" />恢复默认规则集</span>}
      footer={<Space wrap>
        <Button disabled={action.busy} onClick={() => setRestoring(false)}>取消</Button>
        <Button loading={action.busy} onClick={() => runRestore('missing')}>仅补齐缺失</Button>
        <Button danger type="primary" loading={action.busy} onClick={() => runRestore('reset')}>全量重置</Button>
      </Space>}>
      <div className="confirm-card">
        <div className="confirm-desc">
          默认规则集包含局域网、国内直连、AI 服务、海外开发与广告追踪五组已审查规则，已修改的内置规则会保留原 ID 与引用关系。
        </div>
        <div className="confirm-detail">
          <div><strong>仅补齐缺失</strong></div>
          <div className="muted">只为被删除的内置节点与规则集补回默认内容，不改动你编辑过的规则。</div>
          <div><strong>全量重置</strong></div>
          <div className="muted">把五个内置规则节点恢复为默认内容，并补回缺失的规则集；自定义规则不受影响。</div>
        </div>
      </div>
    </Modal>
  </section>;
}
