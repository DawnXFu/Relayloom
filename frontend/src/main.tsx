import { ConfigProvider } from 'antd';
import { createRoot } from 'react-dom/client';
import { PageHeader } from './shared/PageHeader';
import { relayloomTheme } from './shared/antdTheme';
import './style.css';

createRoot(document.getElementById('root')!).render(
  <ConfigProvider theme={relayloomTheme}>
    <main>
      <PageHeader title="Relayloom" />
    </main>
  </ConfigProvider>,
);
