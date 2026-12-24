import type { QueryParams } from './apiClient'
import type {
  LogStream,
  LogStreamHandlers,
  LogStreamRequest,
  TerminalConnection,
  TerminalHandlers,
  TerminalTarget,
  WatchHandlers,
  WatchStream,
} from './streams'
import type {
  AccessCheck,
  AccessReview,
  AppUser,
  AssignmentRole,
  AuditPage,
  AuditQuery,
  ClusterAllocation,
  ClusterEntry,
  ClusterImpersonation,
  ClusterStats,
  ClusterUpdate,
  CloudCredentials,
  GlobalRole,
  K8sEvent,
  CrdDefinition,
  CustomResource,
  Deployment,
  K8sNode,
  KubeObject,
  FilteredListOptions,
  ListOptions,
  ListResult,
  LiveCapabilities,
  MetricKind,
  MetricPoint,
  MetricsSourceInfo,
  Namespace,
  PluginCatalog,
  Pod,
  PodListOptions,
  RecentEventsOptions,
  ResourceListOptions,
  PodLogOptions,
  ServerInfo,
  Service,
  ApplyOptions,
  ApplyResult,
  DeleteOptions,
  MetadataPatch,
  ObjectRef,
  CronJobRun,
  DebugContainer,
  DrainOptions,
  DrainResult,
  NodeTaint,
  PodDeleteResult,
  PodKey,
  RestartableKind,
  RolloutHistory,
  UpdateMode,
  UpdateStatus,
  AuthSettings,
  ExternalAuthSource,
  GroupMapping,
  GroupMappingInput,
  SignInPreview,
  YamlDocument,
} from './types'

/**
 * The contract between the UI and any data source. Every capability has a
 * deterministic mock implementation (src/data/mock) and a live one that
 * calls the Go backend (src/data/api). Live mode never falls back to mock
 * data: an unavailable capability rejects with an ApiError instead.
 */

export interface ClusterProvider {
  // The lists take `options.limit` (design §4.4, "Lists"): at most that many
  // objects, with `truncated` on the result when more exist.
  listNodes(options?: FilteredListOptions): Promise<ListResult<K8sNode>>
  listNamespaces(options?: ListOptions): Promise<ListResult<Namespace>>
  listPods(namespace?: string, options?: PodListOptions): Promise<ListResult<Pod>>
  listDeployments(namespace?: string, options?: FilteredListOptions): Promise<ListResult<Deployment>>
  listServices(namespace?: string, options?: FilteredListOptions): Promise<ListResult<Service>>
  /**
   * How many objects of a resource exist, without listing them (GET
   * /api/count): `topic` names it as live updates do (`pods`,
   * `deployments.apps`); `namespace` limits it to one (ignored for
   * cluster-scoped resources).
   */
  countResource(topic: string, namespace?: string): Promise<number>
  /**
   * Whether the impersonated user may do what each check describes
   * (POST /api/access/review, design §7.20); not enforced (all allowed)
   * when the cluster does not impersonate.
   */
  reviewAccess(checks: AccessCheck[]): Promise<AccessReview>
  getResourceYaml(kind: string, namespace: string | null, name: string): Promise<string>
  /** Events about one object; `uid` (metadata.uid) selects its incarnation, absent = the current one. */
  listEvents(kind: string, namespace: string | null, name: string, uid?: string): Promise<K8sEvent[]>
  getPodLogs(namespace: string, pod: string, container: string, options?: PodLogOptions): Promise<string[]>
  /** Generic list for any catalog resource key (configmaps, secrets, …). */
  listResource(key: string, namespace?: string, options?: ResourceListOptions): Promise<ListResult<KubeObject>>
  /**
   * The newest Event objects (as listResource('events') lists them), newest
   * first: at most `limit`, with `truncated.remaining` = how many more match.
   */
  listRecentEvents(options: RecentEventsOptions): Promise<ListResult<KubeObject>>
  getResource(key: string, namespace: string | null, name: string): Promise<KubeObject>
  /** Runs one command in a container and returns its output lines. */
  execCommand(namespace: string, pod: string, container: string, command: string): Promise<string[]>
  /** Follows container logs as they are written (design §7.1, Server-Sent Events). */
  streamLogs(request: LogStreamRequest, handlers: LogStreamHandlers): LogStream
  /** Opens an interactive terminal (TTY) in a container (design §7.1, WebSocket). */
  openTerminal(target: TerminalTarget, handlers: TerminalHandlers): TerminalConnection
  /**
   * Read-only Kubernetes API passthrough (GET /api/k8s/<path>), e.g.
   * `k8sGet('/api/v1/namespaces')`. Secrets and the other kinds that can
   * hold credentials (design §4.5) are not readable this way.
   */
  k8sGet<T = unknown>(path: string, params?: QueryParams): Promise<T>
  /** Workload mutations (in mock mode they change the in-memory dataset). */
  deletePod(namespace: string, name: string): Promise<void>
  restartDeployment(namespace: string, name: string): Promise<void>
  // Resource editing (design §7.2):
  /** YAML of any object; `neat` drops what the API server maintains. Secret values come redacted. */
  getYaml(ref: ObjectRef, options?: { neat?: boolean }): Promise<string>
  /** getYaml with the resourceVersion read, which an edit sends as its precondition. */
  getYamlDocument(ref: ObjectRef, options?: { neat?: boolean }): Promise<YamlDocument>
  /** Server-side apply of YAML/JSON manifests (any number of documents): one result per object. */
  applyYaml(manifests: string, options?: ApplyOptions): Promise<ApplyResult[]>
  /**
   * Edits one existing object: sends the changes from `original` (the YAML
   * editing started from) to `edited` as a merge patch, so removed fields are
   * removed and placeholders left unchanged keep the Secret's values. With
   * `resourceVersion` (of `original`, from getYamlDocument) an object that
   * changed since fails with `conflict` (reason `edit.changed_on_server`)
   * instead of losing that change. One result.
   */
  editYaml(
    ref: ObjectRef,
    original: string,
    edited: string,
    options?: { dryRun?: boolean; resourceVersion?: string },
  ): Promise<ApplyResult[]>
  deleteResource(ref: ObjectRef, options?: DeleteOptions): Promise<void>
  patchMetadata(ref: ObjectRef, patch: MetadataPatch): Promise<void>
  /**
   * A Secret with its values (`data`, base64). Needs the exec permission and
   * is audited; callers show the values once and never keep them.
   */
  revealSecret(namespace: string, name: string): Promise<KubeObject>
}

