import { ConfigProvider } from 'antd';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { createRoot } from 'react-dom/client';
import { WorkspaceSettingsPanel } from './features/settings/WorkspaceSettings';
import { NodeConfigurations } from './features/configurations/NodeConfigurations';
import { SourceImports } from './features/sources/SourceImports';
import { PageHeader } from './shared/PageHeader';
import { relayloomTheme } from './shared/antdTheme';
import './style.css';

const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });

createRoot(document.getElementById('root')!).render(
  <QueryClientProvider client={queryClient}>
    <ConfigProvider theme={relayloomTheme}>
      <main>
        <PageHeader title="Relayloom" />
        <SourceImports />
        <NodeConfigurations />
        <WorkspaceSettingsPanel />
      </main>
    </ConfigProvider>
  </QueryClientProvider>,
);
