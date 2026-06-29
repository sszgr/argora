export type ProjectResponse = {
  hosted?: boolean
  project: { id: string; name: string; repo_path?: string; remote_url?: string; memory_path?: string }
  paths?: Record<string, string>
}

export type AgentSettings = {
  enabled: boolean
  binary?: string
  model?: string
  permission_mode?: string
  command?: string
}

export type ConfigResponse = {
  path: string
  config: {
    default_agent: 'codex' | 'claude' | 'custom'
    max_parallel_tasks: number
    default_task_timeout_minutes: number
    require_plan_approval: boolean
    require_task_approval: boolean
    require_review: boolean
    require_tests: boolean
    git: { branch_prefix: string }
    paths: { worktrees_dir: string }
    language: { owner_language: 'auto' | 'zh-CN' | 'en-US'; engineering_language: 'en-US' }
    agents: {
      codex: AgentSettings
      claude: AgentSettings
      custom: AgentSettings
    }
  }
}

export type AgentConfigSaveResponse = {
  ok: boolean
  message: string
  path: string
  config: ConfigResponse['config']
}

export type LanguageConfigSaveResponse = AgentConfigSaveResponse

export type AgentCheckResponse = {
  ok: boolean
  agent: 'codex' | 'claude' | 'custom'
  binary?: string
  command?: string
  message: string
  output?: string
  error?: string
}

export type Job = {
  id: string
  type: string
  status: 'queued' | 'running' | 'completed' | 'failed'
  run_id?: string
  idea_id?: string
  started_at?: string
  finished_at?: string
  error?: string
  message?: string
  artifacts?: Record<string, string>
}

export type Idea = {
  id: string
  title: string
  status: string
  current_revision: string
  updated_at: string
  content?: string
}

export type IntakeChoice = {
  id: string
  label: string
  description?: string
}

export type IntakeQuestion = {
  id: string
  label: string
  reason?: string
  type: 'single_select' | 'multi_select' | 'short_text'
  choices?: IntakeChoice[]
  recommended_choice?: string
  material_to_direction?: boolean
}

export type IntakeAnswer = {
  question_id: string
  value?: string
  values?: string[]
  note?: string
}

export type IntakeArtifact = {
  run_id: string
  status: 'missing' | 'draft' | 'answered' | 'defaulted' | string
  questions: IntakeQuestion[]
  answers?: IntakeAnswer[]
  assumptions?: string[]
  defaulted?: boolean
  generated_at?: string
  answered_at?: string
  updated_at?: string
}

export type IntakeResponse = {
  missing?: boolean
  path?: string
  summary?: string
  status?: string
  intake?: IntakeArtifact
  ready?: boolean
}

export type Run = {
  id: string
  summary?: string
  status?: string
  phase?: string
  started_at?: string
  finished_at?: string
  last_event_at?: string
  has_proposals: boolean
  has_approved_plan: boolean
  has_prd?: boolean
  has_approved_prd?: boolean
  has_task_graph: boolean
  has_integration: boolean
  has_report: boolean
  pending_decisions: number
  integration_status?: string
  submit_status?: string
  token_usage?: TokenUsageSummary
  language?: {
    missing?: boolean
    owner_language?: 'auto' | 'zh-CN' | 'en-US' | string
    engineering_language?: 'en-US' | string
    source?: string
    path?: string
  }
}

export type TokenUsageSummary = {
  invocations: number
  input_tokens: number
  output_tokens: number
  total_tokens: number
  estimated: boolean
  by_role?: Record<string, { input_tokens?: number; output_tokens?: number; total_tokens?: number; estimated?: boolean; source?: string }>
}

export type Decision = {
  id: string
  title: string
  type: string
  reason: string
  status: string
  recommended_choice?: string
  confidence?: number
  impact?: string
  impact_by_choice?: Record<string, string>
  evidence_artifacts?: string[]
  after_choice_behavior?: string
  created_by?: string
  phase?: string
  task_id?: string
  blocks_run?: boolean
  created_at?: string
  resolved_at?: string
  resolved_choice?: string
  resolution_note?: string
  choices?: Array<{ id: string; label: string; description: string }>
}

export type DecisionSummaryResponse = {
  ok: boolean
  run_id: string
  pending: number
  resolved: number
  total: number
  recommended?: Decision | null
  decisions: Decision[]
  artifacts?: Record<string, string>
}

