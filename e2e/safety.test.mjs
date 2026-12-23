import assert from 'node:assert/strict'
import { spawnSync } from 'node:child_process'
import { cpSync, existsSync, mkdirSync, mkdtempSync, readFileSync, readdirSync, rmSync, writeFileSync } from 'node:fs'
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
    ({ title, tests: [{ status: /^(two tabs|identity providers):/.test(title) ? 'skipped' : 'expected', results: [] }] })))

function summary(dir, scenarios, message = '', env = {}) {
  writeFileSync(join(dir, 'results.json'), JSON.stringify({ suites: [{ specs: scenarios }], errors: [{ message }] }))
  return spawnSync(process.execPath, ['summary.mjs'], { cwd: dir, encoding: 'utf8', env: { KUBEBENCH_ADMIN_PASSWORD: 'original"value', ...env } })
}

/** The scenarios with the two-tab one passed instead of skipped. */
const passed = specs.map(s => ({ ...s, tests: [{ status: 'expected', results: [] }] }))

test('summary rejects a duplicate replacing a required scenario', t => {
  const dir = sandbox(t)
  assert.equal(summary(dir, passed).status, 0)
  assert.equal(summary(dir, [passed[1], ...passed.slice(1)]).status, 1)
})

test('summary fails a skipped two-tab scenario unless the run is declared single-cluster', t => {
  const dir = sandbox(t)
  const refused = summary(dir, specs)
  assert.equal(refused.status, 1)
  assert.match(refused.stdout, /FAIL skipped .*two tabs/)
  const single = summary(dir, specs, '', { E2E_SINGLE_CLUSTER: '1' })
  assert.equal(single.status, 0)
  assert.match(single.stdout, /^ok +skipped .*two tabs/m)
  assert.match(single.stdout + single.stderr, /WARNING.*E2E_SINGLE_CLUSTER=1.*two-tab scenario did not run/)
})

test('summary accepts skipped identity-provider scenarios only in a run without E2E_IDP=1', t => {
  const dir = sandbox(t)
  const idp = passed.map(s => s.title.startsWith('identity providers:') ? { ...s, tests: [{ status: 'skipped', results: [] }] } : s)
  assert.ok(idp.filter(s => s.tests[0].status === 'skipped').length >= 2)
  assert.equal(summary(dir, idp).status, 0)
  const refused = summary(dir, idp, '', { E2E_IDP: '1', E2E_IDP_PASSWORD: 'provider-secret' })
  assert.equal(refused.status, 1)
  assert.match(refused.stdout, /^FAIL skipped .*identity providers/m)
})

test('summary scrubs the identity-provider password', t => {
  const dir = sandbox(t)
  const result = summary(dir, [], 'login with provider-secret failed', { E2E_IDP: '1', E2E_IDP_PASSWORD: 'provider-secret' })
  assert.equal(result.status, 1)
  assert.doesNotMatch(readFileSync(join(dir, 'results.json'), 'utf8'), /provider-secret/)
})

test('e2e.sh refuses a run without a second cluster before contacting anything', t => {
  const dir = sandbox(t)
  const env = {
    PATH: process.env.PATH, KUBECONFIG: kubeconfigFile(dir, 'first', 'k3d-test'),
    KUBEBENCH_URL: 'http://127.0.0.1:1', KUBEBENCH_ADMIN_PASSWORD: 'unused',
  }
  const run = extra => spawnSync('bash', [join(root, '../scripts/e2e.sh')], { encoding: 'utf8', env: { ...env, ...extra } })
  const refused = run({})
  assert.equal(refused.status, 2)
  assert.match(refused.stderr, /KUBECONFIG2 is required.*E2E_SINGLE_CLUSTER=1/)
  const same = run({ KUBECONFIG2: kubeconfigFile(dir, 'second', 'k3d-other') })
  assert.equal(same.status, 2)
  assert.match(same.stderr, /KUBECONFIG2 names the same API server as KUBECONFIG/)
})

test('summary scrubs bootstrap and run passwords even on failure', t => {
  const dir = sandbox(t)
  mkdirSync(join(dir, '.state'))
  writeFileSync(join(dir, '.state/run.json'), JSON.stringify({ adminPassword: 'temporary', alice: { password: 'generated' } }))
  assert.equal(summary(dir, [], 'original"value temporary generated').status, 1)
  const report = JSON.parse(readFileSync(join(dir, 'results.json'), 'utf8'))
  assert.doesNotMatch(report.errors[0].message, /original|temporary|generated/)
})

const SERVER = 'https://127.0.0.1:1'

