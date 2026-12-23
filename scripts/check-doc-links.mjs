#!/usr/bin/env node
// Checks the repository's documentation references:
// - relative Markdown links in tracked *.md files point at a file or
//   directory that exists, and a #fragment into a Markdown file names one
//   of its headings (GitHub's anchors);
// - every `docs/<name>.md` path named anywhere in a tracked file (code
//   comments, chart values, examples) exists.
// Prints each broken reference and exits 1 when there is one.
//
// Usage: node scripts/check-doc-links.mjs   (from anywhere in the repo)
import { execFileSync } from 'node:child_process';
import { existsSync, readFileSync } from 'node:fs';
import { dirname, join, relative, resolve } from 'node:path';

const root = execFileSync('git', ['rev-parse', '--show-toplevel'], { encoding: 'utf8' }).trim();
const files = execFileSync('git', ['ls-files', '-z'], { cwd: root, encoding: 'utf8' })
  .split('\0')
  .filter((f) => f && existsSync(join(root, f)));

const problems = [];
const anchorCache = new Map();

// GitHub's heading anchors: inline markup dropped, punctuation removed,
// lowercase, spaces to hyphens, repeated headings numbered.
function slug(heading) {
  // Strip tags until none is left, so nested or split tags cannot survive.
  let text = heading;
  for (let before = ''; before !== text; ) {
    before = text;
    text = text.replace(/<[^>]*>/g, '');
  }
  return text
    .replace(/!?\[([^\]]*)\]\([^)]*\)/g, '$1')
    .toLowerCase()
    .replace(/[^\p{L}\p{N}\p{M}\p{Pc} -]/gu, '')
    .replace(/ /g, '-');
}

// The Markdown outside fenced code blocks, line by line.
function proseLines(text) {
  const out = [];
  let fence = null;
  for (const line of text.split('\n')) {
    const m = /^\s*(`{3,}|~{3,})/.exec(line);
    if (m) {
      if (!fence) fence = m[1][0];
      else if (m[1][0] === fence) fence = null;
      out.push('');
      continue;
    }
    out.push(fence ? '' : line);
  }
  return out;
}

function anchors(file) {
  if (anchorCache.has(file)) return anchorCache.get(file);
  const seen = new Map();
  const set = new Set();
  for (const line of proseLines(readFileSync(file, 'utf8'))) {
    const h = /^#{1,6}\s+(.*?)\s*#*\s*$/.exec(line);
    if (!h) continue;
    const base = slug(h[1]);
    const n = seen.get(base) ?? 0;
    seen.set(base, n + 1);
    set.add(n ? `${base}-${n}` : base);
  }
  for (const m of readFileSync(file, 'utf8').matchAll(/<a\s+(?:name|id)="([^"]+)"/g)) set.add(m[1]);
  anchorCache.set(file, set);
  return set;
}

for (const f of files) {
  const abs = join(root, f);
  let text;
  try {
    const data = readFileSync(abs);
    if (data.length > 2_000_000) continue;
    text = data.toString('utf8');
  } catch {
    continue;
  }
  if (text.includes('\0')) continue; // binary

  if (f.endsWith('.md')) {
    proseLines(text).forEach((line, i) => {
      // Inline code is not a link.
      const plain = line.replace(/`[^`]*`/g, '');
      for (const m of plain.matchAll(/\]\(\s*<?([^)\s>]+)>?(?:\s+"[^"]*")?\s*\)/g)) {
        const target = m[1];
        if (/^[a-z][a-z0-9+.-]*:/i.test(target)) continue; // http:, mailto:, ...
        const [path, fragment] = target.split('#', 2);
        const dest = path ? resolve(dirname(abs), decodeURI(path)) : abs;
        const where = `${f}:${i + 1}`;
        if (!existsSync(dest)) {
          problems.push(`${where}: ${target}: no such file`);
          continue;
        }
        if (fragment && dest.endsWith('.md') && !anchors(dest).has(decodeURIComponent(fragment).toLowerCase())) {
          problems.push(`${where}: ${target}: no heading #${fragment} in ${relative(root, dest)}`);
        }
      }
    });
  }

  text.split('\n').forEach((line, i) => {
    for (const m of line.matchAll(/(?<![\w./-])docs\/[\w./-]*?\.md\b/g)) {
      if (!existsSync(join(root, m[0]))) problems.push(`${f}:${i + 1}: ${m[0]}: no such file`);
    }
  });
}

if (problems.length) {
  console.error(`Broken documentation references (${problems.length}):`);
  for (const p of problems) console.error(`  ${p}`);
  process.exit(1);
}
console.log(`documentation references: ${files.length} files checked, all resolve`);
