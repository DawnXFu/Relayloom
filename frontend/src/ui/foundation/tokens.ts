/**
 * Single semantic token source shared between Ant Design ThemeConfig (`theme.ts`)
 * and CSS variables (`tokens.css`). No component outside `ui/foundation/`
 * should hardcode palette hex values.
 */
export const semanticTokens = {
  surface: {
    canvas: '#F4F7FB',
    sidebar: '#F8FAFD',
    region: '#F5F9FE',
    card: '#FFFFFF',
    inset: '#F1F5FA',
    selected: '#EAF3FE',
    hover: '#F3F8FE',
    subtle: '#EEF3F9',
  },
  border: {
    decorative: '#E2EAF2',
    control: '#C5D1DF',
    global: '#CFD9E5',
  },
  text: {
    primary: '#162436',
    secondary: '#52647A',
    muted: '#7B8CA0',
    inverse: '#FFFFFF',
  },
  brand: {
    primary: '#123CA3',
    hover: '#0E318A',
    active: '#0A246B',
    soft: '#EAF0FC',
    selectedBorder: '#B3C6EE',
  },
  status: {
    success: '#0B7A5C',
    successBg: '#E9FBF4',
    successBorder: '#A8EBD1',
    warning: '#B45309',
    warningBg: '#FFFBEB',
    warningBorder: '#FDE68A',
    error: '#C03939',
    errorBg: '#FEF2F2',
    errorBorder: '#F5CACA',
  },
  focus: {
    ring: '0 0 0 2px rgba(18, 60, 163, 0.18)',
  },
  spacing: {
    1: 4,
    2: 8,
    3: 12,
    4: 16,
    6: 24,
    8: 32,
  },
  radius: {
    sm: 4,
    md: 6,
    lg: 8,
    card: 6,
  },
  controlHeight: {
    sm: 28,
    md: 32,
    lg: 36,
  },
  transitionMs: {
    fast: 100,
    normal: 140,
    slow: 160,
  },
  font: {
    sans: '"Segoe UI", "Microsoft YaHei UI", system-ui, -apple-system, sans-serif',
    mono: 'Consolas, "Cascadia Mono", ui-monospace, monospace',
  },
} as const;

export const darkColors = {
  surface: {
    canvas: '#111824', sidebar: '#141D2B', region: '#1C293B', card: '#182333',
    inset: '#121C2A', selected: '#233857', hover: '#213149', subtle: '#1D2A3D',
    elevated: '#202E42',
  },
  border: { decorative: '#2B3A50', control: '#64768F', global: '#3B4D66', hover: '#8EAEFF' },
  text: { primary: '#E5EDF7', secondary: '#B4C3D7', muted: '#9AACC3', inverse: '#111824' },
  brand: { primary: '#8EAEFF', hover: '#ABC2FF', active: '#7299F5', soft: '#233857', selectedBorder: '#5D7CB9' },
  status: {
    success: '#77DBB6', successBg: '#16352F', successBorder: '#356E5E',
    warning: '#FFC375', warningBg: '#392B1F', warningBorder: '#836139',
    error: '#FFA29E', errorBg: '#3F272D', errorBorder: '#8A515A',
  },
  latency: { good: '#77DBB6', fair: '#F4CD74', slow: '#FFAC82', bad: '#FFA29E' },
  focus: { ring: '0 0 0 2px rgba(142, 174, 255, 0.36)', outline: '2px solid #8EAEFF' },
  shadow: { float: '0 8px 24px rgba(0, 0, 0, 0.38)' },
  card: { shadowHover: '0 2px 8px rgba(0, 0, 0, 0.26)' },
} as const;
