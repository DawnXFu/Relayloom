import { deepEqual, equal, ok } from 'node:assert/strict';
import { existsSync, readdirSync, readFileSync } from 'node:fs';
import { join } from 'node:path';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { semanticTokens } from '../src/ui/foundation/tokens.ts';
import { maskAddress } from '../src/ui/patterns/addressMask.ts';
import { moved } from '../src/ui/patterns/arrayOrder.ts';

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
const uiRoot = fileURLToPath(new URL('../src/ui/', import.meta.url));

test('frontend/src/ui/ has zero Wails bindings, TanStack Query, or shared runtime dependencies', () => {
  const uiFiles = walkFiles(uiRoot).filter((file) => /\.(ts|tsx)$/.test(file));
  ok(uiFiles.length > 0, 'ui directory must contain TypeScript modules');

  for (const file of uiFiles) {
    const text = readFileSync(file, 'utf8');
    equal(/bindings\/|@wailsio\/runtime/.test(text), false, `${file} must not import Wails bindings or runtime`);
    equal(
      /@tanstack\/react-query|\buseQuery\b|\buseMutation\b|\buseInfiniteQuery\b|\buseQueryClient\b/.test(text),
      false,
      `${file} must not import or call TanStack Query hooks`,
    );
    equal(/from\s+['"][^'"]*shared\/(api|workbench)['"]/.test(text), false, `${file} must not depend on shared/api or shared/workbench`);
  }
});

test('frontend/src/ui/ .tsx components contain zero hardcoded hex colors', () => {
  const tsxFiles = walkFiles(uiRoot).filter((file) => file.endsWith('.tsx'));
  ok(tsxFiles.length > 0, 'ui directory must contain TSX components');

  for (const file of tsxFiles) {
    const text = readFileSync(file, 'utf8');
    const hexMatch = text.match(/#[0-9a-fA-F]{3,8}\b/g);
    equal(hexMatch, null, `${file} contains hardcoded hex color(s): ${hexMatch?.join(', ')}`);
  }
});

test('legacy dual-track shared modules are removed and have zero remaining callers', () => {
  const legacyPaths = [
    new URL('../src/shared/CardList.tsx', import.meta.url),
    new URL('../src/shared/PageHeader.tsx', import.meta.url),
    new URL('../src/shared/antdTheme.ts', import.meta.url),
  ];
  for (const path of legacyPaths) {
    equal(existsSync(path), false, `${path.pathname} should have been removed`);
  }

  const allSrcFiles = walkFiles(srcRoot).filter((file) => /\.(ts|tsx)$/.test(file));
  for (const file of allSrcFiles) {
    const text = readFileSync(file, 'utf8');
    equal(
      /shared\/(CardList|PageHeader|antdTheme)\b/.test(text),
      false,
      `${file} still imports a removed legacy shared module`,
    );
  }
});

test('tokens.css and tokens.ts/theme.ts define and synchronize all required semantic tokens', () => {
  const css = readFileSync(new URL('../src/ui/foundation/tokens.css', import.meta.url), 'utf8');
  const themeTs = readFileSync(new URL('../src/ui/foundation/theme.ts', import.meta.url), 'utf8');

  const expectedVars = [
    ['--rl-surface-canvas', semanticTokens.surface.canvas],
    ['--rl-surface-sidebar', semanticTokens.surface.sidebar],
    ['--rl-surface-region', semanticTokens.surface.region],
    ['--rl-surface-card', semanticTokens.surface.card],
    ['--rl-surface-inset', semanticTokens.surface.inset],
    ['--rl-surface-selected', semanticTokens.surface.selected],
    ['--rl-border-decorative', semanticTokens.border.decorative],
    ['--rl-border-control', semanticTokens.border.control],
    ['--rl-text-primary', semanticTokens.text.primary],
    ['--rl-text-secondary', semanticTokens.text.secondary],
    ['--rl-text-muted', semanticTokens.text.muted],
    ['--rl-brand-primary', semanticTokens.brand.primary],
    ['--rl-brand-hover', semanticTokens.brand.hover],
    ['--rl-brand-active', semanticTokens.brand.active],
    ['--rl-status-success', semanticTokens.status.success],
    ['--rl-status-warning', semanticTokens.status.warning],
    ['--rl-status-error', semanticTokens.status.error],
    ['--rl-focus-ring', semanticTokens.focus.ring],
  ];

  for (const [cssVar, value] of expectedVars) {
    const pattern = new RegExp(`${cssVar}\\s*:\\s*${value.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')}\\s*;`);
    ok(pattern.test(css), `tokens.css missing or out of sync for ${cssVar}: ${value}`);
  }

  for (const [token, px] of [
    ['--rl-space-1', '4px'],
    ['--rl-space-2', '8px'],
    ['--rl-space-3', '12px'],
    ['--rl-space-4', '16px'],
    ['--rl-space-6', '24px'],
    ['--rl-space-8', '32px'],
    ['--rl-radius-sm', '4px'],
    ['--rl-radius-md', '6px'],
    ['--rl-radius-lg', '8px'],
    ['--rl-control-sm', '28px'],
    ['--rl-control-md', '32px'],
    ['--rl-control-lg', '36px'],
    ['--rl-duration-fast', '100ms'],
    ['--rl-duration-normal', '140ms'],
    ['--rl-duration-slow', '160ms'],
  ]) {
    ok(css.includes(`${token}: ${px};`), `tokens.css missing scale token ${token}: ${px}`);
  }

  ok(css.includes('@media (prefers-reduced-motion: reduce)'), 'tokens.css must degrade motion on prefers-reduced-motion');
  equal(/animation-duration\s*:\s*0\.01ms/i.test(css), false, 'tokens.css must not override AntD CSSMotion with universal 0.01ms animation-duration');
  equal(/#[0-9a-fA-F]{3,8}\b/.test(themeTs), false, 'theme.ts must reference semanticTokens rather than hardcoded hex values');
});

test('maskAddress masks sensitive paths, queries, and tokens while keeping host readable', () => {
  equal(maskAddress(''), '');
  equal(
    maskAddress('http://127.0.0.1:28490/sub?token=rl_demo_secret_token_9876'),
    'http://127.0.0.1:28490/••••?••••',
  );
  equal(
    maskAddress('https://user:pass@example.com/v1/subscribe/secret?k=1'),
    'https://••••@example.com/v1/••••?••••',
  );
  equal(maskAddress('short'), '••••');
  equal(maskAddress('abcd12345678wxyz'), 'abcd••••wxyz');
});

test('moved reorders items immutably and handles edge indices safely', () => {
  const source = ['a', 'b', 'c'];
  deepEqual(moved(source, 0, 2), ['b', 'c', 'a']);
  deepEqual(moved(source, 2, 0), ['c', 'a', 'b']);
  deepEqual(moved(source, -1, 1), ['a', 'b', 'c']);
  deepEqual(moved(source, 0, 99), ['a', 'b', 'c']);
  deepEqual(source, ['a', 'b', 'c']);
});

test('style.css clips html/body overflow so body-portaled tooltips cannot spawn viewport scrollbars', () => {
  const styleCss = readFileSync(new URL('../src/style.css', import.meta.url), 'utf8');
  ok(/html,\s*body\s*\{[^}]*overflow:\s*(clip|hidden)\s*;/s.test(styleCss), 'html, body must clip overflow');
  equal(/html,\s*body\s*\{[^}]*overflow:\s*visible\s*;/s.test(styleCss), false, 'html, body must not use overflow: visible');
});
