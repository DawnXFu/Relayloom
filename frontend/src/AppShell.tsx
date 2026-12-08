import { useEffect, useLayoutEffect, useRef, useState } from 'react';
import type { ReactNode } from 'react';
import { Button, Tooltip } from 'antd';
import { useQueryClient, type QueryKey } from '@tanstack/react-query';
import { Events } from '@wailsio/runtime';
import {
  ActivityLogged,
  DefinitionChanged,
  DeliveryChanged,
  DiagnosticsChanged,
  SourceRefreshChanged,
  TargetGenerationChanged,
  TaskChanged,
  WorkspaceChanged,
} from './bindings/events';
import { NodeConfigurations } from './features/configurations/NodeConfigurations';
import { DnsPoliciesPage } from './features/dns/DnsPoliciesPage';
import { GroupsPage } from './features/groups/GroupsPage';
import { ActivityLogsPage } from './features/logs/ActivityLogsPage';
import { RuleSetsPage } from './features/resources/RuleSetsPage';
import { RoutingPoliciesPage } from './features/routing/RoutingPoliciesPage';
import { WorkspaceSettingsPanel } from './features/settings/WorkspaceSettings';
import { SourcesPage } from './features/sources/SourcesPage';
import { useConfigurations } from './shared/catalog';
import { t } from './shared/i18n';
import { invalidateScopes, queryScope } from './shared/queryKeys';
import {
  buildBreadcrumbs,
  NAV_DEFINITIONS,
  scrollKeyForIntent,
  shouldRestoreScroll,
  topLevelIntent,
} from './shared/navigation';
import type { PageId } from './shared/navigation';
import { useWorkbench } from './shared/workbench';
import { Notice } from './ui/primitives';
import { RelayloomLogo } from './ui/foundation/RelayloomLogo';
import { WorkbenchIcon } from './ui/foundation/WorkbenchIcon';

/** Width-only automatic collapse; no manual lock or persisted preference. */
function useAutoCollapsed(): boolean {
  const [collapsed, setCollapsed] = useState(() => matchMedia('(max-width: 960px)').matches);
  useEffect(() => {
    const media = matchMedia('(max-width: 960px)');
    const listener = () => setCollapsed(media.matches);
    media.addEventListener('change', listener);
    setCollapsed(media.matches);
    return () => media.removeEventListener('change', listener);
  }, []);
  return collapsed;
}

function renderActivePage(page: PageId): ReactNode {
  switch (page) {
    case 'configurations':
      return <NodeConfigurations />;
    case 'sources':
      return <SourcesPage />;
    case 'groups':
      return <GroupsPage />;
    case 'rulesets':
      return <RuleSetsPage />;
    case 'routing':
      return <RoutingPoliciesPage />;
    case 'dns':
      return <DnsPoliciesPage />;
    case 'logs':
      return <ActivityLogsPage />;
    case 'settings':
      return <WorkspaceSettingsPanel />;
  }
}

