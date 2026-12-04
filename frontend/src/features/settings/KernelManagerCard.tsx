import { useEffect, useState } from 'react';
import { App, Descriptions, Progress, Space } from 'antd';
import {
  CheckCircleOutlined,
  CloudDownloadOutlined,
  DeleteOutlined,
  FolderOpenOutlined,
  StopOutlined,
} from '@ant-design/icons';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Events } from '@wailsio/runtime';
import { KernelInstallProgress } from '../../bindings/events';
import { WorkspaceService } from '../../bindings/relayloom/internal/desktop';
import type { KernelAdapterStatus, LocalKernelPreview } from '../../bindings/relayloom/internal/desktop/models';
import { failureMessage, read } from '../../shared/api';
import { t } from '../../shared/i18nCore';
import { queryKeys } from '../../shared/queryKeys';
import { ConfirmImpactModal, DataState, DetailModal, SectionGroup } from '../../ui/patterns';
import type { ConfirmCard } from '../../ui/patterns';
import { Button, Notice, Pill, StatusPill } from '../../ui/primitives';

type InstallProgressPayload = {
  adapterId: string;
  stage: string;
  downloaded: number;
  total: number;
};

export function KernelManagerCard() {
  const { message } = App.useApp();
  const client = useQueryClient();
  const kernels = useQuery({
    queryKey: queryKeys.workspaceKernels(),
    queryFn: () => read(WorkspaceService.ListKernelAdapters()),
  });
  const [installingId, setInstallingId] = useState<string>();
  const [progressMap, setProgressMap] = useState<Record<string, InstallProgressPayload>>({});
  const [localPreview, setLocalPreview] = useState<LocalKernelPreview>();
  const [busyId, setBusyId] = useState<string>();
  const [error, setError] = useState<unknown>();
  const [uninstallCard, setUninstallCard] = useState<ConfirmCard>();

  useEffect(() => {
    const off = Events.On(KernelInstallProgress, (event) => {
      const raw = (event as { data?: unknown })?.data;
      const payload = (Array.isArray(raw) ? raw[0] : raw) as InstallProgressPayload | undefined;
      if (!payload?.adapterId) return;
      setProgressMap((prev) => ({ ...prev, [payload.adapterId]: payload }));
    });
    return () => { off(); };
  }, []);

  async function refreshKernels() {
    await client.invalidateQueries({ queryKey: queryKeys.workspaceKernels() });
    await client.invalidateQueries({ queryKey: queryKeys.workspaceSettings() });
  }

  async function installOfficial(adapter: KernelAdapterStatus) {
    if (installingId || busyId) return;
    setError(undefined);
    setInstallingId(adapter.id);
    setProgressMap((prev) => ({ ...prev, [adapter.id]: { adapterId: adapter.id, stage: 'downloading', downloaded: 0, total: 0 } }));
    try {
      await read(WorkspaceService.InstallOfficialKernel({ adapterId: adapter.id }));
      await refreshKernels();
      void message.success(t('settings.kernel.installedNotice', { name: adapter.name }));
    } catch (err) {
      setError(err);
    } finally {
      setInstallingId(undefined);
      setProgressMap((prev) => {
        const next = { ...prev };
        delete next[adapter.id];
        return next;
      });
    }
  }

  async function cancelInstall(adapterId: string) {
    try {
      await read(WorkspaceService.CancelKernelInstall(adapterId));
    } catch (err) {
      setError(err);
    }
  }

  async function pickLocal(adapter: KernelAdapterStatus) {
    if (busyId || installingId) return;
    setError(undefined);
    setBusyId(adapter.id);
    try {
      const preview = await read(WorkspaceService.PickLocalKernel(adapter.id));
      if (preview.cancelled || !preview.token || !preview.sha256 || !preview.adapterId) return;
      if (preview.matchesManifest) {
        await read(WorkspaceService.TrustLocalKernel({
          token: preview.token,
          adapterId: preview.adapterId,
          sha256: preview.sha256,
        }));
        await refreshKernels();
        void message.success(t('settings.kernel.installedNotice', { name: adapter.name }));
      } else {
        setLocalPreview(preview);
      }
    } catch (err) {
      setError(err);
    } finally {
      setBusyId(undefined);
    }
  }

  async function confirmTrustLocal() {
    if (!localPreview?.token || !localPreview.adapterId || !localPreview.sha256) return;
    setError(undefined);
    setBusyId(localPreview.adapterId);
    try {
      await read(WorkspaceService.TrustLocalKernel({
        token: localPreview.token,
        adapterId: localPreview.adapterId,
        sha256: localPreview.sha256,
      }));
      setLocalPreview(undefined);
      await refreshKernels();
      void message.success(t('settings.kernel.trustedNotice'));
    } catch (err) {
      setError(err);
    } finally {
      setBusyId(undefined);
    }
  }

  async function setActive(adapter: KernelAdapterStatus) {
    if (busyId) return;
    setError(undefined);
    setBusyId(adapter.id);
    try {
      await read(WorkspaceService.SetActiveKernel(adapter.id));
      await refreshKernels();
    } catch (err) {
      setError(err);
    } finally {
      setBusyId(undefined);
    }
  }

  function uninstall(adapter: KernelAdapterStatus) {
    setUninstallCard({
      title: t('settings.kernel.uninstallTitle', { name: adapter.name }),
      description: t('settings.kernel.uninstallDesc'),
      confirmText: t('settings.kernel.uninstall'),
      tone: 'danger',
      onConfirm: async () => {
        setError(undefined);
        await read(WorkspaceService.UninstallKernel(adapter.id));
        await refreshKernels();
      },
    });
  }

  const adapters = kernels.data ?? [];

  return (
    <SectionGroup
      title={t('settings.kernel.title')}
      description={t('settings.kernel.description')}
      surface="card"
    >
      {error != null && (
        <Notice
          tone="error"
          title={failureMessage(error)}
          closable
          onClose={() => setError(undefined)}
        />
      )}
      <DataState loading={kernels.isPending} error={kernels.error}>
        <div className="kernel-list">
          {adapters.map((adapter) => {
            const installing = installingId === adapter.id;
            const progress = progressMap[adapter.id];
            const percent = progress && progress.total > 0
              ? Math.min(100, Math.round((progress.downloaded / progress.total) * 100))
              : undefined;
            const busy = busyId === adapter.id;
            const isActive = adapter.active && adapter.installed;
            const canSwitch = adapter.installed && !isActive && !installing && !busy && !installingId;

            return (
              <div
                className={'kernel-row' + (isActive ? ' active' : '') + (canSwitch ? ' clickable' : '')}
                key={adapter.id}
                role={canSwitch ? 'button' : undefined}
                tabIndex={canSwitch ? 0 : undefined}
                onClick={canSwitch ? () => void setActive(adapter) : undefined}
                onKeyDown={canSwitch ? (event) => {
                  if (event.key === 'Enter' || event.key === ' ') {
                    event.preventDefault();
                    void setActive(adapter);
                  }
                } : undefined}
              >
                <div className="kernel-main">
                  <div className="kernel-title-line">
                    <strong>{adapter.name}</strong>
                    <Pill tone="muted">{adapter.license}</Pill>
                    {adapter.installed
                      ? <StatusPill tone="success" text={t('settings.kernel.installed', { version: adapter.installedVersion || adapter.officialVersion })} />
                      : <StatusPill tone="warning" text={t('settings.kernel.notInstalled')} />}
                    {isActive && <StatusPill tone="accent" text={t('settings.kernel.active')} />}
                    {adapter.trustedLocal && <Pill>{t('settings.kernel.localCustom')}</Pill>}
                  </div>
                  <div className="kernel-protocols">
                    {(adapter.supportedProtocols ?? []).map((proto) => <Pill key={proto}>{proto}</Pill>)}
                  </div>
                  {installing && (
                    <div className="kernel-progress">
                      <Progress percent={percent ?? 0} status="active" size="small" />
                      <span className="muted">{progress?.stage ?? 'downloading'}</span>
                    </div>
                  )}
                </div>
                <Space className="kernel-actions" wrap onClick={(event) => event.stopPropagation()}>
                  {installing ? (
                    <Button
                      size="sm"
                      variant="danger"
                      icon={<StopOutlined />}
                      onClick={() => void cancelInstall(adapter.id)}
                    >
                      {t('common.cancel')}
                    </Button>
                  ) : (
                    <>
                      {adapter.installed && !adapter.active && (
                        <Button
                          size="sm"
                          variant="primary"
                          icon={<CheckCircleOutlined />}
                          loading={busy}
                          disabled={Boolean(installingId)}
                          onClick={() => void setActive(adapter)}
                        >
                          {t('settings.kernel.setActive')}
                        </Button>
                      )}
                      <Button
                        size="sm"
                        icon={<CloudDownloadOutlined />}
                        disabled={Boolean(installingId) || busy}
                        onClick={() => void installOfficial(adapter)}
                      >
                        {adapter.installed ? t('settings.kernel.reinstallOfficial') : t('settings.kernel.installOfficial')}
                      </Button>
                      <Button
                        size="sm"
                        icon={<FolderOpenOutlined />}
                        loading={busy}
                        disabled={Boolean(installingId)}
                        onClick={() => void pickLocal(adapter)}
                      >
                        {t('settings.kernel.importLocal')}
                      </Button>
                      {adapter.installed && (
                        <Button
                          size="sm"
                          variant="danger"
                          icon={<DeleteOutlined />}
                          disabled={Boolean(installingId) || busy}
                          onClick={() => uninstall(adapter)}
                        >
                          {t('settings.kernel.uninstall')}
                        </Button>
                      )}
                    </>
                  )}
                </Space>
              </div>
            );
          })}
        </div>
      </DataState>

      {localPreview && (
        <DetailModal
          title={t('settings.kernel.trustTitle')}
          okText={t('settings.kernel.trustConfirm')}
          width={540}
          initial={{}}
          close={() => { if (!busyId) setLocalPreview(undefined); }}
          save={async () => { await confirmTrustLocal(); }}
        >
          {() => (
            <div className="modal-stack">
              <Notice tone="warning" title={t('settings.kernel.trustWarning')} />
              <Descriptions
                column={1}
                size="small"
                items={[
                  { key: 'adapter', label: t('settings.kernel.adapter'), children: localPreview.adapterId ?? '' },
                  { key: 'version', label: t('settings.kernel.version'), children: localPreview.version || t('common.unknown') },
                  { key: 'sha256', label: 'SHA-256', children: <code className="sensitive-address">{localPreview.sha256 ?? ''}</code> },
                ]}
              />
            </div>
          )}
        </DetailModal>
      )}

      <ConfirmImpactModal card={uninstallCard} close={() => setUninstallCard(undefined)} />
    </SectionGroup>
  );
}
