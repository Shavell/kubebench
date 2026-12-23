# Contributing to KubeBench

Thank you for helping. This guide covers the development set-up, the rules
the code base relies on, how to extend KubeBench, the checks to run and how
pull requests are handled.

**For a small fix** you need none of it: fork, change, run `make test`, and
open a pull request that says what was wrong. A maintainer helps with
translations, the CHANGELOG line and the rest.

Before you start on something large, open an
issue so we can agree on the approach. [ROADMAP.md](ROADMAP.md) lists what
is in progress and the candidates for later versions; propose additions or
changes to it in an issue or a discussion.

## Development set-up

You need Node.js 24 with npm, Go (the version in `backend/go.mod`) and make.
Docker, Helm, kubectl and a local cluster (k3d or kind) help for end-to-end
work; GoReleaser, shellcheck, actionlint and kubeconform are needed only for
packaging and CI changes.

```bash
git clone https://github.com/Shavell/kubebench.git && cd kubebench
npm ci

npm run dev                                         # UI on http://localhost:5173 with demo data
KUBECONFIG=/path/to/kubeconfig npm run server:go    # backend on :9876 (the dev UI proxies /api to it)
make build && ./bin/kubebench                       # the production binary with the UI embedded
```

- The dev server falls back to deterministic demo data while the backend is
  down; `?demo` forces it. Production builds never use demo data.
- Test anything that changes cluster state only on a **disposable** local
  cluster (k3d or kind), and always pass that cluster's kubeconfig
  explicitly (`--kubeconfig` or `KUBECONFIG`) so that a shared or
  production context is never used. Clean up what the test created (or
  delete the cluster) afterwards.
- `backend/internal/web/dist/` holds only `.gitkeep` in git. `make build`
  copies the frontend there; do not commit the copy (`make clean` removes it).

## Architecture in brief

- Backend: one Go binary in `backend/` — `internal/store` (SQLite),
  `internal/kube` (a Runtime per cluster), `internal/api` (route table,
  router, handlers), `internal/plugin` + `internal/plugins/<id>` (backend
  plugins), `internal/watch` (live updates), `internal/updates`,
  `internal/cloud` and `internal/cloudauth`, `internal/web` (embedded UI).
- Frontend: `src/core` (shell, plugin registry, boot, permissions, live
  updates, palette), `src/plugins/<id>` (every module), `src/data`
  (provider interfaces with live and mock implementations), `src/shared`
  (UI kit), `src/i18n`.

Read [docs/architecture.md](docs/architecture.md), and for behaviour the
contract [docs/design-v0.5.md](docs/design-v0.5.md). When code and contract
disagree, fix one of them in the same change.

## Rules

**Language and wording**

- Repository documentation, code comments, commit messages and pull
  requests are in English only. The UI is multi-language (`en`, `tr`,
  `de`; see [docs/i18n.md](docs/i18n.md)).
- Docs, CHANGELOG entries, commit messages and pull requests describe
  KubeBench on its own and do not name other products.

**Layering (frontend)**

- `src/core/shell` never imports `src/plugins/*`; plugins never import each
  other or `core/shell`.
- Cross-plugin flows use tab kinds (`useLayoutStore.getState().openTab`)
  and bottom panel requests (`showInPanel` in `core/plugin/panelRequests.ts`).
- Each module registers one `PluginManifest` in `src/plugins/index.ts`
  (admin-only modules in `adminPlugins`).

**Data: mock and live**

- Components read data only through `src/data/providers.ts` or plugin data
  (`definePluginData` in `src/data/pluginData.ts`).
- Every capability has **both** implementations: `data/mock` (deterministic:
  seeded RNG, no `Date.now()`/`Math.random()` in generated data) and
  `data/api` (the Go backend).
- **Live mode never falls back to mock data.** A capability the server
  reports missing rejects with `capability_unavailable`; the view shows
  Unavailable with the reason.
- After a mutation call `refreshData()`; declare live-update topics on
  queries that read cluster objects.

**i18n**

- Every user-visible string goes through i18next, in **every** language
  (`en`, `tr`, `de`): core strings in `src/i18n/locales`, platform strings in
  `src/core/locales`, plugin strings in `src/plugins/<id>/locales`
  (namespace = plugin id). Manifest display strings are keys.
- Kubernetes nouns stay untranslated (Turkish adds suffixes with an
  apostrophe: `Pod'lar`); Turkish uses the polite "siz" form, German "Sie".
  See [docs/i18n.md](docs/i18n.md).

**Permissions**

- Gate mutation UI with `usePermission` / `<Can>` from
  `src/core/permissions.ts`: `write` for changes, `exec` for shells, debug
  containers and Secret reveal. Show it disabled with the reason as tooltip,
  or hide it.
- Destructive actions ask through `ConfirmDialog` (type-to-confirm on
  production clusters).
- The backend is the authority: register every route once with the right
  access level (`read`, `write`, `exec`, `admin`). A dry-run variant may
  need only `read` (`allowDryRun` / `plugin.DryRunnable`), and then its
  handler must perform a real dry run.

**API**

- New endpoint → `backend/internal/api/routes.go` (or the plugin's
  `Routes`), a JSON shape that matches `src/data/types.ts` (or the plugin's
  `data/types.ts`), wired in `src/data/api` and mocked in `src/data/mock`,
  and listed in [docs/api.md](docs/api.md). Errors are
  `{"error","code"}` with the codes of design §3.3.

**Style**

