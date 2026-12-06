import { Space } from 'antd';
import { CopyOutlined, DeleteOutlined, EditOutlined, PlusOutlined, ReloadOutlined, SwapOutlined } from '@ant-design/icons';
import type { ConfigurationTree, ConfigurationTreeSource } from '../../bindings/relayloom/internal/desktop/models';
import type { Configuration, Group, Ref } from '../../bindings/relayloom/internal/domain/resources/models';
import { refKind } from '../../shared/catalog';
import { t } from '../../shared/i18nCore';
import { canRestore, ManagementPills } from '../../shared/ownedResource';
import type { ResourceOperation } from '../../shared/ownedResource';
import { DataState, DragHandle, InsetRegion, ObjectCard, ResourceLink, SectionGroup, useSortableOrder } from '../../ui/patterns';
import { Button, IconButton, Metadata, Notice, Pill, StatusPill } from '../../ui/primitives';
import { refToKey } from '../../shared/refs';
import { ReferenceRepairActions } from '../../shared/referenceRepair';
import { replacementOptions, suppressedResourceOperation } from '../../shared/referenceRepairModel';
import { GroupMemberBranch, modeLabel } from './groupEditors';
import { analyzeConfigGroups } from './presentation/groupViewModels';

type NamedNode = { id: string; name: string; missing?: boolean };

export interface GroupSectionModel {
  cfg: Configuration;
  tree?: ConfigurationTree;
  loading: boolean;
  error: unknown;
  groups: Group[];
  filteredGroups: Group[];
  suppressedGroups: Ref[];
  searching: boolean;
}

export interface GroupSectionHandlers {
  allScope: boolean;
  blocked: boolean;
  selectedConfigId?: string;
  openedGroup?: string;
  viewConfigReturn?: { configScopeId?: string };
  onToggleGroup: (key: string) => void;
  onNewGroup: (cfg: Configuration, tree: ConfigurationTree) => void;
  onQuickFromSource: (cfg: Configuration, tree: ConfigurationTree) => void;
  onEditGroup: (cfg: Configuration, tree: ConfigurationTree, group: Group) => void;
  onCopyGroup: (cfg: Configuration, group: Group) => void;
  onPickScope: (cfg: Configuration, tree: ConfigurationTree) => void;
  onRemoveScope: (cfg: Configuration, ref: Ref) => void;
  onReselectMember: (cfg: Configuration, group: Group, ref: Ref) => void;
  onReorderGroups: (cfg: Configuration, groupIds: string[]) => Promise<void>;
  onResourceAction: (cfg: Configuration, op: ResourceOperation, resource: Ref, name: string) => void;
  onViewConfig: (cfg: Configuration) => void;
}

