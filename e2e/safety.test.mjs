import assert from 'node:assert/strict'
import { spawnSync } from 'node:child_process'
import { cpSync, mkdirSync, mkdtempSync, readFileSync, readdirSync, rmSync, writeFileSync } from 'node:fs'
import { join } from 'node:path'
import test from 'node:test'

const root = import.meta.dirname
function sandbox(t) {
  mkdirSync(join(root, '.state'), { recursive: true })
  const dir = mkdtempSync(join(root, '.state/check-'))
  t.after(() => rmSync(dir, { recursive: true }))
  cpSync(join(root, 'lib'), join(dir, 'lib'), { recursive: true })
  cpSync(join(root, 'summary.mjs'), join(dir, 'summary.mjs'))
  return dir
}

const specs = readdirSync(root).filter(f => f.endsWith('.spec.ts')).sort().flatMap(f =>
  [...readFileSync(join(root, f), 'utf8').matchAll(/^test\('([^']+)'/gm)].map(([, title]) =>
    ({ title, tests: [{ status: title.startsWith('two tabs') ? 'skipped' : 'expected', results: [] }] })))

function summary(dir, scenarios, message = '') {
  writeFileSync(join(dir, 'results.json'), JSON.stringify({ suites: [{ specs: scenarios }], errors: [{ message }] }))
  return spawnSync(process.execPath, ['summary.mjs'], { cwd: dir, encoding: 'utf8', env: { KUBEBENCH_ADMIN_PASSWORD: 'original"value' } })
}

test('summary rejects a duplicate replacing a required scenario', t => {
  const dir = sandbox(t)
  assert.equal(summary(dir, specs).status, 0)
  assert.equal(summary(dir, [specs[1], ...specs.slice(1)]).status, 1)
})

test('summary scrubs bootstrap and run passwords even on failure', t => {
  const dir = sandbox(t)
  mkdirSync(join(dir, '.state'))
  writeFileSync(join(dir, '.state/run.json'), JSON.stringify({ adminPassword: 'temporary', alice: { password: 'generated' } }))
  assert.equal(summary(dir, [], 'original"value temporary generated').status, 1)
  const report = JSON.parse(readFileSync(join(dir, 'results.json'), 'utf8'))
  assert.doesNotMatch(report.errors[0].message, /original|temporary|generated/)
})

async function fixtures(t) {
  const dir = sandbox(t)
  Object.assign(process.env, { KUBECONFIG: 'unused', KUBECONFIG2: '', KUBEBENCH_URL: 'unused', KUBEBENCH_ADMIN_PASSWORD: 'original' })
  const { KubeBench } = await import(join(dir, 'lib/kubebench.ts'))
  const { Kubectl } = await import(join(dir, 'lib/kubectl.ts'))
  const kb = {
    login: async () => ({ mustChangePassword: false }),
    markVersionSeen: async () => {},
    dispose: async () => {},
    send: async () => [{ id: 1, name: 'test' }],
  }
  KubeBench.open = async () => kb
  Kubectl.prototype.run = () => ''
  return { kb, Kubectl, ...await import(join(dir, 'lib/fixtures.ts')) }
}

test('failed sign-in after rotation still restores the original password', async t => {
  const f = await fixtures(t)
  let current = 'original'
  let attempts = 0
  f.kb.login = async (_, password) => {
    if (++attempts === 2 || password !== current) throw Error('login failed')
    return { mustChangePassword: true }
  }
  const changes = []
  f.kb.changePassword = async (old, next) => {
    assert.equal(old, current)
    changes.push(f.loadState().adminPasswordChanged)
    current = next
  }
  await assert.rejects(f.setup(), /admin sign-in/)
  assert.deepEqual(changes, [true, true])
  assert.equal(current, 'original')
})

