import { type ApiPage, apiDelete, apiGet, apiGetPage, apiPatch, apiPost } from "@/lib/api-client"

// --- System settings -------------------------------------------------------

export type SettingType = "string" | "number" | "boolean" | "json"

export type SettingValue = string | number | boolean | Record<string, unknown> | unknown[] | null

/** One row from `GET /api/admin/settings`; secret values are always null. */
export type Setting = {
  key: string
  category: string
  type: SettingType
  value: SettingValue
  is_secret: boolean
  restart_required: boolean
  description: string
  version: number
  updated_at: string
}

export type SettingGroup = {
  category: string
  label: string
  settings: Setting[]
}

/** Human labels for the frozen P0 setting categories (unknown keys fall back). */
export const SETTING_CATEGORY_LABELS: Record<string, string> = {
  runtime: "运行时",
  paths: "路径",
  execution: "执行",
  agent: "Agent",
  llm: "LLM",
  context: "上下文",
  team_room: "团队房间",
  retention: "保留与清理",
  report: "报告",
  knowledge: "知识",
  security: "安全",
  feature: "功能开关",
}

/**
 * Groups settings by category in the order the API returned them, which keeps
 * the panel stable across reloads without re-sorting server-owned data.
 */
export function groupSettings(settings: Setting[]): SettingGroup[] {
  const groups = new Map<string, Setting[]>()
  for (const setting of settings) {
    const bucket = groups.get(setting.category)
    if (bucket) {
      bucket.push(setting)
    } else {
      groups.set(setting.category, [setting])
    }
  }
  return Array.from(groups, ([category, items]) => ({
    category,
    label: SETTING_CATEGORY_LABELS[category] ?? category,
    settings: items,
  }))
}

export function fetchSettings(): Promise<Setting[]> {
  return apiGet<Setting[]>("/api/admin/settings")
}

/** Reads one catalog setting by key (`GET /api/admin/settings/{key}`, admin). */
export function getSetting(key: string): Promise<Setting> {
  return apiGet<Setting>(`/api/admin/settings/${encodeURIComponent(key)}`)
}

export function updateSetting(key: string, value: unknown): Promise<Setting> {
  return apiPatch<Setting>(`/api/admin/settings/${encodeURIComponent(key)}`, { value })
}

// --- LLM configurations ----------------------------------------------------

/** Canonical 0.2.1 protocols plus the legacy P0 values kept readable. */
export type LLMProtocol =
  | "openai"
  | "openai_compatible"
  | "openai_chat_completions"
  | "openai_responses"
export type LLMStatus = "active" | "disabled"
export type LLMModelSource = "catalog" | "manual"
export type LLMThinkingType = "auto" | "enabled" | "disabled"
export type LLMCapabilitySource = LLMModelSource | "builtin" | "unknown" | "probe"
export type LLMReasoningEffort =
  | "minimal"
  | "ultra"
  | "persistent"
  | "none"
  | "low"
  | "medium"
  | "high"
  | "xhigh"
  | "max"

/** Merged capability set returned for a model (`llm.Model.Capabilities`). */
export type LLMModelCapabilities = {
  reasoning_levels?: LLMReasoningEffort[]
  reasoning_levels_source?: LLMCapabilitySource
  builtin_window?: boolean
  supports_tools: boolean
  supports_vision: boolean
  supports_reasoning: boolean
  supports_prompt_cache: boolean
  context_window: number
  /** Provenance mirrors (catalog|manual) exposed by the 0.2.3 DTO. */
  supports_tools_source?: LLMCapabilitySource
  supports_vision_source?: LLMCapabilitySource
  supports_reasoning_source?: LLMCapabilitySource
  supports_prompt_cache_source?: LLMCapabilitySource
}

/** M-07 configuration pre-check (`configDTO.health`). */
export type LLMConfigHealth = {
  default_model_valid: boolean
  vision_ready: boolean
  /** Stable detail code; empty when the configuration is fully ready. */
  reason?: "" | "default_model_missing" | "default_model_disabled" | "default_model_not_vision"
}

