import { equal, ok } from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';
import {
  canCopySubscriptionLANURL,
  canCopySubscriptionPath,
  deriveGatewayStatus,
  externalStatusKey,
  gatewayBaseUrl,
  gatewayEndpointLabel,
  isExternalScope,
  resolveEffectiveCopyMode,
  resolveSubscriptionCopyState,
} from '../src/shared/gatewayStatusModel.ts';
import { setLocale, t } from '../src/shared/i18nCore.ts';

const src = (path) => readFileSync(new URL(`../src/${path}`, import.meta.url), 'utf8');

test('a loopback gateway advertises only the local address', () => {
  const view = deriveGatewayStatus({
    state: 'enabled',
    port: 28490,
    configuredPort: 28490,
    desiredScope: 'loopback',
    actualScope: 'loopback',
  });

  equal(view.listening, true);
  equal(view.scope, 'loopback');
  equal(view.externalDesired, false);
  equal(view.externalActual, false);
  equal(view.fallbackToLoopback, false);
  equal(view.policyNotSaved, false);
  equal(view.port, 28490);
  equal(view.endpointLabel, '127.0.0.1:28490');
});

test('an external bind is advertised as 0.0.0.0 and is external by both wish and fact', () => {
  const view = deriveGatewayStatus({
    state: 'enabled',
    port: 28490,
    desiredScope: 'all_ipv4',
    actualScope: 'all_ipv4',
  });

  equal(view.scope, 'external');
  equal(view.externalDesired, true);
  equal(view.externalActual, true);
  equal(view.fallbackToLoopback, false);
  equal(view.endpointLabel, '0.0.0.0:28490');
});

test('a refused external bind reports the requested scope against the loopback it got', () => {
  const view = deriveGatewayStatus({
    state: 'enabled',
    port: 28490,
    desiredScope: 'all_ipv4',
    actualScope: 'loopback',
    diagnostic: { code: 'SUBSCRIPTION_PORT_DENIED', severity: 'warning', reason: '外部地址不可用' },
  });

  equal(view.listening, true);
  equal(view.externalDesired, true);
  equal(view.externalActual, false);
  equal(view.fallbackToLoopback, true);
  equal(view.scope, 'loopback');
  // The fallback must never hand out an address nothing answers on.
  equal(view.endpointLabel, '127.0.0.1:28490');
  equal(view.diagnostic?.code, 'SUBSCRIPTION_PORT_DENIED');
});

test('a listener that could not save its preference keeps the applied state and flags it', () => {
  const view = deriveGatewayStatus({
    state: 'enabled',
    port: 28490,
    desiredScope: 'all_ipv4',
    actualScope: 'all_ipv4',
    warning: 'policy_not_saved',
  });

  equal(view.policyNotSaved, true);
  equal(view.externalActual, true);
  equal(view.listening, true);
});

test('a stopped listener reports offline without pretending to be a fallback', () => {
  const view = deriveGatewayStatus({
    state: 'unavailable',
    port: 28490,
    configuredPort: 28490,
    desiredScope: 'all_ipv4',
    actualScope: 'loopback',
    diagnostic: { code: 'SUBSCRIPTION_PORT_CONFLICT', severity: 'error', reason: '端口被占用' },
  });

  equal(view.listening, false);
  equal(view.externalActual, false);
  equal(view.fallbackToLoopback, false);
  equal(view.scope, 'offline');
  equal(view.port, 28490);
});

test('an unread snapshot derives a quiet offline view instead of throwing', () => {
  const view = deriveGatewayStatus(undefined);
  equal(view.listening, false);
  equal(view.externalDesired, false);
  equal(view.externalActual, false);
  equal(view.fallbackToLoopback, false);
  equal(view.policyNotSaved, false);
  equal(view.port, 0);
  equal(view.scope, 'offline');
  equal(view.diagnostic, null);
});