export type RunDetail = Run & {
  status_snapshot?: {
    status?: string
    phase?: string
    active_tasks?: string[]
    tasks?: Array<{
      id: string
      status: string
      phase?: string
      attempts: number
      error?: string
      review_verdict?: string
    }>
  }
  runtime?: {
    active_job_id?: string
    stale_running: boolean
    recoverable: boolean
    last_event_at?: string
    interrupted_tasks?: string[]
    next_action: string
    owner_next_action?: string
    owner_next_action_label?: string
    owner_next_action_reason?: string
    recommended_choice?: string
    confidence?: number
    allowed_owner_actions?: string[]
    blockers?: string[]
    evidence_links?: Record<string, string>
  }
  pending_decisions_detail?: Decision[]
  integration?: { readiness?: string; final_branch?: string; final_worktree?: string; missing?: boolean }
  integration_state?: {
    missing?: boolean
    branch?: string
    head_commit?: string
    integrated_count?: number
    integrated_tasks?: string[]
    pending_sync?: string[]
    repair_attempts?: number
    blocker?: string
  }
  submit?: { status: string; commit?: string; time?: string }
  artifacts?: Record<string, string>
}

export type Proposal = {
  id: string
  title: string
  current_revision: string
  status: string
  path: string
  content?: string
  reviews?: Array<{ name: string; path: string; content?: unknown }>
}

export type MemorySuggestion = {
  id: string
  target: string
  type: string
  reason: string
  suggested_text: string
  source_run: string
  source_agent: string
  confidence: string
  status: string
}

export type ManagedMemoryFile = {
  scope: 'global' | 'project' | 'role' | 'guide'
  id: string
  label: string
  path: string
  exists: boolean
  editable: boolean
  needs_confirm?: boolean
  warning?: string
}

export type ManagedMemoryGroup = {
  scope: 'global' | 'project' | 'role' | 'guide'
  label: string
  files: ManagedMemoryFile[]
}

export type ManagedMemoryFileResponse = ManagedMemoryFile & {
  ok: boolean
  content: string
}

export type ContextInspectResponse = {
  ok: boolean
  status?: Record<string, string[]>
  global?: ManagedMemoryGroup
  project?: ManagedMemoryGroup
  roles?: ManagedMemoryGroup
  guides?: ManagedMemoryGroup
  inspect?: {
    status?: Record<string, string[]>
    global?: ManagedMemoryGroup
    project?: ManagedMemoryGroup
    roles?: ManagedMemoryGroup
    guides?: ManagedMemoryGroup
  }
}

export type ContextResponse = ContextInspectResponse & {
  role: string
  context: string
}

// File browser types
export type TreeEntry = {
  path: string
  name: string
  size: number
  is_dir: boolean
}

export type FileTreeResponse = {
  root: string
  path: string
  entries: TreeEntry[]
}

export type FileContentResponse = {
  root: string
  path: string
  size: number
  content: string
}

// Agent log types
export type AgentLogItem = {
  id: string
  role?: string
  task_id?: string
  adapter?: string
  status?: string
  duration_ms?: number
  output_path?: string
  error_summary?: string
  path: string
  invalid?: boolean
  error?: string
}

export type AgentLogDetailResponse = {
  log: Record<string, unknown>
  path: string
  output_artifact?: { path: string; size: number }
}

export type AgentLogListResponse = {
  logs: AgentLogItem[]
  invalid: number
  path: string
  count?: number
  total?: number
  has_more?: boolean
  next_cursor?: string
}

export type PaginatedResponse<T> = {
  count?: number
  total?: number
  has_more?: boolean
  next_cursor?: string
} & T

// SSE event from /api/v1/runs/{runId}/stream
export type RunEvent = {
  type: string
  time: string
  run_id?: string
  task_id?: string
  status?: string
  message?: string
  artifact_paths?: Record<string, string>
  data?: Record<string, string>
}

export type PRDReadinessResponse = {
  ok: boolean
  run_id: string
  readiness: 'missing' | 'draft' | 'ready' | string
  next_action: string
  has_prd: boolean
  has_approved_prd: boolean
  stale_approval: boolean
  missing_sections?: string[]
  blockers?: string[]
  approved_revision?: string
  current_revision?: string
  source_proposal_id?: string
  implementation_gate?: boolean
}

export type RunEvidenceResponse = {
  ok: boolean
  run_id: string
  runtime?: RunDetail['runtime']
  latest_event?: RunEvent
  events_path?: string
  events_skipped?: number
  agent_logs?: Record<string, unknown>
  work_queue?: Record<string, unknown>
  submit_readiness?: SubmitReadinessResponse
  integration?: RunDetail['integration']
  integration_state?: RunDetail['integration_state']
  preview_feedback?: PreviewFeedback[]
  artifacts?: Record<string, string>
  pending_decisions?: Decision[]
}

export type BranchTreeNode = {
  id: string
  kind: 'project-head' | 'integration' | 'task' | 'final'
  label: string
  task_id?: string
  branch?: string
  head_commit?: string
  status: string
  dependencies?: string[]
  integrated?: boolean
  integrated_at?: string
  pending_sync?: boolean
  blocker?: string
  validation?: string
  review?: string
  repair_count?: number
  submitted_commit?: string
  not_pushed?: boolean
  worktree?: { exists?: boolean; clean?: boolean; branch_exists?: boolean }
  recent_commits?: Array<{ sha: string; subject: string }>
  readonly_actions?: Record<string, string>
}

