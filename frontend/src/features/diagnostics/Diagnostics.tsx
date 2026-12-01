import { useState } from 'react';
import { Button, Descriptions, List, Select, Space, Tag, Tooltip } from 'antd';
import { useQuery } from '@tanstack/react-query';
import { DiagnosticsService } from '../../bindings/relayloom/internal/desktop';
import type { Diagnostic } from '../../bindings/relayloom/internal/desktop/models';
import { read } from '../../shared/api';
import { StatusPill } from '../../shared/CardList';
import { useConfigurations, useMissingLabels, useResourceNames } from '../../shared/catalog';
import { t, tk } from '../../shared/i18n';
import { diagnosticLabel, formatDiagnosticLocation, missingReferenceLabel } from '../../shared/presentation';
import { formats } from '../configurations/TargetDelivery';
import { DataState, ScopeTags, useWorkbench } from '../../shared/workbench';

const severityKeys: Record<string, 'diagPage.severity.error' | 'diagPage.severity.warning'> = {
  error: 'diagPage.severity.error',
  warning: 'diagPage.severity.warning',
};

function severityLabel(value: string) {
  // Anything that is not an error was shown as a reminder before the migration.
  return t(severityKeys[value] ?? 'diagPage.severity.warning');
}

/** Server-provided text stays visible until the dictionary learns the code. */
function diagField(code: string, field: 'reason' | 'impact' | 'action', fallback: string) {
  return tk(`diag.${code}.${field}`, undefined, fallback);
}

export function useDiagnostics(subjectId?: string) {
  return useQuery({ queryKey: ['diagnostics', subjectId], queryFn: async () => (await read(DiagnosticsService.List({ subjectId }))) ?? [] });
}

export function Diagnostics({ subjectId }: { subjectId?: string }) {
  const data = useDiagnostics(subjectId);
  const [severity, setSeverity] = useState<string>();
  const wb = useWorkbench();
  const rows = data.data?.filter((item) => !severity || item.severity === severity) ?? [];
  return <div className="editor-grid">
    <Select allowClear placeholder={t('diagPage.severity.all')} aria-label={t('diagPage.severity.aria')} value={severity} onChange={setSeverity}
      style={{ minWidth: 160, maxWidth: 320 }}
      options={[{ value: 'error', label: t('diagPage.severity.error') }, { value: 'warning', label: t('diagPage.severity.warning') }]} />
    <DataState loading={data.isPending} error={data.error} empty={!rows.length} text={t('diagPage.empty')}>
      <List dataSource={rows} rowKey="id" renderItem={(item) =>
        <List.Item actions={[<Button key="detail" type="link" onClick={() => wb.drawer(t('diagPage.drawer.title'), <DiagnosticDetails item={item} />)}>{t('diagPage.action.viewImpact')}</Button>]}>
          <List.Item.Meta title={<Space><Tag color={item.severity === 'error' ? 'error' : 'warning'}>{severityLabel(item.severity)}</Tag>{diagnosticLabel(item.code)}</Space>}
            description={<DiagnosticLocation item={item} />} />
        </List.Item>} />
    </DataState>
  </div>;
}

function DiagnosticLocation({ item }: { item: Diagnostic }) {
  const names = useResourceNames();
  return <span>{diagField(item.code, 'reason', item.reason)}<br /><small className="muted">{formatDiagnosticLocation(item.fieldPath, item.subject, names)}</small></span>;
}

export function DiagnosticDetails({ item }: { item: Diagnostic }) {
  const names = useResourceNames();
  const tombstones = useMissingLabels().data;
  const configs = useConfigurations();
  const impact = useQuery({ queryKey: ['diagnostics', 'impact', item.id], queryFn: () => read(DiagnosticsService.GetImpact({ id: item.id })) });
  const targetNames = new Map<string, string>();
  for (const config of configs.data ?? []) {
    for (const target of config.targets ?? []) {
      targetNames.set(target.id, `${config.name} · ${formats[target.format] ?? target.format}`);
    }
  }
  const action = item.action?.trim() ? item.action : t('diagPage.detail.actionFallback');
  return <div className="editor-grid">
    <Descriptions column={1} items={[
      { key: 'code', label: t('diagPage.detail.diagnostic'), children: diagnosticLabel(item.code) },
      { key: 'reason', label: t('diagPage.detail.reason'), children: diagField(item.code, 'reason', item.reason) },
      { key: 'impact', label: t('diagPage.detail.impact'), children: diagField(item.code, 'impact', item.impact) },
      { key: 'action', label: t('diagPage.detail.action'), children: diagField(item.code, 'action', action) },
      { key: 'field', label: t('diagPage.detail.location'), children: formatDiagnosticLocation(item.fieldPath, item.subject, names) },
      { key: 'time', label: t('diagPage.detail.observed'), children: item.time ? new Date(item.time).toLocaleString() : t('diagPage.detail.currentDefinition') },
    ]} />
    <DataState loading={impact.isPending} error={impact.error}>
      <strong>{t('diagPage.impact.configurations')}</strong>
      <ScopeTags items={(impact.data?.configurationIds ?? []).map((id) => names.get(id) ?? missingReferenceLabel('configuration', tombstones?.get(id)))} />
      <strong>{t('diagPage.impact.targets')}</strong>
      <ScopeTags items={(impact.data?.targetIds ?? []).map((id) => targetNames.get(id) ?? missingReferenceLabel('target', tombstones?.get(id)))} />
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
  return <Tooltip title={t('diagPage.status.tooltip')}>
    <span className="status-clickable" onClick={(event) => {
      event.stopPropagation();
      wb.drawer(t('diagPage.drawer.subject', { name }), <Diagnostics subjectId={subjectId} />);
    }}><StatusPill text={text} color={color} /></span>
  </Tooltip>;
}
