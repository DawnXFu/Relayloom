import { t } from '../../shared/i18nCore.ts';

/** Source kinds are resolved per render so the label follows the locale. */
export function ruleSourceKind(kind: string): string {
  switch (kind) {
    case 'manual': return t('ruleSource.manual');
    case 'file': return t('ruleSource.file');
    case 'remote': return t('ruleSource.remote');
    case 'geo': return t('ruleSource.geo');
    default: return kind;
  }
}

export function ruleSourceKindOptions(): { value: string; label: string }[] {
  return ['manual', 'file', 'remote', 'geo'].map((value) => ({ value, label: ruleSourceKind(value) }));
}
