import { useCallback, useEffect, useRef, useState } from 'react';
import { Events } from '@wailsio/runtime';
import { useQueries, useQuery, useQueryClient } from '@tanstack/react-query';
import { DefinitionChanged, DeliveryChanged, WorkspaceChanged } from '../../bindings/events';
import { ConfigService, WorkspaceService } from '../../bindings/relayloom/internal/desktop';
import { read } from '../../shared/api';
import {
  gatewayEndpointLabel,
  resolveEffectiveCopyMode,
  useGatewayStatus,
} from '../../shared/useGatewayStatus';
import type { CopyAddressMode } from '../../shared/useGatewayStatus';
import { useI18n } from '../../shared/i18n';
import type { I18n } from '../../shared/i18n';
import { queryKeys, queryScope } from '../../shared/queryKeys';
import { RelayloomLogo } from '../../ui/foundation/RelayloomLogo';

/**
 * Registry key for the configuration the popover last switched to. A missing or
 * deleted id falls back to the first configuration, so the popover never opens
 * on an empty switcher while configurations exist.
 */
const selectedConfigStorageKey = 'relayloom.tray.selectedConfigId';

/** How long the copy button keeps its confirmation (or failure) label. */
const copyFeedbackMs = 1500;

function postTrayAction(action: 'open' | 'hide') {
  return fetch('/relayloom/tray-action', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ action }),
  }).catch(() => {
    // Ignore cancellations if the tray window is already tearing down.
  });
}

function readRememberedConfigId(): string | null {
  try {
    return localStorage.getItem(selectedConfigStorageKey);
  } catch {
    // Storage may be unavailable in the embedded browser.
    return null;
  }
}

function rememberConfigId(id: string) {
  try {
    localStorage.setItem(selectedConfigStorageKey, id);
  } catch {
    // A read-only store only costs the memory of the selection, nothing else.
  }
}

/**
 * Writes to the clipboard with the async API and falls back to the legacy
 * `execCommand` path, which is the only one the attached tray WebView always
 * grants without a user gesture on the document.
 */
async function writeClipboard(text: string): Promise<boolean> {
  try {
    if (navigator.clipboard?.writeText) {
      await navigator.clipboard.writeText(text);
      return true;
    }
  } catch {
    // Denied or unavailable: try the hidden textarea fallback below.
  }
  try {
    const area = document.createElement('textarea');
    area.value = text;
    area.setAttribute('readonly', '');
    area.style.position = 'fixed';
    area.style.top = '-1000px';
    area.style.opacity = '0';
    document.body.appendChild(area);
    area.select();
    const copied = document.execCommand('copy');
    document.body.removeChild(area);
    return copied;
  } catch {
    return false;
  }
}

function formatLabel(format: string, t: I18n['t']): string {
  if (format === 'mihomo') return t('tray.formatMihomo');
  if (format === 'singbox') return t('tray.formatSingbox');
  if (format === 'uri') return t('tray.formatUri');
  return format;
}

function TargetFormatIcon({ format }: { format: string }) {
  if (format === 'mihomo') {
    return (
      <svg className="rl-tray-row-icon" viewBox="0 0 24 24" fill="none" aria-hidden="true">
        <rect width="24" height="24" rx="6" fill="#2563EB" />
        <path
          d="M6.5 16.5V9.2L9.4 11.4C10.2 10.9 11.1 10.7 12 10.7C12.9 10.7 13.8 10.9 14.6 11.4L17.5 9.2V16.5C17.5 17.6 16.6 18.5 15.5 18.5H8.5C7.4 18.5 6.5 17.6 6.5 16.5Z"
          fill="#FFFFFF"
        />
        <circle cx="10" cy="14.6" r="1.05" fill="#2563EB" />
        <circle cx="14" cy="14.6" r="1.05" fill="#2563EB" />
        <path d="M11.1 16.4H12.9L12 17.3L11.1 16.4Z" fill="#2563EB" />
      </svg>
    );
  }
  if (format === 'singbox') {
    return (
      <svg className="rl-tray-row-icon" viewBox="0 0 24 24" fill="none" aria-hidden="true">
        <rect width="24" height="24" rx="6" fill="#0F766E" />
        <path
          d="M12 5.4L17.8 8.7V15.3L12 18.6L6.2 15.3V8.7L12 5.4Z"
          stroke="#FFFFFF"
          strokeWidth="1.7"
          strokeLinejoin="round"
        />
        <path
          d="M12 12L17.8 8.7M12 12L6.2 8.7M12 12V18.6"
          stroke="#FFFFFF"
          strokeWidth="1.6"
          strokeLinecap="round"
          strokeLinejoin="round"
        />
      </svg>
    );
  }
  return (
    <svg className="rl-tray-row-icon" viewBox="0 0 24 24" fill="none" aria-hidden="true">
      <rect width="24" height="24" rx="6" fill="#4F46E5" />
      <path
        d="M10.2 13.8L13.8 10.2M9.5 16.5L8.2 17.8a2.7 2.7 0 0 1-3.8-3.8l1.3-1.3m8.8-5.2 1.3-1.3a2.7 2.7 0 0 1 3.8 3.8l-1.3 1.3"
        stroke="#FFFFFF"
        strokeWidth="1.8"
        strokeLinecap="round"
        strokeLinejoin="round"
      />
    </svg>
  );
}

