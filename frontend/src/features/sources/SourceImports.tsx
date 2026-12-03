import { useState } from 'react';
import { Alert, Button, Modal, Space } from 'antd';
import { DeleteOutlined, EditOutlined, FileSearchOutlined, ReloadOutlined, StopOutlined, ThunderboltOutlined } from '@ant-design/icons';
import { useInfiniteQuery, useQueryClient } from '@tanstack/react-query';
import { SourceService } from '../../bindings/relayloom/internal/desktop';
import type { DefinitionSummary, SourceSummary } from '../../bindings/relayloom/internal/desktop/models';
import { read } from '../../shared/api';
import { EntityCard, IconAction, Pill } from '../../shared/CardList';
import { t, tk } from '../../shared/i18nCore';
import { PageHeader } from '../../shared/PageHeader';
import { diagnosticLabel } from '../../shared/presentation';
import { DataState, useAction, useWorkbench } from '../../shared/workbench';
import type { ConfirmCard } from '../../shared/workbench';
import { ConfirmCardModal } from '../../shared/workbench';
import { SourceImportModal } from './SourceImportModal';
import { ManualEditor, SourceEditor } from './SourceEditor';
import { RawRecords, SourceNodes } from './SourceNodes';
import { DependencySummary, previewNodeRemoval } from './sourceImpact';
import { useSourceDetection } from './useSourceDetection';

const kindLabel = (source: SourceSummary) => source.manual
  ? t('src.kind.manual')
  : tk(`src.kind.${source.kind}`, undefined, source.kind);

const refreshLabel = (state: string) => tk(`src.refresh.${state}`, undefined, state);
const refreshTone = (state: string) => state === 'failed' ? 'warn' as const : state === 'updated' ? 'success' as const : 'muted' as const;

