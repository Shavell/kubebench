import { randomBytes } from 'node:crypto'
import { existsSync, mkdirSync, readFileSync, rmSync, writeFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import { fileURLToPath } from 'node:url'
import { adminPassword, baseURL, image, kubeconfig, kubeconfig2 } from './env.ts'
import { KubeBench, type ClusterEntry } from './kubebench.ts'
import { Kubectl, type Fixture, type Manifest } from './kubectl.ts'

const here = dirname(fileURLToPath(import.meta.url))
/** Run state for the tests and for the crash cleanup; holds passwords, so mode 0600 and git-ignored. */
export const stateFile = join(here, '..', '.state', 'run.json')
export const LABEL = 'kubebench-e2e/run'

export type Person = { username: string; password: string; k8sUser: string }
export type State = {
  run: string
  adminPassword: string
  created: (Fixture & { second: boolean })[]
  /** Set before attempting the bootstrap password change. */
  adminPasswordChanged: boolean
  clusterName: string
  clusterId: number
  nsA: string
  nsB: string
  deployment: string
  alice: Person
  bob: Person
  carol: Person
  operator: Person
  policy: string
  binding: string
  /** ClusterRoleBinding that lets carol list admission bindings. */
  bindingReader: string
  userIds: number[]
  originalImpersonation: Record<string, unknown>
  originalAllowedNamespaces: string[]
  /** The second cluster registered in KubeBench for the two-tab scenario. */
  second?: { name: string; id: number; ns: string; deployment: string }
}

const secret = () => randomBytes(12).toString('base64url')
const owned = (run: string, extra: Record<string, string> = {}) => ({ [LABEL]: run, ...extra })

export function loadState(): State {
  if (!existsSync(stateFile)) throw new Error('run state missing: global setup did not complete')
  return JSON.parse(readFileSync(stateFile, 'utf8')) as State
}

function save(s: Partial<State>): void {
  mkdirSync(dirname(stateFile), { recursive: true, mode: 0o700 })
  writeFileSync(stateFile, JSON.stringify(s), { mode: 0o600 })
}

/** Signs in as the bootstrap admin, whatever state a previous run left it in. */
async function adminSession(s: State): Promise<KubeBench> {
  const kb = await KubeBench.open(baseURL())
  const orig = adminPassword()
  try {
    const r = await kb.login('admin', orig)
    s.adminPasswordChanged = r.mustChangePassword
    if (!r.mustChangePassword) s.adminPassword = orig
    save(s)
    if (r.mustChangePassword) {
      await kb.changePassword(orig, s.adminPassword)
      await kb.login('admin', s.adminPassword)
    }
    await kb.markVersionSeen()
    return kb
  } catch {
    await kb.dispose()
    throw new Error('admin sign-in or password change failed')
  }
}

export function create(s: State, k: Kubectl, manifests: Manifest[], second = false): void {
  for (const manifest of manifests) {
    record(s, k.create(manifest, s.run), second)
  }
}

export function record(s: State, fixture: Fixture, second = false): void {
  s.created.push({ ...fixture, second })
  save(s)
}

export function grant(s: State, k: Kubectl, person: Person, suffix: string, rules: object[], namespace?: string): void {
  const kind = namespace ? 'Role' : 'ClusterRole'
  const apiGroup = 'rbac.authorization.k8s.io'
  const apiVersion = apiGroup + '/v1'
  const name = s.run + '-' + suffix
  const metadata = { name, namespace, labels: owned(s.run) }
  create(s, k, [
    { apiVersion, kind, metadata, rules },
    { apiVersion, kind: kind + 'Binding', metadata, roleRef: { apiGroup, kind, name }, subjects: [{ apiGroup, kind: 'User', name: person.k8sUser }] },
  ])
}

export function installCrd(s: State, k: Kubectl, kind: string, apiVersion: string, column?: string): string {
  const [group, version] = apiVersion.split('/')
  const plural = kind.toLowerCase() + 's'
  const name = plural + '.' + group
  create(s, k, [{
    apiVersion: 'apiextensions.k8s.io/v1', kind: 'CustomResourceDefinition',
    metadata: { name, labels: owned(s.run) },
    spec: {
      group, scope: 'Namespaced', names: { kind, plural, singular: kind.toLowerCase() },
      versions: [{
        name: version, served: true, storage: true,
        schema: { openAPIV3Schema: { type: 'object', 'x-kubernetes-preserve-unknown-fields': true } },
        additionalPrinterColumns: column ? [{ name: 'CloudData', type: 'string', jsonPath: column }] : [],
      }],
    },
  }])
  k.run(['wait', '--for=condition=Established', 'crd/' + name, '--timeout=30s'])
  return name
}

function deployment(name: string, namespace: string, run: string): Manifest {
  const labels = owned(run, { app: name })
  return {
    apiVersion: 'apps/v1',
    kind: 'Deployment',
    metadata: { name, namespace, labels },
    spec: {
      replicas: 1,
      selector: { matchLabels: { app: name } },
      template: {
        metadata: { labels },
        spec: { terminationGracePeriodSeconds: 0, containers: [{ name: 'main', image: image(), imagePullPolicy: 'IfNotPresent', command: ['sleep', '3600'] }] },
      },
    },
  }
}

const readRole = (name: string, namespace: string, run: string, user: string): Manifest[] => [
  {
    apiVersion: 'rbac.authorization.k8s.io/v1',
    kind: 'Role',
    metadata: { name, namespace, labels: owned(run) },
    rules: [
      { apiGroups: [''], resources: ['pods', 'pods/log', 'services', 'events', 'configmaps'], verbs: ['get', 'list', 'watch'] },
      { apiGroups: ['apps'], resources: ['deployments', 'replicasets', 'statefulsets', 'daemonsets'], verbs: ['get', 'list', 'watch'] },
    ],
  },
  {
    apiVersion: 'rbac.authorization.k8s.io/v1',
    kind: 'RoleBinding',
    metadata: { name, namespace, labels: owned(run) },
    roleRef: { apiGroup: 'rbac.authorization.k8s.io', kind: 'Role', name },
    subjects: [{ apiGroup: 'rbac.authorization.k8s.io', kind: 'User', name: user }],
  },
]

/** Creates everything the scenarios need. On any failure it removes what it made and rethrows. */
export async function setup(): Promise<void> {
  if (existsSync(stateFile)) throw new Error('previous run state exists, run cleanup first')
  const run = `e2e${Date.now().toString(36)}`
  const k = new Kubectl(kubeconfig())
  const prefix = 'kubebench:'
  const person = (n: string): Person => ({ username: `${run}-${n}`, password: secret(), k8sUser: `${prefix}${run}-${n}` })
  const s: State = {
    run,
    created: [],
    adminPassword: secret(),
    adminPasswordChanged: false,
    clusterName: '',
    clusterId: 0,
    nsA: `${run}-a`,
    nsB: `${run}-b`,
    deployment: `${run}-web`,
    alice: person('alice'),
    bob: person('bob'),
    carol: person('carol'),
    operator: person('operator'),
    policy: `${run}-policy`,
    binding: `${run}-binding`,
    bindingReader: `${run}-binding-reader`,
    userIds: [],
    originalImpersonation: {},
    originalAllowedNamespaces: [],
  }
  save(s)
  try {
    const kb = await adminSession(s)
    try {
      await provision(s, k, kb)
    } finally {
      await kb.dispose()
    }
  } catch (e) {
    await teardown().catch((te) => console.error('cleanup after failed setup:', te))
    throw e
  }
}

async function provision(s: State, k: Kubectl, kb: KubeBench): Promise<void> {
  const run = s.run
  const ns = (name: string) => ({ apiVersion: 'v1', kind: 'Namespace', metadata: { name, labels: owned(run) } })
  const cluster = (await kb.send<ClusterEntry[]>('GET', '/api/clusters'))[0]
  if (!cluster) throw new Error('KubeBench has no cluster')
  s.clusterName = cluster.name
  s.clusterId = cluster.id
  s.originalImpersonation = cluster.impersonation ?? {}
  s.originalAllowedNamespaces = (cluster as unknown as { allowedNamespaces?: string[] }).allowedNamespaces ?? []
  save(s)

  create(s, k, [
    ns(s.nsA),
    ns(s.nsB),
    deployment(s.deployment, s.nsA, run),
    deployment(s.deployment, s.nsB, run),
    ...readRole(`${run}-reader`, s.nsA, run, s.alice.k8sUser),
    ...readRole(`${run}-reader`, s.nsB, run, s.bob.k8sUser),
    {
      apiVersion: 'rbac.authorization.k8s.io/v1',
      kind: 'ClusterRole',
      metadata: { name: `${run}-policy-reader`, labels: owned(run) },
      rules: [{ apiGroups: ['admissionregistration.k8s.io'], resources: ['validatingadmissionpolicies', 'mutatingwebhookconfigurations', 'validatingwebhookconfigurations'], verbs: ['get', 'list', 'watch'] }],
    },
    {
      apiVersion: 'rbac.authorization.k8s.io/v1',
      kind: 'ClusterRoleBinding',
      metadata: { name: `${run}-policy-reader`, labels: owned(run) },
      roleRef: { apiGroup: 'rbac.authorization.k8s.io', kind: 'ClusterRole', name: `${run}-policy-reader` },
      subjects: [{ apiGroup: 'rbac.authorization.k8s.io', kind: 'User', name: s.carol.k8sUser }],
    },
    // Carol may list the bindings until the Admission scenario withdraws this binding.
    {
      apiVersion: 'rbac.authorization.k8s.io/v1',
      kind: 'ClusterRole',
      metadata: { name: s.bindingReader, labels: owned(run) },
      rules: [{ apiGroups: ['admissionregistration.k8s.io'], resources: ['validatingadmissionpolicybindings'], verbs: ['get', 'list', 'watch'] }],
    },
    {
      apiVersion: 'rbac.authorization.k8s.io/v1',
      kind: 'ClusterRoleBinding',
      metadata: { name: s.bindingReader, labels: owned(run) },
      roleRef: { apiGroup: 'rbac.authorization.k8s.io', kind: 'ClusterRole', name: s.bindingReader },
      subjects: [{ apiGroup: 'rbac.authorization.k8s.io', kind: 'User', name: s.carol.k8sUser }],
    },
    // Impersonation is on, so the KubeBench admin needs RBAC of its own on this cluster.
    {
      apiVersion: 'rbac.authorization.k8s.io/v1',
      kind: 'ClusterRoleBinding',
      metadata: { name: `${run}-admin`, labels: owned(run) },
      roleRef: { apiGroup: 'rbac.authorization.k8s.io', kind: 'ClusterRole', name: 'cluster-admin' },
      subjects: [{ apiGroup: 'rbac.authorization.k8s.io', kind: 'User', name: 'kubebench:admin' }],
    },
    {
      apiVersion: 'admissionregistration.k8s.io/v1',
      kind: 'ValidatingAdmissionPolicy',
      metadata: { name: s.policy, labels: owned(run) },
      spec: {
        failurePolicy: 'Fail',
        matchConstraints: { resourceRules: [{ apiGroups: [''], apiVersions: ['v1'], operations: ['CREATE'], resources: ['configmaps'] }] },
        validations: [{ expression: 'true', message: 'always allowed' }],
      },
    },
    {
      apiVersion: 'admissionregistration.k8s.io/v1',
      kind: 'ValidatingAdmissionPolicyBinding',
      metadata: { name: s.binding, labels: owned(run) },
      spec: {
        policyName: s.policy,
        validationActions: ['Audit'],
        matchResources: { namespaceSelector: { matchLabels: { [LABEL]: run } } },
      },
    },
  ])

  // The first sign-in can cache the user's CRD capabilities.
  grant(s, k, s.bob, 'crd-reader', [
    { apiGroups: ['apiextensions.k8s.io'], resources: ['customresourcedefinitions'], verbs: ['get', 'list'] },
  ])

  // KubeBench side: impersonation on, the two namespaces offered, four local users.
  await kb.send('PATCH', `/api/clusters/${s.clusterId}`, {
    impersonation: { enabled: true, userPrefix: 'kubebench:' },
    allowedNamespaces: [s.nsA, s.nsB],
  })
  for (const p of [s.alice, s.bob, s.carol, s.operator]) {
    const { id } = await kb.send<{ id: number }>('POST', '/api/users', { username: p.username, password: p.password, role: 'user' })
    s.userIds.push(id)
    save(s)
    await kb.send('PUT', `/api/users/${id}/clusters`, { assignments: [{ clusterId: s.clusterId, role: p === s.operator ? 'operator' : 'viewer' }] })
    // The first sign-in demands a new password; do it here so a scenario signs in once.
    const u = await KubeBench.open(baseURL())
    try {
      const first = secret()
      await u.login(p.username, p.password)
      await u.changePassword(p.password, first)
      p.password = first
      await u.login(p.username, p.password)
      await u.markVersionSeen()
    } finally {
      await u.dispose()
    }
  }
  save(s)

  const second = kubeconfig2()
  if (second) await provisionSecond(s, kb, new Kubectl(second), second)

  k.run(['wait', '--for=condition=Available', `deployment/${s.deployment}`, '-n', s.nsA, '--timeout=120s'])
  k.run(['wait', '--for=condition=Available', `deployment/${s.deployment}`, '-n', s.nsB, '--timeout=120s'])
}

async function provisionSecond(s: State, kb: KubeBench, k2: Kubectl, path: string): Promise<void> {
  const ns = `${s.run}-x`
  const name = `${s.run}-same`
  s.second = { name: `${s.run}-second`, id: 0, ns, deployment: name }
  save(s)
  const manifests = [
    { apiVersion: 'v1', kind: 'Namespace', metadata: { name: ns, labels: owned(s.run) } },
    deployment(name, ns, s.run),
  ]
  create(s, k2, manifests, true)
  create(s, new Kubectl(kubeconfig()), manifests)
  const content = readFileSync(path, 'utf8')
  const r = await kb.send<{ id: number }>('POST', '/api/clusters', { name: s.second.name, content })
  s.second.id = r.id
  save(s)
  k2.run(['wait', '--for=condition=Available', `deployment/${name}`, '-n', ns, '--timeout=120s'])
  new Kubectl(kubeconfig()).run(['wait', '--for=condition=Available', `deployment/${name}`, '-n', ns, '--timeout=120s'])
}

/** Removes what setup created; collects every error and throws them together, so a leftover fails the run. */
export async function teardown(): Promise<void> {
  if (!existsSync(stateFile)) return
  const s = JSON.parse(readFileSync(stateFile, 'utf8')) as State
  const errors: string[] = []
  const step = async (what: string, f: () => unknown) => {
    try {
      await f()
    } catch (e) {
      errors.push(`${what}: ${(e as Error).message.split('\n')[0]}`)
    }
  }
  await step('KubeBench cleanup', async () => {
    const kb = await KubeBench.open(baseURL())
    try {
      const orig = adminPassword()
      let restore = s.adminPasswordChanged
      try {
        await kb.login('admin', s.adminPassword)
      } catch {
        await kb.login('admin', orig)
        restore = false
      }
      for (const id of s.userIds) await step(`delete user ${id}`, () => kb.send('DELETE', `/api/users/${id}`))
      if (s.second?.id) await step('delete second cluster', () => kb.send('DELETE', `/api/clusters?name=${encodeURIComponent(s.second!.name)}`))
      if (s.clusterId) {
        await step('restore cluster settings', () =>
          kb.send('PATCH', `/api/clusters/${s.clusterId}`, { impersonation: s.originalImpersonation, allowedNamespaces: s.originalAllowedNamespaces }),
        )
      }
      if (restore) await kb.changePassword(s.adminPassword, orig)
    } catch {
      throw new Error('admin login or password restoration failed')
    } finally {
      await kb.dispose()
    }
  })
  // Never cascade a namespace deletion over a replacement or an unchecked child.
  const keep = new Set<string>()
  for (const fixture of s.created.slice().reverse()) {
    const cluster = fixture.second ? 'second' : 'first'
    if (fixture.kind === 'Namespace' && keep.has(cluster + '/' + fixture.name)) continue
    try {
      const config = fixture.second ? kubeconfig2() : kubeconfig()
      if (!config) throw new Error('missing second kubeconfig')
      new Kubectl(config).remove(fixture, s.run)
    } catch (e) {
      if (fixture.namespace) keep.add(cluster + '/' + fixture.namespace)
      errors.push(`delete ${fixture.kind}/${fixture.name}: ${(e as Error).message.split('\n')[0]}`)
    }
  }
  if (errors.length === 0) rmSync(stateFile)
  else throw new Error(`cleanup incomplete, retained ${stateFile}:\n  ${errors.join('\n  ')}`)
}
