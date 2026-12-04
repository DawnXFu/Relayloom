import type { ReactNode } from 'react';
import { Input, Space } from 'antd';
import { PlusOutlined } from '@ant-design/icons';
import type { Configuration } from '../../bindings/relayloom/internal/domain/resources/models';
import { t } from '../../shared/i18nCore';
import { useWorkbench } from '../../shared/workbench';
import { DetailModal, PageToolbar } from '../../ui/patterns';
import type { ConfirmImpactGroup } from '../../ui/patterns';
import { Button, Field, Notice, Search } from '../../ui/primitives';
import { CatalogPage } from '../../ui/templates';
import type { PageId } from '../../shared/navigation';
import { bindingStateLabel } from '../routing/presentation/routingViewModels';

/** The usage row shape both policy delete-impact previews return. */
export interface PolicyUsageLike {
  configName: string;
  targetSummary?: readonly string[] | null;
  bindingState: string;
}

/** "config · format" for a delivery target id, falling back to the raw id. */
export function targetLabel(targetId: string, configurations: readonly Configuration[]): string {
  for (const config of configurations) {
    for (const target of config.targets ?? []) {
      if (target.id === targetId) return `${config.name} · ${target.format}`;
    }
  }
  return targetId;
}

/**
 * Groups a delete-impact preview into confirm-card sections: affected
 * configurations first, then the delivery targets that lose their policy.
 */
export function policyDeleteImpacts({
  usage,
  targetIds,
  configurations,
}: {
  usage?: readonly PolicyUsageLike[] | null;
  targetIds?: readonly string[] | null;
  configurations: readonly Configuration[];
}): ConfirmImpactGroup[] {
  const impacts: ConfirmImpactGroup[] = [];
  const rows = usage ?? [];
  if (rows.length > 0) {
    impacts.push({
      label: t('pol.page.affectedRefs'),
      items: rows.map((item) => {
        const targets = (item.targetSummary ?? []).filter(Boolean).join(t('common.listSeparator'));
        const state = bindingStateLabel(item.bindingState);
        return targets ? `${item.configName} · ${state} · ${targets}` : `${item.configName} · ${state}`;
      }),
    });
  }
  const ids = targetIds ?? [];
  if (ids.length > 0) {
    impacts.push({
      label: t('pol.page.affectedTargets'),
      items: ids.map((id) => targetLabel(id, configurations)),
    });
  }
  return impacts;
}

/**
 * The policy catalog scaffold shared by DNS and routing: title, scope/back
 * header, search toolbar, notices and the empty/loading/error states.
 */
export function PolicyCatalogShell({
  title,
  description,
  back,
  newLabel,
  newDisabled,
  onNew,
  search,
  notice,
  loading,
  error,
  empty,
  emptyTitle,
  emptyDescription,
  emptyAction,
  children,
}: {
  title: ReactNode;
  description: ReactNode;
  back?: { label: string; onClick: () => void };
  newLabel: string;
  newDisabled?: boolean;
  onNew: () => void;
  search?: { value: string; placeholder: string; onChange: (value: string) => void };
  notice?: ReactNode;
  loading?: boolean;
  error?: unknown;
  empty?: boolean;
  emptyTitle?: string;
  emptyDescription?: string;
  emptyAction?: ReactNode;
  children?: ReactNode;
}) {
  return (
    <CatalogPage
      title={title}
      description={description}
      back={back}
      actions={(
        <Space wrap>
          <Button
            variant="primary"
            icon={<PlusOutlined />}
            disabled={newDisabled}
            onClick={onNew}
          >
            {newLabel}
          </Button>
        </Space>
      )}
      toolbar={search ? (
        <PageToolbar
          search={(
            <Search
              value={search.value}
              placeholder={search.placeholder}
              onChange={search.onChange}
            />
          )}
        />
      ) : undefined}
      notice={notice}
      loading={loading}
      error={error}
      empty={empty}
      emptyTitle={emptyTitle}
      emptyDescription={emptyDescription}
      emptyAction={emptyAction}
    >
      {children}
    </CatalogPage>
  );
}

/** The name-only copy dialog both policy catalogs open from `DetailModal`. */
export function PolicyCopyModal({
  title,
  sourceName,
  close,
  save,
}: {
  title: string;
  sourceName: string;
  close: () => void;
  save: (name: string) => Promise<void>;
}) {
  return (
    <DetailModal
      title={title}
      initial={t('pol.page.copySuffix', { name: sourceName })}
      close={close}
      save={save}
    >
      {(name, setName) => (
        <Field label={t('pol.field.name')}>
          <Input value={name} onChange={(event) => setName(event.target.value)} />
        </Field>
      )}
    </DetailModal>
  );
}

/**
 * Explains a missing or unbound configuration scope, with a shortcut back into
 * the configuration. Renders nothing when the scope resolves.
 */
export function PolicyScopeNotice({
  page,
  creating,
  configScopeId,
  configsReady,
  scopeConfig,
  scopeState,
}: {
  page: PageId;
  creating: boolean;
  configScopeId?: string;
  configsReady: boolean;
  scopeConfig?: Configuration;
  scopeState?: 'bound' | 'unbound' | 'missing';
}) {
  const { navigate } = useWorkbench();
  if (creating) return undefined;
  if (configScopeId && configsReady && !scopeConfig) {
    return (
      <Notice
        tone="warning"
        title={t('pol.scope.configMissing')}
        action={(
          <Button size="sm" onClick={() => navigate({ page: 'configurations' }, { isReturn: true })}>
            {t('pol.scope.openConfig')}
          </Button>
        )}
      />
    );
  }
  if (!scopeState || scopeState === 'bound') return undefined;
  const missing = scopeState === 'missing';
  return (
    <Notice
      tone={missing ? 'error' : 'warning'}
      title={t(missing ? 'pol.scope.missingTitle' : 'pol.scope.unboundTitle')}
      description={t(missing ? 'pol.scope.missingHint' : 'pol.scope.unboundHint')}
      action={(
        <Button
          size="sm"
          onClick={() => navigate({
            page: 'configurations',
            objectId: scopeConfig?.id,
            returnTo: { page, configScopeId: scopeConfig?.id },
          })}
        >
          {t('pol.scope.openConfig')}
        </Button>
      )}
    />
  );
}
