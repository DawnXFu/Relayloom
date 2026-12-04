import { useMemo, useState } from 'react';
import { App, Input, Select, Space, Tooltip } from 'antd';
import { ClearOutlined, CopyOutlined, RightOutlined, SwapOutlined } from '@ant-design/icons';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { WorkspaceService } from '../../bindings/relayloom/internal/desktop';
import type { ActivityLogDetail, ActivityLogEntry } from '../../bindings/relayloom/internal/desktop/models';
import { read } from '../../shared/api';
import { useResourceNames } from '../../shared/catalog';
import { t, tk } from '../../shared/i18n';
import type { MessageKey, Params } from '../../shared/i18n';
import { formatDuration, formatLogTime, logMatches, logMatcher } from '../../shared/presentation';
import { queryKeys, queryScope } from '../../shared/queryKeys';
import { PageToolbar } from '../../ui/patterns';
import { Button } from '../../ui/primitives';
import { DenseListPage } from '../../ui/templates';

const categoryKeys: Record<string, MessageKey> = {
  all: 'log.category.all',
  source: 'log.category.source',
  detection: 'log.category.detection',
  generation: 'log.category.generation',
  system: 'log.category.system',
};

const categoryValues = ['all', 'source', 'detection', 'generation', 'system'];

const levelKeys: Record<string, MessageKey> = {
  all: 'log.level.all',
  info: 'log.level.info',
  warning: 'log.level.warning',
  error: 'log.level.error',
};

const levelValues = ['all', 'info', 'warning', 'error'];

/** One label for the filter dropdown, the row badge and the clipboard export. */
function categoryLabel(value: string) {
  const key = categoryKeys[value];
  return key ? t(key) : value;
}

function levelLabel(value: string) {
  const key = levelKeys[value];
  return key ? t(key) : value.toUpperCase();
}

/** Model params allow undefined values; the dictionary formatter does not. */
function paramsOf(params?: { [key: string]: string | undefined } | null): Params | undefined {
  if (!params) return undefined;
  const result: Params = {};
  for (const [key, value] of Object.entries(params)) {
    if (value !== undefined) result[key] = value;
  }
  return result;
}

function entryTitle(entry: ActivityLogEntry) {
  return entry.titleKey ? tk(entry.titleKey, paramsOf(entry.params), entry.title) : entry.title;
}

function entryDetail(entry: ActivityLogEntry) {
  return entry.detailKey ? tk(entry.detailKey, paramsOf(entry.params), entry.detail) : entry.detail;
}

function itemLabel(item: ActivityLogDetail) {
  return item.labelKey ? tk(item.labelKey, paramsOf(item.params), item.label) : item.label;
}

function itemValue(item: ActivityLogDetail) {
  return item.valueKey ? tk(item.valueKey, paramsOf(item.params), item.value) : item.value;
}

