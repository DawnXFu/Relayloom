import { t } from '../../../shared/i18nCore.ts';

export type NodeCardFieldInput = {
  protocol?: string;
  transport?: string;
  tls?: boolean;
  udp?: boolean | null;
  manual?: boolean;
  managed?: boolean;
  missing?: boolean;
};

export type NodeCardFields = {
  /** 1. Link protocol (e.g. anytls, vless, hy2, ss, or —). */
  protocol: string;
  /** 2. Encryption & transport layer (e.g. TLS, ws · Reality, TCP, or —). */
  encryptionTransport: string;
  /** 3. Other parameters (e.g. UDP, Manual, Subscription-managed, or —). */
  parameters: string;
};

const SECURITY_TOKENS = new Set(['tls', 'reality', 'xtls', 'mtls']);

function formatSecurityToken(token: string): string {
  const lower = token.toLowerCase();
  if (lower === 'tls') return 'TLS';
  if (lower === 'xtls') return 'XTLS';
  if (lower === 'mtls') return 'mTLS';
  if (lower === 'reality') return 'Reality';
  return token;
}

function formatTransportToken(token: string): string {
  const lower = token.toLowerCase();
  if (lower === 'tcp') return 'TCP';
  if (lower === 'ws' || lower === 'websocket') return 'ws';
  if (lower === 'grpc') return 'gRPC';
  if (lower === 'h2' || lower === 'http2') return 'h2';
  if (lower === 'http' || lower === 'httpupgrade') return lower;
  if (lower === 'quic') return 'QUIC';
  return token;
}

/**
 * Strictly separates node attributes into three distinct groups:
 * 1. Link protocol (e.g. anytls, vless, hy2, ss)
 * 2. Encryption & transport layer (e.g. TLS, ws · Reality, TCP)
 * 3. Other parameters (e.g. UDP, Manual / Managed mode)
 */
export function splitNodeCardFields(input: NodeCardFieldInput): NodeCardFields {
  const protocol = input.protocol?.trim() || '—';

  const rawParts = (input.transport ?? '')
    .split(/[+,·/\s]+/)
    .map((part) => part.trim())
    .filter(Boolean);

  const transports: string[] = [];
  const securities: string[] = [];
  const seenSecurity = new Set<string>();
  const seenTransport = new Set<string>();

  if (input.tls) {
    seenSecurity.add('tls');
    securities.push('TLS');
  }

  for (const part of rawParts) {
    const lower = part.toLowerCase();
    if (SECURITY_TOKENS.has(lower)) {
      if (!seenSecurity.has(lower)) {
        seenSecurity.add(lower);
        securities.push(formatSecurityToken(part));
      }
    } else if (!seenTransport.has(lower)) {
      seenTransport.add(lower);
      transports.push(formatTransportToken(part));
    }
  }

  const encryptionTransportParts = [...transports, ...securities];
  const encryptionTransport = encryptionTransportParts.length > 0
    ? encryptionTransportParts.join(' · ')
    : '—';

  const paramParts: string[] = [];
  if (input.udp) paramParts.push('UDP');
  if (input.manual) paramParts.push(t('src.node.manual'));
  if (input.managed === true) paramParts.push(t('cfg.owned.subscriptionManaged'));
  else if (input.managed === false) paramParts.push(t('cfg.owned.manuallyManaged'));

  const parameters = paramParts.length > 0 ? paramParts.join(' · ') : '—';

  return {
    protocol,
    encryptionTransport,
    parameters,
  };
}

export function matchesSourceSearch(
  query: string,
  sourceName: string,
  nodes: { name: string; protocol?: string }[] = [],
): boolean {
  const q = query.trim().toLocaleLowerCase();
  if (!q) return true;
  if (sourceName.toLocaleLowerCase().includes(q)) return true;
  return nodes.some((node) =>
    node.name.toLocaleLowerCase().includes(q)
    || Boolean(node.protocol && node.protocol.toLocaleLowerCase().includes(q)),
  );
}