/** One enabled subscription: format badge, endpoint hint and a one-click copy. */
function SubscriptionRow({ targetId, format, endpoint, useLan }: {
  targetId: string;
  format: string;
  endpoint: string;
  useLan: boolean;
}) {
  const { t } = useI18n();
  const [phase, setPhase] = useState<'idle' | 'busy' | 'copied' | 'failed'>('idle');
  const timer = useRef<number | undefined>(undefined);

  useEffect(() => () => {
    if (timer.current !== undefined) window.clearTimeout(timer.current);
  }, []);

  async function handleCopy() {
    if (phase === 'busy') return;
    setPhase('busy');
    let next: 'copied' | 'failed' = 'failed';
    try {
      const url = useLan
        ? await read(ConfigService.GetSubscriptionLANURL({ id: targetId }))
        : await read(ConfigService.GetSubscriptionURL({ id: targetId }));
      next = (await writeClipboard(url)) ? 'copied' : 'failed';
    } catch {
      // A stopped listener or a missing credential has no URL to hand out.
      next = 'failed';
    }
    setPhase(next);
    if (timer.current !== undefined) window.clearTimeout(timer.current);
    timer.current = window.setTimeout(() => setPhase('idle'), copyFeedbackMs);
  }

  const label = phase === 'copied'
    ? t('tray.copied')
    : phase === 'failed' ? t('tray.copyFailed') : t('tray.copy');
  const state = phase === 'copied' ? ' is-copied' : phase === 'failed' ? ' is-failed' : '';

  return (
    <li className="rl-tray-row">
      <TargetFormatIcon format={format} />
      <div className="rl-tray-row-meta">
        <span className="rl-tray-row-title">{formatLabel(format, t)}</span>
        <code className="rl-tray-endpoint" title={endpoint}>{endpoint}</code>
      </div>
      <button
        type="button"
        className={`rl-tray-copy${state}`}
        disabled={phase === 'busy'}
        onClick={() => void handleCopy()}
      >
        {label}
      </button>
    </li>
  );
}

