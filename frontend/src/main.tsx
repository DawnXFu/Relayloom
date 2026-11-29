import { App, ConfigProvider } from 'antd';
import zhCN from 'antd/locale/zh_CN';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { createRoot } from 'react-dom/client';
import { AppShell } from './AppShell';
import { relayloomTheme } from './shared/antdTheme';
import { WorkbenchProvider } from './shared/workbench';
import './style.css';

const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });

createRoot(document.getElementById('root')!).render(
  <QueryClientProvider client={queryClient}>
    <ConfigProvider theme={relayloomTheme} locale={zhCN}>
      <App><WorkbenchProvider><AppShell /></WorkbenchProvider></App>
    </ConfigProvider>
  </QueryClientProvider>,
);
