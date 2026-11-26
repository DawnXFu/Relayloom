"use client";

/**
 * Reviewed compact workbench shell: quiet sidebar, breadcrumb header and one
 * page title in the content.
 *
 * Ported from the reviewed Next app (`archived web source before #21`) with two
 * desktop changes and nothing else:
 *  - `next/link` + `usePathname` are replaced by the local router, so the
 *    sidebar selects the active route in-process;
 *  - the startup banner (phase / failure reason / log folder / retry) sits
 *    above the content, because in the desktop app the backend lifecycle is
 *    user-visible state, not an invisible deployment detail.
 */

import { useState, type ReactNode } from 'react';
import { Breadcrumb, Button, Drawer, Layout, Menu, Typography, theme } from 'antd';
import { useAppearance } from './ThemeProvider';
import { usePathname, useRouter, type RouteKey } from './router';
import { StartupBanner } from './startup';
import {
  ApiOutlined,
  CloudDownloadOutlined,
  MenuOutlined,
  PlayCircleOutlined,
  RadarChartOutlined,
  SlidersOutlined,
  SettingOutlined,
  MoonOutlined,
  SunOutlined,
} from '@ant-design/icons';

const NAV = [
  { key: '/sources' as RouteKey, label: '来源', icon: <ApiOutlined /> },
  { key: '/policy' as RouteKey, label: '统一策略', icon: <SlidersOutlined /> },
  { key: '/configs' as RouteKey, label: '配置管理', icon: <SettingOutlined /> },
  { key: '/generation' as RouteKey, label: '生成检查', icon: <PlayCircleOutlined /> },
  { key: '/versions' as RouteKey, label: '配置版本', icon: <CloudDownloadOutlined /> },
];

const SIDER_W = 184;

function Logo() {
  const { token } = theme.useToken();
  const { navigate } = useRouter();
  return (
    <button
      type="button"
      onClick={() => navigate('/configs')}
      aria-label="回到配置管理"
      style={{
        display: 'flex',
        alignItems: 'center',
        gap: 8,
        height: 52,
        paddingInline: 16,
        whiteSpace: 'nowrap',
        color: token.colorText,
        background: token.colorBgContainer,
        border: 0,
        width: '100%',
        cursor: 'pointer',
        textAlign: 'start',
      }}
    >
      <span
        style={{
          display: 'inline-flex',
          width: 28,
          height: 28,
          alignItems: 'center',
          justifyContent: 'center',
          borderRadius: 8,
          background: token.colorPrimary,
          color: token.colorTextLightSolid,
          fontSize: 15,
        }}
      >
        <RadarChartOutlined />
      </span>
      <span style={{ fontSize: 13, fontWeight: 650, letterSpacing: '-0.4px' }}>Proxy Converter</span>
    </button>
  );
}

export function AppShell({ children }: { children: ReactNode }) {
  const pathname = usePathname();
  const { navigate } = useRouter();
  const [drawerOpen, setDrawerOpen] = useState(false);
  const { token } = theme.useToken();
  const { dark, toggle } = useAppearance();
  const selected = pathname;
  const title = NAV.find((n) => n.key === selected)?.label ?? '';

  const menu = (
    <Menu
      mode="inline"
      selectedKeys={[selected]}
      onClick={(info) => {
        setDrawerOpen(false);
        navigate(info.key);
      }}
      items={NAV.map((n) => ({
        key: n.key,
        icon: n.icon,
        label: (
          <span data-pc-testid={`nav-${n.key.slice(1)}`}>{n.label}</span>
        ),
      }))}
      style={{ borderInlineEnd: 0, background: 'transparent', paddingInline: 8 }}
    />
  );

  return (
    <Layout style={{ minHeight: '100vh' }}>
      <Layout.Sider
        className="pc-sidebar"
        width={SIDER_W}
        theme="light"
        breakpoint="lg"
        collapsedWidth={0}
        zeroWidthTriggerStyle={{ display: 'none' }}
        style={{
          position: 'fixed',
          insetBlock: 0,
          insetInlineStart: 0,
          borderInlineEnd: `1px solid ${token.colorBorderSecondary}`,
          zIndex: 90,
        }}
      >
        <Logo />
        <div className="pc-nav-caption">工作区</div>
        {menu}
        <div className="pc-sidebar-footer">
          本机运行
          <br />
          配置下载后手动导入
        </div>
      </Layout.Sider>

      {/* Mobile sidebar */}
      <Drawer
        placement="left"
        width={SIDER_W}
        open={drawerOpen}
        onClose={() => setDrawerOpen(false)}
        closable={false}
        styles={{ body: { padding: 0 } }}
      >
        <Logo />
        {menu}
      </Drawer>

      <Layout className="pc-main">
        <Layout.Header
          data-pc-testid="shell-header"
          className="pc-window-header"
          style={{
            position: 'sticky',
            top: 0,
            zIndex: 80,
            display: 'flex',
            alignItems: 'center',
            gap: 12,
            height: 52,
            paddingInline: 28,
            background: token.colorBgContainer,
            borderBlockEnd: `1px solid ${token.colorBorderSecondary}`,
          }}
        >
          <Button
            type="text"
            aria-label="打开菜单"
            icon={<MenuOutlined />}
            onClick={() => setDrawerOpen(true)}
            className="pc-burger"
          />
          <Breadcrumb items={[{ title: '工作区' }, { title }]} />
          <Typography.Text
            type="secondary"
            className="pc-local-label"
            style={{ marginInlineStart: 'auto', fontSize: 12 }}
          >
            本机工作区
          </Typography.Text>
          <Button
            type="text"
            onClick={toggle}
            aria-label={dark ? '切换浅色外观' : '切换深色外观'}
            data-pc-testid="theme-toggle"
            icon={dark ? <SunOutlined /> : <MoonOutlined />}
          />
        </Layout.Header>

        <Layout.Content className="pc-content">
          <div style={{ maxWidth: 1320, margin: '0 auto' }}>
            <StartupBanner />
            {children}
          </div>
        </Layout.Content>
      </Layout>
    </Layout>
  );
}
