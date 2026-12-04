import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState } from 'react';
import type { ReactNode } from 'react';
import { Alert, Button, Drawer, Input, Modal, Segmented, Space } from 'antd';
import { useQueryClient } from '@tanstack/react-query';
import type { QueryKey } from '@tanstack/react-query';
import { failureMessage, fieldIssueText, ServiceError } from './api';
import { leaveDecision } from './presentation';
import { invalidateScopes } from './queryKeys';
import { t } from './i18nCore';
import {
  loadPersistedIntent,
  persistNavigationIntent,
  resolveNavigationIntent,
  sameNavigationIntent,
} from './navigation';
import type { NavigationIntent, NavigationReturnTarget, PageId } from './navigation';
import { UIFoundationProvider } from '../ui/foundation/uiContext';
import type { ActiveDraft, DraftGuardBridge, ErrorFormatter } from '../ui/foundation/uiContext';
import { DataState } from '../ui/patterns/DataState';

export type { PageId, NavigationReturnTarget, NavigationIntent };

type Location = { title: string; close: () => void } | undefined;

type NavigateOptions = {
  isReturn?: boolean;
};

type Workbench = {
  guard(action: () => void): void;
  register(draft: ActiveDraft): () => void;
  drawer(title: string, content: ReactNode): void;
  closeDrawer(): void;
  locate(location: Location): void;
  location: Location;
  intent: NavigationIntent;
  isReturnNavigation: boolean;
  navigate(next: NavigationIntent, options?: NavigateOptions): void;
  navNotice?: string;
  clearNavNotice(): void;
  fallbackMissingObject(page: PageId): void;
};

const WorkbenchContext = createContext<Workbench | null>(null);

export function useWorkbench() {
  return useContext(WorkbenchContext)!;
}

const formatServiceError: ErrorFormatter = (err) => ({
  title: failureMessage(err),
  description: err instanceof ServiceError && err.problem?.fieldIssues?.length
    ? err.problem.fieldIssues.map((issue) => `${issue.path} · ${fieldIssueText(issue)}`).join(t('workbench.fieldIssueSeparator'))
    : undefined,
});

