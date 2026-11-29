import { useEffect, useState } from 'react';
import { Badge, Button, Tooltip } from 'antd';
import {
  ApartmentOutlined, BellOutlined, CloudOutlined, DatabaseOutlined, DeploymentUnitOutlined,
  FileSearchOutlined, MenuFoldOutlined, MenuUnfoldOutlined, ProfileOutlined, SettingOutlined, UnorderedListOutlined,
} from '@ant-design/icons';
import { useQueryClient } from '@tanstack/react-query';
import { Events } from '@wailsio/runtime';
import {
  DefinitionChanged, DeliveryChanged, DiagnosticsChanged, SourceRefreshChanged,
  TargetGenerationChanged, TaskChanged, WorkspaceChanged,
} from './bindings/events';
import { NodeConfigurations } from './features/configurations/NodeConfigurations';
import { Diagnostics, TasksPanel, useDiagnostics, useTasks } from './features/diagnostics/Diagnostics';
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
  { id: 'settings', title: '设置', icon: SettingOutlined, page: WorkspaceSettingsPanel },
] as const;

export function AppShell() {
  const wb = useWorkbench();
  const query = useQueryClient();
  const diagnostics = useDiagnostics();
  const tasks = useTasks();
  const [page, setPage] = useState(() => navigation.find((item) => item.id === localStorage.getItem('relayloom.page')) ?? navigation[0]);
  const [collapsed, setCollapsed] = useState(() => matchMedia('(max-width: 1100px)').matches ||
    localStorage.getItem('relayloom.sidebar') === 'collapsed');
  useEffect(() => {
    const media = matchMedia('(max-width: 1100px)');
    const listener = () => setCollapsed(media.matches || localStorage.getItem('relayloom.sidebar') === 'collapsed');
    media.addEventListener('change', listener);
    return () => media.removeEventListener('change', listener);
  }, []);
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
    ];
    return () => remove.forEach((unsubscribe) => unsubscribe());
  }, [query]);
  const activeTasks = tasks.data?.filter((item) => item.state === 'running' || item.state === 'queued').length ?? 0;
  const Page = page.page;
  return <div className={'app-shell' + (collapsed ? ' collapsed' : '')}>
    <aside className="sidebar">
      <div className="brand">
        <Tooltip title={collapsed ? '展开侧栏' : '折叠侧栏'}><Button type="text" size="small"
          aria-label={collapsed ? '展开侧栏' : '折叠侧栏'} icon={collapsed ? <MenuUnfoldOutlined /> : <MenuFoldOutlined />}
          onClick={() => setCollapsed((value) => { localStorage.setItem('relayloom.sidebar', value ? 'expanded' : 'collapsed'); return !value; })} /></Tooltip>
        <span className="brand-mark" aria-hidden>≡</span>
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
        <div className="top-actions">
          <Badge count={activeTasks} size="small"><Button size="small" type="text" icon={<UnorderedListOutlined />} aria-label="检测任务" onClick={() => wb.drawer('检测任务', <TasksPanel />)}>任务</Button></Badge>
          <Badge count={diagnostics.data?.length ?? 0} size="small"><Button size="small" type="text" icon={<BellOutlined />} aria-label="工作区诊断" onClick={() => wb.drawer('工作区诊断', <Diagnostics />)}>诊断</Button></Badge>
        </div>
      </div>
      <main><Page /></main>
    </div>
  </div>;
}
