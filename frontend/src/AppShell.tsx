import { useEffect, useState } from 'react';
import type { ReactNode } from 'react';
import { Button, Tooltip } from 'antd';
import {
  ApartmentOutlined, CloudOutlined, DatabaseOutlined, DeploymentUnitOutlined,
  FileSearchOutlined, FileTextOutlined, ProfileOutlined, SettingOutlined,
} from '@ant-design/icons';
import { useQueryClient } from '@tanstack/react-query';
import { Events } from '@wailsio/runtime';
import {
  ActivityLogged, DefinitionChanged, DeliveryChanged, DiagnosticsChanged, SourceRefreshChanged,
  TargetGenerationChanged, TaskChanged, WorkspaceChanged,
} from './bindings/events';
import { NodeConfigurations } from './features/configurations/NodeConfigurations';
import { ActivityLogsPage } from './features/logs/ActivityLogsPage';
import { GroupsPage } from './features/resources/GroupsPage';
import { RulesPage } from './features/resources/RulesPage';
import { RoutingPage, DNSPage } from './features/policies/PolicyEditors';
import { WorkspaceSettingsPanel } from './features/settings/WorkspaceSettings';
import { SourceImports } from './features/sources/SourceImports';
import { useWorkbench } from './shared/workbench';

const navigation = [
  { id: 'configurations', title: '配置工作台', icon: ProfileOutlined, page: NodeConfigurations },
  { id: 'sources', title: '代理来源', group: '资源库', icon: CloudOutlined, page: SourceImports },
  { id: 'groups', title: '代理组', group: '资源库', icon: ApartmentOutlined, page: GroupsPage },
  { id: 'rules', title: '规则资源', group: '资源库', icon: FileSearchOutlined, page: RulesPage },
  { id: 'routing', title: '分流策略', group: '策略库', icon: DeploymentUnitOutlined, page: RoutingPage },
  { id: 'dns', title: 'DNS 策略', group: '策略库', icon: DatabaseOutlined, page: DNSPage },
  { id: 'logs', title: '日志', group: '系统', icon: FileTextOutlined, page: ActivityLogsPage },
  { id: 'settings', title: '设置', group: '系统', icon: SettingOutlined, page: WorkspaceSettingsPanel },
] as const;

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
      Events.On(DefinitionChanged, invalidate('sources', 'groups', 'rules', 'routing', 'dns', 'configurations', 'artifact', 'detection', 'diagnostics')),
      Events.On(SourceRefreshChanged, invalidate('sources', 'groups', 'configurations', 'artifact', 'detection', 'diagnostics')),
      Events.On(TargetGenerationChanged, invalidate('artifact', 'diagnostics')),
      Events.On(DeliveryChanged, invalidate('subscription', 'diagnostics')),
      Events.On(TaskChanged, invalidate('tasks', 'detection', 'diagnostics')),
      Events.On(DiagnosticsChanged, invalidate('diagnostics')),
      Events.On(ActivityLogged, invalidate('logs')),
    ];
    return () => remove.forEach((unsubscribe) => unsubscribe());
  }, [query]);
  const Page = page.page;
  return <div className={'app-shell' + (collapsed ? ' collapsed' : '')}>
    <aside className="sidebar">
      <div className="brand" title="Relayloom">
        <RelayloomLogo />
        {!collapsed && <strong>Relayloom</strong>}
      </div>
      <nav aria-label="工作台导航">
        {navigation.map((item, index) => {
          const group = 'group' in item ? item.group : null;
          const previous = navigation[index - 1];
          const heading = group && (!previous || !('group' in previous) || previous.group !== group);
          return <div key={item.id}>
            {heading && <div className="nav-heading">{collapsed ? <hr /> : group}</div>}
            <Tooltip title={collapsed ? item.title : undefined} placement="right">
              <button className={'nav-link' + (page.id === item.id ? ' selected' : '')}
                aria-label={item.title} aria-current={page.id === item.id ? 'page' : undefined}
                onClick={() => { if (page.id !== item.id) wb.guard(() => { wb.closeDrawer(); wb.locate(undefined); setPage(item); localStorage.setItem('relayloom.page', item.id); }); }}>
                <item.icon />{!collapsed && <span>{item.title}</span>}
              </button>
            </Tooltip>
          </div>;
        })}
      </nav>
    </aside>
    <div className="workspace">
      <div className="topbar">
        <nav aria-label="当前位置" className="breadcrumbs">
          {wb.location ? <><Button type="link" size="small" onClick={() => wb.guard(() => wb.location?.close())}>{page.title}</Button>
            <span aria-hidden>/</span><span className="truncate">{wb.location.title}</span></> : <strong>{page.title}</strong>}
        </nav>
      </div>
      <main><Page /></main>
    </div>
  </div>;
}
