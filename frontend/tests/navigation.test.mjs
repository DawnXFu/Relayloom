import { deepEqual, equal, ok } from 'node:assert/strict';
import { test } from 'node:test';
import { setLocale } from '../src/shared/i18nCore.ts';
import {
  buildBreadcrumbs,
  isPageId,
  loadPersistedIntent,
  NAV_DEFINITIONS,
  NAV_STORAGE_OBJECT_KEY,
  NAV_STORAGE_PAGE_KEY,
  persistNavigationIntent,
  reconcileMissingObject,
  resolveNavigationIntent,
  scrollKeyForIntent,
  shouldRestoreScroll,
  topLevelIntent,
} from '../src/shared/navigation.ts';

function memoryStorage(initial = {}) {
  const map = new Map(Object.entries(initial));
  return {
    getItem: (key) => map.get(key) ?? null,
    setItem: (key, value) => map.set(key, String(value)),
    removeItem: (key) => map.delete(key),
    dump: () => Object.fromEntries(map),
  };
}

test('NAV_DEFINITIONS defines the 4 groups and 8 typed top-level entries', () => {
  equal(NAV_DEFINITIONS.length, 8);
  deepEqual(
    NAV_DEFINITIONS.map((item) => [item.group, item.id]),
    [
      ['workbench', 'configurations'],
      ['resources', 'sources'],
      ['resources', 'groups'],
      ['resources', 'rulesets'],
      ['policies', 'routing'],
      ['policies', 'dns'],
      ['system', 'logs'],
      ['system', 'settings'],
    ],
  );
  equal(isPageId('configurations'), true);
  equal(isPageId('routing'), true);
  equal(isPageId('unknown'), false);
});

test('topLevelIntent clears detail objectId, configScopeId, and returnTo context', () => {
  deepEqual(topLevelIntent('routing'), { page: 'routing' });
  deepEqual(resolveNavigationIntent({
    page: 'routing',
    objectId: '  ',
    configScopeId: 'cfg-1',
    returnTo: { page: 'configurations', objectId: 'cfg-1' },
  }), {
    page: 'routing',
    configScopeId: 'cfg-1',
    returnTo: { page: 'configurations', objectId: 'cfg-1' },
  });
  // Self-referential returnTo is stripped cleanly.
  deepEqual(resolveNavigationIntent({
    page: 'configurations',
    objectId: 'cfg-1',
    returnTo: { page: 'configurations', objectId: 'cfg-1' },
  }), {
    page: 'configurations',
    objectId: 'cfg-1',
  });
});

test('persistence restores only validated page and objectId and drops deleted objects safely', () => {
  const store = memoryStorage();
  persistNavigationIntent({
    page: 'configurations',
    objectId: 'cfg-42',
    configScopeId: 'ignored',
    returnTo: { page: 'routing' },
  }, store);

  deepEqual(loadPersistedIntent(store), { page: 'configurations', objectId: 'cfg-42' });
  equal(store.getItem(NAV_STORAGE_PAGE_KEY), 'configurations');
  equal(store.getItem(NAV_STORAGE_OBJECT_KEY), 'cfg-42');

  const invalidStore = memoryStorage({ [NAV_STORAGE_PAGE_KEY]: 'bogus-page' });
  deepEqual(loadPersistedIntent(invalidStore), { page: 'configurations' });

  const existing = new Set(['cfg-1', 'cfg-2']);
  deepEqual(
    reconcileMissingObject({ page: 'configurations', objectId: 'cfg-1' }, existing),
    { intent: { page: 'configurations', objectId: 'cfg-1' }, missingFallback: false },
  );
  deepEqual(
    reconcileMissingObject({ page: 'configurations', objectId: 'cfg-42' }, existing),
    { intent: { page: 'configurations' }, missingFallback: true },
  );
});

test('scroll restoration matches (page, objectId) on return and resets when opening a new object', () => {
  equal(scrollKeyForIntent({ page: 'configurations', objectId: 'cfg-1' }), 'configurations:cfg-1');
  equal(
    shouldRestoreScroll(
      { page: 'configurations' },
      { page: 'configurations', objectId: 'cfg-1' },
      { isReturn: false },
    ),
    false,
  );
  equal(
    shouldRestoreScroll(
      { page: 'routing', returnTo: { page: 'configurations', objectId: 'cfg-1' } },
      { page: 'configurations', objectId: 'cfg-1' },
      { isReturn: true },
    ),
    true,
  );
  equal(
    shouldRestoreScroll(
      { page: 'configurations', objectId: 'cfg-1' },
      { page: 'configurations', objectId: 'cfg-1' },
    ),
    true,
  );
});

test('buildBreadcrumbs reflects active object and returnTo context cleanly', () => {
  setLocale('zh-CN');
  const directDetail = buildBreadcrumbs({ page: 'configurations', objectId: 'cfg-1' }, '主力配置');
  equal(directDetail.length, 2);
  deepEqual(directDetail[0].intent, { page: 'configurations' });
  equal(directDetail[1].label, '主力配置');
  equal(directDetail[1].intent, undefined);

  const fromConfig = buildBreadcrumbs(
    {
      page: 'routing',
      configScopeId: 'cfg-1',
      returnTo: { page: 'configurations', objectId: 'cfg-1' },
    },
    undefined,
    '主力配置',
  );
  equal(fromConfig.length, 3);
  deepEqual(fromConfig[0].intent, { page: 'configurations' });
  equal(fromConfig[1].label, '主力配置');
  deepEqual(fromConfig[1].intent, { page: 'configurations', objectId: 'cfg-1' });
  ok(fromConfig[2].label.length > 0);
  equal(fromConfig[2].intent, undefined);
});

test('NavigationReturnTarget preserves configScopeId and section for scoped returns', () => {
  setLocale('zh-CN');
  const intent = resolveNavigationIntent({
    page: 'settings',
    returnTo: {
      page: 'sources',
      configScopeId: ' cfg-9 ',
      section: ' kernel ',
    },
  });
  deepEqual(intent, {
    page: 'settings',
    returnTo: {
      page: 'sources',
      configScopeId: 'cfg-9',
      section: 'kernel',
    },
  });

  const crumbs = buildBreadcrumbs(intent);
  equal(crumbs.length, 2);
  deepEqual(crumbs[0].intent, { page: 'sources', configScopeId: 'cfg-9' });
});