export interface CrdProvider {
  listCrds(): Promise<CrdDefinition[]>
  /** One definition by name (`<plural>.<group>`), described as `listCrds` does. */
  getCrd(name: string): Promise<CrdDefinition>
  listCustomResources(crdName: string, options?: ListOptions): Promise<ListResult<CustomResource>>
}

export interface MetricsProvider {
  listSources(): Promise<MetricsSourceInfo[]>
  clusterOverview(): Promise<ClusterStats>
  clusterAllocation(): Promise<ClusterAllocation>
  nodeSeries(node: string, metric: MetricKind, minutes: number): Promise<MetricPoint[]>
  clusterSeries(metric: MetricKind, minutes: number): Promise<MetricPoint[]>
  podSeries(
    namespace: string,
    pod: string,
    metric: MetricKind,
    minutes: number,
  ): Promise<MetricPoint[]>
}

export interface InventoryProvider {
  listClusters(): Promise<ClusterEntry[]>
  addCluster(entry: {
    name: string
    kubeconfigPath?: string
    content?: string
    address?: string
    context?: string
    /** Per-cluster cloud credentials (design §7.12); omitted = the server's own identity. */
    credentials?: CloudCredentials
    /** Per-user Kubernetes impersonation (design §7.20); omitted = off. */
    impersonation?: ClusterImpersonation
  }): Promise<void>
  /** Removes a cluster by its stable inventory ID (a name may have moved to another cluster). */
  removeCluster(id: number): Promise<void>
  /** Activates a cluster by its stable inventory ID. */
  activateCluster(id: number): Promise<void>
  /** Admin: rename a cluster, set its environment or read-only flag. */
  updateCluster(id: number, update: ClusterUpdate): Promise<void>
}

export interface UsersProvider {
  listUsers(): Promise<AppUser[]>
  createUser(username: string, password: string, role: GlobalRole): Promise<void>
  /** Changes the global role and/or resets the password (forces a change at next sign-in). */
  updateUser(id: number, update: { role?: GlobalRole; password?: string }): Promise<void>
  deleteUser(id: number): Promise<void>
  /** Replaces the user's cluster assignments. */
  assignClusters(id: number, assignments: { clusterId: number; role: AssignmentRole }[]): Promise<void>
}

/** The signed-in user's own session. */
export interface SessionProvider {
  /** The session facts: user, active cluster, permissions, capabilities (GET /api/info). */
  info(): Promise<ServerInfo>
  /** Clears `mustChangePassword`; the server revokes the user's other sessions. */
  changePassword(currentPassword: string, newPassword: string): Promise<void>
  /** Ends the session; `logoutUrl` ends the identity provider's session too (OIDC). */
  logout(): Promise<{ logoutUrl?: string }>
}

export interface AuditProvider {
  /** Newest first; page with `before` = the previous page's `nextBefore`. */
  listAudit(query: AuditQuery): Promise<AuditPage>
}

export interface PluginsProvider {
  listPlugins(): Promise<PluginCatalog>
  /** Admin: enable or disable any plugin id (built-in, backend or external). */
  setPluginEnabled(id: string, enabled: boolean): Promise<void>
}

