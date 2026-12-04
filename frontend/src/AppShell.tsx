import { useEffect, useLayoutEffect, useRef, useState } from 'react';
import type { ComponentType, ReactNode } from 'react';
import { Button, Tooltip } from 'antd';
import {
  BranchesOutlined,
  CloudOutlined,
  ClusterOutlined,
  FileProtectOutlined,
  FileTextOutlined,
  GlobalOutlined,
  ProfileOutlined,
  SettingOutlined,
} from '@ant-design/icons';
import { useQueryClient } from '@tanstack/react-query';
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

const pageIcons: Record<PageId, ComponentType> = {
  configurations: ProfileOutlined,
  sources: CloudOutlined,
  groups: ClusterOutlined,
  rulesets: FileProtectOutlined,
  routing: BranchesOutlined,
  dns: GlobalOutlined,
  logs: FileTextOutlined,
  settings: SettingOutlined,
};

/** Rounded accent square with three staggered white bars; matches the Windows titlebar mark. */
export function RelayloomLogo({ size = 26 }: { size?: number }) {
  return (
    <svg className="brand-logo" width={size} height={size} viewBox="0 0 32 32" role="img" aria-label="Relayloom">
      <rect x="1" y="1" width="30" height="30" rx="8" fill="var(--rl-brand-primary)" />
      <rect x="7" y="8.6" width="18" height="3.3" rx="1.65" fill="var(--rl-text-inverse)" />
      <rect x="7" y="14.35" width="13" height="3.3" rx="1.65" fill="var(--rl-text-inverse)" opacity="0.9" />
      <rect x="7" y="20.1" width="15.5" height="3.3" rx="1.65" fill="var(--rl-text-inverse)" opacity="0.8" />
    </svg>
  );
}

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
    const invalidate = (...keys: string[]) => () => {
      for (const key of keys) void query.invalidateQueries({ queryKey: [key] });
    };
    const remove = [
      Events.On(WorkspaceChanged, () => { void query.invalidateQueries(); }),
      Events.On(DefinitionChanged, invalidate(
        'sources', 'configurations', 'artifact', 'detection', 'diagnostics',
        'routingPolicies', 'dnsPolicies', 'ruleSets',
      )),
      Events.On(SourceRefreshChanged, invalidate('sources', 'configurations', 'artifact', 'detection', 'diagnostics')),
      Events.On(TargetGenerationChanged, invalidate('artifact', 'diagnostics')),
      Events.On(DeliveryChanged, invalidate('subscription', 'diagnostics')),
      Events.On(TaskChanged, invalidate('tasks', 'detection', 'diagnostics')),
      Events.On(DiagnosticsChanged, invalidate('diagnostics')),
      Events.On(ActivityLogged, invalidate('logs')),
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
          <RelayloomLogo />
          {!collapsed && <strong>Relayloom</strong>}
        </div>
        <nav aria-label={t('app.navigation')}>
          {NAV_DEFINITIONS.map((item, index) => {
            const Icon = pageIcons[item.id];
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
                    <Icon />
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
