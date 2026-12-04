import { useEffect, useMemo, useRef, useState } from 'react';
import { Select, Space } from 'antd';
import { PlusOutlined } from '@ant-design/icons';
import { useQueries, useQueryClient } from '@tanstack/react-query';
import { ConfigService } from '../../bindings/relayloom/internal/desktop';
import type { ConfigurationTree } from '../../bindings/relayloom/internal/desktop/models';
import type { Configuration, Group, Ref } from '../../bindings/relayloom/internal/domain/resources/models';
import { read, ServiceError } from '../../shared/api';
import { refKey, useConfigurations } from '../../shared/catalog';
import { t } from '../../shared/i18nCore';
import { queryKeys, queryScope, invalidateScopes } from '../../shared/queryKeys';
import { ResourcePicker, useAction, useWorkbench } from '../../shared/workbench';
import type { PickOption } from '../../shared/workbench';
import { ConfirmImpactModal, PageToolbar, PickerModal, ScopeTags } from '../../ui/patterns';
import type { ConfirmCard } from '../../ui/patterns';
import { Button, Search } from '../../ui/primitives';
import { CollectionPage } from '../../ui/templates';
import { createGroupFromSource, refToKey } from '../configurations/configHelpers';
import { ConfigGroupEditor, QuickGroupFromSourceModal } from './groupEditors';
import { GroupConfigSection } from './GroupSections';
import { useOwnedResourceAction } from '../configurations/ownedResourceAction';
import { filterConfigGroups } from './presentation/groupViewModels';

