// Prints per-test status and duration from e2e/results.json and exits non-zero
// when a mandatory scenario did not run. The two-tab scenario may skip only in
// a run declared single-cluster (E2E_SINGLE_CLUSTER=1), with a warning.
import { existsSync, readFileSync, writeFileSync } from 'node:fs'

const twoTabs = 'two tabs: a scale made in a tab that shows cluster A must not change cluster B'
const singleCluster = process.env.E2E_SINGLE_CLUSTER === '1'
/** Scenarios this run may skip. */
const optional = new Set(singleCluster ? [twoTabs] : [])
const expected = new Set([
  'sign-in: a real user reaches the workbench as their own Kubernetes identity',
  'sign-in: a wrong password does not reach the workbench',
  'pod list: the names and namespaces on screen are the ones kubectl lists for the same user',
  'isolation: alice cannot see the namespace of bob',
  'isolation: bob cannot see the namespace of alice',
  'admission: a policy whose bindings the user may not list shows Unknown, never Unbound',
  'demo: ?demo opens the sample workbench and leaves the real cluster alone',
  twoTabs,
  'argo-cd: selective sync requires a current selection and writes exactly that resource',
  'helm: malformed dry runs create nothing and install preserves the preview',
  'helm: an operator install that Kubernetes RBAC does not allow is refused by the cluster',
  'volume: an operator can expand a bound claim without listing classes',
  'redaction: viewer lists, YAML and passthrough never expose cloud-init data',
  'stream identity: changing a local role group ends an existing watch',
  'action permissions: who may only scale can scale and cannot restart or delete',
])

const file = new URL('./results.json', import.meta.url)
const stateFile = new URL('./.state/run.json', import.meta.url)
const state = existsSync(stateFile) ? JSON.parse(readFileSync(stateFile, 'utf8')) : {}
const secrets = [process.env.KUBEBENCH_ADMIN_PASSWORD, state.adminPassword, state.alice?.password, state.bob?.password, state.carol?.password, state.operator?.password]
  .filter(Boolean).sort((a, b) => b.length - a.length)
function scrub(value) {
  for (const secret of secrets) value = value.replaceAll(secret, '[redacted]')
  return value
}
const results = JSON.parse(readFileSync(file, 'utf8'))
writeFileSync(file, JSON.stringify(results, (_, value) => typeof value === 'string' ? scrub(value) : value, 2))

const tests = []
const walk = (suite) => {
  for (const spec of suite.specs ?? []) for (const t of spec.tests) tests.push({ title: spec.title, status: t.status, ms: t.results.reduce((n, r) => n + r.duration, 0) })
  for (const s of suite.suites ?? []) walk(s)
}
for (const s of results.suites) walk(s)

let bad = 0
for (const t of tests) {
  const ok = expected.delete(t.title) && (t.status === 'expected' || (t.status === 'skipped' && optional.has(t.title)))
  if (!ok) bad++
  console.log(scrub(`${ok ? 'ok  ' : 'FAIL'} ${t.status.padEnd(10)} ${String(t.ms).padStart(6)} ms  ${t.title}`))
}
for (const title of expected) console.log(scrub(`FAIL missing: ${title}`))
if (singleCluster && tests.some(t => t.title === twoTabs && t.status === 'skipped')) {
  console.log('WARNING: E2E_SINGLE_CLUSTER=1: the two-tab scenario did not run; this run does not count as a full e2e pass')
}
process.exit(bad || expected.size ? 1 : 0)
