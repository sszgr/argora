import { render, screen } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { App as AntApp, ConfigProvider } from 'antd'
import { MemoryRouter, Route, Routes } from 'react-router-dom'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { RunFinalAcceptancePage } from './RunFinalAcceptancePage'

function renderPage() {
  return render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <MemoryRouter initialEntries={['/runs/run-1/final-acceptance']}>
        <ConfigProvider>
          <AntApp>
            <Routes><Route path="/runs/:runId/final-acceptance" element={<RunFinalAcceptancePage />} /></Routes>
          </AntApp>
        </ConfigProvider>
      </MemoryRouter>
    </QueryClientProvider>,
  )
}

function jsonResponse(body: unknown) {
  return Promise.resolve(new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } }))
}

describe('RunFinalAcceptancePage', () => {
  afterEach(() => vi.restoreAllMocks())

  it('keeps submit disabled when readiness is blocked', async () => {
    vi.spyOn(globalThis, 'fetch').mockImplementation((input) => {
      const url = String(input)
      if (url.endsWith('/submit/readiness')) return jsonResponse({ ready: false, readiness: 'blocked', blockers: ['final-submit decision must be resolved'], final_branch: 'argora/run-1/final' })
      if (url.endsWith('/final/diff')) return jsonResponse({ diff: '' })
      if (url.endsWith('/final/files')) return jsonResponse({ files: [] })
      if (url.endsWith('/decisions/summary')) return jsonResponse({ pending: 1, resolved: 0, total: 1, decisions: [{ id: 'final-submit', status: 'pending' }] })
      if (url.endsWith('/evidence')) return jsonResponse({ ok: true, runtime: {}, integration: {} })
      if (url.endsWith('/report')) return Promise.resolve(new Response('# Report', { status: 200 }))
      return jsonResponse({})
    })

    renderPage()

    expect(await screen.findByText(/Final Acceptance|最终验收/)).toBeInTheDocument()
    expect(screen.getByRole('button', { name: /Proceed to Submit|前往提交/i })).toBeDisabled()
    expect(screen.getByText(/final-submit decision resolved as submit|final-submit 决策已解决为 submit/)).toBeInTheDocument()
  })

  it('shows submitted state as read-only completion', async () => {
    vi.spyOn(globalThis, 'fetch').mockImplementation((input) => {
      const url = String(input)
      if (url.endsWith('/submit/readiness')) return jsonResponse({ ready: true, readiness: 'ready', run_status: 'completed', integration: 'ready', branch_exists: true, worktree_clean: true, final_branch: 'argora/run-1/final' })
      if (url.endsWith('/release/readiness')) return jsonResponse({ readiness: 'staging_ready', test_ready: true, staging_ready: true, production_ready: false, submitted_commit: 'abc123', submitted_to_branch: 'main', not_pushed: true, external_gates: [{ id: 'stripe', label: 'Stripe', status: 'mock_or_test_placeholder', requirement: 'Verify live Stripe credentials.' }] })
      if (url.endsWith('/decisions/summary')) return jsonResponse({ pending: 0, resolved: 1, total: 1, decisions: [{ id: 'final-submit', status: 'resolved', resolved_choice: 'submit' }] })
      return jsonResponse({})
    })

    renderPage()

    expect(await screen.findByText(/Submitted locally to main|已本地提交到 main/i)).toBeInTheDocument()
    expect(screen.getAllByText(/not been pushed automatically|不会自动 push/i).length).toBeGreaterThan(0)
    expect(screen.getByText(/Final output has already been submitted locally|最终产物已本地 submit/i)).toBeInTheDocument()
    expect(screen.getByRole('button', { name: /Inspect Submitted Evidence|检查已提交证据/i })).toBeInTheDocument()
    expect(screen.getAllByText(/Stripe: mock_or_test_placeholder/i).length).toBeGreaterThan(0)
  })
})
