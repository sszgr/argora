import { render, screen } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { ConfigProvider } from 'antd'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { BranchTree } from './BranchTree'

function jsonResponse(body: unknown) {
  return Promise.resolve(new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } }))
}

describe('BranchTree', () => {
  afterEach(() => vi.restoreAllMocks())

  it('shows project, integration, task, and missing final nodes', async () => {
    const fetchSpy = vi.spyOn(globalThis, 'fetch').mockImplementation(() => jsonResponse({
      run_id: 'run-1',
      status: 'running',
      nodes: [
        { id: 'project-head', kind: 'project-head', label: 'Project HEAD', status: 'current', branch: 'main', worktree: { exists: true, clean: true } },
        { id: 'integration', kind: 'integration', label: 'Integration', status: 'syncing', branch: 'argora/run-1/integration', head_commit: 'abc123', worktree: { exists: true, clean: true }, readonly_actions: { download: '/api/v1/runs/run-1/exports/integration.zip' } },
        { id: 'task-001', kind: 'task', task_id: 'task-001', label: 'task-001', status: 'accepted', integrated: true, integrated_at: '2026-06-04T00:00:00Z', repair_count: 2, validation: 'pass', review: 'pass', worktree: { exists: true, clean: true } },
        { id: 'final', kind: 'final', label: 'Final Snapshot', status: 'submitted', submitted_commit: 'def456', not_pushed: true, worktree: { exists: true, clean: true } },
      ],
      edges: [
        { from: 'project-head', to: 'integration', type: 'based_on' },
        { from: 'task-001', to: 'integration', type: 'integrated_into' },
        { from: 'integration', to: 'final', type: 'frozen_as' },
      ],
    }))

    render(
      <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <ConfigProvider><BranchTree runId="run-1" /></ConfigProvider>
      </QueryClientProvider>,
    )

    expect(await screen.findByText('Project HEAD')).toBeInTheDocument()
    expect(screen.getAllByText('Integration').length).toBeGreaterThan(0)
    expect(screen.getByText('task-001')).toBeInTheDocument()
    expect(screen.getByText('Final Snapshot')).toBeInTheDocument()
    expect(screen.getAllByText('submitted').length).toBeGreaterThan(0)
    expect(screen.queryByRole('link', { name: /Download ZIP|下载 ZIP/i })).not.toBeInTheDocument()
    expect(fetchSpy).toHaveBeenCalledWith('/api/v1/runs/run-1/branches', undefined)
  })
})