export function GroupsPage() {
  const wb = useWorkbench();
  const action = useAction(queryScope.configurations, queryScope.sources, queryScope.ruleSets, queryScope.artifact);
  const ownedAction = useOwnedResourceAction();
  const client = useQueryClient();
  const configs = useConfigurations();

  const [scope, setScope] = useState<string>(() => wb.intent.configScopeId ?? 'all');
  const [search, setSearch] = useState('');
  const [openedGroup, setOpenedGroup] = useState<string>();
  const [editing, setEditing] = useState<{ config: Configuration; tree: ConfigurationTree; group: Group | 'new' }>();
  const [pickingScopeFor, setPickingScopeFor] = useState<{ config: Configuration; tree: ConfigurationTree }>();
  const [quickSourceFor, setQuickSourceFor] = useState<{ config: Configuration; tree: ConfigurationTree }>();
  const [impactConfirm, setImpactConfirm] = useState<ConfirmCard>();
  const declineImpact = useRef<((ok: boolean) => void) | null>(null);

  const { fallbackMissingObject } = wb;

  useEffect(() => {
    if (wb.intent.configScopeId) {
      setScope(wb.intent.configScopeId);
    } else if (wb.isReturnNavigation && wb.intent.page === 'groups') {
      setScope('all');
    }
  }, [wb.intent.configScopeId, wb.isReturnNavigation, wb.intent.page]);

  const configList = useMemo(() => configs.data ?? [], [configs.data]);

  useEffect(() => {
    if (configs.isSuccess && scope !== 'all' && !configList.some((cfg) => cfg.id === scope)) {
      setScope('all');
    }
  }, [configs.isSuccess, configList, scope]);

  const scopedConfigs = useMemo(
    () => (scope === 'all' ? configList : configList.filter((cfg) => cfg.id === scope)),
    [configList, scope],
  );

  const treeQueries = useQueries({
    queries: scopedConfigs.map((cfg) => ({
      queryKey: queryKeys.configurationTree(cfg.id),
      queryFn: () => read(ConfigService.GetConfigurationTree({ configId: cfg.id })),
    })),
  });

  const reconciledObjectRef = useRef<string | undefined>(undefined);

  useEffect(() => {
    const targetId = wb.intent.objectId;
    if (!targetId) {
      reconciledObjectRef.current = undefined;
      return;
    }
    if (reconciledObjectRef.current === targetId) return;
    if (!configs.isSuccess) return;
    reconciledObjectRef.current = targetId;
    const owner = configList.find((cfg) => (cfg.groups ?? []).some((group) => group.id === targetId));
    if (owner) {
      setOpenedGroup(`${owner.id}:${targetId}`);
    } else {
      fallbackMissingObject('groups');
    }
  }, [wb.intent.objectId, configs.isSuccess, configList, fallbackMissingObject]);

  async function saveConfigurationUpdate(config: Configuration, next: Configuration) {
    const request = { definition: next, expectedRevision: config.revision };
    try {
      await read(ConfigService.Update(request));
    } catch (err) {
      if (!(err instanceof ServiceError) || err.problem?.code !== 'CONFIRMATION_REQUIRED') throw err;
      const impact = await read(ConfigService.PreviewImpact(request));
      const proceed = await new Promise<boolean>((resolve) => {
        declineImpact.current = resolve;
        setImpactConfirm({
          title: t('cfg.config.confirm.title'),
          description: t('cfg.config.confirm.impact', {
            targets: impact.removedTargets?.length ?? 0,
            bindings: impact.missingBindings?.length ?? 0,
          }),
          detail: <ScopeTags items={impact.removedTargets ?? []} />,
          confirmText: t('cfg.config.confirm.save'),
          tone: 'warning',
          onConfirm: async () => {
            setImpactConfirm(undefined);
            try {
              await read(ConfigService.ConfirmImpact({ token: impact.token }));
              declineImpact.current = null;
              resolve(true);
            } catch (error) {
              declineImpact.current = null;
              resolve(false);
              throw error;
            }
          },
        });
      });
      if (!proceed) return;
    }
    await invalidateScopes(client, queryScope.configurations, queryScope.sources, queryScope.ruleSets, queryScope.artifact);
  }

  async function updateExistingGroup(config: Configuration, group: Group, reselect?: Ref[]) {
    await read(ConfigService.ApplyConfigurationChange({
      configId: config.id,
      expectedRevision: config.revision,
      kind: 'set-members',
      resource: { kind: 'group', id: group.id },
      members: group.members ?? [],
      groupName: group.name,
      groupMode: group.mode,
      fixed: group.selected,
      reselect,
    }));
    await invalidateScopes(client, queryScope.configurations, queryScope.sources, queryScope.ruleSets, queryScope.artifact);
  }

  async function saveGroupFromEditor(config: Configuration, saved: Group) {
    const exists = (config.groups ?? []).some((g) => g.id === saved.id);
    if (exists) {
      await updateExistingGroup(config, saved);
    } else {
      await saveConfigurationUpdate(config, {
        ...config,
        groups: [...(config.groups ?? []), saved],
      });
    }
    setEditing(undefined);
  }

  function copyGroup(config: Configuration, group: Group) {
    const copy: Group = {
      ...group,
      id: `grp-${crypto.randomUUID()}`,
      name: t('cfg.config.copy.defaultName', { name: group.name }),
    };
    action.run(() => saveConfigurationUpdate(config, {
      ...config,
      groups: [...(config.groups ?? []), copy],
    }));
  }

  const selectedConfig = scope !== 'all' ? configList.find((cfg) => cfg.id === scope) : undefined;
  const primaryConfig = selectedConfig ?? configList[0];
  const primaryTreeIndex = primaryConfig ? scopedConfigs.findIndex((cfg) => cfg.id === primaryConfig.id) : -1;
  const primaryTree = primaryTreeIndex >= 0 ? treeQueries[primaryTreeIndex]?.data : undefined;

  const sections = scopedConfigs.map((cfg, index) => {
    const tree = treeQueries[index]?.data;
    const loading = Boolean(treeQueries[index]?.isPending);
    const error = treeQueries[index]?.error;
    const groups = cfg.groups ?? [];
    const suppressedGroups = (tree?.suppressed ?? []).filter((ref) => ref.kind === 'group');
    return {
      cfg,
      tree,
      loading,
      error,
      groups,
      filteredGroups: filterConfigGroups(groups, search),
      suppressedGroups,
      searching: Boolean(search),
    };
  });

  const visibleSections = sections.filter((sec) => (
    scope !== 'all'
    || sec.loading
    || Boolean(sec.error)
    || sec.filteredGroups.length > 0
    || (!search && sec.suppressedGroups.length > 0)
    || (!search && configList.length === 1)
  ));

  const returnTo = wb.intent.returnTo;
  const scopeOptions = [
    { value: 'all', label: t('grp.scope.all') },
    ...configList.map((cfg) => ({ value: cfg.id, label: cfg.name })),
  ];

  const anyBlocked = action.busy || ownedAction.action.busy;
  const viewConfigReturn = { configScopeId: selectedConfig?.id };

  return (
    <>
      <CollectionPage
        title={t('nav.groups')}
        description={selectedConfig ? t('nav.shell.scopedConfig', { name: selectedConfig.name }) : t('grp.page.description')}
        back={returnTo ? {
          label: returnTo.page === 'configurations' ? t('nav.backToConfig') : t('nav.backToList'),
          onClick: () => wb.navigate(returnTo, { isReturn: true }),
        } : undefined}
        actions={
          primaryConfig && primaryTree ? (
            <Space wrap>
              {(primaryTree.sources ?? []).some((s) => !s.missing) && (
                <Button
                  disabled={anyBlocked}
                  onClick={() => setQuickSourceFor({ config: primaryConfig, tree: primaryTree })}
                >
                  {t('cfg.groups.quickFromSource')}
                </Button>
              )}
              <Button
                variant="primary"
                icon={<PlusOutlined />}
                disabled={anyBlocked}
                onClick={() => setEditing({ config: primaryConfig, tree: primaryTree, group: 'new' })}
              >
                {t('res.group.new')}
              </Button>
            </Space>
          ) : undefined
        }
        toolbar={
          configList.length > 0 ? (
            <PageToolbar
              search={
                <Search
                  value={search}
                  placeholder={t('res.group.search')}
                  onChange={setSearch}
                />
              }
              filters={
                <Select
                  className="rl-toolbar-select"
                  aria-label={t('grp.scope.selectAria')}
                  value={scope}
                  options={scopeOptions}
                  popupMatchSelectWidth={false}
                  onChange={setScope}
                />
              }
            />
          ) : undefined
        }
        notice={
          <>
            {action.notice}
            {ownedAction.action.notice}
          </>
        }
        loading={configs.isPending}
        error={configs.error}
        empty={!configs.isPending && visibleSections.length === 0}
        emptyTitle={configList.length === 0 ? t('grp.empty.noConfig') : t('cfg.groups.empty')}
        emptyDescription={
          configList.length === 0
            ? t('grp.empty.noConfigHint')
            : search
              ? t('grp.empty.searchHint')
              : t('res.group.emptyHint')
        }
        emptyAction={
          configList.length === 0 ? (
            <Button variant="primary" onClick={() => wb.navigate({ page: 'configurations' })}>
              {t('nav.shell.openConfigurations')}
            </Button>
          ) : primaryConfig && primaryTree && !search ? (
            <Button
              variant="primary"
              icon={<PlusOutlined />}
              onClick={() => setEditing({ config: primaryConfig, tree: primaryTree, group: 'new' })}
            >
              {t('res.group.new')}
            </Button>
          ) : undefined
        }
      >
        {visibleSections.map((section) => (
          <GroupConfigSection
            key={section.cfg.id}
            section={section}
            handlers={{
              allScope: scope === 'all',
              blocked: anyBlocked,
              selectedConfigId: selectedConfig?.id,
              openedGroup,
              viewConfigReturn,
              onToggleGroup: (key) => setOpenedGroup((current) => (current === key ? undefined : key)),
              onNewGroup: (cfg, tree) => setEditing({ config: cfg, tree, group: 'new' }),
              onQuickFromSource: (cfg, tree) => setQuickSourceFor({ config: cfg, tree }),
              onEditGroup: (cfg, tree, group) => setEditing({ config: cfg, tree, group }),
              onCopyGroup: copyGroup,
              onPickScope: (cfg, tree) => setPickingScopeFor({ config: cfg, tree }),
              onRemoveScope: (cfg, ref) => action.run(() => saveConfigurationUpdate(cfg, {
                ...cfg,
                scope: (cfg.scope ?? []).filter((item) => refToKey(item) !== refToKey(ref)),
              })),
              onReselectMember: (cfg, group, ref) => action.run(() => updateExistingGroup(cfg, group, [ref])),
              onResourceAction: (cfg, op, resource, name) => ownedAction.triggerResourceAction(cfg, op, resource, name),
              onViewConfig: (cfg) => wb.navigate({
                page: 'configurations',
                objectId: cfg.id,
                returnTo: { page: 'groups', ...(viewConfigReturn.configScopeId ? { configScopeId: viewConfigReturn.configScopeId } : {}) },
              }),
            }}
          />
        ))}
      </CollectionPage>

      {pickingScopeFor && (() => {
        const { config, tree } = pickingScopeFor;
        const sources = (tree.sources ?? []).filter((s) => !s.missing);
        const nodes = sources.flatMap((s) => s.nodes ?? []).filter((n) => !n.missing);
        const options: PickOption<Ref>[] = [
          ...sources.map((s) => ({
            key: refKey({ kind: 'source', id: s.id }),
            value: { kind: 'source', id: s.id },
            label: s.name,
            kind: 'source',
            description: t('catalog.refDescription.source'),
          })),
          ...nodes.map((n) => ({
            key: refKey({ kind: 'node', id: n.id }),
            value: { kind: 'node', id: n.id },
            label: n.name,
            kind: 'node',
            description: t('catalog.refDescription.node'),
          })),
        ];
        return (
          <PickerModal title={t('cfg.config.scope.add')} close={() => setPickingScopeFor(undefined)}>
            <ResourcePicker
              options={options}
              selected={(config.scope ?? []).map(refToKey)}
              onPick={(ref) => {
                action.run(() => saveConfigurationUpdate(config, {
                  ...config,
                  scope: [...(config.scope ?? []), ref],
                }));
              }}
              onClose={() => setPickingScopeFor(undefined)}
            />
          </PickerModal>
        );
      })()}

      {quickSourceFor && (
        <QuickGroupFromSourceModal
          open
          sources={(quickSourceFor.tree.sources ?? []).filter((s) => !s.missing)}
          onPick={(source, mode) => {
            const targetCfg = quickSourceFor.config;
            setQuickSourceFor(undefined);
            action.run(() => saveConfigurationUpdate(targetCfg, createGroupFromSource(targetCfg, source, mode)));
          }}
          onClose={() => setQuickSourceFor(undefined)}
        />
      )}

      {editing && (
        <ConfigGroupEditor
          existing={editing.group === 'new' ? undefined : editing.group}
          config={editing.config}
          sources={(editing.tree.sources ?? []).filter((s) => !s.missing)}
          allNodes={(editing.tree.sources ?? []).flatMap((s) => s.nodes ?? []).filter((n) => !n.missing)}
          onSave={(saved) => saveGroupFromEditor(editing.config, saved)}
          close={() => setEditing(undefined)}
        />
      )}

      <ConfirmImpactModal
        card={impactConfirm ?? ownedAction.confirmCard}
        close={() => {
          declineImpact.current?.(false);
          declineImpact.current = null;
          setImpactConfirm(undefined);
          ownedAction.clearConfirm();
        }}
      />
    </>
  );
}
