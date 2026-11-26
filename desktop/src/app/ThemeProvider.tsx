/**
 * Compact workbench tokens. Light is the reviewed default; the shell can
 * switch to the matching dark palette without changing business state.
 *
 * Ported from the reviewed Next app (`archived web source before #21`) —
 * same tokens, same antd locale, same light/dark algorithms. The theme is the
 * only thing this file owns: the toggle lives in the shell and business state
 * never depends on it.
 */

import { createContext, useContext, useState, type ReactNode } from 'react';
import { App as AntdApp, ConfigProvider, theme } from 'antd';
import zhCN from 'antd/locale/zh_CN';

const AppearanceContext = createContext({ dark: false, toggle: () => {} });

export function useAppearance() {
  return useContext(AppearanceContext);
}

export const LIGHT_BG_CONTAINER = '#ffffff';
export const DARK_BG_CONTAINER = '#1b1f26';

export function ThemeProvider({ children }: { children: ReactNode }) {
  const [dark, setDark] = useState(false);
  return (
    <AppearanceContext.Provider value={{ dark, toggle: () => setDark((v) => !v) }}>
      <ConfigProvider
        locale={zhCN}
        theme={{
          cssVar: { prefix: 'ant' },
          algorithm: dark ? theme.darkAlgorithm : theme.defaultAlgorithm,
          token: {
            colorPrimary: dark ? '#9da5ff' : '#5961d6',
            colorInfo: dark ? '#9da5ff' : '#5961d6',
            colorSuccess: dark ? '#87c3aa' : '#28765a',
            colorBgLayout: dark ? '#15181d' : '#f7f8fa',
            colorBgContainer: dark ? DARK_BG_CONTAINER : LIGHT_BG_CONTAINER,
            colorBorderSecondary: dark ? '#30363f' : '#e5e8ef',
            colorText: dark ? '#e1e4e9' : '#20242d',
            colorTextSecondary: dark ? '#a1aabb' : '#687182',
            borderRadius: 8,
            fontFamily:
              'system-ui, -apple-system, "Segoe UI", "PingFang SC", "Microsoft YaHei", sans-serif',
            controlHeight: 36,
          },
          components: {
            Layout: {
              lightSiderBg: dark ? '#191c23' : '#f1f2f6',
              headerBg: dark ? DARK_BG_CONTAINER : LIGHT_BG_CONTAINER,
            },
            Menu: {
              itemBg: 'transparent',
              itemSelectedBg: dark ? '#292d43' : '#eef0ff',
              itemBorderRadius: 6,
              itemHeight: 40,
            },
            Card: { headerFontSize: 15, headerHeight: 52, bodyPadding: 20 },
            Table: {
              headerBg: dark ? '#20242d' : '#f8f9fc',
              cellPaddingBlockSM: 14,
            },
            Button: { primaryShadow: 'none' },
          },
        }}
      >
        {/* antd App wrapper enables static-free message/modal/notification. */}
        <AntdApp>{children}</AntdApp>
      </ConfigProvider>
    </AppearanceContext.Provider>
  );
}
