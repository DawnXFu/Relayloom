/**
 * Pure view model for the local subscription gateway.
 *
 * The gateway — not the workspace draft — owns the listener, so the settings
 * page and the tray read one snapshot and derive every label from it. Keeping
 * those derivations here, free of React and of the Wails bindings, lets the
 * Node unit tests cover the states a live socket cannot be forced into:
 * loopback, external, an external request that fell back to loopback, and a
 * listener that applied its socket but could not save the preference file.
 */

import type { MessageKey } from './i18nCore';

/** Bind scope the gateway reports when it serves one concrete external NIC + loopback companion. */
export const scopeInterface = 'interface';

/** Legacy bind scope the gateway reports when it serves every IPv4 interface (0.0.0.0). */
export const scopeAllIPv4 = 'all_ipv4';

/** Reports whether a persisted or runtime scope exposes the gateway beyond loopback. */
export function isExternalScope(scope?: string | null): boolean {
  return scope === scopeInterface || scope === scopeAllIPv4;
}

/** Warning the gateway reports when the socket applied but the policy file did not. */
export const warningPolicyNotSaved = 'policy_not_saved';

/** The diagnostic the gateway attaches to a bind it could not complete. */
export type GatewayDiagnostic = {
  code?: string;
  severity?: string;
  reason?: string;
  impact?: string;
  action?: string;
};

/** One auto-detected local IPv4 network adapter available for external binding. */
export type NetworkInterface = {
  name: string;
  address: string;
};

/** The subset of `SubscriptionStatus` these derivations need. */
export type GatewayStatusSnapshot = {
  state?: string;
  port?: number;
  configuredPort?: number;
  desiredScope?: string;
  actualScope?: string;
  desiredHost?: string;
  actualHost?: string;
  interfaces?: NetworkInterface[] | null;
  warning?: string;
  diagnostic?: GatewayDiagnostic | null;
};

/**
 * The address family actually served: `external` only when the external socket
 * is really bound, `offline` when nothing listens, `loopback` otherwise.
 */
export type GatewayScope = 'external' | 'loopback' | 'offline';

export type GatewayStatusView = {
  listening: boolean;
  externalDesired: boolean;
  externalActual: boolean;
  fallbackToLoopback: boolean;
  policyNotSaved: boolean;
  scope: GatewayScope;
  port: number;
  desiredHost: string;
  actualHost: string;
  /** Concrete external IPv4 host currently bound (e.g. `10.66.66.4`), or `""`. */
  lanHost: string;
  /** Auto-detected IPv4 interfaces reported by the backend. */
  interfaces: NetworkInterface[];
  /** `<actualHost>:<port>` when the network is really served, else `127.0.0.1:<port>`. */
  endpointLabel: string;
  /** `http://<lanHost>:<port>` when serving a concrete LAN IP, else `""`. */
  lanBaseUrl: string;
  diagnostic?: GatewayDiagnostic | null;
};

/** Reports whether host is a concrete non-loopback, non-wildcard external IPv4 literal. */
export function isConcreteExternalHost(host?: string | null): boolean {
  const trimmed = host?.trim() ?? '';
  return Boolean(trimmed) && trimmed !== '127.0.0.1' && trimmed !== '0.0.0.0';
}

/** Formats `http://<host>:<port>` when both host and port are known. */
export function gatewayBaseUrl(host?: string | null, port = 0): string {
  const trimmed = host?.trim() ?? '';
  return trimmed && port > 0 ? `http://${trimmed}:${port}` : '';
}

/**
 * The address a client should use. The network address is only ever shown when
 * the socket really holds it: telling a phone to call an external IP after a
 * firewall refusal hands out an address nothing answers on.
 */
export function gatewayEndpointLabel(port: number, externalActual: boolean, actualHost?: string): string {
  const host = externalActual ? (actualHost?.trim() || '0.0.0.0') : '127.0.0.1';
  return port > 0 ? `${host}:${port}` : host;
}

