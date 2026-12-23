import { execFileSync } from 'node:child_process'
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { expect, test } from '@playwright/test'
import { baseURL, kubeconfig } from './lib/env.ts'
import { grant, LABEL, loadState, record } from './lib/fixtures.ts'
import { clusterHeaders, KubeBench } from './lib/kubebench.ts'
import { Kubectl } from './lib/kubectl.ts'
import { primaryAdmin, selectNamespace, shot } from './lib/ui.ts'

function archive(run: string) {
  const dir = mkdtempSync(join(tmpdir(), 'chart-'))
  try {
    mkdirSync(join(dir, 'sample/templates'), { recursive: true })
    writeFileSync(join(dir, 'sample/Chart.yaml'), 'apiVersion: v2\nname: sample\nversion: 0.1.0\n')
    writeFileSync(join(dir, 'sample/values.yaml'), 'marker: original\n')
    writeFileSync(join(dir, 'sample/templates/config.yaml'), `apiVersion: v1
kind: ConfigMap
metadata:
  name: {{ .Release.Name }}
  labels:
    ${LABEL}: ${run}
data:
  marker: {{ .Values.marker | quote }}
`)
    // With broken=true an upgrade renders an object the API server refuses,
    // which leaves a failed revision behind.
    writeFileSync(join(dir, 'sample/templates/broken.yaml'), `{{- if .Values.broken }}
apiVersion: v1
kind: ConfigMap
metadata:
  name: {{ .Release.Name }}-Not_A_Name
  labels:
    ${LABEL}: ${run}
{{- end }}
`)
    return execFileSync('tar', ['-czf', '-', '-C', dir, 'sample'])
  } finally {
    rmSync(dir, { recursive: true })
  }
}

test('helm: malformed dry runs create nothing and install preserves the preview', async ({ browser }) => {
  const s = loadState()
  const k = new Kubectl(kubeconfig())
  const namespace = s.nsA
  const name = s.run + '-chart'
  const secret = 'sh.helm.release.v1.' + name + '.v1'
  const failedSecret = 'sh.helm.release.v1.' + name + '.v2'
  const path = '/api/plugins/helm/install'
  const headers = clusterHeaders(s.clusterId)
  const read = (kind: string, key: string, field: string) =>
    k.run(['get', kind, key, '-n', namespace, '--ignore-not-found', '-o', 'jsonpath={' + field + '}'], { as: 'kubebench:admin' })
  const empty = () => {
    const releases = k.run(['get', 'secrets', '-n', namespace, '-l', 'owner=helm,name=' + name, '-o', 'name'], { as: 'kubebench:admin' })
    expect(releases.trim()).toBe('')
    expect(read('secret', secret, '.metadata.uid')).toBe('')
    expect(read('configmap', name, '.metadata.uid')).toBe('')
  }
  empty()
  const { context, page } = await primaryAdmin(browser, s)
  try {
    await selectNamespace(page, namespace)
    await page.getByTitle('Helm', { exact: true }).click()
    await page.getByText('Install Chart', { exact: true }).first().click()
    await page.getByLabel('Chart source').selectOption('upload')
    const upload = page.waitForResponse(r => r.url().endsWith('/charts/upload'))
    await page.locator('input[type=file]').setInputFiles({ name: 'sample.tgz', mimeType: 'application/gzip', buffer: archive(s.run) })
    const { uploadId } = await (await upload).json()
    expect(uploadId).toBeTruthy()
    await page.getByRole('button', { name: 'Next' }).click()
    await page.getByLabel(/Release name/).fill(name)
    const marker = 'preview-' + s.run
    const data = { name, namespace, chart: { uploadId }, values: 'marker: ' + marker }
    const valid = await page.request.post(path + '?dryRun=true', { headers, data })
    expect(valid.ok()).toBe(true)
    expect((await valid.json()).manifest).toContain(marker)
    empty()
    for (const [flag, reason] of [['tru', 'field.boolean'], ['true%ZZ', 'request.invalid_query']]) {
      const denied = await page.request.post(path + '?dryRun=' + flag, { headers, data })
      expect(denied.status()).toBe(400)
      expect(await denied.json()).toMatchObject({ code: 'bad_request', reason })
      empty()
    }

    const answer = () => page.waitForResponse(r => new URL(r.url()).pathname === path)
    const editor = page.locator('.helm-pane__editor .view-lines')
    await editor.getByText('original', { exact: false }).first().click()
    await page.keyboard.press('Control+a')
    await page.keyboard.insertText(data.values)
    await expect(editor).toContainText(marker)
    const preview = answer()
    await page.getByRole('button', { name: 'Dry Run' }).click()
    const result = await preview
    expect(result.ok()).toBe(true)
    expect(result.request().postDataJSON()).toMatchObject({ name, namespace, dryRun: true })
    const { manifest } = await result.json()
    expect(manifest).toMatch(new RegExp('marker: ["\']?' + marker))
    await expect(editor).toContainText('ConfigMap')
    await expect(editor).toContainText(marker)
    empty()
    await shot(page, '08-helm')
    const installed = answer()
    await page.getByRole('button', { name: 'Install', exact: true }).click()
    expect((await installed).ok()).toBe(true)
    expect(read('secret', secret, '.metadata.labels.status')).toBe('deployed')
    expect(read('configmap', name, '.metadata.annotations.meta\\.helm\\.sh/release-name')).toBe(name)
    expect(read('configmap', name, '.data.marker')).toBe(marker)

    // After a failed upgrade the failed revision is the latest, yet Helm
    // upgrades from the deployed one: the next preview compares with that.
    const upgradePath = `/api/plugins/helm/releases/${namespace}/${name}/upgrade`
    const failedMarker = 'failed-' + s.run
    const failed = await page.request.post(upgradePath, { headers, data: { values: `marker: ${failedMarker}\nbroken: true\n` } })
    expect(failed.ok()).toBe(false)
    expect(read('secret', failedSecret, '.metadata.labels.status')).toBe('failed')
    const next = await page.request.post(upgradePath + '?dryRun=true', { headers, data: { values: 'marker: next-' + s.run + '\n' } })
    expect(next.ok()).toBe(true)
    const preview2 = await next.json()
    expect(preview2).toMatchObject({ baseRevision: 1, baseStatus: 'deployed' })
    expect(preview2.currentManifest).toContain(marker)
    expect(preview2.currentManifest).not.toContain(failedMarker)
    expect(preview2.manifest).toContain('next-' + s.run)
    expect(read('secret', 'sh.helm.release.v1.' + name + '.v3', '.metadata.uid')).toBe('')
  } finally {
    await context.close()
    // Also collect a partial install if a malformed flag unexpectedly succeeded.
    for (const [kind, key] of [['Secret', secret], ['Secret', failedSecret], ['ConfigMap', name]]) {
      const metadata = read(kind, key, '.metadata')
      if (!metadata) continue
      const { uid, labels } = JSON.parse(metadata)
      if (kind === 'Secret') expect(labels).toMatchObject({ owner: 'helm', name })
      else expect(labels[LABEL]).toBe(s.run)
      record(s, { apiVersion: 'v1', kind, namespace, name: key, uid })
    }
  }
})

