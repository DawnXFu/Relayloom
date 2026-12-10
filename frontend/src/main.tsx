import { useCallback, useEffect, useState } from 'react';
import { App, ConfigProvider } from 'antd';
import enUS from 'antd/locale/en_US';
import zhCN from 'antd/locale/zh_CN';
import { QueryClient, QueryClientProvider, useQuery } from '@tanstack/react-query';
import { createRoot } from 'react-dom/client';
import { AppShell } from './AppShell';
import { WorkspaceService } from './bindings/relayloom/internal/desktop';
import { TrayPanel } from './features/tray/TrayPanel';
import { read } from './shared/api';
import { queryKeys } from './shared/queryKeys';
import { AppearanceProvider, initializeAppearance, useAppearance } from './ui/foundation/appearance';
import { relayloomDarkTheme, relayloomTheme } from './ui/foundation/theme';
import { I18nProvider, isLocale, resolveLanguage, setLocale as applyLocale } from './shared/i18n';
import type { Locale } from './shared/i18n';
import { WorkbenchProvider } from './shared/workbench';
import './style.css';

const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });

/**
 * The workspace preference is the source of truth for the rendered language:
 * `effectiveLanguage` already resolves `auto` against the Windows display
 * language, so the page and the tray menu cannot disagree. The browser tag only
 * covers the first frame, before the settings query settles.
 */
function Root() {
  const { scheme } = useAppearance();
  const settings = useQuery({
    queryKey: queryKeys.workspaceSettings(),
    queryFn: () => read(WorkspaceService.GetSettings()),
  });
  const [locale, setLocale] = useState<Locale>(() => resolveLanguage());
  const syncLocale = useCallback((next: Locale) => {
    applyLocale(next);
    setLocale(next);
  }, []);
  const effective = settings.data?.effectiveLanguage;
  useEffect(() => {
    if (isLocale(effective)) syncLocale(effective);
  }, [effective, syncLocale]);
  const isTrayPopover = new URLSearchParams(window.location.search).get('tray') === '1';
  return <ConfigProvider theme={scheme === 'dark' ? relayloomDarkTheme : relayloomTheme} button={{ autoInsertSpace: false }} locale={locale === 'zh-CN' ? zhCN : enUS}>
    <App>
      <I18nProvider locale={locale} onChange={syncLocale}>
        {isTrayPopover ? <TrayPanel /> : <WorkbenchProvider><AppShell /></WorkbenchProvider>}
      </I18nProvider>
    </App>
  </ConfigProvider>;
}

initializeAppearance();

createRoot(document.getElementById('root')!).render(
  <QueryClientProvider client={queryClient}>
    <AppearanceProvider><Root /></AppearanceProvider>
  </QueryClientProvider>,
);
