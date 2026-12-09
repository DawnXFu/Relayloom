#!/usr/bin/env node
/**
 * Deterministic README gate, run by scripts/lint.ps1.
 *
 * The Chinese and English READMEs are maintained as two hand-written files: a
 * generator would mean editing something other than the file readers see, which
 * is a bad trade for a document this size. The drift that actually happens is
 * structural — one side gains a section, points at a renamed image, or keeps an
 * old screenshot alive — and none of it needs a browser to detect.
 *
 * Deliberately not checked: prose, and the screenshots' pixels. Screenshot bytes
 * depend on fonts and browser version, so a pixel gate would fail at random.
 * Only the wiring is verified here; `npm run capture:screenshots --prefix
 * frontend` regenerates the images themselves.
 */
import { readdir, readFile } from 'node:fs/promises';
import { existsSync } from 'node:fs';
import { execFileSync } from 'node:child_process';
import { join } from 'node:path';

const PAIR = ['README.md', 'README_EN.md'];
const SHOT_DIR = 'assets/screenshots';

/** Fenced blocks hold shell comments that start with '#' and are not headings. */
const stripFences = (markdown) => markdown.replace(/^[ \t]*```[\s\S]*?^[ \t]*```[ \t]*$/gm, '');

function fingerprint(markdown) {
  const body = stripFences(markdown);
  const headings = [...body.matchAll(/^(#{1,6})[ \t]+(.+)$/gm)].map(([, hashes]) => hashes.length);
  const images = [...body.matchAll(/src="([^"]+)"|srcset="([^"]+)"|!\[[^\]]*\]\(([^)\s]+)\)/g)]
    .map(([, src, srcset, md]) => (src ?? srcset ?? md ?? '').trim())
    .filter(Boolean);
  const local = images.filter((url) => !/^[a-z]+:/i.test(url));
  const links = [...body.matchAll(/(?:href="([^"]+)"|\]\(([^)\s]+)\))/g)]
    .map(([, href, md]) => (href ?? md ?? '').trim())
    .filter((url) => url && !/^[a-z]+:/i.test(url) && !url.startsWith('#'));
  return { headings, local, links };
}

const isGitIgnored = (reference) => {
  try {
    execFileSync('git', ['ls-files', '--error-unmatch', '--', reference], { stdio: 'ignore' });
    return false;
  } catch {
    try {
      execFileSync('git', ['check-ignore', '-q', '--', reference], { stdio: 'ignore' });
      return true;
    } catch {
      return false;
    }
  }
};

const errors = [];
const report = (message) => errors.push(message);

const fingerprints = [];
for (const file of PAIR) {
  if (!existsSync(file)) {
    report(`${file} is missing`);
    continue;
  }
  const { headings, local, links } = fingerprint(await readFile(file, 'utf8'));
  fingerprints.push({ file, headings, local });
  for (const reference of new Set([...local, ...links])) {
    if (!existsSync(reference)) {
      report(`${file} points at a missing file: ${reference}`);
    } else if (isGitIgnored(reference)) {
      report(`${file} points at a gitignored file (will 404 on GitHub): ${reference}`);
    }
  }
  for (const reference of local) {
    if (!reference.startsWith(`${SHOT_DIR}/`) && !reference.startsWith('assets/')) {
      report(`${file} references an image outside assets/: ${reference}`);
    }
  }
}

if (fingerprints.length === PAIR.length) {
  const [first, second] = fingerprints;
  if (first.headings.join(',') !== second.headings.join(',')) {
    report(`${first.file} and ${second.file} disagree on heading structure: `
      + `${first.headings.join(',')} vs ${second.headings.join(',')}`);
  }
  const basenames = (entry) => entry.local.map((reference) => reference.split('/').pop()).sort().join(',');
  if (basenames(first) !== basenames(second)) {
    report(`${first.file} and ${second.file} reference different images: ${basenames(first)} vs ${basenames(second)}`);
  }
  const referenced = new Set(fingerprints.flatMap((entry) => entry.local.map((reference) => reference.split('/').pop())));
  // Screenshots live one directory per language, so the listing is recursive.
  const onDisk = (await readdir(SHOT_DIR, { recursive: true, withFileTypes: true }).catch(() => []))
    .filter((entry) => entry.isFile() && /\.(png|webp|jpe?g)$/i.test(entry.name))
    .map((entry) => entry.name);
  for (const file of onDisk) {
    if (!referenced.has(file)) report(`${join(SHOT_DIR, file)} is not referenced by any README; delete it or embed it`);
  }
}

if (errors.length) {
  console.error('README checks failed:');
  for (const message of errors) console.error(`  - ${message}`);
  process.exitCode = 1;
} else {
  console.log(`README checks passed (${PAIR.join(' + ')}, screenshots wired consistently)`);
}
