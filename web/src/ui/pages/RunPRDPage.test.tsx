import { render, screen } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { App as AntApp, ConfigProvider } from 'antd'
import { MemoryRouter, Route, Routes } from 'react-router-dom'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { RunPRDPage } from './RunPRDPage'

function renderPage(path = '/runs/run-1/prd') {
  return render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <MemoryRouter initialEntries={[path]}>
        <ConfigProvider>
          <AntApp>
            <Routes><Route path="/runs/:runId/prd" element={<RunPRDPage />} /></Routes>
          </AntApp>
        </ConfigProvider>
      </MemoryRouter>
    </QueryClientProvider>,
  )
}

function jsonResponse(body: unknown) {
  return Promise.resolve(new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } }))
}

describe('RunPRDPage', () => {
  afterEach(() => vi.restoreAllMocks())

  it('renders PRD readiness blockers and missing sections', async () => {
    vi.spyOn(globalThis, 'fetch').mockImplementation((input) => {
      const url = String(input)
      if (url.endsWith('/prd/readiness')) {
        return jsonResponse({ ok: true, readiness: 'draft', next_action: 'approve_prd', has_prd: true, has_approved_prd: false, stale_approval: false, current_revision: '001', approved_revision: '', blockers: ['PRD is not approved'], missing_sections: ['Risks'] })
      }
      if (url.endsWith('/prd/messages')) return jsonResponse({ messages: [] })
      if (url.endsWith('/prd')) return jsonResponse({ content: '# PRD\n\nDraft', revisions: [{ id: '001', current: true }] })
      return jsonResponse({})
    })

    renderPage()

    expect(await screen.findByText(/PRD (Studio|工作台)/)).toBeInTheDocument()
    expect(screen.getByText('approve_prd')).toBeInTheDocument()
    expect(screen.getByText(/PRD (blockers|阻塞项)/)).toBeInTheDocument()
    expect(screen.getByText(/Recommended sections to improve|建议补强的章节/)).toBeInTheDocument()
  })
})
