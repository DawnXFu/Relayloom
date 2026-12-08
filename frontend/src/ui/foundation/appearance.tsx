import { createContext, useContext, useEffect, useLayoutEffect, useState } from 'react';
import type { ReactNode } from 'react';
import { darkColors } from './tokens';

export type ThemePreference = 'system' | 'light' | 'dark';
export type ColorScheme = Exclude<ThemePreference, 'system'>;

interface Appearance {
  preference: ThemePreference;
  scheme: ColorScheme;
  setPreference: (preference: ThemePreference) => void;
}

const storageKey = 'relayloom.appearance';
const systemScheme = window.matchMedia('(prefers-color-scheme: dark)');
const AppearanceContext = createContext<Appearance | null>(null);
const darkVariables = Object.entries(darkColors).flatMap(([group, tokens]) =>
  Object.entries(tokens).map(([name, value]) => [
    '--rl-' + group + '-' + name.replace(/[A-Z]/g, (letter) => '-' + letter.toLowerCase()), value,
  ] as const),
);

function readPreference(): ThemePreference {
  try {
    const value = localStorage.getItem(storageKey);
    if (value === 'light' || value === 'dark') return value;
  } catch {
    // Storage may be unavailable in an embedded browser.
  }
  return 'system';
}

function resolveScheme(preference: ThemePreference): ColorScheme {
  return preference === 'system' ? (systemScheme.matches ? 'dark' : 'light') : preference;
}

function applyScheme(scheme: ColorScheme) {
  const root = document.documentElement;
  root.dataset.theme = scheme;
  root.style.colorScheme = scheme;
  for (const [name, value] of darkVariables) {
    if (scheme === 'dark') root.style.setProperty(name, value);
    else root.style.removeProperty(name);
  }
}

export function initializeAppearance() {
  applyScheme(resolveScheme(readPreference()));
}

export function AppearanceProvider({ children }: { children: ReactNode }) {
  const [preference, updatePreference] = useState(readPreference);
  const [systemDark, setSystemDark] = useState(() => systemScheme.matches);
  const scheme = preference === 'system' ? (systemDark ? 'dark' : 'light') : preference;

  useEffect(() => {
    const sync = () => setSystemDark(systemScheme.matches);
    const syncStorage = (event: StorageEvent) => {
      if (event.key === storageKey) updatePreference(readPreference());
    };
    systemScheme.addEventListener('change', sync);
    window.addEventListener('storage', syncStorage);
    sync();
    return () => {
      systemScheme.removeEventListener('change', sync);
      window.removeEventListener('storage', syncStorage);
    };
  }, []);

  useLayoutEffect(() => applyScheme(scheme), [scheme]);

  useEffect(() => {
    if (window.location.origin !== 'http://wails.localhost') return;
    const controller = new AbortController();
    void fetch('/relayloom/title-bar', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ scheme }),
      signal: controller.signal,
    }).catch(() => {
      // WebView shutdown and theme changes can cancel an in-flight request.
    });
    return () => controller.abort();
  }, [scheme]);

  function setPreference(next: ThemePreference) {
    updatePreference(next);
    try {
      localStorage.setItem(storageKey, next);
    } catch {
      // Keep session switching available without persistent storage.
    }
  }

  return <AppearanceContext.Provider value={{ preference, scheme, setPreference }}>{children}</AppearanceContext.Provider>;
}

export function useAppearance(): Appearance {
  const appearance = useContext(AppearanceContext);
  if (!appearance) throw new Error('useAppearance requires AppearanceProvider');
  return appearance;
}
