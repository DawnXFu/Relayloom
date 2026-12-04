import { t } from './i18nCore.ts';
import type { MessageKey } from './i18nCore.ts';

/** Typed top-level navigation identifiers defined by Relayloom 0040. */
export type PageId =
  | 'configurations'
  | 'sources'
  | 'groups'
  | 'rulesets'
  | 'routing'
  | 'dns'
  | 'logs'
  | 'settings';

export type NavigationReturnTarget = {
  page: PageId;
  objectId?: string;
  configScopeId?: string;
  section?: string;
};

export type NavigationIntent = {
  page: PageId;
  objectId?: string;
  configScopeId?: string;
  returnTo?: NavigationReturnTarget;
};

export type NavGroupId = 'workbench' | 'resources' | 'policies' | 'system';

export type NavPageDefinition = {
  id: PageId;
  group: NavGroupId;
  groupTitleKey: MessageKey;
  titleKey: MessageKey;
};

export const NAV_DEFINITIONS: readonly NavPageDefinition[] = [
  { id: 'configurations', group: 'workbench', groupTitleKey: 'nav.group.workbench', titleKey: 'nav.configurations' },
  { id: 'sources', group: 'resources', groupTitleKey: 'nav.group.resources', titleKey: 'nav.sources' },
  { id: 'groups', group: 'resources', groupTitleKey: 'nav.group.resources', titleKey: 'nav.groups' },
  { id: 'rulesets', group: 'resources', groupTitleKey: 'nav.group.resources', titleKey: 'nav.rules' },
  { id: 'routing', group: 'policies', groupTitleKey: 'nav.group.policies', titleKey: 'nav.routing' },
  { id: 'dns', group: 'policies', groupTitleKey: 'nav.group.policies', titleKey: 'nav.dns' },
  { id: 'logs', group: 'system', groupTitleKey: 'nav.group.system', titleKey: 'nav.logs' },
  { id: 'settings', group: 'system', groupTitleKey: 'nav.group.system', titleKey: 'nav.settings' },
] as const;

const PAGE_SET = new Set<string>(NAV_DEFINITIONS.map((item) => item.id));

export const NAV_STORAGE_PAGE_KEY = 'relayloom.nav.page';
export const NAV_STORAGE_OBJECT_KEY = 'relayloom.nav.objectId';
const LEGACY_PAGE_KEY = 'relayloom.page';
const LEGACY_CONFIG_OPENED_KEY = 'relayloom.config.opened';

export function isPageId(value: unknown): value is PageId {
  return typeof value === 'string' && PAGE_SET.has(value);
}

export function navDefinitionFor(page: PageId): NavPageDefinition {
  return NAV_DEFINITIONS.find((item) => item.id === page) ?? NAV_DEFINITIONS[0];
}

export function pageTitleKey(page: PageId): MessageKey {
  return navDefinitionFor(page).titleKey;
}

/** Creates a clean top-level intent that drops stale detail or returnTo context. */
export function topLevelIntent(page: PageId): NavigationIntent {
  return { page };
}

function cleanId(value?: string): string | undefined {
  const trimmed = value?.trim();
  return trimmed ? trimmed : undefined;
}

/** Normalizes a NavigationIntent and removes self-referential return targets. */
export function resolveNavigationIntent(next: NavigationIntent): NavigationIntent {
  const page: PageId = isPageId(next.page) ? next.page : 'configurations';
  const objectId = cleanId(next.objectId);
  const configScopeId = cleanId(next.configScopeId);
  let returnTo: NavigationReturnTarget | undefined;
  if (next.returnTo && isPageId(next.returnTo.page)) {
    const returnObj = cleanId(next.returnTo.objectId);
    const returnScope = cleanId(next.returnTo.configScopeId);
    const returnSection = cleanId(next.returnTo.section);
    const sameTarget = next.returnTo.page === page && returnObj === objectId;
    if (!sameTarget) {
      returnTo = {
        page: next.returnTo.page,
        ...(returnObj ? { objectId: returnObj } : {}),
        ...(returnScope ? { configScopeId: returnScope } : {}),
        ...(returnSection ? { section: returnSection } : {}),
      };
    }
  }
  return {
    page,
    ...(objectId ? { objectId } : {}),
    ...(configScopeId ? { configScopeId } : {}),
    ...(returnTo ? { returnTo } : {}),
  };
}

export function sameNavigationIntent(a: NavigationIntent, b: NavigationIntent): boolean {
  return a.page === b.page
    && a.objectId === b.objectId
    && a.configScopeId === b.configScopeId
    && a.returnTo?.page === b.returnTo?.page
    && a.returnTo?.objectId === b.returnTo?.objectId
    && a.returnTo?.configScopeId === b.returnTo?.configScopeId
    && a.returnTo?.section === b.returnTo?.section;
}

export function scrollKeyForIntent(intent: Pick<NavigationIntent, 'page' | 'objectId'>): string {
  return `${intent.page}:${intent.objectId ?? ''}`;
}

