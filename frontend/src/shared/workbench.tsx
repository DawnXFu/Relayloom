import { createContext, useContext, useEffect, useRef, useState } from 'react';
import type { ReactNode } from 'react';
import { Alert, Button, Drawer, Empty, Input, Modal, Segmented, Space, Spin, Tag, Tooltip } from 'antd';
import { ArrowDownOutlined, ArrowUpOutlined, CloseOutlined, ExclamationCircleFilled } from '@ant-design/icons';
import { useQueryClient } from '@tanstack/react-query';
import { failureMessage, fieldIssueText, ServiceError } from './api';
import { draftChanged, leaveDecision } from './presentation';
import { t } from './i18nCore';

type ActiveDraft = { save: () => Promise<boolean>; discard: () => void };
type Location = { title: string; close: () => void } | undefined;
type Workbench = {
  guard(action: () => void): void;
  register(draft: ActiveDraft): () => void;
  drawer(title: string, content: ReactNode): void;
  closeDrawer(): void;
  locate(location: Location): void;
  location: Location;
};

const WorkbenchContext = createContext<Workbench | null>(null);

export function useWorkbench() {
  return useContext(WorkbenchContext)!;
}

export function WorkbenchProvider({ children }: { children: ReactNode }) {
  const active = useRef<ActiveDraft[]>([]);
  const [pending, setPending] = useState<{ action: () => void; draft: ActiveDraft }>();
  const [saving, setSaving] = useState(false);
  const [drawer, setDrawer] = useState<{ title: string; content: ReactNode }>();
  const [location, locate] = useState<Location>();
  const methods: Workbench = {
    guard(action) {
      const draft = active.current.at(-1);
      if (draft) setPending({ action, draft });
      else action();
    },
    register(draft) {
      active.current.push(draft);
      return () => { active.current = active.current.filter((item) => item !== draft); };
    },
    drawer(title, content) { setDrawer({ title, content }); },
    closeDrawer() { setDrawer(undefined); },
    locate,
    location,
  };
  async function resolve(choice: 'save' | 'discard' | 'stay') {
    if (!pending || saving) return;
    let saved = false;
    if (choice === 'save') {
      setSaving(true);
      try {
        saved = await pending.draft.save();
      } finally {
        setSaving(false);
      }
    }
    if (choice === 'discard') pending.draft.discard();
    const { action } = pending;
    setPending(undefined);
    if (leaveDecision(choice, saved)) action();
  }
  return <WorkbenchContext.Provider value={methods}>
    {children}
    <Drawer title={drawer?.title} open={Boolean(drawer)} onClose={methods.closeDrawer} size="min(460px, 100vw)"
      keyboard zIndex={1060} destroyOnHidden>
      {drawer?.content}
    </Drawer>
    <Modal title={t('app.unsaved.title')} open={Boolean(pending)} onCancel={() => void resolve('stay')} zIndex={1100}
      closable={!saving} keyboard={!saving} mask={{ closable: false }}
      footer={<Space><Button disabled={saving} onClick={() => void resolve('stay')}>{t('app.unsaved.stay')}</Button>
        <Button disabled={saving} onClick={() => void resolve('discard')}>{t('app.unsaved.discard')}</Button>
        <Button type="primary" loading={saving} onClick={() => void resolve('save')}>{t('app.unsaved.save')}</Button></Space>}>
      <p>{t('app.unsaved.description')}</p>
    </Modal>
  </WorkbenchContext.Provider>;
}

export function useDraftGuard(dirty: boolean, save: () => Promise<boolean>, discard: () => void) {
  const workbench = useWorkbench();
  const actions = useRef({ save, discard });
  actions.current = { save, discard };
  useEffect(() => {
    if (dirty) return workbench.register({ save: () => actions.current.save(), discard: () => actions.current.discard() });
    // Keep registration stable while reading new callbacks through the ref.
  }, [dirty]);
}