test('the endpoint helper keeps a bare host while no port is known', () => {
  equal(gatewayEndpointLabel(0, false), '127.0.0.1');
  equal(gatewayEndpointLabel(0, true), '0.0.0.0');
  equal(gatewayEndpointLabel(1080, false), '127.0.0.1:1080');
  equal(gatewayEndpointLabel(1080, true), '0.0.0.0:1080');
  equal(gatewayEndpointLabel(1080, true, '10.66.66.4'), '10.66.66.4:1080');
  equal(gatewayBaseUrl('10.66.66.4', 27891), 'http://10.66.66.4:27891');
  equal(gatewayBaseUrl('', 27891), '');
});

test('a concrete external NIC bind (interface scope) advertises that IP and enables full LAN URL copying', () => {
  const view = deriveGatewayStatus({
    state: 'enabled',
    port: 27891,
    desiredScope: 'interface',
    actualScope: 'interface',
    desiredHost: '10.66.66.4',
    actualHost: '10.66.66.4',
    interfaces: [
      { name: 'WireGuard', address: '10.66.66.4' },
      { name: 'vEthernet (WSL)', address: '172.27.179.150' },
    ],
  });

  equal(view.scope, 'external');
  equal(view.externalDesired, true);
  equal(view.externalActual, true);
  equal(view.fallbackToLoopback, false);
  equal(view.lanHost, '10.66.66.4');
  equal(view.endpointLabel, '10.66.66.4:27891');
  equal(view.lanBaseUrl, 'http://10.66.66.4:27891');
  equal(view.interfaces.length, 2);
  equal(canCopySubscriptionLANURL(view, true), true);
  equal(canCopySubscriptionLANURL(view, false), false);
  equal(isExternalScope('interface'), true);
  equal(isExternalScope('all_ipv4'), true);
  equal(isExternalScope('loopback'), false);

  const interfaceFallback = deriveGatewayStatus({
    state: 'enabled',
    port: 27891,
    desiredScope: 'interface',
    actualScope: 'loopback',
    desiredHost: '10.66.66.4',
    actualHost: '127.0.0.1',
  });
  equal(interfaceFallback.fallbackToLoopback, true);
  equal(interfaceFallback.lanHost, '');
  equal(interfaceFallback.endpointLabel, '127.0.0.1:27891');
  equal(canCopySubscriptionLANURL(interfaceFallback, true), false);

  const wildcard = deriveGatewayStatus({
    state: 'enabled',
    port: 27891,
    desiredScope: 'all_ipv4',
    actualScope: 'all_ipv4',
  });
  equal(wildcard.lanHost, '');
  equal(canCopySubscriptionLANURL(wildcard, true), false);
});

test('resolveSubscriptionCopyState never leaks 127.0.0.1 while LAN URL is loading or failing', () => {
  const localUrl = 'http://127.0.0.1:27891/s/secret';
  const lanUrl = 'http://10.66.66.4:27891/s/secret';

  const loading = resolveSubscriptionCopyState({
    useLan: true,
    localUrl,
    lanUrl: undefined,
    lanLoading: true,
    lanError: false,
  });
  equal(loading.url, undefined);
  equal(loading.pending, true);
  equal(loading.error, false);

  const failed = resolveSubscriptionCopyState({
    useLan: true,
    localUrl,
    lanUrl: undefined,
    lanLoading: false,
    lanError: true,
  });
  equal(failed.url, undefined);
  equal(failed.pending, false);
  equal(failed.error, true);

  const ready = resolveSubscriptionCopyState({
    useLan: true,
    localUrl,
    lanUrl,
    lanLoading: false,
    lanError: false,
  });
  equal(ready.url, lanUrl);
  equal(ready.pending, false);
  equal(ready.error, false);

  const localMode = resolveSubscriptionCopyState({
    useLan: false,
    localUrl,
    lanUrl,
    lanLoading: true,
    lanError: true,
  });
  equal(localMode.url, localUrl);
  equal(localMode.pending, false);
  equal(localMode.error, false);
});

