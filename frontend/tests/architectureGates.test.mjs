import { equal, ok } from 'node:assert/strict';
import { existsSync, readdirSync, readFileSync } from 'node:fs';
import { dirname, isAbsolute, join, relative, resolve, sep } from 'node:path';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';

function walkFiles(dir) {
  const results = [];
  for (const entry of readdirSync(dir, { withFileTypes: true })) {
    const full = join(dir, entry.name);
    if (entry.isDirectory()) results.push(...walkFiles(full));
    else results.push(full);
  }
  return results;
}

const srcRoot = fileURLToPath(new URL('../src/', import.meta.url));
const featuresRoot = fileURLToPath(new URL('../src/features/', import.meta.url));
const sourceFiles = walkFiles(srcRoot);
const codeFiles = sourceFiles.filter((file) => /\.(ts|tsx)$/.test(file));
const styleFiles = sourceFiles.filter((file) => file.endsWith('.css'));

test('frontend/src has no imports of removed legacy modules', () => {
  ok(codeFiles.length > 0, 'src must contain TypeScript modules');

  const removedModules = [
    'ConfigGroupsTab',
    'ConfigSourcesTab',
    'ConfigTargetsTab',
    'TargetDelivery',
    'SourceImports',
    'PendingSectionPages',
    'ComponentCatalog',
    'Diagnostics',
  ];
  const importPattern = new RegExp(
    `(?:from|import)\\s*\\(?\\s*['"\`][^'"\`]*(?:${removedModules.join('|')})['"\`]`,
  );

  for (const file of codeFiles) {
    const text = readFileSync(file, 'utf8');
    const match = text.match(importPattern);
    equal(match, null, `${file} still imports a removed legacy module: ${match?.[0]}`);
  }

  for (const removed of [
    '../src/features/configurations/ConfigGroupsTab.tsx',
    '../src/features/configurations/ConfigSourcesTab.tsx',
    '../src/features/configurations/ConfigTargetsTab.tsx',
    '../src/features/configurations/TargetDelivery.tsx',
    '../src/features/sources/SourceImports.tsx',
    '../src/features/placeholders/PendingSectionPages.tsx',
    '../src/ui/catalog/ComponentCatalog.tsx',
    '../src/features/diagnostics/Diagnostics.tsx',
  ]) {
    equal(existsSync(new URL(removed, import.meta.url)), false, `${removed} should have been removed`);
  }
});

test('frontend/src has no legacy relayloom:navigate DOM event', () => {
  for (const file of [...codeFiles, ...styleFiles]) {
    equal(
      readFileSync(file, 'utf8').includes('relayloom:navigate'),
      false,
      `${file} still references the retired relayloom:navigate event`,
    );
  }
});

test('frontend/src has zero bare sessionStorage reads or writes', () => {
  for (const file of codeFiles) {
    equal(
      /sessionStorage/.test(readFileSync(file, 'utf8')),
      false,
      `${file} reads or writes sessionStorage directly; route UI state through shared/navigation.ts`,
    );
  }
});

test('frontend features do not import from sibling features', () => {
  const importPattern = /\b(?:from\s*|import\s*(?:\(\s*)?)['"]([^'"]+)['"]/g;

  for (const file of codeFiles) {
    const sourceFeature = relative(featuresRoot, file).split(sep)[0];
    if (!sourceFeature || sourceFeature.startsWith('..')) continue;

    const text = readFileSync(file, 'utf8');
    for (const match of text.matchAll(importPattern)) {
      const specifier = match[1];
      if (!specifier.startsWith('.')) continue;

      const target = relative(featuresRoot, resolve(dirname(file), specifier));
      if (target === '..' || target.startsWith(`..${sep}`) || isAbsolute(target)) continue;

      const targetFeature = target.split(sep)[0];
      equal(
        targetFeature,
        sourceFeature,
        `${file} imports sibling feature "${targetFeature}" through "${specifier}"`,
      );
    }
  }
});

test('frontend/src has no global .ant-select-dropdown override', () => {
  for (const file of [...codeFiles, ...styleFiles]) {
    equal(
      readFileSync(file, 'utf8').includes('.ant-select-dropdown'),
      false,
      `${file} overrides the Ant Design dropdown class globally; scope it with popupClassName or a ConfigProvider token`,
    );
  }
});
