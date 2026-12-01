import { useState } from 'react';
import { Alert, Button, Checkbox, Input, Space } from 'antd';
import { CopyOutlined, DeleteOutlined, EditOutlined, ExportOutlined, ImportOutlined } from '@ant-design/icons';
import { useQueryClient } from '@tanstack/react-query';
import { ResourcesService } from '../../bindings/relayloom/internal/desktop';
import type { RulePackMeta, RuleSet } from '../../bindings/relayloom/internal/domain/resources/models';
import { read } from '../../shared/api';
import { EntityCard, IconAction, Pill } from '../../shared/CardList';
import { useMissingLabels, useResourceNames, useRuleLibrary } from '../../shared/catalog';
import { t } from '../../shared/i18nCore';
import { PageHeader } from '../../shared/PageHeader';
import { missingReferenceLabel, subjectStatus } from '../../shared/presentation';
import { packRegions, packSetSummary } from '../../shared/rulePack';
import { ConfirmCardModal, DataState, DetailModal, Field, ScopeTags, useAction } from '../../shared/workbench';
import type { ConfirmCard } from '../../shared/workbench';
import { SubjectStatusPill, useDiagnostics } from '../diagnostics/Diagnostics';
import { ruleSourceKind } from './ruleLabels';
import { RulePackImport } from './RulePackImport';
import { RuleSetEditor } from './RuleSetEditor';

type ExportRequest = { ids: string[]; defaultName: string };

