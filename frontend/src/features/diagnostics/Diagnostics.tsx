import { useState } from 'react';
import { Button, Descriptions, List, Select, Space, Tag, Tooltip } from 'antd';
import { useQuery } from '@tanstack/react-query';
import { DiagnosticsService, TasksService } from '../../bindings/relayloom/internal/desktop';
import type { Diagnostic } from '../../bindings/relayloom/internal/desktop/models';
import { read } from '../../shared/api';
import { StatusPill } from '../../shared/CardList';
import { useConfigurations, useResourceNames } from '../../shared/catalog';
import { diagnosticLabel, formatDiagnosticLocation } from '../../shared/presentation';
import { formats } from '../configurations/TargetDelivery';
import { DataState, ScopeTags, useWorkbench } from '../../shared/workbench';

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

/**
 * A subject's card status. Only non-normal states open the diagnostic drawer,
 * so healthy cards stay non-interactive.
 */
export function SubjectStatusPill({ text, color, subjectId, name }: {
  text: string; color?: string; subjectId: string; name: string;
}) {
  const wb = useWorkbench();
  if (color === 'success') return <StatusPill text={text} color={color} />;
  return <Tooltip title="点击查看诊断与影响">
    <span className="status-clickable" onClick={(event) => {
      event.stopPropagation();
      wb.drawer('诊断 · ' + name, <Diagnostics subjectId={subjectId} />);
    }}><StatusPill text={text} color={color} /></span>
  </Tooltip>;
}