export function DetailModal<T>({ title, initial, save, close, okText = t('common.save'), children }: {
  title: string; initial: T; save: (value: T) => Promise<void>; close: () => void; okText?: string;
  children: (value: T, update: (value: T) => void) => ReactNode;
}) {
  const [value, setValue] = useState(initial);
  const [error, setError] = useState<unknown>();
  const [busy, setBusy] = useState(false);
  const wb = useWorkbench();
  const dirty = draftChanged(initial, value);
  async function commit() {
    if (busy) return false;
    setError(undefined);
    setBusy(true);
    try {
      await save(value);
      close();
      return true;
    } catch (err) {
      setError(err);
      return false;
    } finally {
      setBusy(false);
    }
  }
  useDraftGuard(dirty, commit, close);
  return <Modal title={title} open centered width={920} okText={okText} cancelText={t('common.cancel')} confirmLoading={busy}
    mask={{ closable: false }} onOk={() => void commit()} onCancel={() => { if (!busy) wb.guard(close); }}
    styles={{ body: { maxHeight: 'min(64vh, 640px)', overflowY: 'auto', paddingInlineEnd: 6 } }}>
    <div className="editor-grid">
      {error != null && <Alert showIcon type="error" title={failureMessage(error)}
        description={error instanceof ServiceError && error.problem?.fieldIssues?.map((issue) => `${issue.path} · ${fieldIssueText(issue)}`).join(t('workbench.fieldIssueSeparator'))} />}
      {children(value, setValue)}
    </div>
  </Modal>;
}

export type ConfirmCard = {
  /** Short action title, e.g. "删除来源". */
  title: string;
  /** The object the action applies to; rendered in a highlighted bar. */
  subject?: ReactNode;
  /** What happens and what is kept. */
  description?: ReactNode;
  /** Structured summary of affected objects (groups, configurations, ...). */
  detail?: ReactNode;
  confirmText?: string;
  tone?: 'danger' | 'warning';
  onConfirm: () => Promise<void>;
};

/**
 * Centred confirmation card for destructive actions. Replaces the side drawer
 * so the decision reads as a focused dialog. Esc closes unless a save is in
 * flight, and the confirm button guards against double submits.
 */
export function ConfirmCardModal({ card, close }: { card?: ConfirmCard; close: () => void }) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>();
  useEffect(() => { setError(undefined); }, [card]);
  async function confirm() {
    if (!card || busy) return;
    setBusy(true);
    setError(undefined);
    try {
      await card.onConfirm();
      close();
    } catch (err) {
      setError(err);
    } finally {
      setBusy(false);
    }
  }
  const tone = card?.tone ?? 'danger';
  return <Modal open={Boolean(card)} centered width={460} destroyOnHidden keyboard={!busy}
    mask={{ closable: false }} onCancel={() => { if (!busy) close(); }}
    title={<span className="confirm-title">
      <ExclamationCircleFilled className={'confirm-icon ' + tone} />
      {card?.title}
    </span>}
    footer={<Space>
      <Button disabled={busy} onClick={close}>{t('common.cancel')}</Button>
      <Button danger={tone === 'danger'} type="primary" loading={busy} onClick={() => void confirm()}>
        {card?.confirmText ?? (tone === 'danger' ? t('common.confirmDelete') : t('common.confirm'))}
      </Button>
    </Space>}>
    <div className="confirm-card">
      {error != null && <Alert showIcon type="error" title={failureMessage(error)} />}
      {card?.subject != null && <div className="confirm-subject">{card.subject}</div>}
      {card?.description != null && <div className="confirm-desc">{card.description}</div>}
      {card?.detail != null && <div className="confirm-detail">{card.detail}</div>}
    </div>
  </Modal>;
}

export function Field({ label, children }: { label: string; children: ReactNode }) {
  return <label className="field"><span>{label}</span>{children}</label>;
}