test('resolveEffectiveCopyMode only uses LAN when a concrete external host is active', () => {
  const activeLan = deriveGatewayStatus({
    state: 'enabled',
    port: 27891,
    desiredScope: 'interface',
    actualScope: 'interface',
    actualHost: '10.66.66.4',
  });
  const fallback = deriveGatewayStatus({
    state: 'enabled',
    port: 27891,
    desiredScope: 'interface',
    actualScope: 'loopback',
    actualHost: '127.0.0.1',
  });

  equal(resolveEffectiveCopyMode('lan', activeLan), 'lan');
  equal(resolveEffectiveCopyMode('local', activeLan), 'local');
  equal(resolveEffectiveCopyMode('lan', fallback), 'local');
});

test('the status label follows read, socket and scope in that order', () => {
  const external = deriveGatewayStatus({ state: 'enabled', port: 1080, desiredScope: 'all_ipv4', actualScope: 'all_ipv4' });
  const fallback = deriveGatewayStatus({ state: 'enabled', port: 1080, desiredScope: 'all_ipv4', actualScope: 'loopback' });
  const offline = deriveGatewayStatus({ state: 'unavailable', port: 1080 });

  equal(externalStatusKey(external), 'settings.subscriptionExternal.statusExternal');
  equal(externalStatusKey(fallback), 'settings.subscriptionExternal.statusLoopback');
  equal(externalStatusKey(offline), 'settings.subscriptionExternal.statusOffline');
  equal(externalStatusKey(external, { readFailed: true }), 'settings.subscriptionServer.readFailed');
  equal(externalStatusKey(external, { isPending: true }), 'app.loading');

  // Every derived key exists in both dictionaries with the endpoint placeholder.
  setLocale('zh-CN');
  equal(t(externalStatusKey(external), { endpoint: external.endpointLabel }), '局域网可访问 · 0.0.0.0:1080');
  equal(t(externalStatusKey(fallback), { endpoint: fallback.endpointLabel }), '仅本机 · 127.0.0.1:1080');
  equal(t('settings.subscriptionExternal.fallback'), '已请求开启外部访问，当前仅监听本机');
  setLocale('en-US');
  equal(t(externalStatusKey(offline)), 'Subscription server is not listening');
  equal(t('settings.subscriptionExternal.policyNotSaved').includes('preference file'), true);
  setLocale('zh-CN');
});

test('the subscription path is only offered when a second device can reach it', () => {
  const external = deriveGatewayStatus({ state: 'enabled', port: 1080, desiredScope: 'all_ipv4', actualScope: 'all_ipv4' });
  const loopback = deriveGatewayStatus({ state: 'enabled', port: 1080, desiredScope: 'loopback', actualScope: 'loopback' });
  const fallback = deriveGatewayStatus({ state: 'enabled', port: 1080, desiredScope: 'all_ipv4', actualScope: 'loopback' });
  const offline = deriveGatewayStatus({ state: 'unavailable', port: 1080, actualScope: 'all_ipv4' });

  equal(canCopySubscriptionPath(external, true), true);
  equal(canCopySubscriptionPath(external, false), false);
  equal(canCopySubscriptionPath(loopback, true), false);
  equal(canCopySubscriptionPath(fallback, true), false);
  equal(canCopySubscriptionPath(offline, true), false);
});

