import { useMemo, useState } from 'react';
import { App, Button, Input, Select, Space, Tooltip } from 'antd';
import { ClearOutlined, CopyOutlined, RightOutlined, SwapOutlined } from '@ant-design/icons';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { WorkspaceService } from '../../bindings/relayloom/internal/desktop';
import type { ActivityLogEntry } from '../../bindings/relayloom/internal/desktop/models';
import { read } from '../../shared/api';
import { useResourceNames } from '../../shared/catalog';
import { PageHeader } from '../../shared/PageHeader';
import { formatDuration, formatLogTime, logMatches, logMatcher } from '../../shared/presentation';
import { DataState } from '../../shared/workbench';

const categories = [
  { value: 'all', label: '全部来源' },
  { value: 'source', label: '订阅来源' },
  { value: 'detection', label: '节点检测' },
  { value: 'generation', label: '配置生成' },
  { value: 'system', label: '系统' },
];

const levels = [
  { value: 'all', label: '全部级别' },
  { value: 'info', label: 'INFO' },
  { value: 'warning', label: 'WARN' },
  { value: 'error', label: 'ERROR' },
];

const categoryLabels: Record<string, string> = {
  source: '订阅来源', detection: '节点检测', generation: '配置生成', system: '系统',
};

const levelLabels: Record<string, string> = { info: '信息', warning: '警告', error: '错误' };

function entryText(entry: ActivityLogEntry, subjectName?: string) {
  const object = subjectName ?? entry.subject;
  const head = [formatLogTime(entry.time), levelLabels[entry.level] ?? entry.level,
    categoryLabels[entry.category] ?? entry.category, entry.title,
    object ? `对象：${object}` : '', entry.detail,
    entry.durationMs ? `耗时：${formatDuration(entry.durationMs)}` : '', entry.code ? `代码：${entry.code}` : '']
    .filter(Boolean).join(' | ');
  const details = (entry.items ?? []).map((item) => `  - ${item.label}：${item.value}`);
  return [head, ...details].join('\n');
}

