// Self-tests of scripts/check-release.sh: node --test scripts/check-release.test.mjs
//
// Each test copies the script into a minimal release tree whose manifests
// are always current (render-manifests.sh is stubbed: it needs Helm), so
// only the checks under test decide the outcome.
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { spawnSync } from 'node:child_process'
import { chmodSync, copyFileSync, mkdirSync, mkdtempSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { dirname, join } from 'node:path'
import { fileURLToPath } from 'node:url'

const scripts = dirname(fileURLToPath(import.meta.url))

function tree(version, security) {
  const root = mkdtempSync(join(tmpdir(), 'check-release-'))
  mkdirSync(join(root, 'scripts'))
  mkdirSync(join(root, 'charts/kubebench'), { recursive: true })
  for (const f of ['check-release.sh', 'extract-changelog.sh']) copyFileSync(join(scripts, f), join(root, 'scripts', f))
  writeFileSync(join(root, 'scripts/render-manifests.sh'), '#!/bin/sh\nexit 0\n')
  chmodSync(join(root, 'scripts/render-manifests.sh'), 0o755)
  writeFileSync(join(root, 'package.json'), JSON.stringify({ name: 'kubebench', version }, null, 2))
  writeFileSync(join(root, 'charts/kubebench/Chart.yaml'), `apiVersion: v2\nname: kubebench\nversion: ${version}\nappVersion: "${version}"\n`)
  writeFileSync(join(root, 'CHANGELOG.md'), `# Changelog\n\n## [Unreleased]\n\n## [${version}] - 2027-01-04\n\n### Fixed\n\n- Something.\n`)
  writeFileSync(join(root, 'LICENSE'), 'license\n')
  writeFileSync(join(root, 'charts/kubebench/LICENSE'), 'license\n')
  writeFileSync(join(root, 'SECURITY.md'), security)
  return root
}

const check = (root, version) => spawnSync('bash', [join(root, 'scripts/check-release.sh'), version], { encoding: 'utf8' })

const table = (rows) => `# Security policy\n\n## Supported versions\n\n| Version | Supported |\n|---|---|\n${rows.join('\n')}\n`

test('a release whose minor line SECURITY.md supports is ready', () => {
  const r = check(tree('1.2.0', table(['| 1.2.x | yes |', '| 1.1.x | security fixes until 2027-04-01 |', '| 1.0.x and older | no |'])), '1.2.0')
  assert.equal(r.status, 0, r.stderr)
  assert.match(r.stdout, /ready to release 1\.2\.0/)
})

test('a release that SECURITY.md does not list as supported is not ready', () => {
  for (const rows of [['| 1.1.x | yes |', '| 1.0.x | no |'], ['| 1.2.x | no |'], ['| 11.2.x | yes |']]) {
    const r = check(tree('1.2.0', table(rows)), 'v1.2.0')
    assert.equal(r.status, 1, `${rows}: ${r.stdout}`)
    assert.match(r.stderr, /SECURITY\.md .*1\.2\.x/)
  }
})

test('a pre-release does not need its line in SECURITY.md yet', () => {
  const r = check(tree('1.3.0-rc.1', table(['| 1.2.x | yes |'])), '1.3.0-rc.1')
  assert.equal(r.status, 0, r.stderr)
})
