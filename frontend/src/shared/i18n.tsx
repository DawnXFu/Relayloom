import { createContext, useContext, useEffect, useMemo, useState } from 'react';
import type { ReactNode } from 'react';
import {
  defaultLocale, getLocale, setLocale as applyLocale, subscribe, t,
} from './i18nCore';
import type { Locale, MessageKey, Params } from './i18nCore';

export { t, tk, format, getLocale, setLocale, normalizeLocale, detectLocale, resolveLanguage, hasKey, isLocale, localeNames, locales, defaultLocale } from './i18nCore';
export type { Locale, Language, MessageKey, Params } from './i18nCore';

export type I18n = {
  locale: Locale;
  /** Translate one known dictionary key. */
  t: (key: MessageKey, params?: Params) => string;
  setLocale: (locale: Locale) => void;
};

const fallback: I18n = { locale: defaultLocale, t, setLocale: applyLocale };

const I18nContext = createContext<I18n>(fallback);

/**
 * Holds the rendered locale. The root component re-renders the whole tree when
 * it changes, so plain `t()` calls in components that never read the context
 * also pick up the new language without a page reload.
 */
export function I18nProvider({ locale, onChange, children }: {
  locale: Locale; onChange: (locale: Locale) => void; children: ReactNode;
}) {
  const [rendered, setRendered] = useState(locale);
  useEffect(() => {
    applyLocale(locale);
    setRendered(locale);
  }, [locale]);
  useEffect(() => subscribe(() => setRendered(getLocale())), []);
  const value = useMemo<I18n>(() => ({
    locale: rendered,
    t,
    setLocale: (next: Locale) => {
      applyLocale(next);
      setRendered(next);
      onChange(next);
    },
  }), [rendered, onChange]);
  return <I18nContext.Provider value={value}>{children}</I18nContext.Provider>;
}

export function useI18n(): I18n {
  return useContext(I18nContext);
}
