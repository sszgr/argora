import { describe, expect, it } from 'vitest'
import { completedStages, currentStage } from './runWorkspaceModel'

describe('Run workspace stage derivation', () => {
  it('maps backend next actions to owner-facing stages', () => {
    expect(currentStage({ runtime: { next_action: 'answer_intake', stale_running: false, recoverable: false } })).toBe('intake')
    expect(currentStage({ runtime: { next_action: 'propose', stale_running: false, recoverable: false } })).toBe('propose')
    expect(currentStage({ runtime: { next_action: 'approve_proposal', stale_running: false, recoverable: false } })).toBe('approve')
    expect(currentStage({ runtime: { next_action: 'generate_prd', stale_running: false, recoverable: false } })).toBe('prd')
    expect(currentStage({ runtime: { next_action: 'approve_prd', stale_running: false, recoverable: false } })).toBe('approve_prd')
    expect(currentStage({ runtime: { next_action: 'approve_tasks', stale_running: false, recoverable: false } })).toBe('plan')
    expect(currentStage({ runtime: { next_action: 'recover', stale_running: true, recoverable: true } })).toBe('execute')
    expect(currentStage({ runtime: { next_action: 'report', stale_running: false, recoverable: false } })).toBe('learn')
  })

  it('marks stages completed from durable artifacts', () => {
    const stages = completedStages({
      has_proposals: true,
      has_approved_plan: true,
      has_prd: true,
      has_approved_prd: true,
      has_task_graph: true,
      has_integration: true,
      has_report: true,
      status: 'completed',
      status_snapshot: { status: 'completed', tasks: [] },
      submit: { status: 'submitted' },
    })

    expect(stages).toEqual(['intake', 'propose', 'approve', 'prd', 'approve_prd', 'plan', 'execute', 'integrate', 'submit', 'learn'])
  })
})
