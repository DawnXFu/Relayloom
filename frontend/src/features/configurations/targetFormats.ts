import { t } from '../../shared/i18nCore';

export const TargetBadgeFormats: Record<string, string> = {
  mihomo: 'Mihomo YAML',
  singbox: 'sing-box JSON',
  get uri_base64() { return t('cfg.target.format.uriBase64'); },
};