- Colours only through the `--vscode-*` tokens in
  `src/core/theme/theme.css`, for dark and light. Charts are single-series
  small multiples without legends.
- TypeScript: `verbatimModuleSyntax`, `noUnusedLocals`, `erasableSyntaxOnly`
  (no enums, parameter properties or namespaces).
- Go: `gofmt`, `go vet`, idiomatic errors, table tests with fake clients
  (`k8s.io/client-go/kubernetes/fake`, `dynamic/fake`,
  `kube.NewRuntimeForTest`).
- Small focused files, accurate comments, meaningful tests, no dead code.

## Extending KubeBench

The full guide with code is [docs/plugins.md](docs/plugins.md).

- **Core UI plugin**: `src/plugins/<id>/manifest.tsx` + views + `locales/`
  (+ `data/` with `mock.ts` and `live.ts`), registered in
  `src/plugins/index.ts`.
- **Backend plugin**: `backend/internal/plugins/<id>/` implementing
  `plugin.Plugin` (`Manifest`, `Routes`, `Detect`), registered from `init()`
  and linked by a blank import in `backend/internal/plugins/all/all.go`.
  Its routes are served under `/api/plugins/<id>/`.
- **External UI plugin**: start from `examples/plugins/hello-cluster`; it
  uses the `window.KubeBench` SDK typed in
  `src/core/plugin/sdk/kubebench.d.ts`.
- **A UI language** is data only: add `<code>.json` next to every `en.json`
  under `src/` and `examples/`, set `language.name`, optionally map Monaco's
  message pack in `src/shared/editor/monacoLocale.ts`, and run
  `npm run i18n:check` ([docs/i18n.md](docs/i18n.md)).

## Checks

Run before you push:

```bash
# frontend
npx tsc -b && npm run build && npm run lint && npm run i18n:check && npm test
# backend
cd backend && test -z "$(gofmt -l .)" && go vet ./... && go test ./... && go build ./...
# end-to-end suite: types and self-tests (no cluster needed)
npx tsc --noEmit -p e2e/tsconfig.json && node --test e2e/safety.test.mjs
```

Or `make test lint build` (`make build` builds the frontend and the
binary).

`npm test` runs the unit tests of pure modules (`src/**/*.test.ts`, `node
--test`) and the component tests (`src/**/*.test.tsx`, Vitest with jsdom);
`npm run test:components` runs only the latter. Component tests render with
`renderWithApp` from `src/test/render.tsx` (fake providers with deferred
answers, a role, English, stores reset between tests; Monaco is stubbed).

The end-to-end suite runs against a build of your change on two disposable clusters: `make e2e-k3d` creates two k3d clusters,
runs it and removes them; `make e2e` (`scripts/e2e.sh`) runs it against a KubeBench and clusters you set up and never creates or
deletes a cluster. Setup and variables are in [e2e/README.md](e2e/README.md). CI runs it on pushes to `main` and nightly; if you
cannot run it, say so in the pull request and a maintainer does.

The backend has Go fuzz tests (`func FuzzXxx` in `fuzz_test.go` next to
the code that parses untrusted input: manifests, Secret redaction, the
service proxy's paths and redirects, LDAP filters, OIDC claims, the
release list). `go test ./...` replays their seeds and the inputs kept
in `testdata/fuzz/`; to fuzz one target, run it on its own, e.g.

```bash
cd backend && go test -run='^$' -fuzz='^FuzzLocation$' -fuzztime=60s ./internal/svcproxy
```

A failing input is written to `testdata/fuzz/<FuzzName>/`; fix the bug
and commit that file as a regression seed. CI fuzzes every target for
30 s on pushes to `main` and once a week (job `fuzz`). Chart, manifest, packaging and workflow changes also
need `make chart-lint`, `make manifests` (commit its output) and `make lint`
(shellcheck, actionlint). UI changes should be tried in the browser, in
demo mode and against a cluster.

Pull requests run the same checks in GitHub Actions (CI, CodeQL, Trivy,
dependency review; see [docs/releasing.md](docs/releasing.md#continuous-integration)),
and `main` accepts a merge only when they pass. Workflows pin every action
by commit SHA with the version as a comment; Dependabot keeps both current.

## Commits

Use [Conventional Commits](https://www.conventionalcommits.org/):

```
feat(helm): install charts from an uploaded archive
fix(api): refuse exec plugins in pasted kubeconfigs
docs: describe the update check
```

Common types: `feat`, `fix`, `perf`, `refactor`, `test`, `docs`, `build`,
`ci`, `chore`. The scope is the plugin or area (`api`, `kube`, `ui`,
`chart`, `i18n`, …). The body explains why. Keep each commit focused and
building.

## Pull requests

1. Fork, create a branch from `main`, and keep it up to date by rebasing.
2. Fill in the pull request template: what and why, how you tested it.
3. Add a line under `## [Unreleased]` in [CHANGELOG.md](CHANGELOG.md) for
   every user-visible change, and update the docs it affects.
4. A maintainer reviews; please answer review comments with follow-up
   commits, which are squashed or rebased when merging.

Report security issues privately, not in a pull request: see
[SECURITY.md](SECURITY.md).

## License

KubeBench is licensed under the [GNU General Public License v3.0](LICENSE)
(`GPL-3.0-only`), and so is what you contribute. You keep the copyright in
your work. There is nothing to sign: opening a pull request means that you
wrote the change, or otherwise have the right to submit it under this
license.
