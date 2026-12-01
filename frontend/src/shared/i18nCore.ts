// Zero-dependency i18n core.
//
// The two JSON files under locales/ are the single source of truth shared with
// the Go side, so this module deliberately stays free of React and of any
// runtime dependency: pure helper modules (presentation.ts, editorJson.ts,
// geo.ts, rulePack.ts) import `t` from here and the Node unit tests can load
// them without a JSX transform.
//
// React wiring lives in i18n.tsx.
import zhCN from '../../../locales/zh-CN.json' with { type: 'json' };
import enUS from '../../../locales/en-US.json' with { type: 'json' };

export type Locale = 'zh-CN' | 'en-US';
export type Language = 'auto' | Locale;
export type MessageKey = keyof typeof zhCN;
export type Params = Record<string, string | number>;

export const defaultLocale: Locale = 'zh-CN';
export const locales: Locale[] = ['zh-CN', 'en-US'];

const dictionaries: Record<Locale, Record<string, string>> = {
  'zh-CN': zhCN as Record<string, string>,
  'en-US': enUS as Record<string, string>,
};

/** Locale names are never translated: each row shows the language endonym. */
export const localeNames: Record<Locale, string> = { 'zh-CN': '简体中文', 'en-US': 'English' };

export function isLocale(value: unknown): value is Locale {
  return value === 'zh-CN' || value === 'en-US';
}

/** Maps an OS or browser language tag to a shipped locale; `zh*` is Chinese. */
export function normalizeLocale(tag?: string | null): Locale {
  return String(tag ?? '').trim().toLowerCase().startsWith('zh') ? 'zh-CN' : 'en-US';
}

/** The viewer's preferred locale when the workspace follows the system. */
export function detectLocale(): Locale {
  const nav = typeof navigator === 'undefined' ? undefined : navigator;
  const candidates = [nav?.language, ...(nav?.languages ?? [])].filter(Boolean) as string[];
  return candidates.length ? normalizeLocale(candidates[0]) : defaultLocale;
}

/** Resolves the stored preference (`auto` included) to the rendered locale. */
export function resolveLanguage(language?: string | null): Locale {
  if (isLocale(language)) return language;
  return detectLocale();
}

let active: Locale = detectLocale();
const listeners = new Set<() => void>();

export function getLocale(): Locale {
  return active;
}

/** Switches the locale for every consumer, including pure helper modules. */
export function setLocale(next: Locale): void {
  if (!isLocale(next) || next === active) return;
  active = next;
  for (const listener of [...listeners]) listener();
}

export function subscribe(listener: () => void): () => void {
  listeners.add(listener);
  return () => { listeners.delete(listener); };
}

/** Replaces `{name}` placeholders. Unknown placeholders are left untouched. */
export function format(template: string, params?: Params): string {
  if (!params) return template;
  return template.replace(/\{(\w+)\}/g, (match, name: string) =>
    Object.prototype.hasOwnProperty.call(params, name) ? String(params[name]) : match);
}

/** Looks a key up in one locale, falling back to the primary locale. */
export function lookup(key: string, locale: Locale = active): string | undefined {
  return dictionaries[locale]?.[key] ?? dictionaries[defaultLocale]?.[key];
}

export function hasKey(key: string): boolean {
  return lookup(key) !== undefined;
}

/**
 * Translates a known key. The `MessageKey` type makes a typo a compile error.
 * A key that somehow escapes the type still degrades to the key itself rather
 * than to an empty label.
 */
export function t(key: MessageKey, params?: Params): string {
  const template = lookup(key);
  return template === undefined ? String(key) : format(template, params);
}

/**
 * Translates a key built at runtime (`diag.${code}.reason`, `err.${code}`).
 * Returns the fallback when the dictionary has no entry, so callers can keep
 * showing the server-provided text.
 */
export function tk(key: string, params?: Params, fallback?: string): string {
  const template = lookup(key);
  return template === undefined ? (fallback ?? key) : format(template, params);
}
