import { useState } from 'react';
import { Button, Space } from 'antd';
import { DeleteOutlined, ImportOutlined, ReloadOutlined, SwapOutlined } from '@ant-design/icons';
import { ConfigService } from '../../bindings/relayloom/internal/desktop';
import type { ConfigurationTree } from '../../bindings/relayloom/internal/desktop/models';
import type { Configuration, Ref } from '../../bindings/relayloom/internal/domain/resources/models';
import { read } from '../../shared/api';
import { refKind } from '../../shared/catalog';
import { EntityCard, IconAction, MiniItemCard, MiniNodeGrid, Pill } from '../../shared/CardList';
import { t } from '../../shared/i18nCore';
import { DataState, useAction } from '../../shared/workbench';
import { OwnedResourceImportModal } from './ConfigImports';

export type ResourceOperation = 'take-over' | 'restore-management' | 'delete-resource';
export type ResourceAction = (kind: ResourceOperation, resource: Ref, name: string) => void;

export function canRestore(tree: ConfigurationTree, resource: Ref) {
  return (tree.restorable ?? []).some((item) => item.kind === resource.kind && item.id === resource.id);
}

function canRestoreSuppressed(tree: ConfigurationTree, resource: Ref) {
  return canRestore(tree, resource);
}

export function ManagementPills({ managed, missing }: { managed: boolean; missing?: boolean }) {
  return <>
    <Pill tone={managed ? 'accent' : 'muted'}>{t(managed ? 'cfg.owned.subscriptionManaged' : 'cfg.owned.manuallyManaged')}</Pill>
    {missing && <Pill tone="warn">{t('cfg.owned.missing')}</Pill>}
  </>;
}

export function ConfigSourcesTab({ config, tree, disabled, onSaved, onResourceAction }: {
  config: Configuration;
  tree: ConfigurationTree;
  disabled: boolean;
  onSaved: () => Promise<void>;
  onResourceAction: ResourceAction;
}) {
  const [opened, setOpened] = useState<string>();
  const [importing, setImporting] = useState(false);
  const action = useAction();
  const sources = tree.sources ?? [];
  const blocked = disabled || action.busy;

  function resourceActions(resource: Ref, name: string, managed: boolean, missing: boolean) {
    return <>
      {managed && !missing && <IconAction title={t('cfg.owned.takeOver')} icon={<SwapOutlined />} disabled={blocked}
        onClick={() => onResourceAction('take-over', resource, name)} />}
      {canRestore(tree, resource) && <IconAction title={t('cfg.owned.restore')} icon={<ReloadOutlined />} disabled={blocked}
        onClick={() => onResourceAction('restore-management', resource, name)} />}
      {!missing && <IconAction title={t('common.delete')} icon={<DeleteOutlined />} danger disabled={blocked}
        onClick={() => onResourceAction('delete-resource', resource, name)} />}
    </>;
  }

  return <div className="editor-grid">
    <div className="section-toolbar">
      <strong>{t('cfg.owned.sources')}</strong>
      <Button type="primary" size="small" icon={<ImportOutlined />} disabled={blocked}
        onClick={() => setImporting(true)}>{t('cfg.owned.importSource')}</Button>
    </div>
    {action.notice}
    <DataState empty={!sources.length} text={t('cfg.scope.empty')}>
      <div className="card-list">
        {sources.map((item) => {
          const nodes = item.nodes ?? [];
          return <EntityCard key={item.id} title={item.name} count={nodes.length} expanded={opened === item.id}
            onToggle={() => setOpened((current) => current === item.id ? undefined : item.id)}
            status={<ManagementPills managed={item.managed} missing={item.missing} />}
            actions={<>
              {item.remote && !item.missing && <IconAction title={t('cfg.owned.refreshSource')} icon={<ReloadOutlined />} disabled={blocked}
                onClick={() => action.run(async () => {
                  await read(ConfigService.RefreshSource({ configId: config.id, sourceId: item.id }));
                  await onSaved();
                })} />}
              {resourceActions({ kind: 'source', id: item.id }, item.name, item.managed, item.missing)}
            </>}>
            <DataState empty={nodes.length === 0} text={t('cfg.scope.empty')}>
              <MiniNodeGrid>
                {nodes.map((node) => <MiniItemCard key={node.id} title={node.name}
                  pills={<ManagementPills managed={node.managed} missing={node.missing} />}
                  actions={resourceActions({ kind: 'node', id: node.id }, node.name, node.managed, node.missing)} />)}
              </MiniNodeGrid>
            </DataState>
          </EntityCard>;
        })}
      </div>
    </DataState>
    {!!tree.suppressed?.length && <div className="form-card">
      <strong>{t('cfg.owned.suppressed')}</strong>
      {tree.suppressed.map((resource, index) => {
        const named = tree.suppressedLabels?.[`${resource.kind}/${resource.id}`];
        const label = named || `${refKind(resource.kind)} ${index + 1}`;
        return <div className="section-toolbar" key={`${resource.kind}/${resource.id}`}>
          <span>{named ? <>{named} <Pill tone="muted">{refKind(resource.kind)}</Pill></> : label}</span>
          {canRestoreSuppressed(tree, resource) && <Space><Button size="small" disabled={blocked}
            onClick={() => onResourceAction('restore-management', resource, label)}>{t('cfg.owned.restore')}</Button></Space>}
        </div>;
      })}
    </div>}
    {importing && <OwnedResourceImportModal config={config} kind="source" close={() => setImporting(false)} onSaved={onSaved} />}
  </div>;
}
