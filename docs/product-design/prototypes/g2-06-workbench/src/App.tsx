import React from 'react';
import { App as AntdApp, ConfigProvider } from 'antd';
import zhCN from 'antd/locale/zh_CN';
import { relayloomTheme } from './theme/antdTheme';
import { AppStateProvider, useAppState } from './state/AppStateContext';
import { AppShell } from './components/AppShell';
import { ConfigsPage } from './pages/ConfigsPage';
import { SourcesPage } from './pages/SourcesPage';
import { GroupsPage } from './pages/GroupsPage';
import { RulesPage } from './pages/RulesPage';
import { RoutesPage } from './pages/RoutesPage';
import { DnsPage } from './pages/DnsPage';
import { SettingsPage } from './pages/SettingsPage';

const PageRouter: React.FC = () => {
  const { route } = useAppState();

  if (route.section === 'configs') return <ConfigsPage />;
  if (route.section === 'sources') return <SourcesPage />;
  if (route.section === 'groups') return <GroupsPage />;
  if (route.section === 'rules') return <RulesPage />;
  if (route.section === 'routes') return <RoutesPage />;
  if (route.section === 'dns') return <DnsPage />;
  return <SettingsPage />;
};

export const App: React.FC = () => {
  return (
    <ConfigProvider locale={zhCN} theme={relayloomTheme}>
      <AntdApp>
        <AppStateProvider>
          <AppShell>
            <PageRouter />
          </AppShell>
        </AppStateProvider>
      </AntdApp>
    </ConfigProvider>
  );
};

export default App;
