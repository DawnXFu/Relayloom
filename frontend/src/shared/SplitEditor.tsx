import { useState } from 'react';
import type { ReactNode } from 'react';
import { Alert, Button, Input, Modal, Segmented, Tooltip } from 'antd';
import {
  DeleteOutlined, HolderOutlined, PlusOutlined, VerticalAlignTopOutlined,
} from '@ant-design/icons';
import { failureMessage, ServiceError } from './api';
import { IconButton, Pill } from '../ui/primitives';
import { t } from './i18nCore';
import { useDraftGuard, useWorkbench } from './workbench';

/** A row shown in a candidate pane. Mirrors PickOption's shape without its generic value. */
export type PaneOption = {
  key: string;
  label: string;
  description?: string;
  kind?: string;
  disabled?: boolean;
};

// ---------------------------------------------------------------------------
// SplitEditorModal
// ---------------------------------------------------------------------------

export type SplitJson<T> = {
  /** Format the current visual state as the canonical, human-readable JSON document. */
  serialize: () => string;
  /** Parse + validate raw text. Throws a user-facing Error when invalid. */
  parse: (text: string) => T;
  /** Apply a validated document back into visual state. */
  apply: (value: T) => void;
  hint?: ReactNode;
  notice?: ReactNode;
};

function messageOf(error: unknown) {
  return error instanceof Error ? error.message : String(error);
}

function localMessage(error: unknown) {
  return error instanceof ServiceError ? failureMessage(error) : messageOf(error);
}

export function SplitEditorModal<T>({
  title, onClose, onSave, dirty, saving, error, headerBar, left, right, json,
}: {
  title: string;
  onClose: () => void;
  onSave: (override?: T) => Promise<boolean | void>;
  dirty: boolean;
  saving?: boolean;
  error?: unknown;
  headerBar?: ReactNode;
  left: ReactNode;
  right: ReactNode;
  json?: SplitJson<T>;
}) {
  const wb = useWorkbench();
  const [mode, setMode] = useState<'visual' | 'json'>('visual');
  const [text, setText] = useState('');
  const [parseError, setParseError] = useState<string>();
  const [localError, setLocalError] = useState<unknown>();
  const [busy, setBusy] = useState(false);
  const initialJson = json ? json.serialize() : '';
  const jsonDirty = Boolean(json) && mode === 'json' && text !== initialJson;
  const pending = dirty || jsonDirty;

  function enterJson() {
    if (!json) return;
    setText(json.serialize());
    setParseError(undefined);
    setMode('json');
  }
  function leaveJson() {
    if (!json) return;
    try {
      json.apply(json.parse(text));
      setParseError(undefined);
      setMode('visual');
    } catch (err) {
      setParseError(messageOf(err));
    }
  }
  async function commit(override?: T): Promise<boolean> {
    if (busy) return false;
    setLocalError(undefined);
    setBusy(true);
    try {
      const result = await onSave(override);
      return result !== false;
    } catch (err) {
      setLocalError(err);
      return false;
    } finally {
      setBusy(false);
    }
  }
  async function save(): Promise<boolean> {
    if (json && mode === 'json') {
      let parsed: T;
      try {
        parsed = json.parse(text);
      } catch (err) {
        setParseError(messageOf(err));
        return false;
      }
      setParseError(undefined);
      json.apply(parsed);
      if (!(await commit(parsed))) return false;
    } else if (!(await commit())) {
      return false;
    }
    onClose();
    return true;
  }
  useDraftGuard(pending, save, onClose);

  const busyNow = busy || saving;
  return <Modal open centered width="min(1060px, 92vw)" mask={{ closable: false }} destroyOnHidden
    title={<div className="split-editor-heading">
      <span>{title}</span>
      {json && <Button type="primary" onClick={() => (mode === 'visual' ? enterJson() : leaveJson())}>
        {mode === 'visual' ? t('common.advanced') : t('common.visual')}
      </Button>}
    </div>}
    onCancel={() => { if (!busyNow) wb.guard(onClose); }}
    okText={t('common.save')} cancelText={t('common.cancel')} confirmLoading={busyNow}
    onOk={() => void save()}
    styles={{ body: { padding: 16, paddingTop: 12 } }}>
    <div className="split-editor-body">
      {headerBar && <div className="split-editor-headerbar">{headerBar}</div>}
      {(error ?? localError) != null && <Alert showIcon type="error"
        title={localError != null ? localMessage(localError) : failureMessage(error)} />}
      {mode === 'json' && json
        ? <div className="split-editor-json">
          {json.notice}
          <div className="split-json-toolbar">
            <span className="split-json-hint">{json.hint}</span>
            <Button size="small" onClick={() => {
              try {
                setText(JSON.stringify(JSON.parse(text), null, 2));
                setParseError(undefined);
              } catch (err) {
                setParseError(messageOf(err));
              }
            }}>{t('common.formatJson')}</Button>
          </div>
          {parseError && <Alert showIcon type="error" title={parseError} closable onClose={() => setParseError(undefined)} />}
          <Input.TextArea className="split-json-text" value={text} spellCheck={false}
            style={{ fontFamily: "Consolas, 'Cascadia Code', monospace", resize: 'none', flex: 1 }}
            onChange={(event) => { setText(event.target.value); setParseError(undefined); }} />
        </div>
        : <div className="split-editor-panes">
          <div className="split-pane left">{left}</div>
          <div className="split-pane right">{right}</div>
        </div>}
    </div>
  </Modal>;
}