export function WorkbenchProvider({ children }: { children: ReactNode }) {
  const active = useRef<ActiveDraft[]>([]);
  const [pending, setPending] = useState<{ action: () => void; draft: ActiveDraft }>();
  const [saving, setSaving] = useState(false);
  const [drawerState, setDrawerState] = useState<{ title: string; content: ReactNode }>();
  const [location, setLocation] = useState<Location>();
  const [intent, setIntent] = useState<NavigationIntent>(() =>
    loadPersistedIntent(typeof localStorage !== 'undefined' ? localStorage : null),
  );
  const [isReturnNavigation, setIsReturnNavigation] = useState(false);
  const [navNotice, setNavNotice] = useState<string>();

  useEffect(() => {
    persistNavigationIntent(intent, typeof localStorage !== 'undefined' ? localStorage : null);
  }, [intent]);

  const guard = useCallback((action: () => void) => {
    const draft = active.current.at(-1);
    if (draft) setPending({ action, draft });
    else action();
  }, []);

  const register = useCallback((draft: ActiveDraft) => {
    active.current.push(draft);
    return () => { active.current = active.current.filter((item) => item !== draft); };
  }, []);

  const openDrawer = useCallback((title: string, content: ReactNode) => {
    setDrawerState({ title, content });
  }, []);

  const closeDrawer = useCallback(() => {
    setDrawerState(undefined);
  }, []);

  const locate = useCallback((nextLocation: Location) => {
    setLocation((current) => {
      if (current === undefined && nextLocation === undefined) return current;
      if (current && nextLocation && current.title === nextLocation.title && current.close === nextLocation.close) {
        return current;
      }
      return nextLocation;
    });
  }, []);

  const clearNavNotice = useCallback(() => {
    setNavNotice(undefined);
  }, []);

  const navigate = useCallback((next: NavigationIntent, options?: NavigateOptions) => {
    const resolved = resolveNavigationIntent(next);
    guard(() => {
      closeDrawer();
      setLocation(undefined);
      setNavNotice(undefined);
      setIsReturnNavigation(Boolean(options?.isReturn));
      setIntent((current) => (sameNavigationIntent(current, resolved) ? current : resolved));
    });
  }, [guard, closeDrawer]);

  const fallbackMissingObject = useCallback((page: PageId) => {
    setLocation(undefined);
    setIsReturnNavigation(false);
    setIntent((current) => {
      if (current.page === page && !current.objectId) return current;
      return { page };
    });
    setNavNotice(t('nav.fallback.missingObject'));
  }, []);

  const draftGuard = useMemo<DraftGuardBridge>(() => ({ guard, register }), [guard, register]);

  const methods = useMemo<Workbench>(() => ({
    guard,
    register,
    drawer: openDrawer,
    closeDrawer,
    locate,
    location,
    intent,
    isReturnNavigation,
    navigate,
    navNotice,
    clearNavNotice,
    fallbackMissingObject,
  }), [
    guard,
    register,
    openDrawer,
    closeDrawer,
    locate,
    location,
    intent,
    isReturnNavigation,
    navigate,
    navNotice,
    clearNavNotice,
    fallbackMissingObject,
  ]);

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

  return (
    <WorkbenchContext.Provider value={methods}>
      <UIFoundationProvider
        formatError={formatServiceError}
        draftGuard={draftGuard}
      >
        {children}
      </UIFoundationProvider>
      <Drawer
        title={drawerState?.title}
        open={Boolean(drawerState)}
        onClose={closeDrawer}
        size="min(460px, 100vw)"
        keyboard
        zIndex={1060}
        destroyOnHidden
      >
        {drawerState?.content}
      </Drawer>
      <Modal
        title={t('app.unsaved.title')}
        open={Boolean(pending)}
        onCancel={() => void resolve('stay')}
        zIndex={1100}
        closable={!saving}
        keyboard={!saving}
        mask={{ closable: false }}
        footer={
          <Space>
            <Button disabled={saving} onClick={() => void resolve('stay')}>{t('app.unsaved.stay')}</Button>
            <Button disabled={saving} onClick={() => void resolve('discard')}>{t('app.unsaved.discard')}</Button>
            <Button type="primary" loading={saving} onClick={() => void resolve('save')}>{t('app.unsaved.save')}</Button>
          </Space>
        }
      >
        <p>{t('app.unsaved.description')}</p>
      </Modal>
    </WorkbenchContext.Provider>
  );
}

export function useDraftGuard(dirty: boolean, save: () => Promise<boolean>, discard: () => void) {
  const workbench = useWorkbench();
  const actions = useRef({ save, discard });
  actions.current = { save, discard };
  useEffect(() => {
    if (dirty) return workbench.register({ save: () => actions.current.save(), discard: () => actions.current.discard() });
  }, [dirty, workbench.register]);
}

/**
 * Runs a mutation with busy/error handling. Pass the cache scopes the mutation
 * touches (`queryScope.*`) so only the changed domains reload; omit them only
 * for whole-workspace operations such as restore or workspace switch.
 */
export function useAction(...invalidate: QueryKey[]) {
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
      void action()
        .then(() => (invalidate.length ? invalidateScopes(query, ...invalidate) : query.invalidateQueries()))
        .catch(setError)
        .finally(() => setBusy(false));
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
  return (
    <div className="editor-grid">
      <Input.Search aria-label={t('workbench.searchResource')} placeholder={t('workbench.searchResource')} value={search} onChange={(e) => setSearch(e.target.value)} />
      {categorised && <Segmented value={category} options={pickerKinds.map((kind) => ({ value: kind.value, label: t(kind.label) }))} onChange={(value) => setCategory(String(value))} />}
      <DataState empty={!shown.length} text={t('workbench.noMatch')}>
        {shown.map((row) => (
          <div className="picker-row" key={row.key}>
            <span><strong>{row.label}</strong>{row.description && <small>{row.description}</small>}</span>
            <Button disabled={row.disabled || selected.includes(row.key)} onClick={() => { onPick(row.value); onClose(); }}>
              {selected.includes(row.key) ? t('common.chosen') : row.disabled ? t('common.unavailable') : t('common.choose')}
            </Button>
          </div>
        ))}
      </DataState>
    </div>
  );
}
