import { useEffect, useState } from 'react';
import type { ReactNode } from 'react';
import { Button, Tooltip } from 'antd';
import {
  FileTextOutlined, ProfileOutlined, SettingOutlined,
} from '@ant-design/icons';
import { useQueryClient } from '@tanstack/react-query';
import { Events } from '@wailsio/runtime';
import {
  ActivityLogged, DefinitionChanged, DeliveryChanged, DiagnosticsChanged, SourceRefreshChanged,
  TargetGenerationChanged, TaskChanged, WorkspaceChanged,
} from './bindings/events';
import { NodeConfigurations } from './features/configurations/NodeConfigurations';
import { ActivityLogsPage } from './features/logs/ActivityLogsPage';
import { WorkspaceSettingsPanel } from './features/settings/WorkspaceSettings';
import { useWorkbench } from './shared/workbench';
import { t } from './shared/i18n';
import type { MessageKey } from './shared/i18n';

const navigation = [
  { id: 'configurations', titleKey: 'nav.configurations', icon: ProfileOutlined, page: NodeConfigurations },
  { id: 'logs', titleKey: 'nav.logs', groupKey: 'nav.group.system', icon: FileTextOutlined, page: ActivityLogsPage },
  { id: 'settings', titleKey: 'nav.settings', groupKey: 'nav.group.system', icon: SettingOutlined, page: WorkspaceSettingsPanel },
] as const satisfies readonly { id: string; titleKey: MessageKey; groupKey?: MessageKey; icon: unknown; page: unknown }[];

/** Rounded accent square with three staggered white bars; matches the Windows titlebar mark. */
export function RelayloomLogo({ size = 26 }: { size?: number }) {
  return <svg className="brand-logo" width={size} height={size} viewBox="0 0 32 32" role="img" aria-label="Relayloom">
    <rect x="1" y="1" width="30" height="30" rx="8" fill="#216FAE" />
    <rect x="7" y="8.6" width="18" height="3.3" rx="1.65" fill="#FFFFFF" />
    <rect x="7" y="14.35" width="13" height="3.3" rx="1.65" fill="#FFFFFF" opacity="0.9" />
    <rect x="7" y="20.1" width="15.5" height="3.3" rx="1.65" fill="#FFFFFF" opacity="0.8" />
  </svg>;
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

type NavItem = (typeof navigation)[number];

export function AppShell(): ReactNode {
  const wb = useWorkbench();
  const query = useQueryClient();
  const collapsed = useAutoCollapsed();
  const [page, setPage] = useState<NavItem>(() => navigation.find((item) => item.id === localStorage.getItem('relayloom.page')) ?? navigation[0]);
  useEffect(() => {
    const invalidate = (...keys: string[]) => () => {
      for (const key of keys) void query.invalidateQueries({ queryKey: [key] });
    };
    const remove = [
      Events.On(WorkspaceChanged, () => { void query.invalidateQueries(); }),
      Events.On(DefinitionChanged, invalidate('sources', 'configurations', 'artifact', 'detection', 'diagnostics')),
      Events.On(SourceRefreshChanged, invalidate('sources', 'configurations', 'artifact', 'detection', 'diagnostics')),
      Events.On(TargetGenerationChanged, invalidate('artifact', 'diagnostics')),
      Events.On(DeliveryChanged, invalidate('subscription', 'diagnostics')),
      Events.On(TaskChanged, invalidate('tasks', 'detection', 'diagnostics')),
      Events.On(DiagnosticsChanged, invalidate('diagnostics')),
      Events.On(ActivityLogged, invalidate('logs')),
    ];
    return () => remove.forEach((unsubscribe) => unsubscribe());
  }, [query]);
  useEffect(() => {
    const onNavigate = (event: Event) => {
      const targetId = (event as CustomEvent<string>).detail;
      const target = navigation.find((item) => item.id === targetId);
      if (target && target.id !== page.id) {
        wb.guard(() => { wb.closeDrawer(); wb.locate(undefined); setPage(target); localStorage.setItem('relayloom.page', target.id); });
      }
    };
    window.addEventListener('relayloom:navigate', onNavigate);
    return () => window.removeEventListener('relayloom:navigate', onNavigate);
  }, [page.id, wb]);
  const Page = page.page;
  return <div className={'app-shell' + (collapsed ? ' collapsed' : '')}>
    <aside className="sidebar">
      <div className="brand" title="Relayloom">
        <RelayloomLogo />
        {!collapsed && <strong>Relayloom</strong>}
      </div>
      <nav aria-label={t('app.navigation')}>
        {navigation.map((item, index) => {
          const group = 'groupKey' in item ? t(item.groupKey) : null;
          const previous = navigation[index - 1];
          const heading = group && (!previous || !('groupKey' in previous) || t(previous.groupKey) !== group);
          return <div key={item.id}>
            {heading && <div className="nav-heading">{collapsed ? <hr /> : group}</div>}
            <Tooltip title={collapsed ? t(item.titleKey) : undefined} placement="right">
              <button className={'nav-link' + (page.id === item.id ? ' selected' : '')}
                aria-label={t(item.titleKey)} aria-current={page.id === item.id ? 'page' : undefined}
                onClick={() => { if (page.id !== item.id) wb.guard(() => { wb.closeDrawer(); wb.locate(undefined); setPage(item); localStorage.setItem('relayloom.page', item.id); }); }}>
                <item.icon />{!collapsed && <span>{t(item.titleKey)}</span>}
              </button>
            </Tooltip>
          </div>;
        })}
      </nav>
    </aside>
    <div className="workspace">
      <div className="topbar">
        <nav aria-label={t('app.breadcrumb')} className="breadcrumbs">
          {wb.location ? <><Button type="link" size="small" onClick={() => wb.guard(() => wb.location?.close())}>{t(page.titleKey)}</Button>
            <span aria-hidden>/</span><span className="truncate">{wb.location.title}</span></> : <strong>{t(page.titleKey)}</strong>}
        </nav>
      </div>
      <main><Page /></main>
    </div>
  </div>;
}
