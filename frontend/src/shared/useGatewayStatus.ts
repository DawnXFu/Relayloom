import { useCallback, useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { ConfigService } from '../bindings/relayloom/internal/desktop';
import { failureMessage, read } from './api';
import { deriveGatewayStatus } from './gatewayStatusModel';
import type { GatewayStatusSnapshot, GatewayStatusView } from './gatewayStatusModel';
import { queryKeys, queryScope } from './queryKeys';

export {
  canCopySubscriptionLANURL,
  canCopySubscriptionPath,
  deriveGatewayStatus,
  gatewayBaseUrl,
  gatewayEndpointLabel,
  isConcreteExternalHost,
  isExternalScope,
  resolveEffectiveCopyMode,
  resolveSubscriptionCopyState,
  scopeAllIPv4,
  scopeInterface,
} from './gatewayStatusModel';
export type {
  CopyAddressMode,
  GatewayDiagnostic,
  GatewayScope,
  GatewayStatusSnapshot,
  GatewayStatusView,
  NetworkInterface,
  SubscriptionCopyState,
} from './gatewayStatusModel';

/**
 * One gateway snapshot plus the actions that move or refresh it.
 *
 * `busy` and `actionError` describe the toggle/switch/rebind call itself while
 * `isPending`/`error` describe the read, so a section can keep showing the last
 * known state with a spinner on the switch instead of blanking the row.
 */
export type GatewayStatus = GatewayStatusView & {
  isPending: boolean;
  isFetching: boolean;
  error: unknown;
  busy: boolean;
  actionError: string | null;
  clearActionError: () => void;
  toggleExternalAccess: (enabled: boolean) => Promise<boolean>;
  selectExternalHost: (host: string) => Promise<boolean>;
  rebind: () => Promise<boolean>;
  refresh: () => Promise<void>;
};

/**
 * Headless gateway state: reads `GetSubscriptionServerStatus` and keeps the
 * cache authoritative after every call.
 *
 * External access is machine-local and immediate (the gateway writes its own
 * policy file and rebinds the socket), so the actions replace the cached
 * snapshot with the one the backend returned and let the subscription scope
 * refresh everything that renders an endpoint — the settings page, the tray and
 * the delivery cards never poll a second source of truth.
 */
export function useGatewayStatus(): GatewayStatus {
  const client = useQueryClient();
  const query = useQuery({
    queryKey: queryKeys.subscriptionServer(),
    queryFn: () => read(ConfigService.GetSubscriptionServerStatus()),
  });
  const [busy, setBusy] = useState(false);
  const [actionError, setActionError] = useState<string | null>(null);

  const clearActionError = useCallback(() => {
    setActionError(null);
  }, []);

  const apply = useCallback(async (
    call: () => Promise<GatewayStatusSnapshot>,
    verify?: (next: GatewayStatusSnapshot) => boolean,
  ): Promise<boolean> => {
    setBusy(true);
    setActionError(null);
    try {
      const next = await call();
      client.setQueryData(queryKeys.subscriptionServer(), next);
      await client.invalidateQueries({ queryKey: queryScope.subscription });
      return verify ? verify(next) : true;
    } catch (err) {
      setActionError(failureMessage(err));
      return false;
    } finally {
      setBusy(false);
    }
  }, [client]);

  const toggleExternalAccess = useCallback(
    (enabled: boolean) => apply(() => read(ConfigService.SetSubscriptionExternalAccess(enabled))),
    [apply],
  );
  const selectExternalHost = useCallback(
    (host: string) => {
      const trimmed = host.trim();
      return apply(
        () => read(ConfigService.SetSubscriptionExternalHost(trimmed)),
        (next) => {
          const view = deriveGatewayStatus(next);
          return view.listening && view.externalActual && view.lanHost === trimmed;
        },
      );
    },
    [apply],
  );
  const rebind = useCallback(() => apply(() => read(ConfigService.RebindSubscriptionServer())), [apply]);
  const refresh = useCallback(async () => {
    setActionError(null);
    await query.refetch();
  }, [query]);

  return {
    ...deriveGatewayStatus(query.data),
    isPending: query.isPending,
    isFetching: query.isFetching,
    error: query.error,
    busy,
    actionError,
    clearActionError,
    toggleExternalAccess,
    selectExternalHost,
    rebind,
    refresh,
  };
}