/** A kubeconfig that no command can reach: port 1 on loopback, nothing listens there. */
function kubeconfigFile(dir, name, context, server = SERVER) {
  const file = join(dir, name + '.kubeconfig')
  writeFileSync(file, JSON.stringify({
    apiVersion: 'v1', kind: 'Config', 'current-context': context,
    clusters: [{ name: 'c', cluster: { server } }],
    contexts: [{ name: context, context: { cluster: 'c', user: 'u' } }],
    users: [{ name: 'u', user: { token: 'unused' } }],
  }))
  return file
}

async function fixtures(t, { context = 'k3d-test', server = SERVER, env = {} } = {}) {
  const dir = sandbox(t)
  const saved = { ...process.env }
  t.after(() => { process.env = saved })
  Object.assign(process.env, {
    KUBECONFIG: kubeconfigFile(dir, 'first', context, server), KUBECONFIG2: '', E2E_ALLOW_ANY_CLUSTER: '',
    KUBEBENCH_URL: 'http://127.0.0.1:1', KUBEBENCH_ADMIN_PASSWORD: 'original', ...env,
  })
  const { KubeBench } = await import(join(dir, 'lib/kubebench.ts'))
  const { Kubectl } = await import(join(dir, 'lib/kubectl.ts'))
  const calls = []
  const kb = {
    clusters: [{ id: 1, name: 'test', server: SERVER + '/' }],
    login: async () => ({ mustChangePassword: false }),
    changePassword: async () => { calls.push('changePassword') },
    markVersionSeen: async () => {},
    dispose: async () => {},
    send: async (method, path) => {
      calls.push(method + ' ' + path)
      return method === 'GET' && path === '/api/clusters' ? kb.clusters : [{ id: 1, name: 'test' }]
    },
  }
  KubeBench.open = async () => kb
  Kubectl.prototype.run = args => { calls.push('kubectl ' + args[0]); return '' }
  return { dir, kb, calls, Kubectl, kubeconfigFile: (...a) => kubeconfigFile(dir, ...a), ...await import(join(dir, 'lib/fixtures.ts')) }
}

/** Calls that change something: anything but sign-in, reads and kubectl get. */
const writes = calls => calls.filter(c => !/^(GET |kubectl (get|config))/.test(c))

test('setup refuses a context that is not a disposable cluster before signing in', async t => {
  const f = await fixtures(t, { context: 'production' })
  let signedIn = false
  f.kb.login = async () => { signedIn = true; return { mustChangePassword: false } }
  await assert.rejects(f.setup(), /context 'production' is not a disposable k3d\/kind\/minikube cluster/)
  assert.equal(signedIn, false)
  assert.deepEqual(writes(f.calls), [])
  assert.equal(existsSync(f.stateFile), false)
})

test('setup refuses a non-disposable second cluster', async t => {
  const f = await fixtures(t)
  process.env.KUBECONFIG2 = f.kubeconfigFile('second', 'admin@production', 'https://127.0.0.1:2')
  await assert.rejects(f.setup(), /context 'admin@production' is not a disposable/)
  assert.deepEqual(writes(f.calls), [])
})

test('setup refuses an API server that matches no KubeBench cluster before any write', async t => {
  const f = await fixtures(t, { server: 'https://127.0.0.1:2' })
  f.kb.login = async () => ({ mustChangePassword: true })
  await assert.rejects(f.setup(), /https:\/\/127\.0\.0\.1:2 matches no KubeBench cluster/)
  assert.deepEqual(writes(f.calls), [])
  assert.equal(existsSync(f.stateFile), false)
})

test('setup matches the KubeBench cluster by API server, not by position', async t => {
  const f = await fixtures(t, { server: 'HTTPS://127.0.0.1:2/' })
  f.kb.clusters = [
    { id: 1, name: 'other', server: 'https://127.0.0.1:3', impersonation: { enabled: false } },
    { id: 7, name: 'target', server: 'https://127.0.0.1:2', impersonation: { enabled: false } },
  ]
  f.Kubectl.prototype.run = () => { throw Error('stop') }
  await assert.rejects(f.setup(), /stop/)
  assert.ok(f.calls.includes('PATCH /api/clusters/7'), 'cleanup restores the matched cluster')
  assert.ok(!f.calls.some(c => c.startsWith('PATCH /api/clusters/1')))
})