/** One configuration's group catalog: scope inset, group cards, suppressed groups. */
export function GroupConfigSection({ section, handlers }: { section: GroupSectionModel; handlers: GroupSectionHandlers }) {
  const { cfg, tree, loading, error, groups, filteredGroups, suppressedGroups, searching } = section;
  const {
    allScope,
    blocked,
    selectedConfigId,
    openedGroup,
    onToggleGroup,
    onNewGroup,
    onQuickFromSource,
    onEditGroup,
    onCopyGroup,
    onPickScope,
    onRemoveScope,
    onReselectMember,
    onReorderGroups,
    onResourceAction,
    onViewConfig,
  } = handlers;

  const sortable = useSortableOrder({
    items: filteredGroups,
    getId: (group) => group.id,
    scope: `groups:${cfg.id}`,
    disabled: blocked || searching || filteredGroups.length !== groups.length,
    onReorder: (orderedIds) => onReorderGroups(cfg, orderedIds),
  });

  const sources: ConfigurationTreeSource[] = tree?.sources ?? [];
  const allNodes: NamedNode[] = sources.flatMap((src) => src.nodes ?? []);
  const availableSources = sources.filter((src) => !src.missing);
  const availableNodes = allNodes.filter((node) => !node.missing);
  const availableSourceIds = new Set(availableSources.map((s) => s.id));
  const availableNodeIds = new Set(availableNodes.map((n) => n.id));
  const diagnostics = analyzeConfigGroups(groups, availableSourceIds, availableNodeIds, tree?.members ?? []);

  function labelForRef(ref: Ref): string {
    if (ref.kind === 'builtin') return ref.id;
    if (ref.kind === 'source') return sources.find((s) => s.id === ref.id)?.name ?? t('cfg.owned.missing');
    if (ref.kind === 'node') return allNodes.find((n) => n.id === ref.id)?.name ?? t('cfg.owned.missing');
    if (ref.kind === 'group') return groups.find((g) => g.id === ref.id)?.name ?? t('cfg.owned.missing');
    return refKind(ref.kind);
  }

  return (
    <SectionGroup
      className="rl-config-section"
      title={allScope ? t('grp.scope.configSection', { name: cfg.name }) : cfg.name}
      surface="plain"
      actions={
        <Space wrap>
          {tree && availableSources.length > 0 && (
            <Button size="sm" disabled={blocked} onClick={() => onQuickFromSource(cfg, tree)}>
              {t('cfg.groups.quickFromSource')}
            </Button>
          )}
          {tree && (
            <Button
              size="sm"
              variant="primary"
              icon={<PlusOutlined />}
              disabled={blocked}
              onClick={() => onNewGroup(cfg, tree)}
            >
              {t('res.group.new')}
            </Button>
          )}
          {allScope && <ResourceLink label={t('grp.scope.viewConfig')} onClick={() => onViewConfig(cfg)} />}
        </Space>
      }
    >
      {loading ? (
        <Metadata items={[t('app.loading')]} />
      ) : error ? (
        <Notice tone="error" title={t('app.unavailable')} />
      ) : tree ? (
        <>
          {selectedConfigId === cfg.id && (
            <InsetRegion
              title={t('cfg.scope.title')}
              actions={
                <Button size="sm" disabled={blocked} onClick={() => onPickScope(cfg, tree)}>
                  {t('cfg.config.scope.add')}
                </Button>
              }
            >
              <span className="muted">{t('cfg.scope.hint')}</span>
              {!(cfg.scope ?? []).length ? (
                <span className="muted">{t('cfg.scope.empty')}</span>
              ) : (
                <Space wrap>
                  {(cfg.scope ?? []).map((ref) => (
                    <Pill key={refToKey(ref)} tone="accent">
                      {refKind(ref.kind)}: {labelForRef(ref)}{' '}
                      <button
                        type="button"
                        className="pill-close"
                        aria-label={t('common.remove')}
                        disabled={blocked}
                        onClick={() => onRemoveScope(cfg, ref)}
                      >
                        ×
                      </button>
                    </Pill>
                  ))}
                </Space>
              )}
            </InsetRegion>
          )}

          <DataState
            empty={filteredGroups.length === 0}
            text={searching ? t('common.noMatches') : t('cfg.groups.empty')}
            subtext={searching ? t('grp.empty.searchHint') : t('res.group.emptyHint')}
          >
            <div className="card-list">
              {sortable.orderedItems.map((group) => {
                const members = group.members ?? [];
                const cardKey = `${cfg.id}:${group.id}`;
                const resource: Ref = { kind: 'group', id: group.id };
                const managed = (tree.managedGroups ?? []).includes(group.id);
                const diag = diagnostics.get(group.id);

                return (
                  <div key={cardKey} {...sortable.getItemProps(group.id)}>
                  <ObjectCard
                    leading={<DragHandle {...sortable.getHandleProps(group.id)} />}
                    count={members.length}
                    title={group.name}
                    status={
                      <>
                        <Pill tone="accent">{modeLabel(group.mode)}</Pill>
                        <ManagementPills managed={managed} />
                        {diag?.empty && <StatusPill tone="warning" text={t('res.group.emptyPill')} />}
                        {diag?.hasCycle && <StatusPill tone="error" text={t('grp.diag.cycle')} />}
                        {diag && diag.missingRefCount > 0 && (
                          <StatusPill tone="warning" text={t('grp.diag.missingRefs', { count: diag.missingRefCount })} />
                        )}
                        {diag?.fixedMissing && <StatusPill tone="warning" text={t('grp.diag.fixedMissing')} />}
                      </>
                    }
                    meta={
                      <Metadata
                        items={[
                          t(members.length === 1 ? 'res.member.count.one' : 'res.member.count.many', { count: members.length }),
                          ...(group.mode === 'fixed' && group.selected
                            ? [t('res.group.fixedOutbound', { name: labelForRef(group.selected) })]
                            : []),
                        ]}
                      />
                    }
                    actions={
                      <>
                        {managed ? (
                          <IconButton
                            title={t('cfg.owned.takeOver')}
                            icon={<SwapOutlined />}
                            disabled={blocked}
                            onClick={() => onResourceAction(cfg, 'take-over', resource, group.name)}
                          />
                        ) : (
                          <IconButton
                            title={t('common.edit')}
                            icon={<EditOutlined />}
                            disabled={blocked}
                            onClick={() => onEditGroup(cfg, tree, group)}
                          />
                        )}
                        {canRestore(tree, resource) && (
                          <IconButton
                            title={t('cfg.owned.restore')}
                            icon={<ReloadOutlined />}
                            disabled={blocked}
                            onClick={() => onResourceAction(cfg, 'restore-management', resource, group.name)}
                          />
                        )}
                        <IconButton
                          title={t('res.copy')}
                          icon={<CopyOutlined />}
                          disabled={blocked}
                          onClick={() => onCopyGroup(cfg, group)}
                        />
                        <IconButton
                          title={t('common.delete')}
                          danger
                          icon={<DeleteOutlined />}
                          disabled={blocked}
                          onClick={() => onResourceAction(cfg, 'delete-resource', resource, group.name)}
                        />
                      </>
                    }
                    expanded={openedGroup === cardKey}
                    onToggle={() => onToggleGroup(cardKey)}
                  >
                    <DataState
                      empty={!members.length}
                      text={t('res.group.membersEmpty')}
                      subtext={t('res.group.membersEmptyHint')}
                    >
                      <div className="editor-grid">
                        {members.map((ref) => {
                          const selected = group.mode === 'fixed'
                            && Boolean(group.selected)
                            && refToKey(group.selected) === refToKey(ref);
                          const edge = (tree.members ?? []).find(
                            (item) => item.groupId === group.id && refToKey(item.target) === refToKey(ref),
                          );
                          const available = ref.kind === 'node'
                            ? availableNodeIds.has(ref.id)
                            : ref.kind === 'source'
                              ? availableSourceIds.has(ref.id)
                              : ref.kind === 'group'
                                ? groups.some((item) => item.id === ref.id)
                                : true;

                          return (
                            <GroupMemberBranch
                              key={edge?.id ?? refToKey(ref)}
                              target={ref}
                              ancestors={[group.id]}
                              groups={groups}
                              tree={tree}
                              labelForRef={labelForRef}
                              selected={selected}
                              stale={Boolean(edge?.invalidatedAt) || !available}
                              renderRepair={(owner, member) => <ReferenceRepairActions
                                configId={cfg.id}
                                revision={cfg.revision}
                                target={member}
                                options={replacementOptions(cfg, tree, member, [], owner.id)}
                                removable={refToKey(owner.selected) !== refToKey(member) && (owner.members?.length ?? 0) > 1}
                                locations={[{ kind: 'group_member', ownerId: owner.id, ownerName: owner.name, itemId: '', safeToRemove: false }]}
                                disabled={blocked || Boolean(tree.managedGroups?.includes(owner.id))}
                              />}
                              onReselect={edge?.invalidatedAt && available && !blocked && !managed
                                ? () => onReselectMember(cfg, group, ref)
                                : undefined}
                            />
                          );
                        })}
                      </div>
                    </DataState>
                  </ObjectCard>
                  </div>
                );
              })}
            </div>
          </DataState>

          {suppressedGroups.length > 0 && (
            <InsetRegion title={t('cfg.owned.suppressed')}>
              {suppressedGroups.map((resource, idx) => {
                const named = tree.suppressedLabels?.[`${resource.kind}/${resource.id}`];
                const operation = suppressedResourceOperation(tree, resource);
                const label = named || `${refKind(resource.kind)} ${idx + 1}`;
                return (
                  <div className="rl-suppressed-row" key={`${resource.kind}/${resource.id}`}>
                    <span className="rl-suppressed-name">
                      {label} <Pill tone="muted">{refKind(resource.kind)}</Pill>
                    </span>
                      <Button
                        size="sm"
                        disabled={blocked}
                        onClick={() => onResourceAction(cfg, operation, resource, label)}
                      >
                        {t(operation === 'restore-management' ? 'cfg.owned.restore' : 'cfg.owned.purge')}
                      </Button>
                  </div>
                );
              })}
            </InsetRegion>
          )}
        </>
      ) : null}
    </SectionGroup>
  );
}
