// Self-tests of the GitHub Actions workflows: node --test scripts/workflows.test.mjs
//
// A run step without an explicit shell runs as `bash -e {0}`, without
// pipefail: in `check | tee -a "$GITHUB_OUTPUT"` a failing check is hidden by
// tee and the step succeeds. Every step that pipes must run under
// `shell: bash` (GitHub adds -o pipefail) or set pipefail itself.
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { readdirSync, readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import { fileURLToPath } from 'node:url'
import { load } from 'js-yaml'

const dir = join(dirname(fileURLToPath(import.meta.url)), '..', '.github', 'workflows')
const workflows = readdirSync(dir)
  .filter((f) => /\.ya?ml$/.test(f))
  .map((f) => ({ file: f, doc: load(readFileSync(join(dir, f), 'utf8')) }))

// A pipe outside quotes and outside `||`.
export function pipes(script) {
  return script
    .split('\n')
    .map((line) => line.replace(/'[^']*'|"(?:\\.|[^"\\])*"/g, ''))
    .some((line) => /(?<!\|)\|(?!\|)/.test(line))
}

function steps() {
  const out = []
  for (const { file, doc } of workflows) {
    for (const [name, job] of Object.entries(doc.jobs ?? {})) {
      for (const [i, step] of (job.steps ?? []).entries()) {
        if (typeof step.run !== 'string') continue
        const shell = step.shell ?? job.defaults?.run?.shell ?? doc.defaults?.run?.shell
        out.push({ where: `${file} ${name} ${step.name ?? `step ${i + 1}`}`, run: step.run, shell })
      }
    }
  }
  return out
}

test('the pipe detector ignores quotes and ||', () => {
  assert.ok(pipes('a | tee -a "$GITHUB_OUTPUT"'))
  assert.ok(pipes('mapfile -t x < <(jq -r .body f |\n  sort -u)'))
  assert.ok(!pipes('a || b'))
  assert.ok(!pipes("sed -n 's|a|b|p' f"))
  assert.ok(!pipes('echo "a | b"'))
})

test('every run step that pipes fails when any part of the pipe fails', () => {
  const found = steps()
  assert.ok(found.length > 20, 'no run steps found')
  const bad = found
    .filter((s) => pipes(s.run))
    .filter((s) => s.shell !== 'bash' && !/set -[a-zA-Z]*o pipefail|set -o pipefail/.test(s.run))
    .map((s) => s.where)
  assert.deepEqual(bad, [])
})

test('the release workflow cannot pass its source check when the check fails', () => {
  const release = workflows.find((w) => w.file === 'release.yml').doc
  const source = release.jobs['verify-source'].steps.find((s) => s.id === 'source')
  assert.match(source.run, /scripts\/release-source\.sh/)
  assert.equal(source.shell ?? release.jobs['verify-source'].defaults?.run?.shell ?? release.defaults?.run?.shell, 'bash')
})
