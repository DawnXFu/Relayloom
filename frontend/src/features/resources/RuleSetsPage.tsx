import { useEffect, useMemo, useState } from 'react';
import { Checkbox, Input, Select, Space } from 'antd';
import {
  CopyOutlined,
  DeleteOutlined,
  DownOutlined,
  EditOutlined,
  ExportOutlined,
  ImportOutlined,
  PlusOutlined,
  RightOutlined,
  TagsOutlined,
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
import { ConfirmImpactModal, DetailModal, DragHandle, ObjectRow, PageToolbar, useSortableOrder } from '../../ui/patterns';
import type { ConfirmCard } from '../../ui/patterns';
import { Button, Field, IconButton, Metadata, Notice, Pill, Search } from '../../ui/primitives';
import { CatalogPage } from '../../ui/templates';
import { ExportRulePackModal } from './ExportRulePackModal';
import {
  UNCATEGORIZED_FILTER,
  buildRuleSetCatalogItem,
  collectRuleSetCategories,
  collectRuleSetUsage,
  filterRuleSetCatalogItems,
  formatRuleSetUsageMeta,
  groupRuleSetCatalogItems,
} from './presentation/ruleSetViewModels';
import { ruleSourceKindOptions } from './ruleLabels';
import { RulePackImport } from './RulePackImport';
import { RuleSetCategoryModal } from './RuleSetCategoryModal';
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
  const [categoryFilter, setCategoryFilter] = useState('all');
  const [collapsedGroups, setCollapsedGroups] = useState<Record<string, boolean>>({});
  const [draftCategories, setDraftCategories] = useState<string[]>([]);
  const [managingCategories, setManagingCategories] = useState(false);
  const [batchCategory, setBatchCategory] = useState<string>('');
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
  const categories = useMemo(
    () => collectRuleSetCategories(items, draftCategories),
    [items, draftCategories],
  );
  const filteredItems = useMemo(
    () => filterRuleSetCatalogItems(items, search, kindFilter, categoryFilter),
    [items, search, kindFilter, categoryFilter],
  );
  const groupedItems = useMemo(
    () => groupRuleSetCatalogItems(filteredItems),
    [filteredItems],
  );
  const hasFilters = Boolean(search) || kindFilter !== 'all' || categoryFilter !== 'all';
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
    const nextCategory = (saved.category ?? '').trim();
    if (editing && editing !== 'new') {
      await read(PolicyService.UpdateRuleSet({
        definition: { ...saved, id: editing.id, revision: editing.revision },
        expectedRevision: editing.revision ?? '',
      }));
      if (nextCategory !== (editing.category ?? '').trim()) {
        await read(PolicyService.SetRuleSetCategory({
          ruleSetIds: [editing.id],
          category: nextCategory,
        }));
      }
    } else {
      await read(PolicyService.CreateRuleSet({
        definition: { ...saved, category: nextCategory || undefined, id: '', revision: undefined },
        expectedRevision: '',
      }));
    }
    if (nextCategory) {
      setDraftCategories((prev) => prev.filter((item) => item !== nextCategory));
    }
    await refresh();
    setEditing(undefined);
  }

  async function createCategory(name: string, ruleSetIds: string[]) {
    if (ruleSetIds.length > 0) {
      await read(PolicyService.SetRuleSetCategory({ ruleSetIds, category: name }));
      setDraftCategories((prev) => prev.filter((item) => item !== name));
      await refresh();
    } else {
      setDraftCategories((prev) => (prev.includes(name) ? prev : [...prev, name]));
    }
  }

  async function renameCategory(oldName: string, newName: string) {
    const affectedIds = list
      .filter((rs) => (rs.category ?? '').trim() === oldName)
      .map((rs) => rs.id);
    if (affectedIds.length > 0) {
      await read(PolicyService.SetRuleSetCategory({ ruleSetIds: affectedIds, category: newName }));
      await refresh();
    }
    setDraftCategories((prev) => {
      const next = prev.filter((item) => item !== oldName && item !== newName);
      return affectedIds.length === 0 ? [...next, newName] : next;
    });
    if (categoryFilter === oldName) setCategoryFilter(newName);
  }

  async function deleteCategory(name: string) {
    const affectedIds = list
      .filter((rs) => (rs.category ?? '').trim() === name)
      .map((rs) => rs.id);
    if (affectedIds.length > 0) {
      await read(PolicyService.SetRuleSetCategory({ ruleSetIds: affectedIds, category: '' }));
      await refresh();
    }
    setDraftCategories((prev) => prev.filter((item) => item !== name));
    if (categoryFilter === name) setCategoryFilter('all');
  }

  async function updateCategoryMembers(category: string, nextRuleSetIds: string[]) {
    const nextSet = new Set(nextRuleSetIds);
    const toAdd = nextRuleSetIds.filter((id) => {
      const existing = list.find((rs) => rs.id === id);
      return existing && (existing.category ?? '').trim() !== category;
    });
    const toRemove = list
      .filter((rs) => (rs.category ?? '').trim() === category && !nextSet.has(rs.id))
      .map((rs) => rs.id);
    if (toAdd.length > 0) {
      await read(PolicyService.SetRuleSetCategory({ ruleSetIds: toAdd, category }));
    }
    if (toRemove.length > 0) {
      await read(PolicyService.SetRuleSetCategory({ ruleSetIds: toRemove, category: '' }));
    }
    if (toAdd.length > 0) {
      setDraftCategories((prev) => prev.filter((item) => item !== category));
    } else if (nextRuleSetIds.length === 0) {
      setDraftCategories((prev) => (prev.includes(category) ? prev : [...prev, category]));
    }
    if (toAdd.length > 0 || toRemove.length > 0) {
      await refresh();
    }
  }

  function applyBatchCategory() {
    if (selectedIds.length === 0) return;
    const target = batchCategory.trim();
    action.run(async () => {
      await read(PolicyService.SetRuleSetCategory({
        ruleSetIds: selectedIds,
        category: target,
      }));
      if (target) {
        setDraftCategories((prev) => prev.filter((item) => item !== target));
      }
      setNotice(target
        ? t('rs.category.movedNotice', { count: selectedIds.length, category: target })
        : t('rs.category.clearedNotice', { count: selectedIds.length }));
      setSelectedIds([]);
      await refresh();
    });
  }

  function toggleGroup(key: string) {
    setCollapsedGroups((prev) => ({ ...prev, [key]: !prev[key] }));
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

  const isFiltered = Boolean(search.trim()) || kindFilter !== 'all' || categoryFilter !== 'all';

  async function reorderCategoryRuleSets(ids: string[]) {
    await read(PolicyService.ReorderRuleSets({ ids }));
    await refresh();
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
              <Button icon={<TagsOutlined />} disabled={action.busy} onClick={() => setManagingCategories(true)}>
                {t('rs.category.manage')}
              </Button>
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
                  <>
                    <Select
                      className="rl-toolbar-select-sm"
                      aria-label={t('rs.filter.categoryAria')}
                      value={categoryFilter}
                      options={[
                        { value: 'all', label: t('rs.category.all') },
                        ...categories.map((cat) => ({ value: cat, label: cat })),
                        { value: UNCATEGORIZED_FILTER, label: t('rs.category.uncategorized') },
                      ]}
                      popupMatchSelectWidth={false}
                      onChange={setCategoryFilter}
                    />
                    <Select
                      className="rl-toolbar-select-sm"
                      aria-label={t('rs.filter.kindAria')}
                      value={kindFilter}
                      options={[{ value: 'all', label: t('common.all') }, ...ruleSourceKindOptions()]}
                      popupMatchSelectWidth={false}
                      onChange={setKindFilter}
                    />
                  </>
                }
                actions={
                  <Button
                    onClick={() => {
                      setBatchMode(!batchMode);
                      setSelectedIds([]);
                    }}
                  >
                    {batchMode ? t('res.rules.batchExit') : t('res.rules.batchMode')}
                  </Button>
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
          emptyTitle={hasFilters ? t('res.sets.noMatch') : t('res.sets.empty')}
          emptyDescription={hasFilters ? t('rs.empty.filteredHint') : t('rs.empty.workspaceHint')}
          emptyAction={
            !hasFilters ? (
              <Space wrap>
                <Button icon={<ImportOutlined />} onClick={() => setImporting(true)}>{t('res.import.action')}</Button>
                <Button variant="primary" icon={<PlusOutlined />} onClick={() => setEditing('new')}>{t('res.sets.new')}</Button>
              </Space>
            ) : undefined
          }
        >
          {filteredItems.length > 0 && (
            <>
              {batchMode && <div className="rl-batch-bar">
                <Space wrap>
                  <Metadata items={[t('res.rules.selected', { count: selectedIds.length })]} />
                  <Button size="sm" onClick={() => setSelectedIds(filteredItems.map((item) => item.id))}>
                    {t('res.rules.selectAll')}
                  </Button>
                  <Button size="sm" disabled={selectedIds.length === 0} onClick={() => setSelectedIds([])}>
                    {t('res.rules.deselect')}
                  </Button>
                  <Select
                    size="small"
                    className="rl-toolbar-select-sm"
                    aria-label={t('rs.category.moveTargetAria')}
                    value={batchCategory}
                    options={[
                      { value: '', label: t('rs.category.uncategorized') },
                      ...categories.map((cat) => ({ value: cat, label: cat })),
                    ]}
                    popupMatchSelectWidth={false}
                    onChange={setBatchCategory}
                  />
                  <Button
                    size="sm"
                    icon={<TagsOutlined />}
                    disabled={selectedIds.length === 0 || action.busy}
                    onClick={applyBatchCategory}
                  >
                    {t('rs.category.moveSelected')}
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
                </Space>
              </div>}

              <div className="rl-ruleset-groups">
                {groupedItems.map((group) => {
                  const collapsed = Boolean(collapsedGroups[group.key]);
                  return (
                    <section className="rl-ruleset-group" key={group.key}>
                      <button
                        type="button"
                        className="rl-ruleset-group-header"
                        aria-expanded={!collapsed}
                        onClick={() => toggleGroup(group.key)}
                      >
                        <span className="rl-ruleset-group-chevron" aria-hidden="true">
                          {collapsed ? <RightOutlined /> : <DownOutlined />}
                        </span>
                        <span className="rl-ruleset-group-title">{group.label}</span>
                        <Pill tone="muted">{group.items.length}</Pill>
                      </button>
                      {!collapsed && (
                        <SortableRuleSetGroupList
                          groupKey={group.key}
                          items={group.items}
                          busy={action.busy}
                          dragDisabled={action.busy || batchMode || isFiltered}
                          batchMode={batchMode}
                          selectedIds={selectedIds}
                          onReorder={reorderCategoryRuleSets}
                          onToggleSelected={toggleSelected}
                          onOpen={(id) => navigate({
                            page: 'rulesets',
                            objectId: id,
                            ...(returnTo ? { returnTo } : {}),
                          })}
                          onEdit={setEditing}
                          onCopy={setCopying}
                          onDelete={requestDelete}
                        />
                      )}
                    </section>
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
          categories={categories}
          onSave={saveRuleSet}
          close={() => setEditing(undefined)}
        />
      )}

      {managingCategories && (
        <RuleSetCategoryModal
          ruleSets={list}
          categories={categories}
          busy={action.busy}
          onCreateCategory={createCategory}
          onRenameCategory={renameCategory}
          onDeleteCategory={deleteCategory}
          onUpdateCategoryMembers={updateCategoryMembers}
          close={() => setManagingCategories(false)}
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

function SortableRuleSetGroupList({
  groupKey,
  items,
  busy,
  dragDisabled,
  batchMode,
  selectedIds,
  onReorder,
  onToggleSelected,
  onOpen,
  onEdit,
  onCopy,
  onDelete,
}: {
  groupKey: string;
  items: ReturnType<typeof buildRuleSetCatalogItem>[];
  busy: boolean;
  dragDisabled: boolean;
  batchMode: boolean;
  selectedIds: string[];
  onReorder: (ids: string[]) => Promise<void>;
  onToggleSelected: (id: string) => void;
  onOpen: (id: string) => void;
  onEdit: (ruleSet: RuleSet) => void;
  onCopy: (ruleSet: RuleSet) => void;
  onDelete: (ruleSet: RuleSet) => void;
}) {
  const sortable = useSortableOrder({
    items,
    getId: (item) => item.id,
    scope: `ruleset:${groupKey}`,
    disabled: dragDisabled,
    onReorder,
  });

  return (
    <div className="rl-ruleset-list">
      {sortable.orderedItems.map((item) => {
        const checked = batchMode && selectedIds.includes(item.id);
        return (
          <div key={item.id} {...sortable.getItemProps(item.id)}>
            <ObjectRow
              leading={batchMode ? undefined : <DragHandle {...sortable.getHandleProps(item.id)} />}
              selected={checked}
              title={
                batchMode ? (
                  <span className="batch-select" onClick={(e) => e.stopPropagation()}>
                    <Checkbox checked={checked} onChange={() => onToggleSelected(item.id)} />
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
              onClick={batchMode ? () => onToggleSelected(item.id) : () => onOpen(item.id)}
              actions={
                batchMode ? undefined : (
                  <>
                    <IconButton
                      title={t('common.edit')}
                      icon={<EditOutlined />}
                      disabled={busy}
                      onClick={() => onEdit(item.ruleSet)}
                    />
                    <IconButton
                      title={t('res.copy')}
                      icon={<CopyOutlined />}
                      disabled={busy}
                      onClick={() => onCopy(item.ruleSet)}
                    />
                    <IconButton
                      title={t('common.delete')}
                      danger
                      icon={<DeleteOutlined />}
                      disabled={busy}
                      onClick={() => onDelete(item.ruleSet)}
                    />
                  </>
                )
              }
            />
          </div>
        );
      })}
    </div>
  );
}