/** Derives every boolean, label and scope the settings page and tray render. */
export function deriveGatewayStatus(data?: GatewayStatusSnapshot | null): GatewayStatusView {
  const listening = data?.state === 'enabled';
  const port = data?.port ?? 0;
  const externalDesired = isExternalScope(data?.desiredScope);
  const externalActual = isExternalScope(data?.actualScope);
  const desiredHost = data?.desiredHost?.trim() ?? '';
  const actualHost = data?.actualHost?.trim() ?? (listening ? (externalActual ? '0.0.0.0' : '127.0.0.1') : '');
  const lanHost = listening && externalActual && isConcreteExternalHost(actualHost) ? actualHost : '';
  const interfaces = (data?.interfaces ?? []).filter(
    (item): item is NetworkInterface => Boolean(item && item.address?.trim()),
  );
  const scope: GatewayScope = !listening ? 'offline' : externalActual ? 'external' : 'loopback';
  return {
    listening,
    externalDesired,
    externalActual,
    // A fallback is only a fallback while something serves: with the listener
    // down the diagnostic already explains the failure on its own.
    fallbackToLoopback: listening && externalDesired && !externalActual,
    policyNotSaved: data?.warning === warningPolicyNotSaved,
    scope,
    port,
    desiredHost,
    actualHost,
    lanHost,
    interfaces,
    endpointLabel: gatewayEndpointLabel(port, externalActual, actualHost),
    lanBaseUrl: gatewayBaseUrl(lanHost, port),
    diagnostic: data?.diagnostic ?? null,
  };
}

/**
 * The dictionary key describing what the listener actually does, in priority
 * order: the read itself, then the socket, then the scope it was able to bind.
 * Derived here so the settings row renders one label from one rule instead of
 * nesting the same ternary in JSX.
 */
export function externalStatusKey(
  view: GatewayStatusView,
  state: { isPending?: boolean; readFailed?: boolean } = {},
): MessageKey {
  if (state.isPending) return 'app.loading';
  if (state.readFailed) return 'settings.subscriptionServer.readFailed';
  if (!view.listening) return 'settings.subscriptionExternal.statusOffline';
  return view.externalActual
    ? 'settings.subscriptionExternal.statusExternal'
    : 'settings.subscriptionExternal.statusLoopback';
}

/**
 * The subscription path only helps a second device when the gateway really
 * serves the local network and the target's credential is enabled; otherwise
 * the copied `/s/{token}` would point at a listener the device cannot reach.
 */
export function canCopySubscriptionPath(view: GatewayStatusView, subscriptionEnabled: boolean): boolean {
  return subscriptionEnabled && view.listening && view.externalActual;
}

/**
 * A complete LAN subscription URL (`http://<lanHost>:<port>/s/{token}`) can
 * only be handed out when the listener is bound to a concrete external IPv4.
 */
export function canCopySubscriptionLANURL(view: GatewayStatusView, subscriptionEnabled: boolean): boolean {
  return subscriptionEnabled && view.listening && view.externalActual && Boolean(view.lanHost);
}

/** Whether a surface is currently displaying/copying local loopback or LAN URLs. */
export type CopyAddressMode = 'lan' | 'local';

/**
 * Resolves the effective copy mode for a surface. Choosing `lan` only stays
 * active when the gateway is actually bound to a concrete external IPv4 host.
 */
export function resolveEffectiveCopyMode(
  requestedMode: CopyAddressMode,
  view: Pick<GatewayStatusView, 'listening' | 'externalActual' | 'lanHost'>,
): CopyAddressMode {
  if (requestedMode === 'lan' && view.listening && view.externalActual && Boolean(view.lanHost)) {
    return 'lan';
  }
  return 'local';
}

export type SubscriptionCopyState = {
  url?: string;
  pending: boolean;
  error: boolean;
};

/**
 * Resolves the URL displayed or copied for a subscription target.
 *
 * When `useLan` is true, this NEVER falls back to `localUrl` (`127.0.0.1`)
 * while the LAN URL query is refetching or failing, preventing a phone/tablet
 * user from accidentally copying a loopback URL during a NIC switch.
 */
export function resolveSubscriptionCopyState(input: {
  useLan: boolean;
  localUrl?: string;
  lanUrl?: string;
  lanLoading?: boolean;
  lanError?: boolean;
}): SubscriptionCopyState {
  if (!input.useLan) {
    return { url: input.localUrl, pending: false, error: false };
  }
  if (input.lanLoading) {
    return { url: undefined, pending: true, error: false };
  }
  if (input.lanError || !input.lanUrl) {
    return { url: undefined, pending: false, error: true };
  }
  return { url: input.lanUrl, pending: false, error: false };
}