export function AppShell(): ReactNode {
  const wb = useWorkbench();
  const query = useQueryClient();
  const collapsed = useAutoCollapsed();
  const configs = useConfigurations();
  const mainRef = useRef<HTMLElement | null>(null);
  const scrollPositions = useRef<Map<string, number>>(new Map());
  const prevIntentRef = useRef(wb.intent);

  useEffect(() => {
    const invalidate = (...scopes: QueryKey[]) => () => { void invalidateScopes(query, ...scopes); };
    const remove = [
      Events.On(WorkspaceChanged, () => { void query.invalidateQueries(); }),
      Events.On(DefinitionChanged, invalidate(
        queryScope.sources, queryScope.configurations, queryScope.artifact, queryScope.detection,
        queryScope.diagnostics, queryScope.routingPolicies, queryScope.dnsPolicies, queryScope.ruleSets,
      )),
      Events.On(SourceRefreshChanged, invalidate(
        queryScope.sources, queryScope.configurations, queryScope.artifact, queryScope.detection, queryScope.diagnostics,
      )),
      Events.On(TargetGenerationChanged, invalidate(queryScope.artifact, queryScope.diagnostics)),
      Events.On(DeliveryChanged, invalidate(queryScope.subscription, queryScope.diagnostics)),
      Events.On(TaskChanged, invalidate(queryScope.tasks, queryScope.detection, queryScope.diagnostics)),
      Events.On(DiagnosticsChanged, invalidate(queryScope.diagnostics)),
      Events.On(ActivityLogged, invalidate(queryScope.logs)),
    ];
    return () => remove.forEach((unsubscribe) => unsubscribe());
  }, [query]);

  const currentScrollKey = scrollKeyForIntent(wb.intent);

  useLayoutEffect(() => {
    const el = mainRef.current;
    const prevIntent = prevIntentRef.current;
    prevIntentRef.current = wb.intent;
    if (!el) return;
    if (shouldRestoreScroll(prevIntent, wb.intent, { isReturn: wb.isReturnNavigation })) {
      el.scrollTop = scrollPositions.current.get(currentScrollKey) ?? 0;
    } else {
      scrollPositions.current.delete(currentScrollKey);
      el.scrollTop = 0;
    }
  }, [currentScrollKey, wb.intent, wb.isReturnNavigation]);

  const returnConfigTitle = wb.intent.returnTo?.page === 'configurations' && wb.intent.returnTo.objectId
    ? configs.data?.find((item) => item.id === wb.intent.returnTo?.objectId)?.name
    : undefined;
  const breadcrumbs = buildBreadcrumbs(wb.intent, wb.location?.title, returnConfigTitle);

  return (
    <div className={'app-shell' + (collapsed ? ' collapsed' : '')}>
      <aside className="sidebar">
        <div className="brand" title="Relayloom">
          <RelayloomLogo decorative={!collapsed} />
          {!collapsed && <strong>Relayloom</strong>}
        </div>
        <nav aria-label={t('app.navigation')}>
          {NAV_DEFINITIONS.map((item, index) => {
            const previous = NAV_DEFINITIONS[index - 1];
            const showHeading = !previous || previous.group !== item.group;
            const selected = wb.intent.page === item.id;
            return (
              <div key={item.id}>
                {showHeading && (
                  <div className="nav-heading">
                    {collapsed ? <hr /> : t(item.groupTitleKey)}
                  </div>
                )}
                <Tooltip title={collapsed ? t(item.titleKey) : undefined} placement="right">
                  <button
                    type="button"
                    className={'nav-link' + (selected ? ' selected' : '')}
                    aria-label={t(item.titleKey)}
                    aria-current={selected ? 'page' : undefined}
                    onClick={() => wb.navigate(topLevelIntent(item.id))}
                  >
                    <WorkbenchIcon name={item.id} />
                    {!collapsed && <span>{t(item.titleKey)}</span>}
                  </button>
                </Tooltip>
              </div>
            );
          })}
        </nav>
      </aside>
      <div className="workspace">
        <div className="topbar">
          <nav aria-label={t('app.breadcrumb')} className="breadcrumbs">
            {breadcrumbs.map((crumb, index) => (
              <span className="rl-breadcrumb-item" key={crumb.key}>
                {index > 0 && <span className="rl-breadcrumb-sep" aria-hidden>/</span>}
                {crumb.intent ? (
                  <Button
                    type="link"
                    size="small"
                    className="rl-breadcrumb-link"
                    onClick={() => wb.navigate(crumb.intent!, { isReturn: true })}
                  >
                    {crumb.label}
                  </Button>
                ) : (
                  <strong className="truncate">{crumb.label}</strong>
                )}
              </span>
            ))}
          </nav>
        </div>
        <main
          ref={mainRef}
          onScroll={(event) => {
            scrollPositions.current.set(currentScrollKey, event.currentTarget.scrollTop);
          }}
        >
          {wb.navNotice && (
            <div className="rl-nav-notice">
              <Notice
                tone="info"
                title={wb.navNotice}
                closable
                onClose={wb.clearNavNotice}
              />
            </div>
          )}
          {renderActivePage(wb.intent.page)}
        </main>
      </div>
    </div>
  );
}
