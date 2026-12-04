import { useEffect, useMemo, useState } from 'react';
import { Checkbox, Input, Select, Space } from 'antd';
import {
  CopyOutlined,
  DeleteOutlined,
  EditOutlined,
  ExportOutlined,
  ImportOutlined,
  PlusOutlined,
} from '@ant-design/icons';
import { useQueryClient } from '@tanstack/react-query';
import { PolicyService } from '../../bindings/relayloom/internal/desktop';
import type { RuleSet } from '../../bindings/relayloom/internal/domain/resources/models';
import { read } from '../../shared/api';
import { queryScope, invalidateScopes } from '../../shared/queryKeys';
import { useConfigurations, useDnsPolicies, useRoutingPolicies, useRuleSets } from '../../shared/catalog';
import { t } from '../../shared/i18nCore';
import { requireName } from '../../shared/presentation';
import { useAction, useWorkbench } from '../../shared/workbench';
import { ConfirmImpactModal, DetailModal, ObjectRow, PageToolbar } from '../../ui/patterns';
import type { ConfirmCard } from '../../ui/patterns';
import { Button, Field, IconButton, Metadata, Notice, Pill, Search } from '../../ui/primitives';
import { CatalogPage } from '../../ui/templates';
import { ExportRulePackModal } from './ExportRulePackModal';
import {
  buildRuleSetCatalogItem,
  collectRuleSetUsage,
  filterRuleSetCatalogItems,
  formatRuleSetUsageMeta,
} from './presentation/ruleSetViewModels';
import { ruleSourceKindOptions } from './ruleLabels';
import { RulePackImport } from './RulePackImport';
import { RuleSetDetail } from './RuleSetDetail';
import { RuleSetEditor } from './RuleSetEditor';

