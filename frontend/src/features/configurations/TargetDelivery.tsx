import { App, Button, Modal, Space, Tag, Tooltip, Typography } from 'antd';
import { DownloadOutlined, LinkOutlined, ReloadOutlined } from '@ant-design/icons';
import { useEffect, useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { ConfigService } from '../../bindings/relayloom/internal/desktop';
import type { Target } from '../../bindings/relayloom/internal/domain/resources/models';
import { diagnosticLabel, targetStatus } from '../../shared/presentation';
import { read } from '../../shared/api';
import { useAction } from '../../shared/workbench';

export const formats: Record<string, string> = { mihomo: 'Mihomo YAML', singbox: 'sing-box JSON', uri_base64: '节点订阅' };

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
      title: '导出' + formats[target.format], content: artifact.data?.state === 'stale' ? '文件包含连接凭据，将导出上次有效产物。' : '文件包含连接凭据。',
      okText: '选择保存位置', onOk: () => action.run(async () => {
        await read(ConfigService.ExportArtifact({ targetId: target.id, expectedDigest: digest, confirmSecrets: true }));
      }),
    });
  }
  return <div className="target-line">
    <div className="target-title"><strong>{formats[target.format] ?? target.format}</strong></div>
    <Space size={4} wrap>
      <Tag color={status.color}>{artifact.isError ? '产物读取失败' : status.text}</Tag>
      <Tag color={access === 'unavailable' ? 'warning' : undefined}>{access === 'enabled' ? '订阅已启用' : access === 'disabled' ? '订阅已停用' : access === 'unavailable' ? '订阅不可用' : '正在读取订阅'}</Tag>
      {artifact.data?.state === 'stale' && artifact.data.lastSuccess && <span className="muted">上次成功 {new Date(artifact.data.lastSuccess).toLocaleString()}</span>}
    </Space>
    <Space size={4} wrap className="target-actions">
      <Tooltip title="导出文件"><Button aria-label="导出文件" icon={<DownloadOutlined />} disabled={!digest} onClick={exportFile} /></Tooltip>
      <Tooltip title="查看并复制订阅地址"><Button aria-label="查看并复制订阅地址" icon={<LinkOutlined />} disabled={access !== 'enabled'}
        onClick={() => action.run(async () => setLink(await read(ConfigService.GetSubscriptionURL(request))))} /></Tooltip>
      <Tooltip title="轮换订阅地址"><Button aria-label="轮换订阅地址" icon={<ReloadOutlined />} disabled={!access || action.busy} onClick={() => modal.confirm({
        title: '轮换订阅地址', content: '确认后，原地址立即失效。', okText: '轮换', onOk: () => action.run(async () => {
          await read(ConfigService.ResetSubscriptionCredential(request)); setLink(''); await subscription.refetch();
        }),
      })} /></Tooltip>
      <Button disabled={!access || action.busy} onClick={() => action.run(async () => { await read(ConfigService.SetSubscriptionEnabled({ ...request, enabled: access === 'disabled' })); })}>
        {access === 'disabled' ? '启用订阅' : '停用订阅'}
      </Button>
    </Space>
    {action.notice}
    <Space size={4} wrap className="target-diagnostics">
      {subscription.data?.diagnostic && access === 'unavailable' && <Tag color="warning">{diagnosticLabel(subscription.data.diagnostic.code)}</Tag>}
      {artifact.data?.diagnostics?.map((issue, index) => <Tag color="warning" key={index}>{diagnosticLabel(issue.code)}</Tag>)}
    </Space>
    <Modal title="本机订阅地址" open={Boolean(link)} onCancel={() => setLink('')} footer={null} destroyOnHidden>
      <Typography.Paragraph className="sensitive-address" copyable>{link}</Typography.Paragraph>
    </Modal>
  </div>;
}
