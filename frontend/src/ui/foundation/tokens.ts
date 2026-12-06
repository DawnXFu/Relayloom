/**
 * Single semantic token source shared between Ant Design ThemeConfig (`theme.ts`)
 * and CSS variables (`tokens.css`). No component outside `ui/foundation/`
 * should hardcode palette hex values.
 */
export const semanticTokens = {
  surface: {
    canvas: '#F5F6F8',
    sidebar: '#FAFBFD',
    region: '#F4F7FA',
    card: '#FFFFFF',
    inset: '#F2F5F8',
    selected: '#EDF4FB',
    hover: '#F7FAFD',
    subtle: '#F0F3F7',
  },
  border: {
    decorative: '#E7EBF0',
    control: '#768899',
    global: '#8393A3',
  },
  text: {
    primary: '#233446',
    secondary: '#5E6C7C',
    muted: '#7B8794',
    inverse: '#FFFFFF',
  },
  brand: {
    primary: '#216FAE',
    hover: '#1C6097',
    active: '#194F7D',
    soft: '#DCEAF8',
    selectedBorder: '#C7DFF4',
  },
  status: {
    success: '#24765D',
    successBg: '#F0FAF5',
    successBorder: '#C9E7DB',
    warning: '#B45309',
    warningBg: '#FFFBEB',
    warningBorder: '#FDE68A',
    error: '#B44343',
    errorBg: '#FDF2F2',
    errorBorder: '#F2CCCC',
  },
  focus: {
    ring: '0 0 0 2px rgba(33, 111, 174, 0.24)',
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
    card: 10,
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