export function RuleSetsPage() {
  const wb = useWorkbench();
  const action = useAction(
    queryScope.ruleSets, queryScope.configurations, queryScope.routingPolicies, queryScope.dnsPolicies,
  );
  const client = useQueryClient();
  const refresh = () => invalidateScopes(
    client, queryScope.ruleSets, queryScope.configurations, queryScope.routingPolicies,
    queryScope.dnsPolicies, queryScope.artifact,
  );
  const ruleSets = useRuleSets();
  const routingPolicies = useRoutingPolicies();
  const dnsPolicies = useDnsPolicies();
  const configs = useConfigurations();

  const [search, setSearch] = useState('');
  const [kindFilter, setKindFilter] = useState('all');
  const [notice, setNotice] = useState('');
  const [editing, setEditing] = useState<RuleSet | 'new'>();
  const [copying, setCopying] = useState<RuleSet>();
  const [importing, setImporting] = useState(false);
  const [exporting, setExporting] = useState(false);
  const [batchMode, setBatchMode] = useState(false);
  const [selectedIds, setSelectedIds] = useState<string[]>([]);
  const [batchConfirm, setBatchConfirm] = useState<ConfirmCard>();
  const [deleteConfirm, setDeleteConfirm] = useState<ConfirmCard>();

  const { fallbackMissingObject, locate, navigate } = wb;
  const returnTo = wb.intent.returnTo;
  const activeObjectId = wb.intent.page === 'rulesets' ? wb.intent.objectId : undefined;

  const list = useMemo(() => ruleSets.data ?? [], [ruleSets.data]);
  const usageById = useMemo(
    () => collectRuleSetUsage(list, routingPolicies.data ?? [], dnsPolicies.data ?? [], configs.data ?? []),
    [list, routingPolicies.data, dnsPolicies.data, configs.data],
  );
  const items = useMemo(
    () => list.map((ruleSet) => buildRuleSetCatalogItem(ruleSet, usageById.get(ruleSet.id))),
    [list, usageById],
  );
  const filteredItems = useMemo(
    () => filterRuleSetCatalogItems(items, search, kindFilter),
    [items, search, kindFilter],
  );
  const selected = activeObjectId ? items.find((item) => item.id === activeObjectId) : undefined;

  useEffect(() => {
    if (ruleSets.isSuccess && activeObjectId && !selected) {
      fallbackMissingObject('rulesets');
    }
  }, [ruleSets.isSuccess, activeObjectId, selected, fallbackMissingObject]);

  const backTarget = returnTo ?? { page: 'rulesets' as const };

  useEffect(() => {
    if (selected) {
      locate({
        title: selected.name,
        close: () => navigate(backTarget, { isReturn: true }),
      });
      return () => locate(undefined);
    }
    locate(undefined);
  }, [selected?.id, selected?.name, backTarget.page, locate, navigate]);

  async function saveRuleSet(saved: RuleSet) {
    if (editing && editing !== 'new') {
      await read(PolicyService.UpdateRuleSet({
        definition: { ...saved, id: editing.id, revision: editing.revision },
        expectedRevision: editing.revision ?? '',
      }));
    } else {
      await read(PolicyService.CreateRuleSet({
        definition: { ...saved, id: '', revision: undefined },
        expectedRevision: '',
      }));
    }
    await refresh();
    setEditing(undefined);
  }

  async function copyRuleSet(name: string) {
    if (!copying) return;
    await read(PolicyService.CopyRuleSet({ id: copying.id, name: requireName(name) }));
    setCopying(undefined);
    await refresh();
  }

  function requestDelete(ruleSet: RuleSet) {
    action.run(async () => {
      const impact = await read(PolicyService.GetRuleSetDeleteImpact({
        id: ruleSet.id,
        expectedRevision: ruleSet.revision ?? '',
      }));
      const policyCount = (impact.routingPolicyIds?.length ?? 0) + (impact.dnsPolicyIds?.length ?? 0);
      const configCount = impact.configurationIds?.length ?? 0;
      setDeleteConfirm({
        title: t('res.rules.deleteTitle'),
        subject: ruleSet.name,
        description: t('rs.delete.impact', { policies: policyCount, configs: configCount }),
        tone: 'danger',
        confirmText: t('common.delete'),
        onConfirm: async () => {
          await read(PolicyService.DeleteRuleSet({
            id: ruleSet.id,
            expectedRevision: impact.revision,
            token: impact.token,
            confirmed: true,
          }));
          if (activeObjectId === ruleSet.id) navigate(backTarget, { isReturn: true });
          await refresh();
        },
      });
    });
  }

  function requestBatchDelete() {
    const selectedSets = list.filter((ruleSet) => selectedIds.includes(ruleSet.id));
    if (selectedSets.length === 0) return;
    setBatchConfirm({
      title: t('res.rules.batchDeleteTitle'),
      description: t('rs.batch.deleteWorkspaceDesc', { count: selectedSets.length }),
      impacts: [{ label: t('res.confirm.willDelete'), items: selectedSets.map((set) => set.name) }],
      tone: 'danger',
      confirmText: t('rs.batch.deleteConfirm', { count: selectedSets.length }),
      onConfirm: async () => {
        for (const ruleSet of selectedSets) {
          const impact = await read(PolicyService.GetRuleSetDeleteImpact({
            id: ruleSet.id,
            expectedRevision: ruleSet.revision ?? '',
          }));
          await read(PolicyService.DeleteRuleSet({
            id: ruleSet.id,
            expectedRevision: impact.revision,
            token: impact.token,
            confirmed: true,
          }));
        }
        setBatchMode(false);
        setSelectedIds([]);
        await refresh();
      },
    });
  }

  function toggleSelected(id: string) {
    setSelectedIds((prev) => (
      prev.includes(id) ? prev.filter((item) => item !== id) : [...prev, id]
    ));
  }

  const backLabel = returnTo?.page === 'configurations' ? t('nav.backToConfig') : t('nav.backToList');

  return (
    <>
      {selected ? (
        <RuleSetDetail
          item={selected}
          usage={usageById.get(selected.id)}
          backLabel={backLabel}
          busy={action.busy}
          notice={action.notice}
          onBack={() => navigate(backTarget, { isReturn: true })}
          onEdit={setEditing}
          onCopy={setCopying}
          onDelete={requestDelete}
        />
      ) : (
        <CatalogPage
          title={t('nav.rules')}
          description={t('rs.page.description')}
          back={returnTo ? { label: backLabel, onClick: () => navigate(returnTo, { isReturn: true }) } : undefined}
          actions={
            <Space wrap>
              <Button icon={<ImportOutlined />} disabled={action.busy} onClick={() => setImporting(true)}>
                {t('res.import.action')}
              </Button>
              <Button
                icon={<ExportOutlined />}
                disabled={action.busy || list.length === 0}
                onClick={() => setExporting(true)}
              >
                {t('res.export.action')}
              </Button>
              <Button variant="primary" icon={<PlusOutlined />} disabled={action.busy} onClick={() => setEditing('new')}>
                {t('res.sets.new')}
              </Button>
            </Space>
          }
          toolbar={
            list.length > 0 ? (
              <PageToolbar
                search={
                  <Search value={search} placeholder={t('res.search')} onChange={setSearch} />
                }
                filters={
                  <Select
                    className="rl-toolbar-select-sm"
                    aria-label={t('rs.filter.kindAria')}
                    value={kindFilter}
                    options={[{ value: 'all', label: t('common.all') }, ...ruleSourceKindOptions()]}
                    popupMatchSelectWidth={false}
                    onChange={setKindFilter}
                  />
                }
              />
            ) : undefined
          }
          notice={
            <>
              {action.notice}
              {notice && <Notice tone="success" title={notice} closable onClose={() => setNotice('')} />}
            </>
          }
          loading={ruleSets.isPending}
          error={ruleSets.error}
          empty={!ruleSets.isPending && filteredItems.length === 0}
          emptyTitle={search || kindFilter !== 'all' ? t('res.sets.noMatch') : t('res.sets.empty')}
          emptyDescription={search || kindFilter !== 'all' ? t('rs.empty.filteredHint') : t('rs.empty.workspaceHint')}
          emptyAction={
            !search && kindFilter === 'all' ? (
              <Space wrap>
                <Button icon={<ImportOutlined />} onClick={() => setImporting(true)}>{t('res.import.action')}</Button>
                <Button variant="primary" icon={<PlusOutlined />} onClick={() => setEditing('new')}>{t('res.sets.new')}</Button>
              </Space>
            ) : undefined
          }
        >
          {filteredItems.length > 0 && (
            <>
              <div className="rl-batch-bar">
                <Space wrap>
                  <Button
                    size="sm"
                    onClick={() => {
                      setBatchMode(!batchMode);
                      setSelectedIds([]);
                    }}
                  >
                    {batchMode ? t('res.rules.batchExit') : t('res.rules.batchMode')}
                  </Button>
                  {batchMode && (
                    <>
                      <Metadata items={[t('res.rules.selected', { count: selectedIds.length })]} />
                      <Button size="sm" onClick={() => setSelectedIds(filteredItems.map((item) => item.id))}>
                        {t('res.rules.selectAll')}
                      </Button>
                      <Button size="sm" disabled={selectedIds.length === 0} onClick={() => setSelectedIds([])}>
                        {t('res.rules.deselect')}
                      </Button>
                      <Button
                        size="sm"
                        variant="danger"
                        icon={<DeleteOutlined />}
                        disabled={selectedIds.length === 0 || action.busy}
                        onClick={requestBatchDelete}
                      >
                        {t('res.rules.batchDelete')}
                      </Button>
                    </>
                  )}
                </Space>
              </div>

              <div className="rl-ruleset-list">
                {filteredItems.map((item) => {
                  const checked = batchMode && selectedIds.includes(item.id);
                  return (
                    <ObjectRow
                      key={item.id}
                      selected={checked}
                      title={
                        batchMode ? (
                          <span className="batch-select" onClick={(e) => e.stopPropagation()}>
                            <Checkbox checked={checked} onChange={() => toggleSelected(item.id)} />
                            <span>{item.name}</span>
                          </span>
                        ) : item.name
                      }
                      description={item.summary}
                      status={<Pill tone="accent">{item.sourceKindLabel}</Pill>}
                      meta={<Metadata items={formatRuleSetUsageMeta(item)} />}
                      detail={
                        item.referenceCount > 0 ? (
                          <Pill tone="muted">{t('rs.usage.count', { count: item.referenceCount })}</Pill>
                        ) : undefined
                      }
                      onClick={
                        batchMode
                          ? () => toggleSelected(item.id)
                          : () => navigate({
                              page: 'rulesets',
                              objectId: item.id,
                              ...(returnTo ? { returnTo } : {}),
                            })
                      }
                      actions={
                        batchMode ? undefined : (
                          <>
                            <IconButton
                              title={t('common.edit')}
                              icon={<EditOutlined />}
                              disabled={action.busy}
                              onClick={() => setEditing(item.ruleSet)}
                            />
                            <IconButton
                              title={t('res.copy')}
                              icon={<CopyOutlined />}
                              disabled={action.busy}
                              onClick={() => setCopying(item.ruleSet)}
                            />
                            <IconButton
                              title={t('common.delete')}
                              danger
                              icon={<DeleteOutlined />}
                              disabled={action.busy}
                              onClick={() => requestDelete(item.ruleSet)}
                            />
                          </>
                        )
                      }
                    />
                  );
                })}
              </div>
            </>
          )}
        </CatalogPage>
      )}

      {editing && (
        <RuleSetEditor
          existing={editing === 'new' ? undefined : editing}
          onSave={saveRuleSet}
          close={() => setEditing(undefined)}
        />
      )}

      {copying && (
        <DetailModal
          title={t('res.copy.setTitle')}
          initial={t('res.copy.defaultName', { name: copying.name })}
          close={() => setCopying(undefined)}
          save={copyRuleSet}
        >
          {(name, setName) => (
            <Field label={t('res.field.name')}>
              <Input value={name} onChange={(e) => setName(e.target.value)} />
            </Field>
          )}
        </DetailModal>
      )}

      {importing && (
        <RulePackImport
          close={() => setImporting(false)}
          onDone={(msg) => {
            setImporting(false);
            setNotice(msg);
            void refresh();
          }}
        />
      )}

      {exporting && (
        <ExportRulePackModal
          ruleSets={list}
          close={() => setExporting(false)}
          onExported={() => {
            setExporting(false);
            setNotice(t('res.export.saved'));
          }}
        />
      )}

      <ConfirmImpactModal
        card={batchConfirm ?? deleteConfirm}
        close={() => {
          setBatchConfirm(undefined);
          setDeleteConfirm(undefined);
        }}
      />
    </>
  );
}
