import { useState } from 'react';
import { Alert, Button, Form, Input, Modal, Popconfirm, Select, Space, Typography } from 'antd';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { ConfigService, SourceService } from '../../bindings/relayloom/internal/desktop';
import type { Result } from '../../bindings/relayloom/internal/desktop/models';
import type { Configuration, Target } from '../../bindings/relayloom/internal/domain/resources/models';

function unwrap<T>(result: Result<T>): T {
  if (result.ok && result.data != null) return result.data;
  throw new Error(result.error?.message ?? '配置操作失败。');
}

function Artifact({ target }: { target: Target }) {
  const [confirm, setConfirm] = useState(false);
  const status = useQuery({
    queryKey: ['artifact', target.id],
    queryFn: async () => unwrap(await ConfigService.GetArtifactStatus({ id: target.id })),
    refetchInterval: 2000,
  });
  const exportFile = useMutation({
    mutationFn: async (digest: string) => unwrap(await ConfigService.ExportArtifact({
      targetId: target.id, expectedDigest: digest, confirmSecrets: true,
    })),
    onSuccess: () => setConfirm(false),
  });
  const digest = status.data?.digest;
  const text = status.data?.state === 'current' ? '已生成' : status.data?.state === 'stale' ? '最近有效产物已过时' : '等待有效产物';
  return <Space wrap>
    <Typography.Text>{text}</Typography.Text>
    {status.data?.state === 'stale' && status.data.lastSuccess && <Typography.Text type="secondary">
      上次成功生成于 {new Date(status.data.lastSuccess).toLocaleString()}
    </Typography.Text>}
    {status.data?.diagnostics?.map((item) => <Typography.Text key={`${item.code}-${item.subjectId}`} type="secondary">{item.code}</Typography.Text>)}
    {status.error && <Alert type="error" message={status.error.message} />}
    <Button disabled={!digest} onClick={() => { exportFile.reset(); setConfirm(true); }}>导出节点订阅</Button>
    <Subscription targetId={target.id} />
    <Modal open={confirm} title="导出节点订阅" okText="选择保存位置" cancelText="取消"
      onCancel={() => setConfirm(false)} confirmLoading={exportFile.isPending}
      onOk={() => { if (digest) exportFile.mutate(digest); }}>
      <p>文件包含连接凭据。{status.data?.state === 'stale' && '此次导出使用最近一次成功生成的内容。'}</p>
      {exportFile.error && <Alert type="error" message={exportFile.error.message} />}
    </Modal>
  </Space>;
}

function Subscription({ targetId }: { targetId: string }) {
  const [url, setURL] = useState('');
  const status = useQuery({
    queryKey: ['subscription', targetId],
    queryFn: async () => unwrap(await ConfigService.GetSubscriptionStatus({ id: targetId })),
  });
  const change = useMutation({
    mutationFn: async (action: 'enable' | 'disable' | 'rotate' | 'reveal') => {
      if (action === 'reveal') {
        setURL(unwrap(await ConfigService.GetSubscriptionURL({ id: targetId })));
        return;
      }
      setURL('');
      if (action === 'rotate') {
        unwrap(await ConfigService.ResetSubscriptionCredential({ id: targetId }));
      } else {
        unwrap(await ConfigService.SetSubscriptionEnabled({ id: targetId, enabled: action === 'enable' }));
      }
      await status.refetch();
    },
  });
  const state = status.data?.state;
  return <Space wrap>
    {state && <Button loading={change.isPending} onClick={() => change.mutate(state === 'disabled' ? 'enable' : 'disable')}>
      {state === 'disabled' ? '启用本机订阅' : '停用本机订阅'}
    </Button>}
    {state === 'enabled' && <>
      <Button disabled={change.isPending} onClick={() => change.mutate('reveal')}>查看订阅地址</Button>
      <Popconfirm title="重置后原订阅地址立即失效" onConfirm={() => change.mutate('rotate')} okText="重置" cancelText="取消">
        <Button disabled={change.isPending}>重置地址</Button>
      </Popconfirm>
    </>}
    {state === 'unavailable' && <Alert type="warning" message="本机订阅端口不可用。" />}
    {(status.error ?? change.error) && <Alert type="error" message={(status.error ?? change.error)?.message} />}
    <Modal open={url !== ''} title="本机订阅地址" onCancel={() => setURL('')} footer={null}>
      {url && <Typography.Paragraph copyable>{url}</Typography.Paragraph>}
    </Modal>
  </Space>;
}