test('a collision only cleans up the first successful create with its UID', async t => {
  const f = await fixtures(t)
  const commands = []
  let deletion
  f.Kubectl.prototype.run = (args, opts) => {
    commands.push(args[0])
    if (args[0] === 'create') {
      if (commands.length > 1) throw Error('already exists')
      return 'first'
    }
    if (args[0] === 'get') return 'first'
    if (args[0] === 'delete') {
      deletion = { raw: args.includes('--raw'), uid: JSON.parse(opts.input).preconditions.uid }
    }
    return ''
  }
  await assert.rejects(f.setup(), /already exists/)
  assert.deepEqual(deletion, { raw: true, uid: 'first' })
  assert.deepEqual(commands.filter(c => c !== 'get' && c !== 'wait'), ['create', 'create', 'delete'])
})

test('password entry failures hide the value', async () => {
  const { signIn } = await import('./lib/ui.ts')
  class Locator {
    async isEditable() { return true }
    async fill(value) { throw Error('fill ' + value) }
    async evaluate(_, value) { throw Error('evaluate ' + value) }
  }
  const page = {
    goto: async () => {},
    getByLabel: label => label === 'Password' ? new Locator() : { fill: async () => {} },
  }
  await assert.rejects(signIn(page, { username: 'user', password: 'sensitive' }), { message: 'password entry failed' })
})

test('cluster version probe has a request timeout', () => {
  assert.match(readFileSync(join(root, '../scripts/e2e.sh'), 'utf8'), /--request-timeout=\d+s get --raw \/version/)
})

test('restoration failure retains state without exposing either password', async t => {
  const f = await fixtures(t)
  const state = { adminPasswordChanged: true, adminPassword: 'temporary', userIds: [], created: [] }
  mkdirSync(join(f.stateFile, '..'))
  writeFileSync(f.stateFile, JSON.stringify(state))
  f.kb.changePassword = async (old, next) => { throw Error(old + next) }
  await assert.rejects(f.teardown(), err => /retained/.test(err.message) && !/temporary|original/.test(err.message))
  assert.deepEqual(f.loadState(), state)
  const attempts = []
  f.kb.login = async (_, password) => {
    attempts.push(password)
    if (password !== 'original') throw Error('login failed')
  }
  await f.teardown()
  assert.deepEqual(attempts, ['temporary', 'original'])
})

test('a replacement fixture survives cleanup including namespace deletion', async t => {
  const f = await fixtures(t)
  const created = [
    { kind: 'Namespace', name: 'run-a', uid: 'ns', apiVersion: 'v1' },
    { kind: 'Deployment', name: 'run-web', namespace: 'run-a', uid: 'old', apiVersion: 'apps/v1' },
  ]
  mkdirSync(join(f.stateFile, '..'))
  writeFileSync(f.stateFile, JSON.stringify({ run: 'run', created, userIds: [] }))
  const deleted = []
  f.Kubectl.prototype.run = args => {
    if (args[0] === 'delete') deleted.push(args[2])
    return args[1] === 'namespace' ? 'ns' : 'replacement'
  }
  await assert.rejects(f.teardown(), /UID changed/)
  assert.deepEqual(deleted, [])
})

test('fixed-name definitions require a successful create, the original UID and an empty collection', async t => {
  const f = await fixtures(t)
  const k = new f.Kubectl('unused')
  const s = { run: 'run', created: [] }
  const install = () => f.installCrd(s, k, 'Application', 'argoproj.io/v1alpha1')
  k.run = () => { throw Error('already exists') }
  assert.throws(install, /already exists/)
  assert.deepEqual(s.created, [])

  let current = 'original'
  let instances = 'application/foreign'
  const deleted = []
  k.run = (args, opts) => {
    if (args[0] === 'create') return 'original'
    if (args[0] === 'get') return args.includes('-A') ? instances : current
    if (args[0] === 'delete') deleted.push([args[2], JSON.parse(opts.input).preconditions.uid])
    return ''
  }
  const name = install()
  const remove = () => k.remove(f.loadState().created[0], s.run)
  assert.throws(remove, /remaining instances/)
  instances = ''
  current = 'replacement'
  assert.throws(remove, /UID changed/)
  assert.deepEqual(deleted, [])
  current = 'original'
  remove()
  assert.deepEqual(deleted, [['/apis/apiextensions.k8s.io/v1/customresourcedefinitions/' + name, 'original']])
})