test('setup refuses a target that matches several KubeBench clusters', async t => {
  const f = await fixtures(t, { server: 'https://127.0.0.1:443' })
  f.kb.clusters = [{ id: 1, name: 'a', server: 'https://127.0.0.1' }, { id: 2, name: 'b', server: 'https://127.0.0.1:443/' }]
  await assert.rejects(f.setup(), /matches 2 KubeBench clusters/)
  assert.deepEqual(writes(f.calls), [])
})

test('E2E_ALLOW_ANY_CLUSTER=1 accepts any context', async t => {
  const f = await fixtures(t, { context: 'production', env: { E2E_ALLOW_ANY_CLUSTER: '1' } })
  f.Kubectl.prototype.run = () => { throw Error('stop') }
  await assert.rejects(f.setup(), /stop/)
  assert.ok(f.calls.includes('GET /api/clusters'))
})

test('teardown refuses a non-disposable context and keeps the run state', async t => {
  const f = await fixtures(t)
  mkdirSync(join(f.stateFile, '..'))
  writeFileSync(f.stateFile, JSON.stringify({ run: 'run', server: SERVER, clusterId: 1, created: [], userIds: [2] }))
  const result = spawnSync(process.execPath, ['lib/cli.ts', 'teardown'], {
    cwd: f.dir, encoding: 'utf8', env: { ...process.env, KUBECONFIG: f.kubeconfigFile('prod', 'production') },
  })
  assert.notEqual(result.status, 0)
  assert.match(result.stderr, /context 'production' is not a disposable/)
  assert.ok(existsSync(f.stateFile))
})

test('teardown refuses a kubeconfig that now names another API server', async t => {
  const f = await fixtures(t)
  mkdirSync(join(f.stateFile, '..'))
  const created = [{ kind: 'Namespace', name: 'run-a', uid: 'ns', apiVersion: 'v1' }]
  writeFileSync(f.stateFile, JSON.stringify({ run: 'run', server: 'https://127.0.0.1:2', clusterId: 1, created, userIds: [2] }))
  await assert.rejects(f.teardown(), /KUBECONFIG names https:\/\/127\.0\.0\.1:1, the run used https:\/\/127\.0\.0\.1:2/)
  assert.deepEqual(writes(f.calls), [])
  assert.ok(existsSync(f.stateFile))
})

test('teardown deletes the second KubeBench cluster by its ID, only while ID, server and name still match', async t => {
  const SECOND = 'https://127.0.0.1:2'
  const run = async (clusters) => {
    const f = await fixtures(t)
    process.env.KUBECONFIG2 = f.kubeconfigFile('second', 'k3d-second', SECOND)
    mkdirSync(join(f.stateFile, '..'), { recursive: true })
    const second = { name: 'run-second', id: 9, ns: 'run-x', deployment: 'run-same', server: SECOND }
    writeFileSync(f.stateFile, JSON.stringify({ run: 'run', server: SERVER, created: [], userIds: [], second }))
    f.kb.clusters = clusters
    const result = await f.teardown().then(() => null, e => e)
    return { calls: f.calls.filter(c => c.startsWith('DELETE ')), result }
  }
  const ok = await run([{ id: 1, name: 'test', server: SERVER }, { id: 9, name: 'run-second', server: SECOND }])
  assert.equal(ok.result, null)
  assert.deepEqual(ok.calls, ['DELETE /api/clusters/9'])
  const renamed = await run([{ id: 9, name: 'someone-else', server: SECOND }, { id: 3, name: 'run-second', server: SECOND }])
  assert.match(String(renamed.result), /cluster 9 is no longer run-second/)
  assert.deepEqual(renamed.calls, [])
  const moved = await run([{ id: 9, name: 'run-second', server: 'https://127.0.0.1:3' }])
  assert.match(String(moved.result), /cluster 9 is no longer https:\/\/127\.0\.0\.1:2/)
  assert.deepEqual(moved.calls, [])
})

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
    request: { get: async () => ({ json: async () => ({ local: true, providers: [] }) }) },
    getByLabel: label => label === 'Password' ? new Locator() : { fill: async () => {} },
  }
  await assert.rejects(signIn(page, { username: 'user', password: 'sensitive' }), { message: 'password entry failed' })
})

test('cluster version probe has a request timeout', () => {
  assert.match(readFileSync(join(root, '../scripts/e2e.sh'), 'utf8'), /--request-timeout=\d+s get --raw \/version/)
})

test('restoration failure retains state without exposing either password', async t => {
  const f = await fixtures(t)
  const state = { server: SERVER, adminPasswordChanged: true, adminPassword: 'temporary', userIds: [], created: [] }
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
  writeFileSync(f.stateFile, JSON.stringify({ run: 'run', server: SERVER, created, userIds: [] }))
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