export type LLMConfig = {
  id: string
  name: string
  provider: string
  protocol: LLMProtocol
  base_url: string
  api_key_set: boolean
  headers: Record<string, string>
  timeout_seconds: number
  max_retries: number
  is_default: boolean
  status: LLMStatus
  /** Effective values: rows written before 0.2.1 read as auto/none. */
  thinking_type?: LLMThinkingType
  reasoning_effort?: LLMReasoningEffort
  /** Decimal `llm_model.id`; omitted when the config has no default model. */
  default_model_id?: string
  /** Embedded catalog rows (0.2.1 config DTO); the standalone list still exists. */
  models?: LLMModel[]
  /** Optional for older/partial payloads and while creating a config. */
  health?: LLMConfigHealth
  created_by?: string
  created_at: string
  updated_at: string
}

export type LLMModel = {
  id: string
  config_id: string
  model: string
  display_name: string
  /** Raw tokens; the admin UI renders the value in K (1K = 1000 tokens). */
  context_window: number
  /** Raw tokens; the admin UI renders the value in K (1K = 1000 tokens). */
  max_output: number
  /** Derived read-only input budget in raw tokens (0.22 API, v0.22 A §4.1). */
  max_input?: number
  supports_tools: boolean
  supports_vision: boolean
  /** Provenance of each capability: `manual` values survive a catalog refresh. */
  supports_tools_source?: LLMCapabilitySource
  supports_vision_source?: LLMCapabilitySource
  supports_reasoning_source?: LLMCapabilitySource
  supports_prompt_cache_source?: LLMCapabilitySource
  /** 0.2.1 capability set; optional for older/partial payloads. */
  capabilities?: LLMModelCapabilities
  /** Deprecated catalog rows stay visible but are not selectable. */
  deprecated?: boolean
  source: LLMModelSource
  /**
   * Provenance of context_window / max_output: `manual` values survive a
   * catalog refresh; only reset-params hands them back to `catalog` (A §4.2).
   */
  window_source?: LLMModelSource
  output_source?: LLMModelSource
  status: LLMStatus
  created_at: string
  updated_at: string
}

export type RemoteModel = {
  id: string
  context_window: number
  max_output: number
  supports_tools: boolean
  supports_vision: boolean
}

export type LLMTestResult = {
  ok: boolean
  latency_ms: number
  models: RemoteModel[]
  error?: string
}

export type LLMConfigInput = {
  name: string
  base_url: string
  provider?: string
  protocol?: LLMProtocol
  api_key?: string
  headers?: Record<string, string>
  timeout_seconds?: number
  max_retries?: number
  is_default?: boolean
  status?: LLMStatus
  thinking_type?: LLMThinkingType
  reasoning_effort?: LLMReasoningEffort
  default_model_id?: string
}

export type AddLLMModelInput = {
  model: string
  context_window?: number
  max_output?: number
  supports_tools?: boolean
  supports_vision?: boolean
  supports_reasoning?: boolean
  supports_prompt_cache?: boolean
}

/**
 * Partial per-model patch (admin model editor). Numeric fields are raw tokens:
 * the UI converts its K inputs before calling this layer (A §4.3).
 */
export type UpdateLLMModelInput = {
  context_window?: number
  max_output?: number
  supports_tools?: boolean
  supports_vision?: boolean
  supports_reasoning?: boolean
  supports_prompt_cache?: boolean
  deprecated?: boolean
}

export function fetchLLMConfigs(): Promise<LLMConfig[]> {
  return apiGet<LLMConfig[]>("/api/admin/llm/configs")
}

export function createLLMConfig(input: LLMConfigInput): Promise<LLMConfig> {
  return apiPost<LLMConfig>("/api/admin/llm/configs", input)
}

export function updateLLMConfig(id: string, input: LLMConfigInput): Promise<LLMConfig> {
  return apiPatch<LLMConfig>(`/api/admin/llm/configs/${encodeURIComponent(id)}`, input)
}

