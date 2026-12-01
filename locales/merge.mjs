// Merges locales/parts/*.json into the two shipped dictionaries.
//
//   node locales/merge.mjs
//
// Parts are the only place translations are authored: each file holds
// { "zh-CN": {...}, "en-US": {...} }. The script enforces the two rules that
// keep the app from shipping a half-translated label — identical key sets and
// identical {placeholder} sets — and fails loudly on a key defined twice.
import { readFileSync, readdirSync, writeFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

const here = dirname(fileURLToPath(import.meta.url));
const locales = ['zh-CN', 'en-US'];
const merged = Object.fromEntries(locales.map((locale) => [locale, {}]));
const origin = Object.fromEntries(locales.map((locale) => [locale, new Map()]));
const problems = [];

const parts = readdirSync(join(here, 'parts')).filter((name) => name.endsWith('.json')).sort();
for (const name of parts) {
  const data = JSON.parse(readFileSync(join(here, 'parts', name), 'utf8'));
  for (const locale of locales) {
    const entries = data[locale];
    if (!entries || typeof entries !== 'object') {
      problems.push(`${name}: missing "${locale}" object`);
      continue;
    }
    for (const [key, value] of Object.entries(entries)) {
      if (typeof value !== 'string') {
        problems.push(`${name}: ${locale} ${key} is not a string`);
        continue;
      }
      const previous = origin[locale].get(key);
      if (previous && merged[locale][key] !== value) {
        problems.push(`${key} defined in both ${previous} and ${name}`);
        continue;
      }
      origin[locale].set(key, name);
      merged[locale][key] = value;
    }
  }
}

const placeholders = (text) => [...text.matchAll(/\{(\w+)\}/g)].map((match) => match[1]).sort().join(',');
for (const key of Object.keys(merged['zh-CN'])) {
  const zh = merged['zh-CN'][key];
  const en = merged['en-US'][key];
  if (en === undefined) problems.push(`${key} is missing from en-US`);
  else if (placeholders(zh) !== placeholders(en)) {
    problems.push(`${key} placeholders differ: zh={${placeholders(zh)}} en={${placeholders(en)}}`);
  }
}
for (const key of Object.keys(merged['en-US'])) {
  if (merged['zh-CN'][key] === undefined) problems.push(`${key} is missing from zh-CN`);
}

if (problems.length) {
  console.error(`locale merge failed with ${problems.length} problem(s):`);
  for (const problem of problems.sort()) console.error('  - ' + problem);
  process.exit(1);
}

for (const locale of locales) {
  const sorted = Object.fromEntries(Object.entries(merged[locale]).sort(([a], [b]) => (a < b ? -1 : a > b ? 1 : 0)));
  writeFileSync(join(here, locale + '.json'), JSON.stringify(sorted, null, 2) + '\n', 'utf8');
}
console.log(`merged ${parts.length} part(s) into ${Object.keys(merged['zh-CN']).length} keys`);
