import type { ThemeConfig } from 'antd';

export const relayloomTheme: ThemeConfig = {
  token: {
    colorPrimary: '#216FAE',
    colorPrimaryHover: '#1C6097',
    colorPrimaryActive: '#194F7D',
    colorBgLayout: '#F5F6F8',
    colorBgContainer: '#FFFFFF',
    colorBgElevated: '#FFFFFF',
    colorBorder: '#8393A3',
    colorBorderSecondary: '#E8ECF1',
    colorText: '#233446',
    colorTextSecondary: '#63707F',
    colorTextPlaceholder: '#7B8794',
    colorSuccess: '#24765D',
    colorWarning: '#905B19',
    colorError: '#B44343',
    colorInfo: '#216FAE',
    borderRadius: 8,
    borderRadiusSM: 6,
    borderRadiusLG: 10,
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