export function deleteLLMConfig(id: string): Promise<void> {
  return apiDelete<void>(`/api/admin/llm/configs/${encodeURIComponent(id)}`)
}

export function testLLMConfig(id: string): Promise<LLMTestResult> {
  return apiPost<LLMTestResult>(`/api/admin/llm/configs/${encodeURIComponent(id)}/test`)
}

export function refreshLLMModels(id: string): Promise<LLMModel[]> {
  return apiPost<LLMModel[]>(`/api/admin/llm/configs/${encodeURIComponent(id)}/refresh-models`)
}

export function fetchLLMModels(): Promise<LLMModel[]> {
  return apiGet<LLMModel[]>("/api/admin/llm/models")
}

export function addLLMModel(configId: string, input: AddLLMModelInput): Promise<LLMModel> {
  return apiPost<LLMModel>(`/api/admin/llm/configs/${encodeURIComponent(configId)}/models`, input)
}

/**
 * Corrects capability flags for an existing model (0.2.1 capability editor).
 * Gateways whose `/models` response omits capabilities are fixed through this
 * route instead of deleting and re-adding the row.
 */
export function updateLLMModel(
  configId: string,
  modelId: string,
  input: UpdateLLMModelInput,
): Promise<LLMModel> {
  return apiPatch<LLMModel>(
    `/api/admin/llm/configs/${encodeURIComponent(configId)}/models/${encodeURIComponent(modelId)}`,
    input,
  )
}

export function deleteLLMModel(configId: string, modelId: string): Promise<void> {
  return apiDelete<void>(
    `/api/admin/llm/configs/${encodeURIComponent(configId)}/models/${encodeURIComponent(modelId)}`,
  )
}

/**
 * Restores a model's window/output to the last catalog-refresh snapshot and
 * flips both field sources back to `catalog` (R-A1-4).
 */
export function resetLLMModelParams(configId: string, modelId: string): Promise<LLMModel> {
  return apiPost<LLMModel>(
    `/api/admin/llm/configs/${encodeURIComponent(configId)}/models/${encodeURIComponent(modelId)}/reset-params`,
  )
}

export type ModelProbeResult = {
  model: LLMModel
  checks: Record<"tools" | "vision" | "reasoning", "verified" | "error" | "inconclusive">
}
export function probeLLMModel(configId: string, modelId: string): Promise<ModelProbeResult> {
  return apiPost<ModelProbeResult>(
    `/api/admin/llm/configs/${encodeURIComponent(configId)}/models/${encodeURIComponent(modelId)}/probe`,
  )
}

// --- Admin users -----------------------------------------------------------

export type UserRole = "admin" | "user"
export type UserStatus = "active" | "disabled"

export type User = {
  id: string
  username: string
  display_name: string
  role: UserRole
  status: UserStatus
  created_at: string
  updated_at: string
}

export type CreateUserInput = {
  username: string
  display_name: string
  password: string
}

export type UpdateUserInput = {
  display_name?: string
  status?: UserStatus
}

export type PageQuery = {
  cursor?: string
  limit?: number
}

function withQuery(path: string, params: Record<string, string | number | undefined>): string {
  const search = new URLSearchParams()
  for (const [name, value] of Object.entries(params)) {
    if (value === undefined) continue
    const text = String(value).trim()
    if (text.length === 0) continue
    search.set(name, text)
  }
  const query = search.toString()
  return query.length > 0 ? `${path}?${query}` : path
}

// --- Admin GC --------------------------------------------------------------

export type GCRunMode = "dry_run" | "apply"
export type GCRunStatus = "running" | "completed" | "failed"
export type GCActorKind = "user" | "system"

/** Retention values a GC pass used (`gc_run.report.settings`). */
export type GCReportSettings = {
  temp_hours: number
  replaced_export_days: number
  unreferenced_content_days: number
  grace_hours: number
  batch_size: number
}

export type GCReportScanned = {
  objects: number
  refs: number
  files: number
  export_artifacts: number
}

export type GCReportActions = {
  objects: number
  refs: number
  files: number
  bytes: number
}

