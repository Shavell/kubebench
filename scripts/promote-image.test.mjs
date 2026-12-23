// Self-tests of scripts/promote-image.sh: node --test scripts/promote-image.test.mjs
//
// `docker buildx imagetools` is replaced by a stub that keeps a registry
// in a directory (one file per tag, holding its digest) and logs every
// tag it writes, so no registry or Docker is needed.
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { spawnSync } from 'node:child_process'
import { chmodSync, existsSync, mkdirSync, mkdtempSync, readFileSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { dirname, join } from 'node:path'
import { fileURLToPath } from 'node:url'

const script = join(dirname(fileURLToPath(import.meta.url)), 'promote-image.sh')
const IMAGE = 'ghcr.io/example/kubebench'
const A = `sha256:${'a'.repeat(64)}`
const B = `sha256:${'b'.repeat(64)}`

const stub = `#!/usr/bin/env bash
set -euo pipefail
[[ "$1 $2" == "buildx imagetools" ]] || { echo "unexpected: $*" >&2; exit 2; }
tag_of() { echo "\${1##*:}"; }
case "$3" in
  inspect)
    if [[ -n "\${STUB_BROKEN:-}" ]]; then echo "ERROR: unauthorized: authentication required" >&2; exit 1; fi
    f="$REGISTRY/$(tag_of "$4")"
    [[ -f "$f" ]] || { echo "ERROR: $4: not found" >&2; exit 1; }
    printf '%s' "$(cat "$f")"
    ;;
  create)
    [[ "$4" == --tag ]] || exit 2
    echo "$(tag_of "$5")" >>"$REGISTRY/.writes"
    if [[ -z "\${STUB_LOSSY:-}" ]]; then echo "\${6#*@}" >"$REGISTRY/$(tag_of "$5")"; fi
    ;;
  *) exit 2 ;;
esac
`

function registry(tags = {}) {
  const dir = mkdtempSync(join(tmpdir(), 'promote-image-'))
  const bin = join(dir, 'bin')
  const reg = join(dir, 'registry')
  mkdirSync(bin)
  mkdirSync(reg)
  writeFileSync(join(bin, 'docker'), stub)
  chmodSync(join(bin, 'docker'), 0o755)
  for (const [tag, digest] of Object.entries(tags)) writeFileSync(join(reg, tag), digest)
  const tagsNow = () => {
    const out = {}
    for (const t of ['latest', '1.0', '1.1', '2.0', '1.0.0', '1.0.1', '1.0.3', '1.1.0', '1.1.0-rc.1', '2.0.0']) {
      if (existsSync(join(reg, t))) out[t] = readFileSync(join(reg, t), 'utf8').trim()
    }
    return out
  }
  const writes = () => (existsSync(join(reg, '.writes')) ? readFileSync(join(reg, '.writes'), 'utf8').trim().split('\n') : [])
  const promote = (digest, version, published, env = {}) =>
    spawnSync('bash', [script, IMAGE, digest, version], {
      input: published.join('\n') + '\n',
      encoding: 'utf8',
      env: { ...process.env, PATH: `${bin}:${process.env.PATH}`, REGISTRY: reg, ...env },
    })
  return { promote, tagsNow, writes }
}

test('the highest stable release gets its version, X.Y and latest', () => {
  const r = registry({ '1.0.0': B, '1.0': B, latest: B })
  const p = r.promote(A, 'v1.1.0', ['v1.0.0', 'v1.1.0-rc.1'])
  assert.equal(p.status, 0, p.stderr)
  assert.deepEqual(r.tagsNow(), { '1.0.0': B, '1.0': B, latest: A, '1.1': A, '1.1.0': A })
  assert.match(p.stdout, /tagged ghcr\.io\/example\/kubebench:1\.1\.0\n.*:1\.1\n.*:latest\n/)
})

test('a patch of an older line moves its X.Y but not latest', () => {
  const r = registry({ '1.1.0': B, '1.1': B, latest: B, '1.0': B })
  const p = r.promote(A, '1.0.3', ['v1.1.0', 'v1.0.1', 'v1.0.0'])
  assert.equal(p.status, 0, p.stderr)
  assert.deepEqual(r.tagsNow(), { '1.1.0': B, '1.1': B, latest: B, '1.0': A, '1.0.3': A })
})

test('an older patch of the same line moves neither X.Y nor latest', () => {
  const r = registry({ latest: B, '1.0': B })
  const p = r.promote(A, '1.0.1', ['1.0.3', '1.0.0'])
  assert.equal(p.status, 0, p.stderr)
  assert.deepEqual(r.tagsNow(), { latest: B, '1.0': B, '1.0.1': A })
  assert.deepEqual(r.writes(), ['1.0.1'])
})

test('a pre-release gets only its version', () => {
  const r = registry({ latest: B })
  const p = r.promote(A, 'v1.1.0-rc.1', ['v1.0.0'])
  assert.equal(p.status, 0, p.stderr)
  assert.deepEqual(r.tagsNow(), { latest: B, '1.1.0-rc.1': A })
})

test('a re-run keeps what is done and finishes the rest', () => {
  const r = registry({ '1.1.0': A })
  const p = r.promote(A, '1.1.0', ['1.0.0'])
  assert.equal(p.status, 0, p.stderr)
  assert.match(p.stdout, /kept .*:1\.1\.0 \(already/)
  assert.deepEqual(r.writes(), ['1.1', 'latest'])
  const again = r.promote(A, '1.1.0', ['1.0.0'])
  assert.equal(again.status, 0, again.stderr)
  assert.deepEqual(r.writes(), ['1.1', 'latest'])
})

test('a version tag that names another image is never moved', () => {
  const r = registry({ '1.1.0': B })
  const p = r.promote(A, '1.1.0', [])
  assert.equal(p.status, 1)
  assert.match(p.stderr, /1\.1\.0 already names sha256:b+; a released tag is never moved/)
  assert.deepEqual(r.writes(), [])
})

test('registry errors and unconfirmed tags stop the promotion', () => {
  let r = registry()
  let p = r.promote(A, '1.1.0', [], { STUB_BROKEN: '1' })
  assert.equal(p.status, 1)
  assert.match(p.stderr, /cannot read .*:1\.1\.0 from the registry/)
  assert.deepEqual(r.writes(), [])
  r = registry()
  p = r.promote(A, '1.1.0', [], { STUB_LOSSY: '1' })
  assert.equal(p.status, 1)
  assert.match(p.stderr, /does not name sha256:a+ after tagging/)
})

test('bad arguments are refused', () => {
  const r = registry()
  for (const [digest, version] of [['sha256:abc', '1.0.0'], [A, 'latest'], [A, '1.0']]) {
    const p = r.promote(digest, version, [])
    assert.equal(p.status, 1, `${digest} ${version}`)
  }
  assert.deepEqual(r.writes(), [])
})