export function TrayPanel() {
  const { t } = useI18n();
  const queryClient = useQueryClient();
  const [selectedConfigId, setSelectedConfigId] = useState<string | null>(readRememberedConfigId);
  const [switcherOpen, setSwitcherOpen] = useState(false);
  const [copyMode, setCopyMode] = useState<CopyAddressMode>('lan');
  const [endpointOpen, setEndpointOpen] = useState(false);
  const [refreshing, setRefreshing] = useState(false);
  const switcherRef = useRef<HTMLDivElement>(null);
  const endpointRef = useRef<HTMLDivElement>(null);

  const configurations = useQuery({
    queryKey: queryKeys.configurations(),
    queryFn: () => read(ConfigService.List()),
  });
  const gateway = useGatewayStatus();

  const list = configurations.data ?? [];
  const selected = list.find((item) => item.id === selectedConfigId) ?? list[0] ?? null;
  const selectedId = selected?.id ?? '';
  const targets = selected?.targets ?? [];

  const statuses = useQueries({
    queries: targets.map((target) => ({
      queryKey: queryKeys.subscription(target.id),
      queryFn: () => read(ConfigService.GetSubscriptionStatus({ id: target.id })),
    })),
  });

  // The remembered configuration is the only state this window owns; keeping it
  // in the effect means a deleted selection silently falls back to the first.
  useEffect(() => {
    if (selectedId) rememberConfigId(selectedId);
  }, [selectedId]);

  const clearGatewayError = gateway.clearActionError;

  // One reload path feeds the manual refresh button, the backend pushes, and
  // the window focus handler, so they can never drift apart.
  const reload = useCallback(() => {
    clearGatewayError();
    return Promise.all([
      queryClient.invalidateQueries({ queryKey: queryKeys.configurations() }),
      queryClient.invalidateQueries({ queryKey: queryScope.subscription }),
    ]);
  }, [clearGatewayError, queryClient]);

  const invalidate = useCallback(() => {
    void reload();
  }, [reload]);

  const refreshAll = useCallback(async () => {
    setRefreshing(true);
    try {
      await reload();
    } finally {
      setRefreshing(false);
    }
  }, [reload]);

  useEffect(() => {
    const onFocus = () => invalidate();
    const onPointerDown = (event: MouseEvent) => {
      if (switcherRef.current && !switcherRef.current.contains(event.target as Node)) {
        setSwitcherOpen(false);
      }
      if (endpointRef.current && !endpointRef.current.contains(event.target as Node)) {
        setEndpointOpen(false);
      }
    };
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key !== 'Escape') return;
      if (switcherOpen || endpointOpen) {
        event.stopPropagation();
        setSwitcherOpen(false);
        setEndpointOpen(false);
        return;
      }
      void postTrayAction('hide');
    };
    // Backend pushes are the only events the tray bridge allows to arrive here.
    const offDefinition = Events.On(DefinitionChanged, invalidate);
    const offDelivery = Events.On(DeliveryChanged, invalidate);
    const offWorkspace = Events.On(WorkspaceChanged, invalidate);
    window.addEventListener('focus', onFocus);
    window.addEventListener('mousedown', onPointerDown);
    window.addEventListener('keydown', onKeyDown);
    return () => {
      offDefinition();
      offDelivery();
      offWorkspace();
      window.removeEventListener('focus', onFocus);
      window.removeEventListener('mousedown', onPointerDown);
      window.removeEventListener('keydown', onKeyDown);
    };
  }, [invalidate, switcherOpen, endpointOpen]);

  const enabledRows = targets.flatMap((target, index) => {
    const status = statuses[index]?.data;
    if (status?.state !== 'enabled') return [];
    return [{ id: target.id, format: target.format, port: status.port }];
  });
  const pendingSubscriptions = statuses.some((status) => status.isPending);

  // The tray window stays mounted while hidden; reset copy mode to LAN and
  // clear stale switch errors whenever external access or the active NIC changes.
  useEffect(() => {
    setCopyMode('lan');
    clearGatewayError();
  }, [clearGatewayError, gateway.externalActual, gateway.lanHost]);

  // The gateway snapshot decides the address family this window advertises: a
  // listener bound to an external NIC is reachable from that LAN, a loopback
  // one is local-only, and a failed external bind never advertises an unreachable host.
  const listening = gateway.listening;
  const port = gateway.port;
  const effectiveCopyMode = resolveEffectiveCopyMode(copyMode, gateway);
  const useLan = effectiveCopyMode === 'lan';
  const showEndpointControls = gateway.externalDesired;
  const activeNicLabel = gateway.lanHost || gateway.desiredHost || t('tray.endpointLan');
  const busy = refreshing
    || gateway.busy
    || configurations.isFetching
    || gateway.isFetching
    || statuses.some((status) => status.isFetching);

  async function selectTrayNic(host: string) {
    setEndpointOpen(false);
    if (!host || host === gateway.lanHost || gateway.busy) return;
    const ok = await gateway.selectExternalHost(host);
    if (ok) {
      setCopyMode('lan');
    }
  }

  async function openMain() {
    await postTrayAction('open');
  }

  async function retryListener() {
    if (gateway.busy) return;
    await gateway.rebind();
  }

  async function quitApp() {
    await read(WorkspaceService.RequestQuit());
  }

  return (
    <div className="rl-tray-card" role="group" aria-label={t('tray.tooltip')}>
      <header className="rl-tray-head">
        <div className="rl-tray-brand">
          <RelayloomLogo size={22} decorative />
          <span className="rl-tray-name">Relayloom</span>
        </div>
        <button
          type="button"
          className={`rl-tray-icon-btn${busy ? ' is-busy' : ''}`}
          aria-label={t('tray.refresh')}
          title={t('tray.refresh')}
          disabled={busy}
          onClick={() => void refreshAll()}
        >
          <svg className="rl-tray-ico" viewBox="0 0 16 16" fill="none" aria-hidden="true">
            <path
              d="M13 6.25A5.25 5.25 0 0 0 3.4 5.1M3 9.75a5.25 5.25 0 0 0 9.6 1.15"
              stroke="currentColor"
              strokeWidth="1.5"
              strokeLinecap="round"
            />
            <path d="M13 2.9v3.35H9.65" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" />
            <path d="M3 13.1V9.75h3.35" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" />
          </svg>
        </button>
      </header>

      {selected ? (
        <>
          <section className="rl-tray-switcher">
            <div className="rl-tray-select" ref={switcherRef}>
              <button
                type="button"
                className={`rl-tray-select-trigger${switcherOpen ? ' is-open' : ''}`}
                aria-label={t('tray.selectConfig')}
                aria-haspopup="listbox"
                aria-expanded={switcherOpen}
                disabled={list.length < 2}
                onClick={() => setSwitcherOpen((open) => !open)}
              >
                <span className="rl-tray-select-value">{selected.name}</span>
                {list.length > 1 && (
                  <svg className="rl-tray-select-chevron" viewBox="0 0 10 10" fill="none" aria-hidden="true">
                    <path d="M2 3.75 5 6.75l3-3" stroke="currentColor" strokeWidth="1.4" strokeLinecap="round" strokeLinejoin="round" />
                  </svg>
                )}
              </button>
              {switcherOpen && list.length > 1 && (
                <ul className="rl-tray-select-menu" role="listbox" aria-label={t('tray.selectConfig')}>
                  {list.map((configuration) => {
                    const active = configuration.id === selected.id;
                    return (
                      <li key={configuration.id} role="option" aria-selected={active}>
                        <button
                          type="button"
                          className={`rl-tray-select-option${active ? ' is-active' : ''}`}
                          onClick={() => {
                            setSelectedConfigId(configuration.id);
                            setSwitcherOpen(false);
                          }}
                        >
                          <span className="rl-tray-select-option-name">{configuration.name}</span>
                          {active && (
                            <svg className="rl-tray-select-check" viewBox="0 0 12 12" fill="none" aria-hidden="true">
                              <path d="M2.5 6.2 4.8 8.5 9.5 3.5" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" />
                            </svg>
                          )}
                        </button>
                      </li>
                    );
                  })}
                </ul>
              )}
            </div>
          </section>

          <section className="rl-tray-body" aria-label={t('tray.enabledSubscriptions')}>
            <div className="rl-tray-body-head">
              <div className="rl-tray-body-head-left">
                <span className="rl-tray-body-title">{t('tray.enabledSubscriptions')}</span>
                {!pendingSubscriptions && enabledRows.length > 0 && (
                  <span className="rl-tray-count">{enabledRows.length}</span>
                )}
              </div>
              {showEndpointControls && (
                <div className="rl-tray-endpoint-controls">
                  <div className="rl-tray-mode-toggle" role="group" aria-label={t('tray.copyModeAria')}>
                    <button
                      type="button"
                      className={`rl-tray-mode-btn${effectiveCopyMode === 'local' ? ' is-active' : ''}`}
                      aria-pressed={effectiveCopyMode === 'local'}
                      onClick={() => setCopyMode('local')}
                    >
                      {t('tray.endpointLocal')}
                    </button>
                    <button
                      type="button"
                      className={`rl-tray-mode-btn${effectiveCopyMode === 'lan' ? ' is-active' : ''}`}
                      aria-pressed={effectiveCopyMode === 'lan'}
                      disabled={!gateway.externalActual || !gateway.lanHost}
                      onClick={() => setCopyMode('lan')}
                    >
                      {t('tray.endpointLan')}
                    </button>
                  </div>
                  {gateway.interfaces.length > 0 && (
                    <div className="rl-tray-endpoint-picker" ref={endpointRef}>
                      <button
                        type="button"
                        className={`rl-tray-endpoint-trigger${endpointOpen ? ' is-open' : ''}`}
                        aria-label={t('tray.selectEndpoint')}
                        aria-haspopup="listbox"
                        aria-expanded={endpointOpen}
                        disabled={gateway.busy}
                        onClick={() => setEndpointOpen((open) => !open)}
                      >
                        <span className="rl-tray-endpoint-trigger-val">{activeNicLabel}</span>
                        <svg className="rl-tray-select-chevron" viewBox="0 0 10 10" fill="none" aria-hidden="true">
                          <path d="M2 3.75 5 6.75l3-3" stroke="currentColor" strokeWidth="1.4" strokeLinecap="round" strokeLinejoin="round" />
                        </svg>
                      </button>
                      {endpointOpen && (
                        <ul className="rl-tray-endpoint-menu" role="listbox" aria-label={t('tray.selectEndpoint')}>
                          {gateway.interfaces.map((iface) => {
                            const active = gateway.lanHost === iface.address;
                            return (
                              <li key={iface.address} role="option" aria-selected={active}>
                                <button
                                  type="button"
                                  className={`rl-tray-select-option${active ? ' is-active' : ''}`}
                                  onClick={() => void selectTrayNic(iface.address)}
                                >
                                  <span className="rl-tray-endpoint-option-text">
                                    <span className="rl-tray-endpoint-option-ip">{iface.address}</span>
                                    <span className="rl-tray-endpoint-option-nic">{iface.name}</span>
                                  </span>
                                  {active && (
                                    <svg className="rl-tray-select-check" viewBox="0 0 12 12" fill="none" aria-hidden="true">
                                      <path d="M2.5 6.2 4.8 8.5 9.5 3.5" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" />
                                    </svg>
                                  )}
                                </button>
                              </li>
                            );
                          })}
                        </ul>
                      )}
                    </div>
                  )}
                </div>
              )}
            </div>
            {(gateway.actionError || gateway.fallbackToLoopback) && (
              <p className="rl-tray-notice" role="status">
                {gateway.actionError || gateway.diagnostic?.reason || t('settings.subscriptionExternal.fallback')}
              </p>
            )}
            {enabledRows.length > 0 ? (
              <ul className="rl-tray-rows">
                {enabledRows.map((row) => (
                  <SubscriptionRow
                    key={row.id}
                    targetId={row.id}
                    format={row.format}
                    useLan={useLan}
                    endpoint={gatewayEndpointLabel(row.port, useLan, useLan ? gateway.lanHost : '127.0.0.1')}
                  />
                ))}
              </ul>
            ) : (
              <p className="rl-tray-quiet">{pendingSubscriptions ? '' : t('tray.noEnabledSubscriptions')}</p>
            )}
          </section>
        </>
      ) : (
        <div className={`rl-tray-empty${configurations.isPending ? ' is-pending' : ''}`}>
          <span className="rl-tray-empty-mark" aria-hidden="true">
            <RelayloomLogo size={24} decorative />
          </span>
          {!configurations.isPending && <span className="rl-tray-empty-text">{t('tray.noConfigs')}</span>}
        </div>
      )}

      <footer className="rl-tray-foot">
        <div className={`rl-tray-signal ${listening ? 'is-ready' : 'is-attention'}`}>
          <span className="rl-tray-dot" aria-hidden="true" />
          <span className="rl-tray-signal-text">
            {listening
              ? gateway.endpointLabel
              : (port > 0 ? t('tray.portLabel', { port: String(port) }) : t('tray.badgeAttention'))}
          </span>
          {!listening && (
            <button
              type="button"
              className="rl-tray-retry"
              disabled={gateway.busy}
              onClick={() => void retryListener()}
            >
              {t('tray.retryShort')}
            </button>
          )}
        </div>
        <div className="rl-tray-actions">
          <button type="button" className="rl-tray-btn is-primary" onClick={() => void openMain()}>
            {t('tray.openMain')}
          </button>
          <button type="button" className="rl-tray-btn is-quiet" onClick={() => void quitApp()}>
            {t('tray.quitShort')}
          </button>
        </div>
      </footer>
    </div>
  );
}