function entryText(entry: ActivityLogEntry, subjectName?: string) {
  const object = subjectName ?? entry.subject;
  const head = [
    formatLogTime(entry.time),
    levelLabel(entry.level),
    categoryLabel(entry.category),
    entryTitle(entry),
    object ? t('log.copy.subject', { name: object }) : '',
    entryDetail(entry),
    entry.durationMs ? t('log.copy.duration', { value: formatDuration(entry.durationMs) }) : '',
    entry.code ? t('log.copy.code', { code: entry.code }) : '',
  ].filter(Boolean).join(' | ');
  const details = (entry.items ?? []).map((item) =>
    `  - ${t('log.copy.item', { label: itemLabel(item), value: itemValue(item) })}`);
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
    queryKey: queryKeys.activityLogs(),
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

  const categoryOptions = categoryValues.map((value) => ({ value, label: t(categoryKeys[value]) }));
  const levelOptions = levelValues.map((value) => ({ value, label: t(levelKeys[value]) }));

  function toggle(id: string) {
    setExpanded((prev) => (prev.includes(id) ? prev.filter((item) => item !== id) : [...prev, id]));
  }

  async function copyLogs() {
    if (!rows.length) return;
    const text = rows.map((entry) => entryText(entry, entry.subjectId ? names.get(entry.subjectId) : undefined)).join('\n');
    try {
      await navigator.clipboard.writeText(text);
      message.success(t('log.copy.success'));
    } catch {
      message.error(t('log.copy.failed'));
    }
  }

  async function clearLogs() {
    try {
      await read(WorkspaceService.ClearLogs());
      await client.invalidateQueries({ queryKey: queryScope.logs });
      message.success(t('log.clear.success'));
    } catch {
      message.error(t('log.clear.failed'));
    }
  }

  return (
    <DenseListPage
      title={t('nav.logs')}
      description={t('log.description')}
      actions={
        <Space size={6} className="log-toolbar">
          <Tooltip title={newestFirst ? t('log.sort.newestTooltip') : t('log.sort.oldestTooltip')}>
            <Button icon={<SwapOutlined />} onClick={() => setNewestFirst((value) => !value)}>
              {newestFirst ? t('log.sort.newest') : t('log.sort.oldest')}
            </Button>
          </Tooltip>
          <Button icon={<CopyOutlined />} onClick={() => void copyLogs()} disabled={!rows.length}>
            {t('log.action.copy')}
          </Button>
          <Button variant="danger" icon={<ClearOutlined />} onClick={() => void clearLogs()} disabled={!logs.data?.length}>
            {t('log.action.clear')}
          </Button>
        </Space>
      }
      filterBar={
        <PageToolbar
          className="log-filterbar"
          left={
            <div className="log-filterbar-controls">
              <Select
                className="log-filter-cat"
                popupMatchSelectWidth={false}
                value={category}
                options={categoryOptions}
                aria-label={t('log.filter.categoryAria')}
                onChange={(value) => setCategory(value)}
              />
              <Select
                className="log-filter-level"
                popupMatchSelectWidth={false}
                value={level}
                options={levelOptions}
                aria-label={t('log.filter.levelAria')}
                onChange={(value) => setLevel(value)}
              />
              <Input
                className="log-search"
                allowClear
                placeholder={t('log.filter.placeholder')}
                aria-label={t('log.filter.aria')}
                value={search}
                onChange={(event) => setSearch(event.target.value)}
                suffix={
                  <span className="log-search-suffix">
                    <button
                      type="button"
                      aria-pressed={caseSensitive}
                      title={t('log.filter.caseSensitive')}
                      className={'log-toggle' + (caseSensitive ? ' active' : '')}
                      onClick={() => setCaseSensitive((value) => !value)}
                    >
                      Aa
                    </button>
                    <button
                      type="button"
                      aria-pressed={regex}
                      title={t('log.filter.regex')}
                      className={'log-toggle' + (regex ? ' active' : '')}
                      onClick={() => setRegex((value) => !value)}
                    >
                      .*
                    </button>
                  </span>
                }
              />
            </div>
          }
          right={matcher.invalid ? <span className="log-invalid">{t('log.filter.invalidRegex')}</span> : undefined}
        />
      }
      loading={logs.isPending}
      error={logs.error}
      empty={!rows.length}
      emptyTitle={logs.data?.length ? t('log.empty.noMatch') : t('log.empty.none')}
      emptyDescription={logs.data?.length ? t('log.empty.noMatchHint') : t('log.empty.hint')}
    >
      <div className="log-panel">
        {rows.map((entry) => {
          const subject = entry.subject || (entry.subjectId ? names.get(entry.subjectId) : undefined);
          const items = entry.items ?? [];
          const title = entryTitle(entry);
          const detail = entryDetail(entry);
          const open = expanded.includes(entry.id);
          const expandable = items.length > 0 || Boolean(entry.code) || (detail?.length ?? 0) > 64;

          return (
            <div className={'log-entry' + (open ? ' open' : '')} key={entry.id}>
              <div
                className="log-line"
                role={expandable ? 'button' : undefined}
                tabIndex={expandable ? 0 : undefined}
                aria-expanded={expandable ? open : undefined}
                onClick={expandable ? () => toggle(entry.id) : undefined}
                onKeyDown={expandable ? (event) => {
                  if (event.key === 'Enter' || event.key === ' ') {
                    event.preventDefault();
                    toggle(entry.id);
                  }
                } : undefined}
              >
                <time className="log-time">{formatLogTime(entry.time)}</time>
                <span className={'log-level ' + entry.level}>{levelLabel(entry.level || 'info')}</span>
                <span className="log-cat">{categoryLabel(entry.category)}</span>
                {entry.durationMs ? <span className="log-duration">{formatDuration(entry.durationMs)}</span> : null}
                {expandable ? <RightOutlined className="log-chevron" /> : <span className="log-chevron placeholder" />}
              </div>
              <div className="log-body">
                <span className="log-body-title">{title}</span>
                {subject && <span className="log-subject">{subject}</span>}
                {detail && <span className="log-detail">— {detail}</span>}
              </div>
              {open && (
                <div className="log-sublist">
                  {items.map((item, index) => (
                    <div className="log-subitem" key={item.label + '-' + index}>
                      <span
                        className={
                          'log-dot '
                          + (item.status === 'error'
                            ? 'danger'
                            : item.status === 'warn'
                              ? 'warn'
                              : item.status === 'ok'
                                ? 'ok'
                                : 'muted')
                        }
                      />
                      <span className="log-subitem-label">{itemLabel(item)}</span>
                      <span className="log-subitem-value">{itemValue(item)}</span>
                    </div>
                  ))}
                  {items.length === 0 && detail && <div className="log-subitem detail">{detail}</div>}
                  {entry.code && <div className="log-subitem code"><code>{entry.code}</code></div>}
                </div>
              )}
            </div>
          );
        })}
      </div>
    </DenseListPage>
  );
}
