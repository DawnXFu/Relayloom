import type { GeoSettings } from '../bindings/relayloom/internal/application/generation/models';
import { t } from './i18nCore.ts';

export const defaultGeoSettings: GeoSettings = {
  mihomoGeoAutoUpdate: true,
  mihomoGeoUpdateInterval: 24,
  mihomoGeoIpUrl: 'https://github.com/MetaCubeX/meta-rules-dat/releases/download/latest/geoip.dat',
  mihomoGeoSiteUrl: 'https://github.com/MetaCubeX/meta-rules-dat/releases/download/latest/geosite.dat',
  mihomoMmdbUrl: 'https://github.com/MetaCubeX/meta-rules-dat/releases/download/latest/country.mmdb',
  mihomoAsnUrl: 'https://github.com/MetaCubeX/meta-rules-dat/releases/download/latest/GeoLite2-ASN.mmdb',
  singboxGeoSiteTemplate: 'https://raw.githubusercontent.com/SagerNet/sing-geosite/rule-set/geosite-{name}.srs',
  singboxGeoIpTemplate: 'https://raw.githubusercontent.com/SagerNet/sing-geoip/rule-set/geoip-{name}.srs',
};

/** Select options are built at render time so the labels follow the locale. */
export function geoKindOptions(): { value: string; label: string }[] {
  return [
    { value: 'geosite', label: t('geo.kind.geosite') },
    { value: 'geoip', label: t('geo.kind.geoip') },
  ];
}

export const geoCodeSuggestions = [
  'cn', 'private', 'category-ads-all', 'geolocation-!cn', 'us', 'jp', 'hk', 'sg',
  'telegram', 'google', 'microsoft', 'apple', 'netflix', 'spotify', 'twitter',
];

function geoBaseLabel(kind?: string): string {
  if (kind === 'geoip') return t('geo.label.geoip');
  if (kind === 'geosite') return t('geo.label.geosite');
  return t('geo.label.fallback');
}

export function geoRuleLabel(kind?: string, code?: string): string {
  const label = geoBaseLabel(kind);
  return code ? t('geo.label.withCode', { label, code }) : label;
}

export function validGeoCode(code: string): boolean {
  return /^[A-Za-z0-9._!-]{1,128}$/.test(code);
}

/** Mirrors the backend rule: empty is allowed, otherwise http(s) with a host. */
export function geoURLIssue(value: string, template = false): string {
  if (!value) return '';
  if (value.length > 2048) return t('geo.url.tooLong');
  let url: URL;
  try { url = new URL(value); } catch { return t('geo.url.invalid'); }
  if (/[\s#]/.test(value)) return t('geo.url.whitespace');
  if (!/^https?:$/.test(url.protocol) || !url.hostname || url.username || url.password || url.hash) {
    return t('geo.url.invalid');
  }
  if (template && !value.includes('{name}')) return t('geo.url.template');
  return '';
}

export function geoSettingsIssue(settings: GeoSettings): string {
  if (settings.mihomoGeoUpdateInterval < 1 || settings.mihomoGeoUpdateInterval > 720) {
    return t('geo.settings.interval');
  }
  for (const [field, template] of [
    [settings.mihomoGeoIpUrl, false], [settings.mihomoGeoSiteUrl, false],
    [settings.mihomoMmdbUrl, false], [settings.mihomoAsnUrl, false],
    [settings.singboxGeoSiteTemplate, true], [settings.singboxGeoIpTemplate, true],
  ] as [string, boolean][]) {
    const issue = geoURLIssue(field, template);
    if (issue) return issue;
  }
  return '';
}
