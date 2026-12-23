import { execFileSync, spawnSync } from 'node:child_process'

export type Manifest = {
  kind: string
  apiVersion: string
  metadata: { name: string; namespace?: string; labels: Record<string, string> }
  [key: string]: unknown
}
export type Fixture = { kind: string; apiVersion: string; name: string; namespace?: string; uid: string }

// These API names are fixed. Only the UID returned by create authorizes deletion.
const definitions = new Set([
  'applications.argoproj.io', 'virtualmachines.kubevirt.io', 'virtualmachinesnapshotcontents.snapshot.kubevirt.io',
])

function validName(kind: string, name: string, run: string): boolean {
  if (kind === 'CustomResourceDefinition') return definitions.has(name)
  // The Helm scenario's releases: revision 1 (install) and 2 (a failed
  // upgrade), and the operator's install that the cluster must refuse.
  if (kind === 'Secret') {
    return ['v1', 'v2'].some((v) => name === 'sh.helm.release.v1.' + run + '-chart.' + v) || name === 'sh.helm.release.v1.' + run + '-op.v1'
  }
  return name.startsWith(run + '-')
}

/** kubectl against one explicit kubeconfig; never the default one. */
export class Kubectl {
  readonly kubeconfig: string
  constructor(kubeconfig: string) {
    this.kubeconfig = kubeconfig
  }

  private args(a: string[], as?: string): string[] {
    return ['--kubeconfig', this.kubeconfig, '--request-timeout=60s', ...(as ? ['--as', as] : []), ...a]
  }

  /** Runs kubectl (optionally as an impersonated user) and returns stdout; throws on failure. */
  run(a: string[], opts: { as?: string; input?: string } = {}): string {
    return execFileSync('kubectl', this.args(a, opts.as), { encoding: 'utf8', input: opts.input, stdio: ['pipe', 'pipe', 'pipe'] })
  }

  /** Like run, but returns the exit status and output instead of throwing. */
  try(a: string[], opts: { as?: string } = {}): { ok: boolean; stdout: string; stderr: string } {
    const r = spawnSync('kubectl', this.args(a, opts.as), { encoding: 'utf8' })
    return { ok: r.status === 0, stdout: r.stdout ?? '', stderr: r.stderr ?? '' }
  }

  create(manifest: Manifest, run: string): Fixture {
    const { kind, apiVersion, metadata: { name, namespace } } = manifest
    if (!validName(kind, name, run) || manifest.metadata.labels['kubebench-e2e/run'] !== run) throw new Error('fixture name missing run id')
    const uid = this.run(['create', '-f', '-', '-o', 'jsonpath={.metadata.uid}'], { input: JSON.stringify(manifest) }).trim()
    if (!uid) throw new Error('missing fixture UID')
    return { kind, apiVersion, name, namespace, uid }
  }

  remove({ kind, apiVersion, name, namespace, uid }: Fixture, run: string): void {
    if (!uid || !validName(kind, name, run)) throw new Error('invalid fixture identity')
    const resource = kind === 'ValidatingAdmissionPolicy' ? 'validatingadmissionpolicies'
      : kind === 'StorageClass' ? 'storageclasses' : kind.toLowerCase() + 's'
    const qualified = resource + '.' + apiVersion.split('/')[0]
    // A cleanup retry may follow a successful deletion of the definition.
    if (definitions.has(qualified) && !this.run(['get', 'crd', qualified, '--ignore-not-found', '-o', 'name']).trim()) return
    const target = [definitions.has(qualified) ? qualified : kind.toLowerCase(), name, ...(namespace ? ['-n', namespace] : [])]
    const current = this.run(['get', ...target, '--ignore-not-found', '-o', 'jsonpath={.metadata.uid}']).trim()
    if (!current) return
    if (current !== uid) throw new Error(`UID changed for ${kind}/${name}`)
    // The server also checks the UID in case the object was replaced after the get.
    const api = apiVersion === 'v1' ? '/api/v1' : '/apis/' + apiVersion
    const scope = namespace ? '/namespaces/' + namespace : ''
    if (kind === 'CustomResourceDefinition' && this.run(['get', name, '-A', '-o', 'name']).trim()) {
      throw new Error('refusing to cascade over remaining instances of ' + name)
    }
    const input = JSON.stringify({ apiVersion: 'v1', kind: 'DeleteOptions', preconditions: { uid } })
    this.run(['delete', '--raw', `${api}${scope}/${resource}/${name}`, '-f', '-'], { input })
    this.run(['wait', '--for=delete', ...target, '--timeout=120s'])
  }

  json<T>(a: string[], opts: { as?: string } = {}): T {
    return JSON.parse(this.run([...a, '-o', 'json'], opts)) as T
  }

  /** Names of the Pods in a namespace, as the identity sees them. */
  podNames(namespace: string, as?: string): string[] {
    const l = this.json<{ items: { metadata: { name: string } }[] }>(['get', 'pods', '-n', namespace], { as })
    return l.items.map((p) => p.metadata.name).sort()
  }

  replicas(namespace: string, name: string): number {
    return Number(this.run(['get', 'deployment', name, '-n', namespace, '-o', 'jsonpath={.spec.replicas}']))
  }
}