test('the tray delegates gateway state to useGatewayStatus and separates copy mode from NIC selection', () => {
  const tray = src('features/tray/TrayPanel.tsx');

  equal(tray.includes('127.0.0.1:${port}'), false, 'the tray must not hardcode the loopback endpoint');
  equal(tray.includes('loopbackHint'), false, 'the retired loopback helper must stay deleted');
  ok(tray.includes('useGatewayStatus()'), 'the tray shares the gateway hook instead of duplicating mutations');
  equal(tray.includes('ConfigService.SetSubscriptionExternalHost'), false, 'the tray must not duplicate host mutations');
  ok(tray.includes('gateway.selectExternalHost(host)'), 'the tray rebinds when switching NIC');
  ok(tray.includes('ConfigService.GetSubscriptionLANURL({ id: targetId })'), 'the tray copies full LAN URLs when LAN host is active');
  ok(tray.includes('gateway.actionError'), 'the tray surfaces failed NIC switch errors');
  ok(tray.includes('gateway.endpointLabel'), 'the footer shows the derived endpoint');
});

test('the settings section toggles external access and switches NIC outside the draft save bar', () => {
  const section = src('features/settings/SettingsSections.tsx');

  ok(section.includes('settings.subscriptionExternal.label'), 'the settings page names the external-access row');
  ok(section.includes('settings.subscriptionExternal.addressLabel'), 'the settings page offers the LAN address selector row');
  ok(section.includes('checked={gateway.externalDesired}'), 'the switch shows the requested scope');
  ok(section.includes('gateway.toggleExternalAccess(next)'), 'the switch calls the gateway action');
  ok(section.includes('gateway.selectExternalHost(next)'), 'changing the NIC dropdown rebinds the external host');
  ok(section.includes('gateway.fallbackToLoopback'), 'a refused external bind is reported');
  ok(section.includes('gateway.policyNotSaved'), 'a failed preference write is reported');
  ok(section.includes('settings.subscriptionExternal.externalHint'), 'the firewall and token hint is shown with external access');
  equal(section.includes('WorkspaceService.UpdateSettings'), false, 'external access is machine-local, not a workspace draft field');
});

test('the delivery and list surfaces support full LAN subscription URLs and NIC switching', () => {
  const section = src('features/configurations/CompositionDeliverySection.tsx');
  const listPage = src('features/configurations/NodeConfigurations.tsx');
  const card = src('features/configurations/presentation/DeliveryTargetCard.tsx');
  const hook = src('shared/useGatewayStatus.ts');

  ok(section.includes('ConfigService.GetSubscriptionLANURL(request)'), 'the delivery row fetches the full LAN subscription URL');
  ok(section.includes('resolveSubscriptionCopyState('), 'the delivery row prevents 127.0.0.1 fallback while LAN URL refetches');
  ok(section.includes('ConfigService.GetSubscriptionPath(request)'), 'the copy path fallback stays available for wildcard scope');
  ok(section.includes('gateway.selectExternalHost(next)'), 'switching adapters in delivery rebinds the server');
  ok(section.includes('gateway.actionError'), 'delivery surfaces NIC switch failures inline');
  ok(listPage.includes('ConfigService.GetSubscriptionLANURL'), 'configuration list quick-copy respects active LAN host');
  ok(card.includes('<AddressChip value={view.subscriptionUrl} />'), 'the address chip displays and copies the active subscription URL');
  ok(card.includes('cfg.detail.delivery.lanUrlPending'), 'the card shows a LAN loading hint instead of the disabled-subscription prompt');
  ok(card.includes('cfg.detail.delivery.lanUrlUnavailable'), 'the card shows a LAN error hint instead of falling back to 127.0.0.1');
  equal(card.includes('GetSubscriptionPath'), false, 'the card stays a presentational component');

  // The API calls live in the hook and in feature components, never in ui/.
  ok(hook.includes('ConfigService.SetSubscriptionExternalAccess(enabled)'), 'the hook owns the toggle call');
  ok(hook.includes('ConfigService.SetSubscriptionExternalHost(trimmed)'), 'the hook owns the host switch call');
  ok(hook.includes('ConfigService.RebindSubscriptionServer()'), 'the hook owns the rebind call');
  ok(hook.includes('queryKeys.subscriptionServer()'), 'the hook owns the snapshot cache key');
  ok(hook.includes('queryScope.subscription'), 'the hook invalidates the subscription scope after an action');
});