// ---------------------------------------------------------------------------
// SortableCardList
// ---------------------------------------------------------------------------

export function SortableCardList<T>({
  items, keyOf, renderCard, onReorder, onDelete, onSelect, showMoveTop, highlightKeys, highlightKey,
  filterText, searchPlaceholder = t('common.filterPlaceholder'), emptyText = t('common.noContent'), pinnedFooter, extraActions,
}: {
  items: T[];
  keyOf: (item: T, index: number) => string | number;
  renderCard: (item: T, index: number) => ReactNode;
  onReorder?: (from: number, to: number) => void;
  onDelete?: (item: T, index: number) => void;
  onSelect?: (item: T, index: number) => void;
  showMoveTop?: boolean;
  highlightKeys?: Array<string | number>;
  highlightKey?: string | number | null;
  filterText?: (item: T) => string;
  searchPlaceholder?: string;
  emptyText?: ReactNode;
  pinnedFooter?: ReactNode;
  extraActions?: (item: T, index: number) => ReactNode;
}) {
  const [search, setSearch] = useState('');
  const [dragFrom, setDragFrom] = useState<number>();
  const [drop, setDrop] = useState<{ index: number; after: boolean }>();
  const query = search.trim().toLocaleLowerCase();
  const filterActive = Boolean(query);
  const matched = items.map((item, index) => ({ item, index }))
    .filter(({ item }) => !filterActive || (filterText?.(item) ?? '').toLocaleLowerCase().includes(query));
  const dragEnabled = Boolean(onReorder) && !filterActive;
  const highlights = new Set<string | number>(highlightKeys ?? []);
  if (highlightKey != null) highlights.add(highlightKey);

  function dropTarget(from: number, index: number, after: boolean) {
    const insert = after ? index + 1 : index;
    let to = from < insert ? insert - 1 : insert;
    to = Math.max(0, Math.min(items.length - 1, to));
    return to;
  }
  function endDrag() {
    setDragFrom(undefined);
    setDrop(undefined);
  }

  return <div className="sortable-list">
    <div className="sortable-filter">
      <Input.Search aria-label={searchPlaceholder} placeholder={searchPlaceholder} allowClear
        value={search} onChange={(event) => setSearch(event.target.value)} />
      <span className="muted">{filterActive
        ? t('common.totalMatched', { total: items.length, matched: matched.length })
        : t('common.total', { count: items.length })}</span>
    </div>
    {filterActive && onReorder && <div className="sortable-hint">{t('common.clearFilterToSort')}</div>}
    <div className="sortable-scroll">
      {!items.length ? <div className="sortable-empty">{emptyText}</div>
        : !matched.length ? <div className="sortable-empty">{t('common.noMatches')}</div>
        : matched.map(({ item, index }) => {
          const key = keyOf(item, index);
          const classes = ['sortable-card'];
          if (onSelect) classes.push('clickable');
          if (highlights.has(key)) classes.push('highlight');
          if (drop && drop.index === index && dragFrom !== index) classes.push(drop.after ? 'drop-after' : 'drop-before');
          return <div key={key} className={classes.join(' ')} draggable={dragEnabled}
            onClick={() => onSelect?.(item, index)}
            onDragStart={(event) => {
              if (!dragEnabled) return;
              event.dataTransfer.effectAllowed = 'move';
              event.dataTransfer.setData('text/plain', String(index));
              setDragFrom(index);
            }}
            onDragOver={(event) => {
              if (!dragEnabled || dragFrom == null) return;
              event.preventDefault();
              event.dataTransfer.dropEffect = 'move';
              const rect = event.currentTarget.getBoundingClientRect();
              setDrop({ index, after: event.clientY > rect.top + rect.height / 2 });
            }}
            onDrop={(event) => {
              if (!dragEnabled || dragFrom == null || !drop) return;
              event.preventDefault();
              const to = dropTarget(dragFrom, drop.index, drop.after);
              if (to !== dragFrom) onReorder?.(dragFrom, to);
              endDrag();
            }}
            onDragEnd={endDrag}>
            {onReorder && <Tooltip title={dragEnabled ? t('common.dragToSort') : t('common.clearFilterToSort')}>
              <span className={'drag-handle' + (dragEnabled ? '' : ' disabled')}><HolderOutlined /></span>
            </Tooltip>}
            <div className="sortable-card-main">{renderCard(item, index)}</div>
            <div className="sortable-card-actions" onClick={(event) => event.stopPropagation()}>
              {extraActions?.(item, index)}
              {showMoveTop && onReorder && index > 0 && <IconButton title={t('common.moveTop')} icon={<VerticalAlignTopOutlined />} onClick={() => onReorder(index, 0)} />}
              {onDelete && <IconButton title={t('common.delete')} danger icon={<DeleteOutlined />} onClick={() => onDelete(item, index)} />}
            </div>
          </div>;
        })}
    </div>
    {pinnedFooter && <div className="sortable-footer">{pinnedFooter}</div>}
  </div>;
}

