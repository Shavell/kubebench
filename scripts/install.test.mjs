// Self-tests of install.sh: node --test scripts/install.test.mjs
//
// Only sections of the installer are loaded (they touch nothing on the
// host), with log, warn and die stubbed and the constants they use from
// the top of the installer set.
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { spawnSync } from 'node:child_process'
import { createHash } from 'node:crypto'
import { chmodSync, existsSync, mkdirSync, mkdtempSync, readFileSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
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

// --- downloads from a release: signature and attestation checks ----------
//
// The "downloads and checksums", "signatures" and "locating the artifact"
// sections run against a fake release directory: fetch copies files from
// it, and cosign and gh are stubs that log their arguments and succeed or
// fail on demand. `have` sees only the stubs a test installs.
const online = ['downloads and checksums', 'signatures', 'locating the artifact']
  .map((name) => installer.match(new RegExp(`^# --- ${name} -+\\n[\\s\\S]*?(?=^# --- )`, 'm'))?.[0])

function release({ cosign, gh, ghAuth = true, bundle = true, args = '' } = {}) {
  for (const s of online) assert.ok(s, 'install.sh has the download, signature and artifact sections')
  const dir = mkdtempSync(join(tmpdir(), 'install-online-'))
  const files = join(dir, 'release')
  const stubs = join(dir, 'stubs')
  mkdirSync(files)
  mkdirSync(stubs)
  const deb = 'kubebench_1.2.3_amd64.deb'
  writeFileSync(join(files, deb), 'package')
  const sum = createHash('sha256').update('package').digest('hex')
  writeFileSync(join(files, 'checksums.txt'), `${sum}  ${deb}\n`)
  if (bundle) writeFileSync(join(files, 'checksums.txt.sigstore.json'), '{}')
  const tools = []
  if (cosign !== undefined) {
    tools.push('cosign')
    writeFileSync(join(stubs, 'cosign'), `#!/bin/sh\necho "cosign $*" >>"${dir}/calls"\n${cosign ? 'exit 0' : 'echo "error: none of the expected identities matched" >&2; exit 1'}\n`)
  }
  if (gh !== undefined) {
    tools.push('gh')
    writeFileSync(join(stubs, 'gh'), `#!/bin/sh\necho "gh $*" >>"${dir}/calls"\nif [ "$1" = auth ]; then exit ${ghAuth ? 0 : 1}; fi\n${gh ? 'exit 0' : 'echo "verification failed" >&2; exit 1'}\n`)
  }
  for (const t of tools) chmodSync(join(stubs, t), 0o755)
  const script = `set -Eeuo pipefail
opt_version=v1.2.3 opt_offline="" opt_dry_run=false opt_require_signature=false
arch=amd64 rpm_arch=x86_64 artifact="" artifact_method=""
workdir="${dir}/work"; mkdir -p "$workdir"
REPO=Shavell/kubebench RELEASES=https://github.com/Shavell/kubebench/releases
${args}
log() { printf 'log: %s\\n' "$*" >&2; }
warn() { printf 'warning: %s\\n' "$*" >&2; }
die() { printf 'error: %s\\n' "$*" >&2; exit 1; }
have() { case "$1" in cosign|gh) [[ " ${tools.join(' ')} " == *" $1 "* ]] ;; *) command -v "$1" >/dev/null 2>&1 ;; esac; }
${online.join('\n')}
fetch() { cp "${files}/\${1##*/}" "$2" 2>/dev/null; }
resolve_artifact deb
echo "artifact=$(basename "$artifact")"
`
  const r = spawnSync('bash', ['-c', script], { encoding: 'utf8', env: { ...process.env, PATH: `${stubs}:${process.env.PATH}` } })
  const calls = existsSync(join(dir, 'calls')) ? readFileSync(join(dir, 'calls'), 'utf8') : ''
  return { ...r, calls }
}

test('cosign verifies the signature of checksums.txt before the download', () => {
  const r = release({ cosign: true, gh: true })
  assert.equal(r.status, 0, r.stderr)
  assert.match(r.stdout, /artifact=kubebench_1\.2\.3_amd64\.deb/)
  assert.match(r.stderr, /verified the signature of checksums\.txt/)
  assert.match(r.calls, /^cosign verify-blob --bundle \S+checksums\.txt\.sigstore\.json --certificate-identity-regexp \^https:\/\/github\\\.com\/Shavell\/kubebench\/\\\.github\/workflows\/release\\\.yml@ --certificate-oidc-issuer https:\/\/token\.actions\.githubusercontent\.com \S+checksums\.txt$/m)
  assert.doesNotMatch(r.calls, /^gh /m)
})

test('a signature that does not verify stops the install', () => {
  const r = release({ cosign: false, gh: true })
  assert.equal(r.status, 1)
  assert.match(r.stderr, /signature of checksums\.txt for v1\.2\.3 does not verify/)
  assert.doesNotMatch(r.stdout, /artifact=/)
})

test('a release without a signature stops the install when cosign is there', () => {
  const r = release({ cosign: true, bundle: false })
  assert.equal(r.status, 1)
  assert.match(r.stderr, /has no signature/)
})

test('without cosign, an authenticated gh checks the attestation of the package', () => {
  let r = release({ gh: true })
  assert.equal(r.status, 0, r.stderr)
  assert.match(r.calls, /^gh attestation verify \S+kubebench_1\.2\.3_amd64\.deb --repo Shavell\/kubebench --signer-workflow Shavell\/kubebench\/\.github\/workflows\/release\.yml$/m)
  assert.match(r.stderr, /verified the build provenance of kubebench_1\.2\.3_amd64\.deb/)
  r = release({ gh: false })
  assert.equal(r.status, 1)
  assert.match(r.stderr, /attestation of kubebench_1\.2\.3_amd64\.deb does not verify/)
})

test('without cosign or an authenticated gh, checksums alone go ahead with a warning', () => {
  for (const opts of [{}, { gh: true, ghAuth: false }]) {
    const r = release(opts)
    assert.equal(r.status, 0, r.stderr)
    assert.match(r.stderr, /warning: .*only the SHA-256 checksums are verified/)
    assert.doesNotMatch(r.calls, /attestation/)
  }
})

test('--require-signature refuses to install without a way to verify', () => {
  const r = release({ args: 'opt_require_signature=true' })
  assert.equal(r.status, 1)
  assert.match(r.stderr, /--require-signature/)
  assert.doesNotMatch(r.stdout, /artifact=/)
})

test('--require-signature is an option', () => {
  const r = spawnSync('bash', [join(dirname(fileURLToPath(import.meta.url)), '..', 'install.sh'), '--help'], { encoding: 'utf8' })
  assert.match(r.stdout, /--require-signature/)
  // Every address the help names is a release download on github.com.
  const urls = (r.stdout.match(/https:\/\/[^\s"')]+/g) ?? []).map((u) => new URL(u))
  assert.ok(urls.some((u) => u.pathname.endsWith('/releases/latest/download/install.sh')), r.stdout)
  for (const u of urls) {
    assert.equal(u.hostname, 'github.com', u.href)
    assert.match(u.pathname, /^\/Shavell\/kubebench\/releases\//, u.href)
  }
})
