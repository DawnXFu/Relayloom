import type { ThemeConfig } from 'antd';

export const relayloomTheme: ThemeConfig = {
  token: {
    colorPrimary: '#216FAE',
    colorPrimaryHover: '#1C6097',
    colorPrimaryActive: '#194F7D',
    colorBgLayout: '#F9FAFC',
    colorBgContainer: '#FFFFFF',
    colorBgElevated: '#FFFFFF',
    colorBorder: '#8393A3',
    colorBorderSecondary: '#E7EBF0',
    colorText: '#233446',
    colorTextSecondary: '#5E6C7C',
    colorTextPlaceholder: '#5E6C7C',
    colorSuccess: '#24765D',
    colorWarning: '#905B19',
    colorError: '#B44343',
    colorInfo: '#216FAE',
    borderRadius: 6,
    borderRadiusSM: 4,
    borderRadiusLG: 8,
    fontFamily: '"Segoe UI", "Microsoft YaHei UI", system-ui, -apple-system, sans-serif',
    fontSize: 14,
    controlHeight: 32,
    controlHeightSM: 28,
    controlHeightLG: 36,
  },
  components: {
    Button: {
      defaultBorderColor: '#768899',
      defaultColor: '#233446',
      primaryShadow: 'none',
    },
    Input: {
      colorBorder: '#768899',
    },
    Select: {
      colorBorder: '#768899',
    },
    Table: {
      headerBg: '#FAFBFD',
      headerColor: '#5E6C7C',
      borderColor: '#E7EBF0',
      rowHoverBg: '#F9FAFC',
    },
    Tabs: {
      itemColor: '#5E6C7C',
      itemSelectedColor: '#216FAE',
      inkBarColor: '#216FAE',
    },
  },
};
