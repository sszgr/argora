import { fireEvent, render, screen } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { App as AntApp, ConfigProvider } from 'antd'
import { MemoryRouter, Route, Routes } from 'react-router-dom'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { RunDecisionsPage } from './RunDecisionsPage'

function renderPage() {
  return render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <MemoryRouter initialEntries={['/runs/run-1/decisions']}>
        <ConfigProvider>
          <AntApp>
            <Routes><Route path="/runs/:runId/decisions" element={<RunDecisionsPage />} /></Routes>
          </AntApp>
        </ConfigProvider>
      </MemoryRouter>
    </QueryClientProvider>,
  )
}

function jsonResponse(body: unknown) {
  return Promise.resolve(new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } }))
}

describe('RunDecisionsPage', () => {
  afterEach(() => vi.restoreAllMocks())

  it('shows decision cards and confirms high impact choices', async () => {
    const fetchSpy = vi.spyOn(globalThis, 'fetch').mockImplementation((input, init) => {
      const url = String(input)
      if (url.endsWith('/decisions/summary')) {
        return jsonResponse({
          ok: true, pending: 1, resolved: 0, total: 1,
          recommended: { id: 'final-submit', status: 'pending', title: 'Submit final branch', type: 'final_submit', reason: 'Owner approval', recommended_choice: 'submit', choices: [{ id: 'submit', label: 'Submit' }] },
          decisions: [{ id: 'final-submit', status: 'pending', title: 'Submit final branch', type: 'final_submit', reason: 'Owner approval', recommended_choice: 'submit', choices: [{ id: 'submit', label: 'Submit' }] }],
        })
      }
      if (url.endsWith('/decisions/final-submit/resolve') && init?.method === 'POST') return jsonResponse({ ok: true, message: 'decision resolved' })
      return jsonResponse({})
    })

    renderPage()

    expect(await screen.findByText(/Decision Center|决策中心/)).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: /Submit|提交/i }))
    expect(screen.getAllByText(/Resolve final-submit as submit|将 final-submit 解决为 submit/i).length).toBeGreaterThan(0)
    expect(fetchSpy).toHaveBeenCalledWith('/api/v1/runs/run-1/decisions/summary', undefined)
  })

  it('keeps resolved decisions readonly until change resolution is requested', async () => {
    vi.spyOn(globalThis, 'fetch').mockImplementation(() => jsonResponse({
      ok: true, pending: 0, resolved: 1, total: 1,
      decisions: [{
        id: 'task-graph-risk', status: 'resolved', title: 'Approve tasks', type: 'task_graph_risk',
        reason: 'Owner approval', resolved_choice: 'approve', evidence_artifacts: ['[redacted-path]'],
        choices: [{ id: 'approve', label: 'Approve' }, { id: 'cancel', label: 'Cancel' }],
      }],
    }))

    renderPage()

    expect(await screen.findByText('Path hidden in hosted mode')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /Approve|批准/ })).not.toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: /Change resolution|更改决策/ }))
    expect(screen.getByRole('button', { name: /Approve|批准/ })).toBeInTheDocument()
  })
})
