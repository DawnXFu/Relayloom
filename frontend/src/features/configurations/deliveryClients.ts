import { t } from '../../shared/i18nCore';
import type { MessageKey } from '../../shared/i18nCore';

export type DeliveryClientId = 'mihomo' | 'singbox' | 'hiddify' | 'shadowrocket';
export type DeliveryCapability = 'full' | 'nodes';

export interface DeliveryClientDef {
  id: DeliveryClientId;
  format: 'mihomo' | 'singbox' | 'uri_base64';
  capability: DeliveryCapability;
  nameKey: MessageKey;
  appsKey: MessageKey;
}

/**
 * Client-oriented delivery catalog mapped onto the 3 canonical backend formats.
 * Clients with identical import behavior share one entry (e.g. Mihomo family),
 * while clients with distinct routing ownership (Hiddify, iOS Shadowrocket)
 * appear as dedicated first-class entries.
 */
export const DELIVERY_CLIENTS: readonly DeliveryClientDef[] = [
  {
    id: 'mihomo',
    format: 'mihomo',
    capability: 'full',
    nameKey: 'cfg.client.mihomo.name',
    appsKey: 'cfg.client.mihomo.apps',
  },
  {
    id: 'singbox',
    format: 'singbox',
    capability: 'full',
    nameKey: 'cfg.client.singbox.name',
    appsKey: 'cfg.client.singbox.apps',
  },
  {
    id: 'hiddify',
    format: 'uri_base64',
    capability: 'nodes',
    nameKey: 'cfg.client.hiddify.name',
    appsKey: 'cfg.client.hiddify.apps',
  },
  {
    id: 'shadowrocket',
    format: 'uri_base64',
    capability: 'nodes',
    nameKey: 'cfg.client.shadowrocket.name',
    appsKey: 'cfg.client.shadowrocket.apps',
  },
] as const;

export function clientsForFormat(format: string): DeliveryClientDef[] {
  return DELIVERY_CLIENTS.filter((client) => client.format === format);
}

export function clientName(client: DeliveryClientDef): string {
  return t(client.nameKey);
}

export function clientApps(client: DeliveryClientDef): string {
  return t(client.appsKey);
}

export function capabilityLabel(capability: DeliveryCapability): string {
  return t(capability === 'full' ? 'cfg.client.capability.full' : 'cfg.client.capability.nodes');
}

export function formatOptionLabel(format: string): string {
  switch (format) {
    case 'mihomo':
      return t('cfg.client.formatOption.mihomo');
    case 'singbox':
      return t('cfg.client.formatOption.singbox');
    case 'uri_base64':
      return t('cfg.client.formatOption.uriBase64');
    default:
      return format;
  }
}
