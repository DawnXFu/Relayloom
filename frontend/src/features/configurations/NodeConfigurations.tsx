import { useState } from 'react';
import { Alert, Button, Form, Input, Modal, Select, Space, Typography } from 'antd';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { ConfigService, SourceService } from '../../bindings/relayloom/internal/desktop';
import type { Result } from '../../bindings/relayloom/internal/desktop/models';
import type { Target } from '../../bindings/relayloom/internal/domain/resources/models';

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
    {status.data?.diagnostics?.map((item) => <Typography.Text key={`${item.code}-${item.subjectId}`} type="secondary">{item.code}</Typography.Text>)}
    {status.error && <Alert type="error" message={status.error.message} />}
    <Button disabled={!digest} onClick={() => { exportFile.reset(); setConfirm(true); }}>导出节点订阅</Button>
    <Modal open={confirm} title="导出节点订阅" okText="选择保存位置" cancelText="取消"
      onCancel={() => setConfirm(false)} confirmLoading={exportFile.isPending}
      onOk={() => { if (digest) exportFile.mutate(digest); }}>
      <p>文件包含连接凭据。{status.data?.state === 'stale' && '此次导出使用最近一次成功生成的内容。'}</p>
      {exportFile.error && <Alert type="error" message={exportFile.error.message} />}
    </Modal>
  </Space>;
}

export function NodeConfigurations() {
  const client = useQueryClient();
  const [form] = Form.useForm<{ name: string; sources: string[] }>();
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
  const create = useMutation({
    mutationFn: async ({ name, sources }: { name: string; sources: string[] }) => unwrap(await ConfigService.Create({
      definition: {
        id: '', revision: '', name: name.trim(), scope: sources.map((id) => ({ kind: 'source', id })),
        routingBindings: [], dnsBindings: [], connectionPreferences: [], targets: [{ id: '', format: 'uri_base64' }],
      },
    })),
    onSuccess: () => { form.resetFields(); void client.invalidateQueries({ queryKey: ['configurations'] }); },
  });
  return <section aria-labelledby="node-configurations-title">
    <Typography.Title level={2} id="node-configurations-title">节点订阅配置</Typography.Title>
    <Form form={form} layout="vertical" onFinish={(values) => create.mutate(values)}>
      <Form.Item name="name" label="配置名称" rules={[{ required: true, whitespace: true, message: '请输入配置名称' }]}>
        <Input maxLength={160} />
      </Form.Item>
      <Form.Item name="sources" label="来源" rules={[{ required: true, type: 'array', min: 1, message: '请选择来源' }]}>
        <Select mode="multiple" options={sources.data} loading={sources.isLoading} optionFilterProp="label" />
      </Form.Item>
      <Button htmlType="submit" type="primary" loading={create.isPending}>创建节点订阅</Button>
    </Form>
    {(create.error ?? configs.error ?? sources.error) && <Alert type="error" message={(create.error ?? configs.error ?? sources.error)?.message} />}
    {configs.data?.filter((config) => config.targets?.some((target) => target.format === 'uri_base64')).map((config) => (
      <div key={config.id}>
        <Typography.Title level={3}>{config.name}</Typography.Title>
        {config.targets?.filter((target) => target.format === 'uri_base64').map((target) => <Artifact key={target.id} target={target} />)}
      </div>
    ))}
  </section>;
}