// With impersonation, Helm acts as the user: an operator whose Kubernetes
// RBAC may read release Secrets but not create them passes KubeBench's
// gates, and the cluster refuses the install.
test('helm: an operator install that Kubernetes RBAC does not allow is refused by the cluster', async () => {
  const s = loadState()
  const k = new Kubectl(kubeconfig())
  const namespace = s.nsA
  const name = s.run + '-op'
  const as = s.operator.k8sUser
  grant(s, k, s.operator, 'helm-reader', [
    { apiGroups: [''], resources: ['secrets'], verbs: ['get', 'list'] },
    { apiGroups: [''], resources: ['configmaps'], verbs: ['get'] },
  ], namespace)
  expect(k.try(['auth', 'can-i', 'list', 'secrets', '-n', namespace], { as }).stdout.trim()).toBe('yes')
  expect(k.try(['auth', 'can-i', 'create', 'secrets', '-n', namespace], { as }).stdout.trim()).toBe('no')
  const leftovers = () => [
    k.run(['get', 'secrets', '-n', namespace, '-l', 'owner=helm,name=' + name, '-o', 'name'], { as: 'kubebench:admin' }).trim(),
    k.run(['get', 'configmap', name, '-n', namespace, '--ignore-not-found', '-o', 'name'], { as: 'kubebench:admin' }).trim(),
  ]

  const kb = await KubeBench.open(baseURL())
  try {
    await kb.login(s.operator.username, s.operator.password)
    const headers = clusterHeaders(s.clusterId)
    expect((await kb.ctx.post(`/api/clusters/activate?id=${s.clusterId}`)).ok()).toBe(true)
    // Helm's Detect finds the namespace where the operator may list release Secrets.
    const plugins = await (await kb.ctx.get('/api/plugins', { headers })).json()
    expect(plugins.plugins.find((p: { id: string }) => p.id === 'helm')?.status).toMatchObject({ available: true })

    const upload = await kb.ctx.post('/api/plugins/helm/charts/upload', {
      headers, multipart: { chart: { name: 'sample.tgz', mimeType: 'application/gzip', buffer: archive(s.run) } },
    })
    expect(upload.ok()).toBe(true)
    const data = { name, namespace, chart: { uploadId: (await upload.json()).uploadId }, values: '' }
    // A dry run only reads, as the operator.
    const dry = await kb.ctx.post('/api/plugins/helm/install?dryRun=true', { headers, data })
    expect(dry.ok()).toBe(true)
    expect(leftovers()).toEqual(['', ''])

    const refused = await kb.ctx.post('/api/plugins/helm/install', { headers, data })
    expect(refused.status()).toBe(403)
    expect(await refused.json()).toMatchObject({
      code: 'kubernetes', reason: 'kubernetes.forbidden_namespace',
      params: { user: as, verb: 'create', resource: 'secrets', namespace },
    })
    expect(leftovers()).toEqual(['', ''])
  } finally {
    await kb.dispose()
    // Collect what a wrongly allowed install created.
    const release = 'sh.helm.release.v1.' + name + '.v1'
    for (const [kind, key] of [['Secret', release], ['ConfigMap', name]]) {
      const uid = k.run(['get', kind, key, '-n', namespace, '--ignore-not-found', '-o', 'jsonpath={.metadata.uid}'], { as: 'kubebench:admin' }).trim()
      if (uid) record(s, { apiVersion: 'v1', kind, namespace, name: key, uid })
    }
  }
})
