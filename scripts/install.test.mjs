// Self-tests of install.sh's version checks: node --test scripts/install.test.mjs
//
// Only the "versions" section of the installer is loaded (it touches
// nothing on the host), with log, warn and die stubbed and the constants
// it uses from the top of the installer set.
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { spawnSync } from 'node:child_process'
import { readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import { fileURLToPath } from 'node:url'

const installer = readFileSync(join(dirname(fileURLToPath(import.meta.url)), '..', 'install.sh'), 'utf8')
const section = installer.match(/^# --- versions -+\n[\s\S]*?(?=^# --- )/m)?.[0]

function run(script, force = false) {
  assert.ok(section, 'install.sh has a "# --- versions" section')
  const prelude = `set -Eeuo pipefail
opt_force=${force}
DOCS_DEPLOYMENT=https://example.com/deployment.md
log() { printf 'log: %s\\n' "$*" >&2; }
warn() { printf 'warning: %s\\n' "$*" >&2; }
die() { printf 'error: %s\\n' "$*" >&2; exit 1; }
`
  return spawnSync('bash', ['-c', `${prelude}${section}\n${script}`], { encoding: 'utf8' })
}

const lt = (a, b) => run(`version_lt '${a}' '${b}'`).status === 0

test('versions compare by semantic versioning', () => {
  for (const [older, newer] of [
    ['0.11.0', '0.12.0'],
    ['0.9.9', '0.10.0'],
    ['0.12.0', '1.0.0'],
    ['1.0.0-rc.1', '1.0.0'],
    ['1.0.0-rc.2', '1.0.0-rc.10'],
    ['1.0.0-alpha', '1.0.0-alpha.1'],
    ['1.0.0-1', '1.0.0-alpha'],
    ['1.0.0-beta', '1.0.0-rc.1'],
  ]) {
    assert.ok(lt(older, newer), `${older} < ${newer}`)
    assert.ok(!lt(newer, older), `not ${newer} < ${older}`)
  }
  assert.ok(!lt('0.11.0', '0.11.0'))
  assert.ok(!lt('0.11.0+build.1', '0.11.0'))
})

test('release file names give their version', () => {
  for (const [file, version] of [
    ['/tmp/x/kubebench_0.11.0_amd64.deb', '0.11.0'],
    ['kubebench_1.0.0~rc.1_arm64.deb', '1.0.0-rc.1'],
    ['kubebench-0.11.0-1.x86_64.rpm', '0.11.0'],
    ['kubebench-1.0.0~rc.1-1.aarch64.rpm', '1.0.0-rc.1'],
    ['kubebench_0.11.0_linux_amd64.tar.gz', '0.11.0'],
    ['renamed.deb', ''],
  ]) {
    const r = run(`artifact_version '${file}'`)
    assert.equal(r.stdout.trim(), version, file)
  }
})

test('the installed version is read from the binary', () => {
  const r = run(`bin="$(mktemp)"; printf '#!/bin/sh\\necho "kubebench 0.11.0 (d93b3cd, 2026-12-22T12:37:45Z)"\\n' >"$bin"; chmod +x "$bin"
installed_version "$bin"; echo "|"
printf '#!/bin/sh\\necho "kubebench dev (none, unknown)"\\n' >"$bin"; installed_version "$bin"; echo "|"; rm -f "$bin"`)
  assert.equal(r.stdout, '0.11.0\n|\n|\n', r.stderr)
})

test('a downgrade is refused without --force', () => {
  const r = run(`check_downgrade 0.12.0 0.11.0; echo installed`)
  assert.equal(r.status, 1)
  assert.match(r.stderr, /0\.12\.0 is installed and 0\.11\.0 is older/)
  assert.match(r.stderr, /--force/)
  assert.doesNotMatch(r.stdout, /installed/)
})

test('a downgrade with --force goes ahead with a warning', () => {
  const r = run(`check_downgrade 0.12.0 0.11.0; echo installed`, true)
  assert.equal(r.status, 0, r.stderr)
  assert.match(r.stderr, /warning: downgrading/)
  assert.match(r.stdout, /installed/)
})

test('upgrades, reinstalls and unknown versions go ahead', () => {
  for (const [installed, target] of [
    ['0.11.0', '0.12.0'],
    ['1.0.0-rc.1', '1.0.0'],
    ['0.11.0', '0.11.0'],
    ['', '0.11.0'],
    ['0.12.0', ''],
  ]) {
    const r = run(`check_downgrade '${installed}' '${target}'`)
    assert.equal(r.status, 0, `${installed} -> ${target}: ${r.stderr}`)
  }
})
