import { useCallback, useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { ConfigService } from '../bindings/relayloom/internal/desktop';
import { failureMessage, read } from './api';
import { deriveGatewayStatus } from './gatewayStatusModel';
import type { GatewayStatusSnapshot, GatewayStatusView } from './gatewayStatusModel';
import { queryKeys, queryScope } from './queryKeys';

export { canCopySubscriptionPath, deriveGatewayStatus, gatewayEndpointLabel } from './gatewayStatusModel';
export type { GatewayDiagnostic, GatewayScope, GatewayStatusSnapshot, GatewayStatusView } from './gatewayStatusModel';

/**
 * One gateway snapshot plus the two actions that move it.
 *
 * `busy` and `actionError` describe the toggle/rebind call itself while
 * `isPending`/`error` describe the read, so a section can keep showing the last
 * known state with a spinner on the switch instead of blanking the row.
 */
export type GatewayStatus = GatewayStatusView & {
  isPending: boolean;
  error: unknown;
  busy: boolean;
  actionError: string | null;
  toggleExternalAccess: (enabled: boolean) => Promise<void>;
  rebind: () => Promise<void>;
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

  const apply = useCallback(async (call: () => Promise<GatewayStatusSnapshot>) => {
    setBusy(true);
    setActionError(null);
    try {
      const next = await call();
      client.setQueryData(queryKeys.subscriptionServer(), next);
      await client.invalidateQueries({ queryKey: queryScope.subscription });
    } catch (err) {
      setActionError(failureMessage(err));
    } finally {
      setBusy(false);
    }
  }, [client]);

  const toggleExternalAccess = useCallback(
    (enabled: boolean) => apply(() => read(ConfigService.SetSubscriptionExternalAccess(enabled))),
    [apply],
  );
  const rebind = useCallback(() => apply(() => read(ConfigService.RebindSubscriptionServer())), [apply]);

  return {
    ...deriveGatewayStatus(query.data),
    isPending: query.isPending,
    error: query.error,
    busy,
    actionError,
    toggleExternalAccess,
    rebind,
  };
}