export function SourceImports() {
  const wb = useWorkbench();
  const action = useAction();
  const client = useQueryClient();
  const [opened, setOpened] = useState<string>();
  const [editingSource, setEditingSource] = useState<SourceSummary>();
  const [editingNode, setEditingNode] = useState<{ definition: DefinitionSummary; sourceId: string }>();
  const [importing, setImporting] = useState(false);
  const [importNotice, setImportNotice] = useState<string>();
  const [confirm, setConfirm] = useState<ConfirmCard>();
  const sources = useInfiniteQuery({ queryKey: ['sources'], initialPageParam: '',
    queryFn: ({ pageParam }) => read(SourceService.List({ cursor: pageParam })),
    getNextPageParam: (page) => page.nextCursor || undefined });
  const rows = sources.data?.pages.flatMap(page => page.items ?? []) ?? [];
  const { tasks, activeTask, detectScope, detectDefinition, cancelTask, pendingDefs, pendingScope, kernelGuide, closeKernelGuide } = useSourceDetection();

  function previewDelete(row: SourceSummary) {
    action.run(async () => {
      const impact = await read(SourceService.PreviewDelete({ id: row.id, expectedRevision: row.revision }));
      setConfirm({
        title: t('src.delete.title'),
        subject: row.name,
        description: t('src.delete.description', { entries: impact.entryCount ?? 0, nodes: impact.nodeCount ?? 0 }),
        detail: <DependencySummary groups={impact.groupIds ?? []} configurations={impact.configurationIds ?? []} />,
        confirmText: t('src.delete.confirm'),
        onConfirm: async () => {
          await read(SourceService.Delete({ token: impact.token }));
          setOpened((id) => id === row.id ? undefined : id);
          await client.invalidateQueries();
        },
      });
    });
  }
  function previewDeleteNode(definition: DefinitionSummary, sourceId: string) {
    action.run(async () => {
      const { card } = await previewNodeRemoval(definition, sourceId, () => client.invalidateQueries());
      setConfirm(card);
    });
  }

  function actionsFor(source: SourceSummary) {
    const url = source.kind === 'url' && !source.manual;
    const sourceTask = activeTask('source', source.id);
    return <>
      {url && <IconAction title={t('src.action.refresh')} icon={<ReloadOutlined />}
        onClick={() => action.run(async () => { await read(SourceService.RefreshSource({ sourceId: source.id })); })} />}
      {sourceTask
        ? <IconAction title={t('src.action.cancelDetection')} danger icon={<StopOutlined />} onClick={() => void cancelTask(sourceTask.id)} />
        : <IconAction title={t('src.action.detect')} icon={<ThunderboltOutlined />} onClick={() => { setOpened(source.id); detectScope('source', source.id); }} />}
      {!source.manual && <IconAction title={t('src.action.rawRecords')} icon={<FileSearchOutlined />}
        onClick={() => wb.drawer(t('src.rawRecords.drawer', { name: source.name }), <RawRecords entryId={source.entryId} />)} />}
      <IconAction title={t('src.action.editSource')} icon={<EditOutlined />} onClick={() => setEditingSource(source)} />
      <IconAction title={t('common.delete')} danger icon={<DeleteOutlined />} onClick={() => previewDelete(source)} />
    </>;
  }

  const allTask = activeTask('all');
  return <section className="page-grid">
    <PageHeader title={t('src.page.title')} actions={<Space wrap>
      {allTask
        ? <Button danger icon={<StopOutlined />} onClick={() => void cancelTask(allTask.id)}>
          {t('src.detect.stopAll', { done: allTask.progress, total: allTask.total })}
        </Button>
        : <Button onClick={() => detectScope('all')}>{t('src.detect.all')}</Button>}
      <Button type="primary" onClick={() => setImporting(true)}>{t('src.import.open')}</Button>
    </Space>} />
    {action.notice}
    {importNotice && <Alert type="warning" closable showIcon title={importNotice} onClose={() => setImportNotice(undefined)} />}
    <DataState loading={sources.isPending} error={sources.error} empty={!rows.length}
      text={t('src.empty.title')} subtext={t('src.empty.subtext')}
      action={<Button type="primary" onClick={() => setImporting(true)}>{t('src.import.open')}</Button>}>
      <div className="card-list">
        {rows.map((source) => <EntityCard key={source.id} count={source.nodeCount}
          title={source.name}
          status={<>
            <Pill tone="accent">{kindLabel(source)}</Pill>
            <Pill tone={refreshTone(source.refreshState)}>{refreshLabel(source.refreshState)}</Pill>
            {source.issueCount > 0 && <Pill tone="warn">{t('src.issues.count', { count: source.issueCount })}</Pill>}
            {activeTask('source', source.id) && <Pill tone="accent">
              {t('src.detect.progress', { done: activeTask('source', source.id)?.progress ?? 0, total: activeTask('source', source.id)?.total ?? 0 })}
            </Pill>}
          </>}
          meta={<SourceMeta source={source} />}
          actions={actionsFor(source)}
          expanded={opened === source.id}
          onToggle={() => setOpened((id) => id === source.id ? undefined : source.id)}>
          <SourceNodes source={source} tasks={tasks} pendingDefs={pendingDefs}
            scopePending={Boolean(pendingScope && (pendingScope.scope === 'all' || pendingScope.subjectId === source.id))}
            onDetect={(definition) => detectDefinition(definition.id)}
            onCancel={(taskId) => void cancelTask(taskId)}
            onEdit={(definition) => setEditingNode({ definition, sourceId: source.id })}
            onDelete={(definition) => previewDeleteNode(definition, source.id)} />
        </EntityCard>)}
      </div>
    </DataState>
    {sources.hasNextPage && <Button onClick={() => void sources.fetchNextPage()}>{t('src.loadMore')}</Button>}
    {importing && <SourceImportModal close={() => setImporting(false)}
      onImported={(issues) => setImportNotice(issues > 0
        ? t('src.import.issues', { count: issues })
        : undefined)} />}
    {editingSource && <SourceEditor source={editingSource} close={() => setEditingSource(undefined)} />}
    {editingNode && <ManualEditor existing={editingNode.definition} sourceId={editingNode.sourceId}
      close={() => setEditingNode(undefined)} />}
    <ConfirmCardModal card={confirm} close={() => setConfirm(undefined)} />
    <Modal open={kernelGuide} centered width={460} title={t('src.kernelGuide.title')}
      okText={t('src.kernelGuide.goSettings')} cancelText={t('common.cancel')}
      onCancel={closeKernelGuide}
      onOk={() => {
        closeKernelGuide();
        window.dispatchEvent(new CustomEvent('relayloom:navigate', { detail: 'settings' }));
      }}>
      <p>{t('src.kernelGuide.description')}</p>
    </Modal>
  </section>;
}

function SourceMeta({ source }: { source: SourceSummary }) {
  const parts: string[] = [];
  const subscription = source.kind === 'url' && !source.manual;
  if (source.refreshState === 'updated') {
    parts.push(t('src.meta.changes', { added: source.added, removed: source.removed, changed: source.changed }));
    if (source.metadataChanged) parts.push(t('src.meta.metadataChanged'));
    if (source.conflicts > 0) parts.push(t('src.meta.conflicts', { count: source.conflicts }));
  }
  if (subscription) {
    parts.push(source.lastSuccess
      ? t('src.meta.lastSuccess', { time: new Date(source.lastSuccess).toLocaleString() })
      : t('src.meta.neverRefreshed'));
    if (source.refreshCode) parts.push(diagnosticLabel(source.refreshCode));
  } else if (source.importedAt) {
    parts.push(t('src.meta.importedAt', { time: new Date(source.importedAt).toLocaleString() }));
  } else {
    parts.push(t('src.meta.manualSet'));
  }
  return <>{parts.map((text, index) => <span key={index}>{index > 0 ? ' · ' : ''}{text}</span>)}</>;
}
