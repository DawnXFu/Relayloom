import { useState } from 'react';
import { Button, Descriptions, List, Select, Space, Tag, Typography } from 'antd';
import { useQuery } from '@tanstack/react-query';
import { DiagnosticsService, TasksService } from '../../bindings/relayloom/internal/desktop';
import type { Diagnostic } from '../../bindings/relayloom/internal/desktop/models';
import { read } from '../../shared/api';
import { useConfigurations, useResourceNames } from '../../shared/catalog';
import { diagnosticLabel, formatDiagnosticLocation } from '../../shared/presentation';
import { formats } from '../configurations/TargetDelivery';
import { DataState, ScopeTags, useAction, useWorkbench } from '../../shared/workbench';

export function useDiagnostics(subjectId?: string) {
  return useQuery({ queryKey: ['diagnostics', subjectId], queryFn: async () => (await read(DiagnosticsService.List({ subjectId }))) ?? [] });
}

export function useTasks() {
  return useQuery({ queryKey: ['tasks'], queryFn: async () => (await read(TasksService.List({ limit: 75 }))) ?? [] });
}

export function Diagnostics({ subjectId }: { subjectId?: string }) {
  const data = useDiagnostics(subjectId);
  const [severity, setSeverity] = useState<string>();
  const wb = useWorkbench();
  const rows = data.data?.filter((item) => !severity || item.severity === severity) ?? [];
  return <div className="editor-grid">
    <Select allowClear placeholder="全部级别" aria-label="诊断级别" value={severity} onChange={setSeverity}
      options={[{ value: 'error', label: '错误' }, { value: 'warning', label: '提醒' }]} />
    <DataState loading={data.isPending} error={data.error} empty={!rows.length} text="暂无诊断">
      <List dataSource={rows} rowKey="id" renderItem={(item) =>
        <List.Item actions={[<Button key="detail" type="link" onClick={() => wb.drawer('诊断详情', <DiagnosticDetails item={item} />)}>查看影响</Button>]}>
          <List.Item.Meta title={<Space><Tag color={item.severity === 'error' ? 'error' : 'warning'}>{item.severity === 'error' ? '错误' : '提醒'}</Tag>{diagnosticLabel(item.code)}</Space>}
            description={<DiagnosticLocation item={item} />} />
        </List.Item>} />
    </DataState>
  </div>;
}

function DiagnosticLocation({ item }: { item: Diagnostic }) {
  const names = useResourceNames();
  return <span>{item.reason}<br /><small className="muted">{formatDiagnosticLocation(item.fieldPath, item.subject, names)}</small></span>;
}

export function DiagnosticDetails({ item }: { item: Diagnostic }) {
  const names = useResourceNames();
  const configs = useConfigurations();
  const impact = useQuery({ queryKey: ['diagnostics', 'impact', item.id], queryFn: () => read(DiagnosticsService.GetImpact({ id: item.id })) });
  const targetNames = new Map<string, string>();
  for (const config of configs.data ?? []) {
    for (const target of config.targets ?? []) {
      targetNames.set(target.id, `${config.name} · ${formats[target.format] ?? target.format}`);
    }
  }
  return <div className="editor-grid">
    <Descriptions column={1} items={[
      { key: 'code', label: '诊断', children: diagnosticLabel(item.code) },
      { key: 'reason', label: '原因', children: item.reason },
      { key: 'impact', label: '影响', children: item.impact },
      { key: 'action', label: '处理建议', children: item.action || '修正关联资源后重试。' },
      { key: 'field', label: '位置', children: formatDiagnosticLocation(item.fieldPath, item.subject, names) },
      { key: 'time', label: '最近观察', children: item.time ? new Date(item.time).toLocaleString() : '当前定义' },
    ]} />
    <DataState loading={impact.isPending} error={impact.error}>
      <strong>关联配置</strong>
      <ScopeTags items={(impact.data?.configurationIds ?? []).map((id) => names.get(id) ?? id)} />
      <strong>受影响目标</strong>
      <ScopeTags items={(impact.data?.targetIds ?? []).map((id) => targetNames.get(id) ?? id)} />
    </DataState>
  </div>;
}

const taskStatuses: Record<string, string> = {
  queued: '排队中', running: '检测中', succeeded: '已完成', failed: '失败', cancelled: '已取消', interrupted: '已中断',
};

export function TasksPanel() {
  const tasks = useTasks();
  const action = useAction();
  return <div className="editor-grid">
    {action.notice}
    <Space><Button loading={action.busy} onClick={() => action.run(async () => { await read(TasksService.StartDetection({ scope: 'all', requestId: crypto.randomUUID() })); })}>检测全部节点</Button></Space>
    <DataState loading={tasks.isPending} error={tasks.error} empty={!tasks.data?.length} text="暂无检测任务">
      <List dataSource={tasks.data} rowKey="id" renderItem={(item) => <List.Item actions={[
        ['queued', 'running'].includes(item.state)
          ? <Button key="cancel" size="small" onClick={() => action.run(async () => { await read(TasksService.Cancel({ id: item.id })); })}>取消</Button>
          : ['failed', 'cancelled', 'interrupted'].includes(item.state)
            ? <Button key="retry" size="small" onClick={() => action.run(async () => { await read(TasksService.RetryEligibleTask({ id: item.id, requestId: crypto.randomUUID() })); })}>重试</Button> : null,
      ]}>
        <List.Item.Meta title={<Space><Typography.Text>连接检测</Typography.Text><Tag>{taskStatuses[item.state] ?? item.state}</Tag><span>{item.progress}/{item.total}</span></Space>}
          description={item.reason && diagnosticLabel(item.reason)} />
      </List.Item>} />
    </DataState>
  </div>;
}