/**
 * Scroll restoration only applies when returning to the same `(page, objectId)` context
 * (e.g. via `returnTo` or back-to-directory). Opening a new object always resets to top.
 */
export function shouldRestoreScroll(
  prev: NavigationIntent,
  next: NavigationIntent,
  options?: { isReturn?: boolean },
): boolean {
  if (scrollKeyForIntent(prev) === scrollKeyForIntent(next)) return true;
  if (options?.isReturn) return true;
  return false;
}

export type StorageReadLike = Pick<Storage, 'getItem'>;
export type StorageWriteLike = Pick<Storage, 'setItem' | 'removeItem'>;

/** Restores only safe serialized `page` and `objectId` values. */
export function loadPersistedIntent(storage?: StorageReadLike | null): NavigationIntent {
  if (!storage) return { page: 'configurations' };
  const rawPage = storage.getItem(NAV_STORAGE_PAGE_KEY) ?? storage.getItem(LEGACY_PAGE_KEY);
  const page: PageId = isPageId(rawPage) ? rawPage : 'configurations';
  const rawObject = storage.getItem(NAV_STORAGE_OBJECT_KEY)
    ?? (page === 'configurations' ? storage.getItem(LEGACY_CONFIG_OPENED_KEY) : null);
  const objectId = cleanId(rawObject ?? undefined);
  return objectId ? { page, objectId } : { page };
}

export function persistNavigationIntent(intent: NavigationIntent, storage?: StorageWriteLike | null): void {
  if (!storage) return;
  storage.setItem(NAV_STORAGE_PAGE_KEY, intent.page);
  storage.setItem(LEGACY_PAGE_KEY, intent.page);
  if (intent.objectId) {
    storage.setItem(NAV_STORAGE_OBJECT_KEY, intent.objectId);
  } else {
    storage.removeItem(NAV_STORAGE_OBJECT_KEY);
  }
  storage.removeItem(LEGACY_CONFIG_OPENED_KEY);
}

/**
 * Per-window configuration search text. Kept in this module so components never
 * touch browser storage directly and the app has no bare session storage reads
 * or writes; the value survives navigation but resets when the window reloads.
 */
let configSearch = '';

export function loadConfigSearch(): string {
  return configSearch;
}

export function persistConfigSearch(value: string): void {
  configSearch = value;
}

/**
 * Verifies a restored `objectId` against loaded IDs. Missing objects fall back
 * safely to the directory and signal one non-blocking notice.
 */
export function reconcileMissingObject(
  intent: NavigationIntent,
  existingIds: ReadonlySet<string>,
): { intent: NavigationIntent; missingFallback: boolean } {
  if (intent.objectId && !existingIds.has(intent.objectId)) {
    return { intent: { page: intent.page }, missingFallback: true };
  }
  return { intent, missingFallback: false };
}

export type BreadcrumbSegment = {
  key: string;
  label: string;
  intent?: NavigationIntent;
};

export function buildBreadcrumbs(
  intent: NavigationIntent,
  activeTitle?: string,
  returnTitle?: string,
): BreadcrumbSegment[] {
  const currentTitle = t(pageTitleKey(intent.page));
  if (intent.returnTo) {
    const returnPageTitle = t(pageTitleKey(intent.returnTo.page));
    const segments: BreadcrumbSegment[] = [
      {
        key: `return-root-${intent.returnTo.page}`,
        label: returnPageTitle,
        intent: {
          page: intent.returnTo.page,
          ...(intent.returnTo.configScopeId ? { configScopeId: intent.returnTo.configScopeId } : {}),
        },
      },
    ];
    if (intent.returnTo.objectId) {
      segments.push({
        key: `return-object-${intent.returnTo.objectId}`,
        label: returnTitle?.trim() || (intent.returnTo.page === 'configurations' ? t('nav.backToConfig') : t('nav.backToList')),
        intent: {
          page: intent.returnTo.page,
          objectId: intent.returnTo.objectId,
          ...(intent.returnTo.configScopeId ? { configScopeId: intent.returnTo.configScopeId } : {}),
        },
      });
    }
    if (intent.objectId && activeTitle) {
      segments.push({
        key: `current-page-${intent.page}`,
        label: currentTitle,
        intent: {
          page: intent.page,
          ...(intent.configScopeId ? { configScopeId: intent.configScopeId } : {}),
          returnTo: intent.returnTo,
        },
      });
      segments.push({
        key: `current-object-${intent.objectId}`,
        label: activeTitle,
      });
    } else {
      segments.push({
        key: `current-page-${intent.page}`,
        label: currentTitle,
      });
    }
    return segments;
  }

  if (intent.objectId) {
    return [
      {
        key: `page-${intent.page}`,
        label: currentTitle,
        intent: { page: intent.page },
      },
      {
        key: `object-${intent.objectId}`,
        label: activeTitle?.trim() || intent.objectId,
      },
    ];
  }

  return [{ key: `page-${intent.page}`, label: currentTitle }];
}
