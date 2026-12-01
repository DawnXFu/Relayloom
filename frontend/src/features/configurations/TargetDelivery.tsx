import { App, Button, Modal, Space, Tag, Tooltip, Typography } from 'antd';
import { DownloadOutlined, LinkOutlined, ReloadOutlined } from '@ant-design/icons';
import { useEffect, useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { ConfigService } from '../../bindings/relayloom/internal/desktop';
import type { Target } from '../../bindings/relayloom/internal/domain/resources/models';
import { diagnosticLabel, targetStatus } from '../../shared/presentation';
import { read } from '../../shared/api';
import { t } from '../../shared/i18nCore';
import { useAction } from '../../shared/workbench';

/**
 * Target-format labels. The localized entry is a getter so every render
 * resolves it against the active locale instead of freezing the startup text.
 */
export const formats: Record<string, string> = {
  mihomo: 'Mihomo YAML',
  singbox: 'sing-box JSON',
  get uri_base64() { return t('cfg.target.format.uriBase64'); },
};

export function TargetDelivery({ target }: { target: Target }) {
  const { modal } = App.useApp();
  const [link, setLink] = useState('');
  const action = useAction();
  const request = { id: target.id };
  const artifact = useQuery({ queryKey: ['artifact', target.id], queryFn: () => read(ConfigService.GetArtifactStatus(request)) });
  const subscription = useQuery({ queryKey: ['subscription', target.id], queryFn: () => read(ConfigService.GetSubscriptionStatus(request)) });
  const status = targetStatus(artifact.data?.state);
  const access = subscription.data?.state;
  const digest = artifact.data?.digest;
  useEffect(() => { setLink(''); }, [access, subscription.data?.port]);
  function exportFile() {
    if (!digest) return;
    modal.confirm({
      title: t('cfg.target.export.title', { format: formats[target.format] ?? target.format }),
      content: artifact.data?.state === 'stale' ? t('cfg.target.export.staleNotice') : t('cfg.target.export.secretsNotice'),
      okText: t('cfg.target.export.choosePath'), onOk: () => action.run(async () => {
        await read(ConfigService.ExportArtifact({ targetId: target.id, expectedDigest: digest, confirmSecrets: true }));
      }),
    });
  }
  return <div className="target-line">
    <div className="target-title"><strong>{formats[target.format] ?? target.format}</strong></div>
    <Space size={4} wrap>
      <Tag color={status.color}>{artifact.isError ? t('cfg.target.artifact.readFailed') : status.text}</Tag>
      <Tag color={access === 'unavailable' ? 'warning' : undefined}>{access === 'enabled' ? t('cfg.target.subscription.enabled') : access === 'disabled' ? t('cfg.target.subscription.disabled') : access === 'unavailable' ? t('cfg.target.subscription.unavailable') : t('cfg.target.subscription.loading')}</Tag>
      {artifact.data?.state === 'stale' && artifact.data.lastSuccess && <span className="muted">{t('cfg.target.artifact.lastSuccess', { time: new Date(artifact.data.lastSuccess).toLocaleString() })}</span>}
    </Space>
    <Space size={4} wrap className="target-actions">
      <Tooltip title={t('cfg.target.export.file')}><Button aria-label={t('cfg.target.export.file')} icon={<DownloadOutlined />} disabled={!digest} onClick={exportFile} /></Tooltip>
      <Tooltip title={t('cfg.target.subscription.viewCopy')}><Button aria-label={t('cfg.target.subscription.viewCopy')} icon={<LinkOutlined />} disabled={access !== 'enabled'}
        onClick={() => action.run(async () => setLink(await read(ConfigService.GetSubscriptionURL(request))))} /></Tooltip>
      <Tooltip title={t('cfg.target.subscription.rotate')}><Button aria-label={t('cfg.target.subscription.rotate')} icon={<ReloadOutlined />} disabled={!access || action.busy} onClick={() => modal.confirm({
        title: t('cfg.target.subscription.rotate'), content: t('cfg.target.subscription.rotateNotice'), okText: t('cfg.target.subscription.rotateAction'), onOk: () => action.run(async () => {
          await read(ConfigService.ResetSubscriptionCredential(request)); setLink(''); await subscription.refetch();
        }),
      })} /></Tooltip>
      <Button disabled={!access || action.busy} onClick={() => action.run(async () => { await read(ConfigService.SetSubscriptionEnabled({ ...request, enabled: access === 'disabled' })); })}>
        {access === 'disabled' ? t('cfg.target.subscription.enable') : t('cfg.target.subscription.disable')}
      </Button>
    </Space>
    {action.notice}
    <Space size={4} wrap className="target-diagnostics">
      {subscription.data?.diagnostic && access === 'unavailable' && <Tag color="warning">{diagnosticLabel(subscription.data.diagnostic.code)}</Tag>}
      {artifact.data?.diagnostics?.map((issue, index) => <Tag color="warning" key={index}>{diagnosticLabel(issue.code)}</Tag>)}
    </Space>
    <Modal title={t('cfg.target.subscription.addressTitle')} open={Boolean(link)} onCancel={() => setLink('')} footer={null} destroyOnHidden>
      <Typography.Paragraph className="sensitive-address" copyable>{link}</Typography.Paragraph>
    </Modal>
  </div>;
}