export type BranchTreeResponse = {
  run_id: string
  status: string
  nodes: BranchTreeNode[]
  edges: Array<{ from: string; to: string; type: 'depends_on' | 'based_on' | 'integrated_into' | 'frozen_as' }>
  graph?: {
    rows?: Array<{ graph: string; sha: string; parents?: string[]; subject: string; refs?: string; labels?: string[]; status?: string }>
    refs?: string[]
    error?: string
  }
}

export type PreviewSession = {
  id: string
  run_id: string
  root: string
  command: string
  config_path?: string
  config_source?: string
  public_url_template?: string
  status: string
  url: string
  port?: number
  started_at?: string
  finished_at?: string
  error?: string
  stdout_tail?: string
  stderr_tail?: string
  reachable?: boolean
  last_checked_at?: string
  health_error?: string
}

export type PreviewFeedback = {
  id: string
  run_id: string
  root: string
  preview_id?: string
  url?: string
  message: string
  viewport?: Record<string, unknown>
  selected_text?: string
  metadata?: Record<string, unknown>
  status: string
  recommended_action?: string
  derived_work_id?: string
  decision_id?: string
  created_at: string
  updated_at?: string
  path?: string
  ui_schema?: {
    version: string
    components?: Array<{ id: string; type: string; label?: string; props?: Record<string, unknown> }>
    actions?: Array<{ id: string; label: string; target: string }>
  }
}

export type SubmitReadinessResponse = {
  ready?: boolean
  readiness?: string
  blockers?: string[]
  final_branch?: string
  decision?: string
  decision_choice?: string
  branch_exists?: boolean
  worktree_clean?: boolean
  run_status?: string
  integration?: string
}

export type ExternalServiceGate = {
  id: string
  label: string
  status: string
  requirement: string
  evidence?: string[]
}

export type ReleaseReadinessResponse = {
  run_id: string
  readiness: 'blocked' | 'test_ready' | 'staging_ready' | 'production_ready' | string
  test_ready: boolean
  staging_ready: boolean
  production_ready: boolean
  submit_readiness?: SubmitReadinessResponse
  external_gates?: ExternalServiceGate[]
  blockers?: string[]
  manual_gates?: string[]
  mock_accepted?: boolean
  recommendation?: string
  submitted_commit?: string
  submitted_at?: string
  submitted_to_branch?: string
  not_pushed?: boolean
}

async function request<T>(path: string, init?: RequestInit): Promise<T> {
  const res = await fetch(path, init)
  const text = await res.text()
  let data: unknown = text
  try { data = text ? JSON.parse(text) : {} } catch { data = text }
  if (!res.ok) {
    const message = typeof data === 'object' && data && 'error' in data ? String((data as { error: unknown }).error) : text
    throw new Error(message || `Request failed: ${res.status}`)
  }
  return data as T
}

export function getJSON<T>(path: string) {
  return request<T>(path)
}

export function postJSON<T>(path: string, body: unknown = {}) {
  return request<T>(path, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) })
}

export function putJSON<T>(path: string, body: unknown = {}) {
  return request<T>(path, { method: 'PUT', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) })
}

/** Subscribe to SSE stream. Returns an AbortController. Callbacks fire on each event. */
export function subscribeSSE(
  url: string,
  onEvent: (event: RunEvent) => void,
  onError?: (err: Error) => void,
): AbortController {
  const controller = new AbortController()
  const decoder = new TextDecoder()
  let eventType = ''
  let dataBuffer = ''

  fetch(url, { signal: controller.signal }).then(async (res) => {
    if (!res.ok) {
      onError?.(new Error(`SSE connection failed: ${res.status}`))
      return
    }
    const reader = res.body?.getReader()
    if (!reader) { onError?.(new Error('No readable stream')); return }

    while (true) {
      const { done, value } = await reader.read()
      if (done) break

      const text = decoder.decode(value, { stream: true })
      const lines = text.split('\n')

      for (const line of lines) {
        if (line.startsWith('event: ')) {
          eventType = line.slice(7).trim()
        } else if (line.startsWith('data: ')) {
          dataBuffer = line.slice(6).trim()
        } else if (line === '' && dataBuffer) {
          try {
            const parsed = JSON.parse(dataBuffer)
            onEvent({ type: eventType, ...parsed })
          } catch { /* skip malformed */ }
          eventType = ''
          dataBuffer = ''
        }
      }
    }
  }).catch((err) => onError?.(err))

  return controller
}
