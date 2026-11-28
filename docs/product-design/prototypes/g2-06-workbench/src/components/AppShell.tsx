import React, { useEffect, useMemo, useState } from 'react';
import { Button, Select, Tooltip } from 'antd';
import {
  ApiOutlined,
  AppstoreOutlined,
  BranchesOutlined,
  ClusterOutlined,
  DatabaseOutlined,
  FileTextOutlined,
  MenuFoldOutlined,
  MenuUnfoldOutlined,
  ReloadOutlined,
  SettingOutlined,
} from '@ant-design/icons';
import { useAppState } from '../state/AppStateContext';
import type { NavSection, PresetKey } from '../types/domain';
import { getConfigCompleteness } from '../utils/domainHelpers';

interface NavItemDef {
  id: NavSection;
  label: string;
  icon: React.ReactNode;
  hasAttention?: boolean;
}

export const AppShell: React.FC<{ children: React.ReactNode }> = ({ children }) => {
  const { db, presetKey, resetPreset, route, navigate, mainScrollRef } =
    useAppState();

  const [collapsed, setCollapsed] = useState<boolean>(() => {
    try {
      return localStorage.getItem('rl_proto_sidebar_collapsed') === '1';
    } catch {
      return false;
    }
  });
  const [manualExpandedAtNarrow, setManualExpandedAtNarrow] = useState(false);

  useEffect(() => {
    try {
      localStorage.setItem('rl_proto_sidebar_collapsed', collapsed ? '1' : '0');
    } catch {
      // ignore
    }
  }, [collapsed]);

  const configAttention = useMemo(
    () =>
      db.configs.some(
        (c) =>
          !getConfigCompleteness(db, c).isComplete ||
          c.targets.some((t) => t.lastAttemptStatus === 'failed')
      ),
    [db]
  );

  const sourceAttention = useMemo(
    () => db.sources.some((s) => s.entries.some((e) => e.refreshStatus === 'failed')),
    [db]
  );

  const navGroups: { title: string; items: NavItemDef[] }[] = [
    {
      title: '工作空间',
      items: [
        {
          id: 'configs',
          label: '配置工作台',
          icon: <AppstoreOutlined />,
          hasAttention: configAttention,
        },
      ],
    },
    {
      title: '资源库',
      items: [
        {
          id: 'sources',
          label: '代理来源',
          icon: <DatabaseOutlined />,
          hasAttention: sourceAttention,
        },
        { id: 'groups', label: '代理组', icon: <ClusterOutlined /> },
        { id: 'rules', label: '规则资源', icon: <FileTextOutlined /> },
      ],
    },
    {
      title: '策略库',
      items: [
        { id: 'routes', label: '分流策略', icon: <BranchesOutlined /> },
        { id: 'dns', label: 'DNS 策略', icon: <ApiOutlined /> },
      ],
    },
  ];

  const sectionTitleMap: Record<NavSection, string> = {
    configs: '配置工作台',
    sources: '代理来源',
    groups: '代理组',
    rules: '规则资源',
    routes: '分流策略',
    dns: 'DNS 策略',
    settings: '设置',
  };

  const breadcrumb = useMemo(() => {
    const parts = ['工作空间', sectionTitleMap[route.section]];
    if (route.view === 'detail' && route.objectId) {
      if (route.section === 'configs') {
        const c = db.configs.find((x) => x.id === route.objectId);
        if (c) parts.push(c.name);
      } else if (route.section === 'sources') {
        const s = db.sources.find((x) => x.id === route.objectId);
        if (s) parts.push(s.name);
      } else if (route.section === 'groups') {
        const g = db.publicGroups.find((x) => x.id === route.objectId);
        if (g) parts.push(g.name);
      } else if (route.section === 'rules') {
        const rn = db.ruleNodes.find((x) => x.id === route.objectId);
        const rs = db.publicRuleSets.find((x) => x.id === route.objectId);
        if (rn) parts.push(rn.name);
        else if (rs) parts.push(rs.name);
      } else if (route.section === 'routes') {
        const p = db.routingPolicies.find((x) => x.id === route.objectId);
        if (p) parts.push(p.name);
      } else if (route.section === 'dns') {
        const d = db.dnsPolicies.find((x) => x.id === route.objectId);
        if (d) parts.push(d.name);
      }
    } else if (route.view === 'import') {
      parts.push('导入来源 / 追加入口');
    } else if (route.view === 'private_group_edit') {
      parts.push('配置私有代理组');
    } else if (route.view === 'private_set_edit') {
      parts.push('策略私有规则集');
    }
    return parts.join(' / ');
  }, [db, route]);

  const handleToggleSidebar = () => {
    if (window.innerWidth <= 1100) {
      setManualExpandedAtNarrow((v) => !v);
    } else {
      setCollapsed((v) => !v);
    }
  };

  const appClasses = [
    'rl-app',
    collapsed ? 'is-collapsed' : '',
    manualExpandedAtNarrow ? 'is-manual-expanded' : '',
  ]
    .filter(Boolean)
    .join(' ');

  return (
    <div className={appClasses} id="rl-app-root">
      <aside className="rl-sidebar" aria-label="产品导航">
        <div className="rl-brand">
          <Button
            type="text"
            size="small"
            icon={collapsed ? <MenuUnfoldOutlined /> : <MenuFoldOutlined />}
            aria-label="折叠或展开侧栏"
            title="折叠或展开侧栏"
            onClick={handleToggleSidebar}
            style={{ color: 'var(--text-secondary)', flex: 'none' }}
          />
          <svg
            viewBox="0 0 32 26"
            width="24"
            height="20"
            fill="none"
            stroke="currentColor"
            strokeWidth="2.3"
            strokeLinecap="round"
            strokeLinejoin="round"
            aria-hidden="true"
          >
            <path d="M1 3h6l9 10 9-10h6M1 23h6l9-10 9 10h6" />
            <rect x="13" y="10" width="6" height="6" rx="1" fill="currentColor" stroke="none" />
          </svg>
          <span className="rl-brand-text">Relayloom</span>
        </div>

        <nav aria-label="主导航">
          {navGroups.map((group) => (
            <div key={group.title}>
              <div className="rl-nav-group-label">{group.title}</div>
              {group.items.map((item) => {
                const isCurrent = route.section === item.id;
                const btn = (
                  <button
                    key={item.id}
                    type="button"
                    className="rl-nav-btn"
                    aria-current={isCurrent ? 'page' : undefined}
                    aria-label={item.label}
                    onClick={() => navigate({ section: item.id, view: 'list' })}
                  >
                    <span style={{ fontSize: 16, display: 'inline-flex', color: isCurrent ? 'var(--brand-primary)' : 'var(--text-secondary)' }}>
                      {item.icon}
                    </span>
                    <span className="rl-nav-label">{item.label}</span>
                    {item.hasAttention && (
                      <span
                        className="rl-nav-badge"
                        title="存在待处理项"
                        aria-label="存在待处理项"
                      />
                    )}
                  </button>
                );
                return collapsed ? (
                  <Tooltip key={item.id} placement="right" title={item.label}>
                    {btn}
                  </Tooltip>
                ) : (
                  btn
                );
              })}
            </div>
          ))}
        </nav>

        <div className="rl-sidebar-bottom">
          <Tooltip placement="right" title={collapsed ? '设置' : ''}>
            <button
              type="button"
              className="rl-nav-btn"
              aria-current={route.section === 'settings' ? 'page' : undefined}
              aria-label="设置"
              onClick={() => navigate({ section: 'settings', view: 'list' })}
            >
              <span style={{ fontSize: 16, display: 'inline-flex', color: route.section === 'settings' ? 'var(--brand-primary)' : 'var(--text-secondary)' }}>
                <SettingOutlined />
              </span>
              <span className="rl-nav-label">设置</span>
            </button>
          </Tooltip>
          <div className="rl-local-hint">本地配置工作空间</div>
        </div>
      </aside>

      <div className="rl-work">
        <header className="rl-topbar">
          <span className="rl-crumb" title={breadcrumb}>
            工作空间 /{' '}
            {route.view === 'detail' ? (
              <button
                type="button"
                onClick={() => navigate({ section: route.section, view: 'list' })}
                style={{
                  border: 0,
                  background: 'transparent',
                  color: 'var(--brand-primary)',
                  cursor: 'pointer',
                  padding: 0,
                  font: 'inherit',
                }}
              >
                {sectionTitleMap[route.section]}
              </button>
            ) : (
              sectionTitleMap[route.section]
            )}
            {route.view === 'detail' && breadcrumb.split(' / ')[2]
              ? ` / ${breadcrumb.split(' / ')[2]}`
              : ''}
          </span>
          <span style={{ flex: 1 }} />
          <span>织路台</span>
        </header>

        <div className="rl-proto-bar" role="region" aria-label="原型场景控制">
          <strong style={{ color: 'var(--brand-primary)' }}>G2-06.5 交互原型</strong>
          <label htmlFor="proto-preset-select">模拟场景</label>
          <Select<PresetKey>
            id="proto-preset-select"
            size="small"
            style={{ width: 220 }}
            value={presetKey}
            onChange={(val) => resetPreset(val)}
            options={[
              { value: 'default', label: '标准综合场景（默认）' },
              { value: 'first_fail', label: '首次失败与无快照场景' },
              { value: 'empty', label: '空配置工作台场景' },
              { value: 'long_text', label: '长文本与窄窗压力测试' },
            ]}
          />
          <Button
            size="small"
            icon={<ReloadOutlined />}
            onClick={() => resetPreset(presetKey)}
          >
            重置场景
          </Button>
          <span className="rl-proto-hint">
            独立模拟状态机 · 不接真实后端与网络请求
          </span>
        </div>

        <div className="rl-stage" id="rl-stage">
          <main
            ref={mainScrollRef as React.RefObject<HTMLElement>}
            className="rl-main"
            id="rl-main"
            tabIndex={-1}
          >
            {children}
          </main>
        </div>
      </div>
    </div>
  );
};
