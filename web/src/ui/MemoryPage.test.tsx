import { render, screen, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { App as AntApp, ConfigProvider } from 'antd'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { MemoryPage } from './MemoryPage'

function renderPage() {
  return render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <ConfigProvider>
        <AntApp>
          <MemoryPage />
        </AntApp>
      </ConfigProvider>
    </QueryClientProvider>,
  )
}

function jsonResponse(body: unknown) {
  return Promise.resolve(new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } }))
}

describe('MemoryPage', () => {
  afterEach(() => {
    vi.restoreAllMocks()
  })

  it('shows suggestions and context management tabs', async () => {
    vi.spyOn(globalThis, 'fetch').mockImplementation((input) => {
      const url = String(input)
      if (url === '/api/v1/memory') {
        return jsonResponse({ suggestions: [{ id: 'mem-001', target: 'project/testing.md', type: 'add', reason: 'Document tests', suggested_text: 'Run go test ./...', source_run: 'run', source_agent: 'reviewer', confidence: 'high', status: 'pending' }] })
      }
      if (url === '/api/v1/memory/files') {
        return jsonResponse({
          ok: true,
          groups: [
            { scope: 'global', label: 'Global Memory', files: [{ scope: 'global', id: 'core', label: 'Core Memory', path: 'home/memory/core.md', exists: true, editable: true }] },
            { scope: 'project', label: 'Project Memory', files: [{ scope: 'project', id: 'overview', label: 'Overview', path: '.argora/overview.md', exists: true, editable: true }] },
            { scope: 'role', label: 'Role Memory', files: [{ scope: 'role', id: 'worker', label: 'Worker', path: '.argora/roles/worker.md', exists: true, editable: true }] },
            { scope: 'guide', label: 'Project Guides', files: [{ scope: 'guide', id: 'agents', label: 'AGENTS.md', path: 'AGENTS.md', exists: true, editable: true, needs_confirm: true, warning: 'Tracked guide' }] },
          ],
        })
      }
      if (url === '/api/v1/context?role=worker') {
        return jsonResponse({ ok: true, role: 'worker', context: 'Argora context\nWorker rule', inspect: {} })
      }
      if (url === '/api/v1/memory/files/global/core') {
        return jsonResponse({ ok: true, scope: 'global', id: 'core', label: 'Core Memory', path: 'home/memory/core.md', exists: true, editable: true, content: 'Global rule' })
      }
      return Promise.resolve(new Response('{}', { status: 404 }))
    })

    renderPage()

    expect(await screen.findByText(/Memory & Context|记忆与上下文/)).toBeInTheDocument()
    expect(screen.getByText('mem-001')).toBeInTheDocument()
    expect(screen.getByText(/Context Preview|上下文预览/)).toBeInTheDocument()
    expect(screen.getByText('Global Memory')).toBeInTheDocument()
    expect(screen.getByText('Project Guides')).toBeInTheDocument()

    await waitFor(() => expect(globalThis.fetch).toHaveBeenCalledWith('/api/v1/context?role=worker', undefined))
  })
})
