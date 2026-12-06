import { theme } from 'antd';
import type { ThemeConfig } from 'antd';
import { darkColors, semanticTokens } from './tokens';

export { semanticTokens };

function createTheme(dark: boolean): ThemeConfig {
  const palette = dark ? { ...semanticTokens, ...darkColors } : semanticTokens;
  return {
    algorithm: dark ? theme.darkAlgorithm : theme.defaultAlgorithm,
    token: {
      colorPrimary: palette.brand.primary,
      colorPrimaryHover: palette.brand.hover,
      colorPrimaryActive: palette.brand.active,
      colorBgLayout: palette.surface.canvas,
      colorBgContainer: palette.surface.card,
      colorBgElevated: dark ? darkColors.surface.elevated : palette.surface.card,
      colorTextLightSolid: palette.text.inverse,
      colorBorder: palette.border.global,
      colorBorderSecondary: palette.border.decorative,
      colorText: palette.text.primary,
      colorTextSecondary: palette.text.secondary,
      colorTextPlaceholder: palette.text.muted,
      colorSuccess: palette.status.success,
      colorWarning: palette.status.warning,
      colorError: palette.status.error,
      colorInfo: palette.brand.primary,
      borderRadius: semanticTokens.radius.md,
      borderRadiusSM: semanticTokens.radius.sm,
      borderRadiusLG: semanticTokens.radius.card,
      fontFamily: semanticTokens.font.sans,
      fontSize: 14,
      controlHeight: semanticTokens.controlHeight.md,
      controlHeightSM: semanticTokens.controlHeight.sm,
      controlHeightLG: semanticTokens.controlHeight.lg,
    },
    components: {
      Button: {
        defaultBorderColor: palette.border.control,
        defaultColor: palette.text.primary,
        defaultHoverBorderColor: palette.brand.selectedBorder,
        defaultHoverColor: palette.brand.primary,
        primaryShadow: 'none',
        defaultShadow: 'none',
      },
      Input: {
        colorBorder: palette.border.control,
        hoverBorderColor: palette.brand.selectedBorder,
        activeBorderColor: palette.brand.primary,
        activeShadow: palette.focus.ring,
      },
      Select: {
        colorBorder: palette.border.control,
        hoverBorderColor: palette.brand.selectedBorder,
        activeBorderColor: palette.brand.primary,
      },
      Table: {
        headerBg: palette.surface.region,
        headerColor: palette.text.secondary,
        borderColor: palette.border.decorative,
        rowHoverBg: palette.surface.hover,
      },
      Tabs: {
        itemColor: palette.text.secondary,
        itemSelectedColor: palette.brand.primary,
        inkBarColor: palette.brand.primary,
      },
      Tag: {
        borderRadiusSM: semanticTokens.radius.sm,
      },
    },
  };
}

export const relayloomTheme = createTheme(false);
export const relayloomDarkTheme = createTheme(true);
