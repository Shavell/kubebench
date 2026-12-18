import { execFileSync } from 'node:child_process'
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { expect, test } from '@playwright/test'
import { kubeconfig } from './lib/env.ts'
import { LABEL, loadState, record } from './lib/fixtures.ts'
import { clusterHeaders } from './lib/kubebench.ts'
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
    for (const flag of ['tru', 'true%ZZ']) {
      const denied = await page.request.post(path + '?dryRun=' + flag, { headers, data })
      expect(denied.status()).toBe(400)
      expect(await denied.json()).toMatchObject({ code: 'bad_request', reason: 'field.boolean' })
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
  } finally {
    await context.close()
    // Also collect a partial install if a malformed flag unexpectedly succeeded.
    for (const [kind, key] of [['Secret', secret], ['ConfigMap', name]]) {
      const metadata = read(kind, key, '.metadata')
      if (!metadata) continue
      const { uid, labels } = JSON.parse(metadata)
      if (kind === 'Secret') expect(labels).toMatchObject({ owner: 'helm', name })
      else expect(labels[LABEL]).toBe(s.run)
      record(s, { apiVersion: 'v1', kind, namespace, name: key, uid })
    }
  }
})