export type GCReportFiles = {
  deleted: number
  missing: number
  failed: number
}

/** One candidate in the capped report sample (`report.candidate_samples`). */
export type GCCandidateSample = {
  class: string
  object_sha: string
  size: number
  owner_kind?: string
  owner_id?: number
  ref_id?: number
  export_artifact_id?: number
  age_seconds: number
  delete_object: boolean
  delete_ref: boolean
}

export type GCProtectedSample = {
  object_sha?: string
  owner_kind?: string
  owner_id?: number
  ref_id?: number
  reason: string
  age_seconds: number
}

/**
 * `gc_run.report` JSONB. The API passes the stored object through, so optional
 * fields keep old/partial reports renderable without a schema migration.
 */
export type GCReport = {
  mode?: GCRunMode
  dry_run?: boolean
  status?: string
  started_at?: string
  finished_at?: string | null
  error?: string
  settings?: Partial<GCReportSettings>
  scanned?: Partial<GCReportScanned>
  candidates?: Record<string, number>
  candidate_samples?: GCCandidateSample[]
  protected?: Record<string, number>
  protected_samples?: GCProtectedSample[]
  samples_truncated?: boolean
  unknown_owner_kinds?: string[]
  planned?: Partial<GCReportActions>
  deleted?: Partial<GCReportActions>
  files?: Partial<GCReportFiles>
  tombstones?: number
  errors?: string[]
}

/** `GCRunView` from `GET/POST /api/admin/gc/runs` (contract p7-api §3). */
export type GCRun = {
  id: string
  mode: GCRunMode
  status: GCRunStatus
  actor_id?: string | null
  actor_kind: GCActorKind
  started_at: string
  finished_at?: string | null
  scanned_objects: number
  scanned_refs: number
  deleted_objects: number
  deleted_refs: number
  deleted_bytes: number
  report: GCReport
  error?: string | null
}

/** `gcTombstoneDTO` from `GET /api/admin/gc/runs/{gcRunId}`. */
export type GCTombstone = {
  id: string
  run_id: string
  object_sha: string
  size: number
  mime: string
  relative_path: string
  reason: string
  deleted_at: string
}

export type GCRunDetail = GCRun & { tombstones: GCTombstone[] }

/** `GET /api/admin/gc/runs?limit=` (newest first). */
export function listGCRuns(limit = 20): Promise<ApiPage<GCRun>> {
  return apiGetPage<GCRun>(withQuery("/api/admin/gc/runs", { limit }))
}

/**
 * `POST /api/admin/gc/runs`: dry runs need no confirmation; apply passes
 * `confirm=true` (the server answers 400 `confirmation_required` otherwise).
 */
export function createGCRun(mode: GCRunMode, confirm?: boolean): Promise<GCRun> {
  const body: { mode: GCRunMode; confirm?: boolean } = { mode }
  if (confirm === true) body.confirm = true
  return apiPost<GCRun>("/api/admin/gc/runs", body)
}

/** `GET /api/admin/gc/runs/{gcRunId}`: run + tombstones. */
export function getGCRun(id: string): Promise<GCRunDetail> {
  return apiGet<GCRunDetail>(`/api/admin/gc/runs/${encodeURIComponent(id)}`)
}

// --- Admin executors (read-only roster) ------------------------------------

/** `execution.ExecutorStatus`; `degraded` is registry state, never a label. */
export type AdminExecutorStatus = "active" | "draining" | "offline"

/** `ExecutorView` from `GET /api/admin/executors` (no token hash). */
export type AdminExecutor = {
  id: string
  name: string
  endpoint: string
  status: AdminExecutorStatus
  capacity: number
  active_contexts: number
  labels: Record<string, unknown>
  last_heartbeat: string | null
  version: string
  last_error: string
}

/**
 * GET /api/admin/executors — the admin-only executor registry projection.
 * The read model is health/status only; drain/activate remain separate write
 * routes and are intentionally not offered by the read-only panel.
 */
