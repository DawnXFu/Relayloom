import { useEffect, useState } from 'react';
import { Alert, App, Button, Descriptions, Modal, Progress, Space } from 'antd';
import { CheckCircleOutlined, CloudDownloadOutlined, DeleteOutlined, FolderOpenOutlined, StopOutlined } from '@ant-design/icons';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Events } from '@wailsio/runtime';
import { KernelInstallProgress } from '../../bindings/events';
import { WorkspaceService } from '../../bindings/relayloom/internal/desktop';
import type { KernelAdapterStatus, LocalKernelPreview } from '../../bindings/relayloom/internal/desktop/models';
import { Pill } from '../../shared/CardList';
import { failureMessage, read } from '../../shared/api';
import { t } from '../../shared/i18nCore';
import { DataState } from '../../shared/workbench';

type InstallProgressPayload = {
  adapterId: string;
  stage: string;
  downloaded: number;
  total: number;
};

export function KernelManagerCard() {
  const { modal, message } = App.useApp();
  const client = useQueryClient();
  const kernels = useQuery({
    queryKey: ['workspace', 'kernels'],
    queryFn: () => read(WorkspaceService.ListKernelAdapters()),
  });
  const [installingId, setInstallingId] = useState<string>();
  const [progressMap, setProgressMap] = useState<Record<string, InstallProgressPayload>>({});
  const [localPreview, setLocalPreview] = useState<LocalKernelPreview>();
  const [busyId, setBusyId] = useState<string>();
  const [error, setError] = useState<unknown>();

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
    await client.invalidateQueries({ queryKey: ['workspace', 'kernels'] });
    await client.invalidateQueries({ queryKey: ['workspace', 'settings'] });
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
    modal.confirm({
      title: t('settings.kernel.uninstallTitle', { name: adapter.name }),
      content: t('settings.kernel.uninstallDesc'),
      okText: t('settings.kernel.uninstall'),
      okButtonProps: { danger: true },
      onOk: async () => {
        setError(undefined);
        await read(WorkspaceService.UninstallKernel(adapter.id));
        await refreshKernels();
      },
    });
  }

  const adapters = kernels.data ?? [];

  return <section className="settings-card">
    <h2>{t('settings.kernel.title')}</h2>
    <div className="setting-note">
      <p className="setting-desc">{t('settings.kernel.description')}</p>
    </div>
    {error != null && <div className="setting-note"><Alert showIcon type="error" title={failureMessage(error)} closable onClose={() => setError(undefined)} /></div>}
    <DataState loading={kernels.isPending} error={kernels.error}>
      <div className="kernel-list">
        {adapters.map((adapter) => {
          const installing = installingId === adapter.id;
          const progress = progressMap[adapter.id];
          const percent = progress && progress.total > 0 ? Math.min(100, Math.round((progress.downloaded / progress.total) * 100)) : undefined;
          const busy = busyId === adapter.id;
          return <div className={'kernel-row' + (adapter.active ? ' active' : '')} key={adapter.id}>
            <div className="kernel-main">
              <div className="kernel-title-line">
                <strong>{adapter.name}</strong>
                <Pill tone="muted">{adapter.license}</Pill>
                {adapter.installed
                  ? <Pill tone="success">{t('settings.kernel.installed', { version: adapter.installedVersion || adapter.officialVersion })}</Pill>
                  : <Pill tone="warn">{t('settings.kernel.notInstalled')}</Pill>}
                {adapter.active && <Pill tone="accent">{t('settings.kernel.active')}</Pill>}
                {adapter.trustedLocal && <Pill>{t('settings.kernel.localCustom')}</Pill>}
              </div>
              <div className="kernel-protocols">
                {(adapter.supportedProtocols ?? []).map((proto) => <Pill key={proto}>{proto}</Pill>)}
              </div>
              {installing && <div className="kernel-progress">
                <Progress percent={percent ?? 0} status="active" size="small" />
                <span className="muted">{progress?.stage ?? 'downloading'}</span>
              </div>}
            </div>
            <Space className="kernel-actions" wrap>
              {installing
                ? <Button size="small" danger icon={<StopOutlined />} onClick={() => void cancelInstall(adapter.id)}>{t('common.cancel')}</Button>
                : <>
                  {adapter.installed && !adapter.active && (
                    <Button size="small" type="primary" icon={<CheckCircleOutlined />} loading={busy} disabled={Boolean(installingId)}
                      onClick={() => void setActive(adapter)}>{t('settings.kernel.setActive')}</Button>
                  )}
                  <Button size="small" icon={<CloudDownloadOutlined />} disabled={Boolean(installingId) || busy}
                    onClick={() => void installOfficial(adapter)}>
                    {adapter.installed ? t('settings.kernel.reinstallOfficial') : t('settings.kernel.installOfficial')}
                  </Button>
                  <Button size="small" icon={<FolderOpenOutlined />} loading={busy} disabled={Boolean(installingId)}
                    onClick={() => void pickLocal(adapter)}>{t('settings.kernel.importLocal')}</Button>
                  {adapter.installed && (
                    <Button size="small" danger icon={<DeleteOutlined />} disabled={Boolean(installingId) || busy}
                      onClick={() => uninstall(adapter)}>{t('settings.kernel.uninstall')}</Button>
                  )}
                </>}
            </Space>
          </div>;
        })}
      </div>
    </DataState>

    <Modal open={Boolean(localPreview)} centered width={540} title={t('settings.kernel.trustTitle')}
      okText={t('settings.kernel.trustConfirm')} cancelText={t('common.cancel')}
      confirmLoading={Boolean(busyId)}
      onCancel={() => setLocalPreview(undefined)}
      onOk={() => void confirmTrustLocal()}>
      <div className="modal-stack">
        <Alert showIcon type="warning" title={t('settings.kernel.trustWarning')} />
        <Descriptions column={1} size="small" items={[
          { key: 'adapter', label: t('settings.kernel.adapter'), children: localPreview?.adapterId ?? '' },
          { key: 'version', label: t('settings.kernel.version'), children: localPreview?.version || t('common.unknown') },
          { key: 'sha256', label: 'SHA-256', children: <code className="sensitive-address">{localPreview?.sha256 ?? ''}</code> },
        ]} />
      </div>
    </Modal>
  </section>;
}
