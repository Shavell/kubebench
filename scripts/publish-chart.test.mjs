// Self-tests of scripts/publish-chart.sh: node --test scripts/publish-chart.test.mjs
//
// helm is replaced by a stub: `helm pull` serves the chart from a directory
// standing in for the registry (or fails like a registry would), `helm push`
// copies the chart there and prints what helm prints, or not.
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { spawnSync } from 'node:child_process'
import { chmodSync, existsSync, mkdirSync, mkdtempSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { dirname, join } from 'node:path'
import { fileURLToPath } from 'node:url'

const script = join(dirname(fileURLToPath(import.meta.url)), 'publish-chart.sh')
const DIGEST = `sha256:${'c'.repeat(64)}`

const stub = `#!/usr/bin/env bash
set -euo pipefail
case "$1" in
  pull)
    if [[ -n "\${STUB_BROKEN:-}" ]]; then echo "Error: unexpected status code 401 Unauthorized" >&2; exit 1; fi
    f="$REGISTRY/$(basename "$2")-$4.tgz"
    [[ -f "$f" ]] || { echo "Error: ghcr.io/x/charts/kubebench:$4: not found" >&2; exit 1; }
    cp "$f" "$6/"
    echo "Pulled: ghcr.io/x/charts/kubebench:$4"
    echo "Digest: $STUB_DIGEST"
    ;;
  push)
    cp "$2" "$REGISTRY/"
    echo "Pushed: ghcr.io/x/charts/kubebench:1.2.3"
    if [[ -z "\${STUB_NO_DIGEST:-}" ]]; then echo "Digest: $STUB_DIGEST"; fi
    ;;
  *) exit 2 ;;
esac
`

function setup(published) {
  const dir = mkdtempSync(join(tmpdir(), 'publish-chart-'))
  for (const d of ['bin', 'registry', 'build']) mkdirSync(join(dir, d))
  writeFileSync(join(dir, 'bin', 'helm'), stub)
  chmodSync(join(dir, 'bin', 'helm'), 0o755)
  const chart = join(dir, 'build', 'kubebench-1.2.3.tgz')
  writeFileSync(chart, 'chart')
  if (published !== undefined) writeFileSync(join(dir, 'registry', 'kubebench-1.2.3.tgz'), published)
  const run = (env = {}) =>
    spawnSync('bash', [script, chart, 'oci://ghcr.io/x/charts'], {
      encoding: 'utf8',
      env: { ...process.env, PATH: `${join(dir, 'bin')}:${process.env.PATH}`, REGISTRY: join(dir, 'registry'), STUB_DIGEST: DIGEST, ...env },
    })
  return { run, pushed: () => existsSync(join(dir, 'registry', 'kubebench-1.2.3.tgz')) }
}

test('a new chart version is pushed and its digest printed', () => {
  const s = setup()
  const r = s.run()
  assert.equal(r.status, 0, r.stderr)
  assert.equal(r.stdout, `${DIGEST}\n`)
  assert.ok(s.pushed())
})

test('the same package already published is kept, with its digest', () => {
  const r = setup('chart').run()
  assert.equal(r.status, 0, r.stderr)
  assert.equal(r.stdout, `${DIGEST}\n`)
  assert.match(r.stderr, /already published with this content/)
})

test('other content under a published version is never replaced', () => {
  const r = setup('other').run()
  assert.equal(r.status, 1)
  assert.match(r.stderr, /already published with other content/)
  assert.equal(r.stdout, '')
})

test('a missing or malformed digest is an error', () => {
  let r = setup().run({ STUB_NO_DIGEST: '1' })
  assert.equal(r.status, 1)
  assert.match(r.stderr, /no chart digest/)
  assert.equal(r.stdout, '')
  r = setup().run({ STUB_DIGEST: 'sha256:abc' })
  assert.equal(r.status, 1)
  assert.match(r.stderr, /no chart digest/)
})

test('a registry error other than "not found" stops it', () => {
  const s = setup()
  const r = s.run({ STUB_BROKEN: '1' })
  assert.equal(r.status, 1)
  assert.match(r.stderr, /cannot tell whether kubebench 1\.2\.3 is already published/)
  assert.ok(!s.pushed())
})
