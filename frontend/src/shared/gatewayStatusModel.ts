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

/** Bind scope the gateway reports when it serves the whole local network. */
export const scopeAllIPv4 = 'all_ipv4';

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

/** The subset of `SubscriptionStatus` these derivations need. */
export type GatewayStatusSnapshot = {
  state?: string;
  port?: number;
  configuredPort?: number;
  desiredScope?: string;
  actualScope?: string;
  warning?: string;
  diagnostic?: GatewayDiagnostic | null;
};

/**
 * The address family actually served: `external` only when 0.0.0.0 is really
 * bound, `offline` when nothing listens, `loopback` otherwise.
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
  /** `0.0.0.0:<port>` when the network is really served, else `127.0.0.1:<port>`. */
  endpointLabel: string;
  diagnostic?: GatewayDiagnostic | null;
};

/**
 * The address a client should use. The network address is only ever shown when
 * the socket really holds it: telling a phone to call `0.0.0.0` after a
 * firewall refusal hands out an address nothing answers on.
 */
export function gatewayEndpointLabel(port: number, externalActual: boolean): string {
  const host = externalActual ? '0.0.0.0' : '127.0.0.1';
  return port > 0 ? `${host}:${port}` : host;
}

/** Derives every boolean, label and scope the settings page and tray render. */
export function deriveGatewayStatus(data?: GatewayStatusSnapshot | null): GatewayStatusView {
  const listening = data?.state === 'enabled';
  const port = data?.port ?? 0;
  const externalDesired = data?.desiredScope === scopeAllIPv4;
  const externalActual = data?.actualScope === scopeAllIPv4;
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
    endpointLabel: gatewayEndpointLabel(port, externalActual),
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