// ---------------------------------------------------------------------------
// CandidatePane
// ---------------------------------------------------------------------------

export function CandidatePane({
  options, selectedKeys, onAdd, categories, searchPlaceholder = t('common.searchResource'), emptyText = t('common.noMatchingResource'),
}: {
  options: PaneOption[];
  selectedKeys: string[];
  onAdd: (option: PaneOption, position: 'prepend' | 'append') => void;
  categories?: { value: string; label: string }[];
  searchPlaceholder?: string;
  emptyText?: string;
}) {
  const [search, setSearch] = useState('');
  const [category, setCategory] = useState('all');
  const selected = new Set(selectedKeys);
  const query = search.trim().toLocaleLowerCase();
  const shown = options.filter((option) => (category === 'all' || option.kind === category) &&
    (!query || (option.label + ' ' + (option.description ?? '')).toLocaleLowerCase().includes(query)));
  return <div className="candidate-pane">
    <Input.Search aria-label={searchPlaceholder} placeholder={searchPlaceholder} allowClear
      value={search} onChange={(event) => setSearch(event.target.value)} />
    {categories?.length ? <Segmented value={category} options={[{ value: 'all', label: t('common.all') }, ...categories]}
      onChange={(value) => setCategory(String(value))} /> : null}
    <div className="candidate-scroll">
      {!shown.length ? <div className="sortable-empty">{emptyText}</div>
        : shown.map((option) => {
          const added = selected.has(option.key);
          return <div className={'candidate-card' + (added ? ' added' : '')} key={option.key}
            role="button" tabIndex={0}
            onClick={() => { if (!added && !option.disabled) onAdd(option, 'append'); }}
            onKeyDown={(event) => {
              if ((event.key === 'Enter' || event.key === ' ') && !added && !option.disabled) {
                event.preventDefault();
                onAdd(option, 'append');
              }
            }}>
            <div className="candidate-main">
              <div className="candidate-label">{option.label}</div>
              {option.description && <div className="candidate-desc">{option.description}</div>}
            </div>
            {added ? <Pill tone="success">{t('common.added')}</Pill>
              : option.disabled ? <Pill tone="muted">{t('common.notReferenceable')}</Pill>
              : <div className="candidate-quick" onClick={(event) => event.stopPropagation()}>
                <Tooltip title={t('common.addToFront')}><Button size="small" type="text" aria-label={t('common.addToFront')} icon={<VerticalAlignTopOutlined />}
                  onClick={() => onAdd(option, 'prepend')} /></Tooltip>
                <Tooltip title={t('common.add')}><Button size="small" type="text" aria-label={t('common.add')} icon={<PlusOutlined />}
                  onClick={() => onAdd(option, 'append')} /></Tooltip>
              </div>}
          </div>;
        })}
    </div>
  </div>;
}

export function proxyCategories() {
  return [
    { value: 'source', label: t('common.pickKind.source') }, { value: 'node', label: t('common.pickKind.node') },
    { value: 'group', label: t('common.pickKind.group') }, { value: 'builtin', label: t('common.pickKind.builtin') },
  ];
}