export interface DataProviders {
  /** Refresh live capability gates without replacing the mounted workbench. */
  updateCapabilities?: (capabilities: LiveCapabilities) => void
  cluster: ClusterProvider
  crd: CrdProvider
  metrics: MetricsProvider
  inventory: InventoryProvider
  users: UsersProvider
  session: SessionProvider
  audit: AuditProvider
  plugins: PluginsProvider
  workloadOps: WorkloadOpsProvider
  updates: UpdatesProvider
  live: LiveProvider
  identity: IdentityProvider
}

/** Release checks and the What's new state of the signed-in user (design §7.11). */
export interface UpdatesProvider {
  /** The latest check (the server checks first when its cached result expired). */
  status(): Promise<UpdateStatus>
  /** Admin: stores the update mode and returns the status in it. */
  setMode(mode: UpdateMode): Promise<UpdateStatus>
  /** Admin: checks now; rejected with `conflict` while the mode is off. */
  checkNow(): Promise<UpdateStatus>
  /** The version whose What's new the user last closed; empty until then. */
  lastSeenVersion(): Promise<string>
  markSeen(version: string): Promise<void>
}

/**
 * Node, rollout, workload, Pod, CronJob and namespace operations (design
 * §7.3). In mock mode they change the in-memory dataset.
 */
export interface WorkloadOpsProvider {
  /** Cordons (unschedulable) or uncordons a node. */
  cordonNode(name: string, unschedulable: boolean): Promise<void>
  /** Cordons the node and evicts its Pods; resolves when the drain ended, with every Pod's outcome. */
  drainNode(name: string, options: DrainOptions): Promise<DrainResult>
  /** Replaces the node's taints and returns the stored list. */
  setNodeTaints(name: string, taints: NodeTaint[]): Promise<NodeTaint[]>
  deploymentHistory(namespace: string, name: string): Promise<RolloutHistory>
  /** Refused (`conflict`) while the Deployment is paused or for the current revision. */
  rollbackDeployment(namespace: string, name: string, revision: number): Promise<void>
  pauseDeployment(namespace: string, name: string, paused: boolean): Promise<void>
  restartWorkload(kind: RestartableKind, namespace: string, name: string): Promise<void>
  /**
   * Scales through the scale subresource. Without apiVersion kind is a
   * ScalableKind (apps/v1); with it, any kind whose API has a `scale`
   * subresource, e.g. a custom resource (`bad_request` with reason
   * `workload.scale_kind` otherwise, `not_found` for a kind not served),
   * also a cluster-scoped one: namespace "" (a namespaced kind without one
   * is `bad_request`, reason `resource.namespaced_kind`). With
   * `expectedReplicas` it is refused (`conflict`, reason
   * `workload.scale_changed`) unless the object still has that many, so
   * a change made from a stale view cannot undo another one.
   */
  scaleWorkload(
    kind: string,
    namespace: string,
    name: string,
    replicas: number,
    apiVersion?: string,
    expectedReplicas?: number,
  ): Promise<void>
  /** Deletes at once (grace period 0), without waiting for the containers to stop. */
  forceDeletePod(namespace: string, name: string): Promise<void>
  /** Deletes 1 to MAX_BULK_DELETE Pods (else `bad_request`); one result per Pod, in order. */
  deletePods(pods: PodKey[], force: boolean): Promise<PodDeleteResult[]>
  /**
   * Adds an interactive ephemeral container and resolves once it runs (live:
   * up to a minute, rejected with `conflict` when it cannot start); attach to
   * it with the pod-exec tab kind.
   */
  addDebugContainer(namespace: string, pod: string, options: { image?: string; target?: string }): Promise<DebugContainer>
  /** Creates a Job from the CronJob now. */
  triggerCronJob(namespace: string, name: string): Promise<CronJobRun>
  suspendCronJob(namespace: string, name: string, suspend: boolean): Promise<void>
  createNamespace(name: string, labels: Record<string, string>): Promise<void>
  /**
   * System namespaces and the one KubeBench runs in are refused with
   * `forbidden` unless `force` is set.
   */
  deleteNamespace(name: string, force: boolean): Promise<void>
}

/** Live updates (design §7.10): which resources of the active cluster change. */
export interface LiveProvider {
  /** Follows changes of `topics` (1 to 32 resources) until closed. */
  watch(topics: readonly string[], handlers: WatchHandlers): WatchStream
}

/** Admin: external sign-in settings and group mappings (design §3.6). */
export interface IdentityProvider {
  settings(): Promise<AuthSettings>
  listMappings(): Promise<GroupMapping[]>
  createMapping(mapping: GroupMappingInput): Promise<void>
  updateMapping(id: number, mapping: GroupMappingInput): Promise<void>
  deleteMapping(id: number): Promise<void>
  /** "Who would I be": the mapping result for a user, without signing in. `groups` undefined = look them up. */
  preview(source: ExternalAuthSource, username: string, groups?: string[]): Promise<SignInPreview>
}
