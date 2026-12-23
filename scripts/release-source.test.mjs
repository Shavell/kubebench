// Self-tests of scripts/release-source.sh: node --test scripts/release-source.test.mjs
//
// Each test builds a throwaway "origin" repository with a main branch, a
// side branch and tags, clones it, and runs the script in the clone, as the
// release workflow does after actions/checkout.
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { spawnSync } from 'node:child_process'
import { mkdtempSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { dirname, join } from 'node:path'
import { fileURLToPath } from 'node:url'

const script = join(dirname(fileURLToPath(import.meta.url)), 'release-source.sh')

const env = {
  ...process.env,
  GIT_AUTHOR_NAME: 'test',
  GIT_AUTHOR_EMAIL: 'test@example.com',
  GIT_COMMITTER_NAME: 'test',
  GIT_COMMITTER_EMAIL: 'test@example.com',
  GIT_CONFIG_GLOBAL: '/dev/null',
  GIT_CONFIG_NOSYSTEM: '1',
}

function git(cwd, ...args) {
  const r = spawnSync('git', args, { cwd, env, encoding: 'utf8' })
  assert.equal(r.status, 0, `git ${args.join(' ')}: ${r.stderr}`)
  return r.stdout.trim()
}

function commit(dir, name) {
  writeFileSync(join(dir, name), name)
  git(dir, 'add', name)
  git(dir, 'commit', '-q', '-m', name)
  return git(dir, 'rev-parse', 'HEAD')
}

// origin: main with v1.0.0 (annotated) and v1.1.0-rc.1 (lightweight);
// branch "side" off main with v1.0.1-side, which main never merged.
function setup() {
  const root = mkdtempSync(join(tmpdir(), 'release-source-'))
  const work = join(root, 'work')
  git(root, 'init', '-q', '-b', 'main', work)
  const first = commit(work, 'a')
  git(work, 'tag', '-a', 'v1.0.0', '-m', 'v1.0.0')
  const second = commit(work, 'b')
  git(work, 'tag', 'v1.1.0-rc.1')
  git(work, 'tag', 'vfoo')
  git(work, 'switch', '-q', '-c', 'side', first)
  const side = commit(work, 'c')
  git(work, 'tag', '-a', 'v1.0.1-side', '-m', 'side')
  git(work, 'switch', '-q', 'main')
  git(root, 'clone', '-q', '--bare', work, join(root, 'origin.git'))
  const clone = join(root, 'clone')
  git(root, 'clone', '-q', join(root, 'origin.git'), clone)
  return { clone, first, second, side }
}

const verify = (cwd, ref) => spawnSync('bash', [script, ref], { cwd, env, encoding: 'utf8' })

test('a tag on main is released from its commit', () => {
  const { clone, first, second } = setup()
  let r = verify(clone, 'refs/tags/v1.0.0')
  assert.equal(r.status, 0, r.stderr)
  assert.equal(r.stdout, `tag=v1.0.0\nversion=1.0.0\nsha=${first}\n`)
  r = verify(clone, 'refs/tags/v1.1.0-rc.1')
  assert.equal(r.status, 0, r.stderr)
  assert.equal(r.stdout, `tag=v1.1.0-rc.1\nversion=1.1.0-rc.1\nsha=${second}\n`)
})

test('a run on a branch is refused, main included', () => {
  const { clone } = setup()
  for (const ref of ['refs/heads/main', 'refs/heads/side', 'refs/pull/1/merge']) {
    const r = verify(clone, ref)
    assert.equal(r.status, 1, ref)
    assert.match(r.stderr, /only from a v\* tag/, ref)
    assert.equal(r.stdout, '', ref)
  }
})

test('a tag whose commit is not on main is refused', () => {
  const { clone, side } = setup()
  const r = verify(clone, 'refs/tags/v1.0.1-side')
  assert.equal(r.status, 1)
  assert.match(r.stderr, new RegExp(`${side.slice(0, 12)}.* is not on main`))
  assert.equal(r.stdout, '')
})

test('a tag that is no version or does not exist is refused', () => {
  const { clone } = setup()
  let r = verify(clone, 'refs/tags/vfoo')
  assert.equal(r.status, 1)
  assert.match(r.stderr, /must look like v1\.2\.3/)
  r = verify(clone, 'refs/tags/v9.9.9')
  assert.equal(r.status, 1)
  assert.match(r.stderr, /tag v9\.9\.9 does not exist/)
})
