import type { RunDetail } from '../api'

export const STAGES = ['intake', 'propose', 'approve', 'prd', 'approve_prd', 'plan', 'execute', 'integrate', 'submit', 'learn'] as const
export type StageKey = typeof STAGES[number]

export function currentStage(run: Pick<RunDetail, 'runtime'> | undefined): StageKey {
  const next = run?.runtime?.next_action
  if (next === 'answer_intake') return 'intake'
  if (next === 'approve_proposal') return 'approve'
  if (next === 'generate_prd') return 'prd'
  if (next === 'approve_prd') return 'approve_prd'
  if (next === 'approve_tasks' || next === 'approve_high_risk_work' || next === 'plan') return 'plan'
  if (next === 'run' || next === 'recover' || next === 'recover_queue' || next === 'retry_failed_work' || next === 'resolve_queue_blockers' || next === 'resume_queue' || next === 'queue_stopped') return 'execute'
  if (next === 'resolve_final_submit') return 'submit'
  if (next === 'report') return 'learn'
  if (next === 'done') return 'learn'
  if (next && STAGES.includes(next as StageKey)) return next as StageKey
  return 'intake'
}

export function completedStages(run: Pick<RunDetail, 'has_proposals' | 'has_approved_plan' | 'has_prd' | 'has_approved_prd' | 'has_task_graph' | 'has_integration' | 'has_report' | 'submit' | 'status' | 'status_snapshot'> | undefined): StageKey[] {
  const done: StageKey[] = []
  if (run?.has_proposals) done.push('intake')
  if (run?.has_proposals) done.push('propose')
  if (run?.has_approved_plan) done.push('approve')
  if (run?.has_prd) done.push('prd')
  if (run?.has_approved_prd) done.push('approve_prd')
  if (run?.has_task_graph) done.push('plan')
  const status = run?.status_snapshot?.status || run?.status
  if (['completed', 'blocked', 'failed', 'needs_human_decision'].includes(status || '') || run?.has_integration) done.push('execute')
  if (run?.has_integration) done.push('integrate')
  if (run?.submit?.status === 'submitted') done.push('submit')
  if (run?.has_report || run?.submit?.status === 'submitted') done.push('learn')
  return done
}