export function listAdminExecutors(): Promise<AdminExecutor[]> {
  return apiGet<AdminExecutor[]>("/api/admin/executors")
}

/** D8 probe outcome: token accepted, token rejected/missing, or executor down. */
export type ExecutorAuthStatus = "ok" | "unauthenticated" | "unreachable"

/** `POST /api/admin/executors/{id}/check` result (token is never returned). */
export type ExecutorAuthCheck = {
  executor_id: string
  endpoint: string
  auth_status: ExecutorAuthStatus
  detail: string
}

/**
 * Probes the executor with the configured `execution.executor_token` over its
 * bearer-protected route. Unlike the roster heartbeat this distinguishes an
 * unreachable executor from one that rejects the token (D8).
 */
export function checkExecutorAuth(id: string): Promise<ExecutorAuthCheck> {
  return apiPost<ExecutorAuthCheck>(`/api/admin/executors/${encodeURIComponent(id)}/check`)
}

// --- Admin instances -------------------------------------------------------

export type InstanceStatus = "active" | "draining" | "offline" | "stopped"

/** `instanceView` from `GET /api/admin/instances` (contract p7-api §2). */
export type Instance = {
  id: string
  instance_key: string
  hostname: string
  pid: number
  api_port: number
  node_id: number
  status: InstanceStatus
  version: string
  /** P8 in-flight counters reported by the last heartbeat (drain observability). */
  active_requests?: number
  active_work?: number
  last_error?: string | null
  started_at: string
  heartbeat_at: string
  draining_at?: string | null
  stopped_at?: string | null
  created_at: string
  updated_at: string
}

/** `GET /api/admin/instances` (admin-only roster). */
export function listInstances(): Promise<ApiPage<Instance>> {
  return apiGetPage<Instance>("/api/admin/instances")
}

/** `POST /api/admin/instances/{instanceId}/drain`: readiness 503, stop claiming. */
export function drainInstance(id: string): Promise<Instance> {
  return apiPost<Instance>(`/api/admin/instances/${encodeURIComponent(id)}/drain`)
}

/** `POST /api/admin/instances/{instanceId}/activate`: cancel draining. */
export function activateInstance(id: string): Promise<Instance> {
  return apiPost<Instance>(`/api/admin/instances/${encodeURIComponent(id)}/activate`)
}

export function fetchUsers(query: PageQuery = {}): Promise<ApiPage<User>> {
  return apiGetPage<User>(
    withQuery("/api/admin/users", { cursor: query.cursor, limit: query.limit }),
  )
}

export function createUser(input: CreateUserInput): Promise<User> {
  return apiPost<User>("/api/admin/users", input)
}

export function updateUser(id: string, input: UpdateUserInput): Promise<User> {
  return apiPatch<User>(`/api/admin/users/${encodeURIComponent(id)}`, input)
}

/**
 * Sends `new_password` because that is what the implemented identity handler
 * accepts today; the frozen OpenAPI ResetPasswordRequest still names the field
 * `password`. Flagged for contract/backend reconciliation.
 */
export function resetUserPassword(id: string, password: string): Promise<void> {
  return apiPost<void>(`/api/admin/users/${encodeURIComponent(id)}/reset-password`, {
    new_password: password,
  })
}

// --- Audit log -------------------------------------------------------------

export type AuditLogEntry = {
  id: string
  actor_id?: string
  /** Username joined by the backend (`LEFT JOIN app_user`); optional on old payloads. */
  actor_name?: string
  action: string
  target_kind: string
  target_id: string
  request_id: string
  ip: string
  user_agent: string
  metadata: Record<string, unknown>
  created_at: string
}

export type AuditFilters = {
  action?: string
  actor?: string
  cursor?: string
  limit?: number
}

export function listAuditLogs(filters: AuditFilters = {}): Promise<ApiPage<AuditLogEntry>> {
  return apiGetPage<AuditLogEntry>(
    withQuery("/api/admin/audit-logs", {
      action: filters.action,
      actor: filters.actor,
      cursor: filters.cursor,
      limit: filters.limit,
    }),
  )
}
