import { deepEqual, equal, match } from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';
import { replacementOptions, suppressedResourceOperation, suppressedSources } from '../src/shared/referenceRepairModel.ts';

test('the source suppression list excludes groups and rule sets and routes orphans to purge', () => {
  const source = { kind: 'source', id: 'local' };
  const node = { kind: 'node', id: 'remote' };
  const group = { kind: 'group', id: 'remote' };
  const tree = { suppressed: [source, node, group, { kind: 'rule_set', id: 'rules' }], restorable: [node] };
  deepEqual(suppressedSources(tree), [source, node]);
  equal(suppressedResourceOperation(tree, source), 'purge-suppressed');
  equal(suppressedResourceOperation(tree, group), 'purge-suppressed');
  equal(suppressedResourceOperation(tree, node), 'restore-management');
});

test('repair candidates exclude stale nodes, the target, and the group being edited', () => {
  const tree = { sources: [
    { id: 'missing-source', missing: true, nodes: [{ id: 'child', name: 'Child' }] },
    { id: 'active-source', nodes: [{ id: 'live', name: 'Live' }, { id: 'missing', missing: true }] },
  ] };
  const cfg = { groups: [{ id: 'owner' }, { id: 'old' }, { id: 'new', name: 'New' }] };
  deepEqual(replacementOptions(cfg, tree, { kind: 'node', id: 'missing' }), [{ value: 'live', label: 'Live' }]);
  deepEqual(replacementOptions(cfg, tree, { kind: 'group', id: 'old' }, [], 'owner'), [{ value: 'new', label: 'New' }]);
});

test('configuration and group screens connect batch and inline repair controls', () => {
  const card = readFileSync(new URL('../src/features/configurations/BrokenReferencesCard.tsx', import.meta.url), 'utf8');
  const groups = readFileSync(new URL('../src/features/groups/GroupSections.tsx', import.meta.url), 'utf8');
  const source = readFileSync(new URL('../src/features/sources/SourcesBody.tsx', import.meta.url), 'utf8');
  match(card, /ConfigService\.GetBrokenReferences/);
  match(card, /locations=\{\[location\]\}/);
  match(groups, /kind: 'group_member'/);
  match(source, /suppressedSources\(tree\)\.map/);
});
