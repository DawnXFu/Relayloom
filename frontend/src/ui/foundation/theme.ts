import type { ThemeConfig } from 'antd';
import { semanticTokens } from './tokens';

export { semanticTokens };

export const relayloomTheme: ThemeConfig = {
  token: {
    colorPrimary: semanticTokens.brand.primary,
    colorPrimaryHover: semanticTokens.brand.hover,
    colorPrimaryActive: semanticTokens.brand.active,
    colorBgLayout: semanticTokens.surface.canvas,
    colorBgContainer: semanticTokens.surface.card,
    colorBgElevated: semanticTokens.surface.card,
    colorBorder: semanticTokens.border.global,
    colorBorderSecondary: semanticTokens.border.decorative,
    colorText: semanticTokens.text.primary,
    colorTextSecondary: semanticTokens.text.secondary,
    colorTextPlaceholder: semanticTokens.text.muted,
    colorSuccess: semanticTokens.status.success,
    colorWarning: semanticTokens.status.warning,
    colorError: semanticTokens.status.error,
    colorInfo: semanticTokens.brand.primary,
    borderRadius: semanticTokens.radius.lg,
    borderRadiusSM: semanticTokens.radius.md,
    borderRadiusLG: semanticTokens.radius.card,
    fontFamily: semanticTokens.font.sans,
    fontSize: 14,
    controlHeight: semanticTokens.controlHeight.md,
    controlHeightSM: semanticTokens.controlHeight.sm,
    controlHeightLG: semanticTokens.controlHeight.lg,
  },
  components: {
    Button: {
      defaultBorderColor: semanticTokens.border.control,
      defaultColor: semanticTokens.text.primary,
      primaryShadow: 'none',
    },
    Input: {
      colorBorder: semanticTokens.border.control,
    },
    Select: {
      colorBorder: semanticTokens.border.control,
    },
    Table: {
      headerBg: semanticTokens.surface.sidebar,
      headerColor: semanticTokens.text.secondary,
      borderColor: semanticTokens.border.decorative,
      rowHoverBg: semanticTokens.surface.hover,
    },
    Tabs: {
      itemColor: semanticTokens.text.secondary,
      itemSelectedColor: semanticTokens.brand.primary,
      inkBarColor: semanticTokens.brand.primary,
    },
  },
};