export function NodeConfigurations() {
  const client = useQueryClient();
  const [form] = Form.useForm<{ name: string; sources: string[] }>();
  const [editing, setEditing] = useState<Configuration>();
  const [removing, setRemoving] = useState<Configuration>();
  const configs = useQuery({ queryKey: ['configurations'], queryFn: async () => unwrap(await ConfigService.List()) });
  const sources = useQuery({
    queryKey: ['sources', 'configuration-candidates'],
    queryFn: async () => {
      let cursor = '';
      const options = [];
      do {
        const page = unwrap(await SourceService.List({ cursor, limit: 200 }));
        options.push(...(page.items ?? []).map((source) => ({ value: source.id, label: source.name })));
        cursor = page.nextCursor ?? '';
      } while (cursor);
      return options;
    },
  });
  const save = useMutation({
    mutationFn: async ({ name, sources }: { name: string; sources: string[] }) => {
      const selected = sources.map((id) => ({ kind: 'source', id }));
      if (editing) {
        const previous = editing.scope ?? [];
        const scope = previous.filter((ref) => ref.kind !== 'source' || sources.includes(ref.id));
        scope.push(...selected.filter((candidate) => !scope.some((ref) => ref.kind === 'source' && ref.id === candidate.id)));
        return unwrap(await ConfigService.Update({ definition: { ...editing, name: name.trim(), scope }, expectedRevision: editing.revision }));
      }
      return unwrap(await ConfigService.Create({ definition: {
        id: '', revision: '', name: name.trim(), scope: selected,
        routingBindings: [], dnsBindings: [], connectionPreferences: [], targets: [{ id: '', format: 'uri_base64' }],
      } }));
    },
    onSuccess: () => { setEditing(undefined); form.resetFields(); void client.invalidateQueries({ queryKey: ['configurations'] }); },
  });
  const previewRemoval = useMutation({
    mutationFn: async (config: Configuration) => unwrap(await ConfigService.PreviewDelete({ id: config.id, expectedRevision: config.revision })),
  });
  const remove = useMutation({
    mutationFn: async (token: string) => unwrap(await ConfigService.Delete({ token })),
    onSuccess: () => {
      if (editing?.id === removing?.id) { setEditing(undefined); form.resetFields(); }
      setRemoving(undefined);
      void client.invalidateQueries({ queryKey: ['configurations'] });
    },
  });
  return <section aria-labelledby="node-configurations-title">
    <Typography.Title level={2} id="node-configurations-title">节点订阅配置</Typography.Title>
    <Form form={form} layout="vertical" onFinish={(values) => save.mutate(values)}>
      <Form.Item name="name" label="配置名称" rules={[{ required: true, whitespace: true, message: '请输入配置名称' }]}>
        <Input maxLength={160} />
      </Form.Item>
      <Form.Item name="sources" label="来源" rules={[{ required: true, type: 'array', min: 1, message: '请选择来源' }]}>
        <Select mode="multiple" options={sources.data} loading={sources.isLoading} optionFilterProp="label" />
      </Form.Item>
      <Space wrap>
        <Button htmlType="submit" type="primary" loading={save.isPending}>{editing ? '保存配置' : '创建节点订阅'}</Button>
        {editing && <Button onClick={() => { setEditing(undefined); form.resetFields(); save.reset(); }}>取消编辑</Button>}
      </Space>
    </Form>
    {(save.error ?? configs.error ?? sources.error) && <Alert type="error" message={(save.error ?? configs.error ?? sources.error)?.message} />}
    {configs.data?.filter((config) => config.targets?.some((target) => target.format === 'uri_base64')).map((config) => (
      <div key={config.id}>
        <Typography.Title level={3}>{config.name}</Typography.Title>
        {config.targets?.filter((target) => target.format === 'uri_base64').map((target) => <Artifact key={target.id} target={target} />)}
        {config.targets?.every((target) => target.format === 'uri_base64') && <Space wrap>
          <Button onClick={() => {
            save.reset();
            setEditing(config);
            form.setFieldsValue({ name: config.name, sources: (config.scope ?? []).filter((ref) => ref.kind === 'source').map((ref) => ref.id) });
          }}>编辑配置</Button>
          <Button danger disabled={previewRemoval.isPending || remove.isPending} onClick={() => {
            remove.reset();
            previewRemoval.reset();
            setRemoving(config);
            previewRemoval.mutate(config);
          }}>删除配置</Button>
        </Space>}
      </div>
    ))}
    <Modal open={Boolean(removing)} title="删除节点订阅配置" okText="删除配置" cancelText="取消"
      okButtonProps={{ danger: true, disabled: !previewRemoval.data?.token || previewRemoval.isPending }}
      confirmLoading={remove.isPending} onCancel={() => setRemoving(undefined)}
      onOk={() => { if (previewRemoval.data?.token) remove.mutate(previewRemoval.data.token); }}>
      <p>删除「{removing?.name}」会永久撤销其订阅地址并移除已生成的产物。</p>
      {(previewRemoval.error ?? remove.error) && <Alert type="error" message={(previewRemoval.error ?? remove.error)?.message} />}
      {remove.error && removing && <Button onClick={() => { remove.reset(); previewRemoval.mutate(removing); }}>重新检查影响</Button>}
    </Modal>
  </section>;
}