export function DataState({ error, loading, empty, text, subtext, action, children }: {
  error?: unknown; loading?: boolean; empty?: boolean; text?: string; subtext?: string; action?: ReactNode; children: ReactNode;
}) {
  if (error) return <Alert showIcon type="error" title={failureMessage(error)} />;
  if (loading) return <div className="feedback"><Spin aria-label={t('app.loading')} /></div>;
  if (empty) return <div className="empty-state">
    <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description={null} />
    <div className="empty-state-title">{text || t('app.empty')}</div>
    {subtext && <div className="empty-state-subtext">{subtext}</div>}
    {action && <div className="empty-state-action">{action}</div>}
  </div>;
  return <>{children}</>;
}

export function useAction() {
  const query = useQueryClient();
  const [error, setError] = useState<unknown>();
  const [busy, setBusy] = useState(false);
  return {
    busy,
    notice: error != null && <Alert showIcon type="error" title={failureMessage(error)} closable onClose={() => setError(undefined)} />,
    run: (action: () => Promise<void>) => {
      if (busy) return;
      setError(undefined);
      setBusy(true);
      void action().then(() => query.invalidateQueries()).catch(setError).finally(() => setBusy(false));
    },
  };
}

export type PickOption<T> = { key: string; value: T; label: string; description?: string; kind?: string; disabled?: boolean };

const pickerKinds = [
  { value: 'all', label: 'common.all' }, { value: 'source', label: 'workbench.pick.source' },
  { value: 'node', label: 'workbench.pick.node' }, { value: 'group', label: 'workbench.pick.group' },
  { value: 'builtin', label: 'workbench.pick.builtin' },
] as const;

export function ResourcePicker<T>({ options, selected, onPick, onClose }: {
  options: PickOption<T>[]; selected: string[]; onPick: (value: T) => void; onClose: () => void;
}) {
  const [search, setSearch] = useState('');
  const [category, setCategory] = useState('all');
  const categorised = options.some((row) => row.kind);
  const shown = options.filter((row) => (category === 'all' || row.kind === category) &&
    (!search || (row.label + ' ' + (row.description ?? '')).toLocaleLowerCase().includes(search.toLocaleLowerCase())));
  return <div className="editor-grid">
    <Input.Search aria-label={t('workbench.searchResource')} placeholder={t('workbench.searchResource')} value={search} onChange={(e) => setSearch(e.target.value)} />
    {categorised && <Segmented value={category} options={pickerKinds.map((kind) => ({ value: kind.value, label: t(kind.label) }))} onChange={(value) => setCategory(String(value))} />}
    <DataState empty={!shown.length} text={t('workbench.noMatch')}>
      {shown.map((row) => <div className="picker-row" key={row.key}>
        <span><strong>{row.label}</strong>{row.description && <small>{row.description}</small>}</span>
        <Button disabled={row.disabled || selected.includes(row.key)} onClick={() => { onPick(row.value); onClose(); }}>
          {selected.includes(row.key) ? t('common.chosen') : row.disabled ? t('common.unavailable') : t('common.choose')}
        </Button>
      </div>)}
    </DataState>
  </div>;
}

export function Reorder({ index, count, move, remove }: { index: number; count: number; move: (to: number) => void; remove?: () => void }) {
  return <Space size={4}>
    <Tooltip title={t('common.moveUp')}><Button size="small" aria-label={t('common.moveUp')} icon={<ArrowUpOutlined />} disabled={index === 0} onClick={() => move(index - 1)} /></Tooltip>
    <Tooltip title={t('common.moveDown')}><Button size="small" aria-label={t('common.moveDown')} icon={<ArrowDownOutlined />} disabled={index >= count - 1} onClick={() => move(index + 1)} /></Tooltip>
    {remove && <Tooltip title={t('common.remove')}><Button size="small" aria-label={t('common.remove')} icon={<CloseOutlined />} onClick={remove} /></Tooltip>}
  </Space>;
}

export function moved<T>(values: T[], from: number, to: number): T[] {
  const next = [...values];
  next.splice(to, 0, ...next.splice(from, 1));
  return next;
}

export function ScopeTags({ items }: { items: string[] }) {
  return items.length ? <Space wrap>{items.map((value) => <Tag key={value}>{value}</Tag>)}</Space> : <span className="muted">{t('common.none')}</span>;
}