export function ActivityLogsPage() {
  const { message } = App.useApp();
  const client = useQueryClient();
  const names = useResourceNames();
  const [category, setCategory] = useState('all');
  const [level, setLevel] = useState('all');
  const [search, setSearch] = useState('');
  const [caseSensitive, setCaseSensitive] = useState(false);
  const [regex, setRegex] = useState(false);
  const [newestFirst, setNewestFirst] = useState(true);
  const [expanded, setExpanded] = useState<string[]>([]);
  const logs = useQuery({
    queryKey: ['logs'],
    queryFn: () => read(WorkspaceService.ListLogs({})),
  });
  const matcher = logMatcher(search, { caseSensitive, regex });
  const rows = useMemo(() => {
    const filtered = (logs.data ?? []).filter((entry) => {
      if (category !== 'all' && entry.category !== category) return false;
      if (level !== 'all' && entry.level !== level) return false;
      return logMatches(entry, matcher);
    });
    return filtered.sort((left, right) => {
      const delta = new Date(left.time).getTime() - new Date(right.time).getTime();
      return newestFirst ? -delta : delta;
    });
  }, [logs.data, category, level, matcher.matches, newestFirst]);

  function toggle(id: string) {
    setExpanded((prev) => prev.includes(id) ? prev.filter((item) => item !== id) : [...prev, id]);
  }

  async function copyLogs() {
    if (!rows.length) return;
    const text = rows.map((entry) => entryText(entry, entry.subjectId ? names.get(entry.subjectId) : undefined)).join('\n');
    try {
      await navigator.clipboard.writeText(text);
      message.success('已复制当前筛选的日志。');
    } catch {
      message.error('无法写入剪贴板，请检查系统权限。');
    }
  }

  async function clearLogs() {
    try {
      await read(WorkspaceService.ClearLogs());
      await client.invalidateQueries({ queryKey: ['logs'] });
      message.success('日志视图已清空，工作区数据未受影响。');
    } catch {
      message.error('清空日志失败。');
    }
  }

  return <section className="page-grid">
    <PageHeader title="日志" description="按操作聚合 · 最近 500 条 · 已脱敏"
      actions={<Space size={6} className="log-toolbar">
        <Tooltip title={newestFirst ? '当前最新在前，点击切换' : '当前最旧在前，点击切换'}>
          <Button icon={<SwapOutlined />} onClick={() => setNewestFirst((value) => !value)}>
            {newestFirst ? '最新在前' : '最旧在前'}
          </Button>
        </Tooltip>
        <Button icon={<CopyOutlined />} onClick={() => void copyLogs()} disabled={!rows.length}>复制</Button>
        <Button icon={<ClearOutlined />} danger onClick={() => void clearLogs()} disabled={!logs.data?.length}>清空</Button>
      </Space>} />
    <div className="log-filterbar">
      <Select style={{ width: 116 }} value={category} options={categories} aria-label="按来源筛选"
        onChange={(value) => setCategory(value)} />
      <Select style={{ width: 104 }} value={level} options={levels} aria-label="按级别筛选"
        onChange={(value) => setLevel(value)} />
      <Input className="log-search" allowClear placeholder="过滤条件（搜索标题、对象、结果或代码）" aria-label="过滤日志"
        value={search} onChange={(event) => setSearch(event.target.value)}
        suffix={<span className="log-search-suffix">
          <button type="button" aria-pressed={caseSensitive} title="区分大小写"
            className={'log-toggle' + (caseSensitive ? ' active' : '')}
            onClick={() => setCaseSensitive((value) => !value)}>Aa</button>
          <button type="button" aria-pressed={regex} title="正则匹配"
            className={'log-toggle' + (regex ? ' active' : '')}
            onClick={() => setRegex((value) => !value)}>.*</button>
        </span>} />
      {matcher.invalid && <span className="log-invalid">正则表达式无效，已按普通文本匹配。</span>}
    </div>
    <DataState loading={logs.isPending} error={logs.error} empty={!rows.length}
      text={logs.data?.length ? '没有匹配的日志' : '暂无运行日志'}
      subtext={logs.data?.length ? '调整来源、级别或过滤条件后重试。' : '导入或刷新来源、检测节点以及生成配置时，系统会自动记录关键活动。'}>
      <div className="log-panel">
        {rows.map((entry) => {
          const subject = entry.subject || (entry.subjectId ? names.get(entry.subjectId) : undefined);
          const items = entry.items ?? [];
          const open = expanded.includes(entry.id);
          const expandable = items.length > 0 || Boolean(entry.code) || (entry.detail?.length ?? 0) > 64;
          return <div className={'log-entry' + (open ? ' open' : '')} key={entry.id}>
            <div className="log-line" role={expandable ? 'button' : undefined} tabIndex={expandable ? 0 : undefined}
              onClick={expandable ? () => toggle(entry.id) : undefined}
              onKeyDown={expandable ? (event) => {
                if (event.key === 'Enter' || event.key === ' ') { event.preventDefault(); toggle(entry.id); }
              } : undefined}>
              <time className="log-time">{formatLogTime(entry.time)}</time>
              <span className={'log-level ' + entry.level}>{(entry.level ?? 'info').toUpperCase()}</span>
              <span className="log-cat">{categoryLabels[entry.category] ?? entry.category}</span>
              {entry.durationMs ? <span className="log-duration">{formatDuration(entry.durationMs)}</span> : null}
              {expandable ? <RightOutlined className="log-chevron" /> : <span className="log-chevron placeholder" />}
            </div>
            <div className="log-body">
              <span className="log-body-title">{entry.title}</span>
              {subject && <span className="log-subject">{subject}</span>}
              {entry.detail && <span className="log-detail">— {entry.detail}</span>}
            </div>
            {open && <div className="log-sublist">
              {items.map((item, index) => <div className="log-subitem" key={item.label + '-' + index}>
                <span className={'log-dot ' + (item.status === 'error' ? 'danger' : item.status === 'warn' ? 'warn' : item.status === 'ok' ? 'ok' : 'muted')} />
                <span className="log-subitem-label">{item.label}</span>
                <span className="log-subitem-value">{item.value}</span>
              </div>)}
              {items.length === 0 && entry.detail && <div className="log-subitem detail">{entry.detail}</div>}
              {entry.code && <div className="log-subitem code"><code>{entry.code}</code></div>}
            </div>}
          </div>;
        })}
      </div>
    </DataState>
  </section>;
}