export function RulesPage() {
  const [search, setSearch] = useState('');
  const [notice, setNotice] = useState('');
  const [batch, setBatch] = useState(false);
  const [selected, setSelected] = useState<string[]>([]);
  const library = useRuleLibrary();
  const diagnostics = useDiagnostics();
  const names = useResourceNames();
  const tombstones = useMissingLabels().data;
  const query = useQueryClient();
  const action = useAction();
  const [editSet, setEditSet] = useState<RuleSet | 'new'>();
  const [copy, setCopy] = useState<RuleSet>();
  const [confirm, setConfirm] = useState<ConfirmCard>();
  const [importOpen, setImportOpen] = useState(false);
  const [exporting, setExporting] = useState<ExportRequest>();
  const sets = library.data ?? [];
  const current = sets.filter((row) => row.name.toLocaleLowerCase().includes(search.trim().toLocaleLowerCase()));
  const selectedRows = sets.filter((row) => selected.includes(row.id));

  function toggle(id: string) {
    setSelected((items) => items.includes(id) ? items.filter((item) => item !== id) : [...items, id]);
  }
  function leaveBatch() {
    setBatch(false);
    setSelected([]);
  }
  function startExport(rows: RuleSet[]) {
    if (!rows.length) return;
    setExporting({
      ids: rows.map((row) => row.id),
      defaultName: rows.length === 1
        ? t('res.export.defaultName', { name: rows[0].name })
        : t('res.export.defaultNameBatch', { count: rows.length }),
    });
  }
  function impact(row: RuleSet) {
    action.run(async () => {
      const value = await read(ResourcesService.PreviewDeleteRule({ id: row.id, expectedRevision: row.revision }));
      setConfirm({
        title: t('res.rules.deleteTitle'),
        subject: row.name,
        description: t('res.rules.deleteDescription'),
        detail: (value.dependents ?? []).length > 0
          ? <><strong>{t('res.confirm.affected')}</strong><ScopeTags items={(value.dependents ?? []).map((id) => names.get(id) ?? missingReferenceLabel(undefined, tombstones?.get(id)))} /></>
          : <span className="muted">{t('res.rules.noRefs')}</span>,
        confirmText: t('common.confirmDelete'),
        tone: 'danger',
        onConfirm: async () => {
          await read(ResourcesService.DeleteRule({ token: value.token }));
          await query.invalidateQueries();
        },
      });
    });
  }
  function batchDelete() {
    const rows = selectedRows;
    if (!rows.length) return;
    action.run(async () => {
      const value = await read(ResourcesService.PreviewBatchDeleteRules(
        rows.map((row) => ({ id: row.id, expectedRevision: row.revision })),
      ));
      setConfirm({
        title: t('res.rules.batchDeleteTitle'),
        subject: t('res.rules.selected', { count: rows.length }),
        description: t('res.rules.batchDeleteDescription'),
        detail: <>
          <div><strong>{t('res.confirm.willDelete')}</strong><ScopeTags items={rows.map((row) => row.name)} /></div>
          <div><strong>{t('res.confirm.affected')}</strong><ScopeTags items={(value.dependents ?? []).map((id) => names.get(id) ?? missingReferenceLabel(undefined, tombstones?.get(id)))} /></div>
        </>,
        confirmText: t('common.confirmDelete'),
        tone: 'danger',
        onConfirm: async () => {
          await read(ResourcesService.BatchDeleteRules({ token: value.token }));
          setSelected([]);
          setBatch(false);
          await query.invalidateQueries();
        },
      });
    });
  }
  return <section className="page-grid">
    <PageHeader title={t('res.page.title')} actions={<Space wrap>
      <Button icon={<ImportOutlined />} onClick={() => setImportOpen(true)}>{t('res.import.action')}</Button>
      <Button onClick={() => batch ? leaveBatch() : setBatch(true)}>{batch ? t('res.rules.batchExit') : t('res.rules.batchMode')}</Button>
      <Button type="primary" onClick={() => setEditSet('new')}>{t('res.sets.new')}</Button>
    </Space>} />
    <Input.Search className="search-box" aria-label={t('res.search')} placeholder={t('res.search')} value={search} onChange={(e) => setSearch(e.target.value)} />
    {action.notice}
    {notice && <Alert showIcon type="success" title={notice} closable onClose={() => setNotice('')} />}
    {batch && <div className="section-toolbar batch-toolbar">
      <strong>{t('res.rules.selected', { count: selectedRows.length })}</strong>
      <Space wrap>
        <Button size="small" onClick={() => setSelected(current.map((row) => row.id))}>{t('res.rules.selectAll')}</Button>
        <Button size="small" onClick={() => setSelected([])}>{t('res.rules.deselect')}</Button>
        <Button size="small" icon={<ExportOutlined />} disabled={!selectedRows.length} onClick={() => startExport(selectedRows)}>{t('res.export.action')}</Button>
        <Button size="small" danger disabled={!selectedRows.length} onClick={batchDelete}>{t('res.rules.batchDelete')}</Button>
      </Space>
    </div>}
    <DataState error={library.error} loading={library.isPending} empty={!current.length}
      text={search ? t('res.sets.noMatch') : t('res.sets.empty')}>
      <div className="card-list">
        {current.map((row) => {
          const status = subjectStatus(row.id, diagnostics.data);
          const title = batch ? <span className="batch-select"><Checkbox checked={selected.includes(row.id)}
            aria-label={row.name} onChange={() => toggle(row.id)} /><span>{row.name}</span></span> : row.name;
          return <EntityCard key={row.id} title={title}
            status={<>
              <Pill tone="accent">{ruleSourceKind(row.sourceKind)}</Pill>
              <SubjectStatusPill text={status.text} color={status.color} subjectId={row.id} name={row.name} />
            </>}
            meta={<span>{packSetSummary(row)}</span>}
            actions={<>
              <IconAction title={t('common.edit')} icon={<EditOutlined />} onClick={() => setEditSet(row)} />
              <IconAction title={t('res.copy')} icon={<CopyOutlined />} onClick={() => setCopy(row)} />
              <IconAction title={t('res.export.action')} icon={<ExportOutlined />} onClick={() => startExport([row])} />
              <IconAction title={t('common.delete')} danger icon={<DeleteOutlined />} onClick={() => impact(row)} />
            </>} />;
        })}
      </div>
    </DataState>
    {editSet && <RuleSetEditor existing={editSet === 'new' ? undefined : editSet} close={() => setEditSet(undefined)} />}
    {copy && <DetailModal title={t('res.copy.setTitle')}
      initial={t('res.copy.defaultName', { name: copy.name })} close={() => setCopy(undefined)}
      save={async (name) => {
        await read(ResourcesService.CopyRuleSet({ id: copy.id, expectedRevision: copy.revision, name }));
        await query.invalidateQueries();
      }}>{(name, update) => <Field label={t('res.field.name')}><Input value={name} onChange={(e) => update(e.target.value)} /></Field>}</DetailModal>}
    {importOpen && <RulePackImport close={() => setImportOpen(false)} onDone={(message) => { setNotice(message); setImportOpen(false); }} />}
    {exporting && <DetailModal title={t('res.export.title')} okText={t('res.export.ok')}
      initial={{ name: exporting.defaultName, region: 'custom', description: '' } as RulePackMeta}
      close={() => setExporting(undefined)}
      save={async (value) => {
        const result = await read(ResourcesService.ExportRulePack({
          ruleSetIds: exporting.ids,
          packMeta: { id: '', region: value.region, name: value.name, description: value.description ?? '' },
        }));
        if (result.cancelled) return;
        setNotice(result.json
          ? t('res.export.generated')
          : t('res.export.saved'));
      }}>{(value, set) => <>
        <Alert showIcon type="info" title={t('res.export.info')} />
        <Field label={t('res.field.name')}><Input value={value.name} onChange={(e) => set({ ...value, name: e.target.value })} /></Field>
        <Field label={t('res.export.region')}><Space wrap>
          {packRegions().map((region) =>
            <Button key={region.value} type={value.region === region.value ? 'primary' : 'default'}
              onClick={() => set({ ...value, region: region.value })}>{region.label}</Button>)}
        </Space></Field>
        <Field label={t('res.export.description')}><Input.TextArea rows={3} value={value.description}
          onChange={(e) => set({ ...value, description: e.target.value })} /></Field>
      </>}</DetailModal>}
    <ConfirmCardModal card={confirm} close={() => setConfirm(undefined)} />
  </section>;
}
