import { render, screen } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { MemoryRouter } from 'react-router-dom'
import { App as AntApp, ConfigProvider } from 'antd'
import { describe, expect, it } from 'vitest'
import { App } from './App'

describe('App', () => {
  it('renders the owner console shell', async () => {
    render(
      <QueryClientProvider client={new QueryClient()}>
        <MemoryRouter>
          <ConfigProvider>
            <AntApp>
              <App />
            </AntApp>
          </ConfigProvider>
        </MemoryRouter>
      </QueryClientProvider>,
    )

    expect(screen.getByText('Argora')).toBeInTheDocument()
    expect(screen.getByText('Owner Console')).toBeInTheDocument()
    expect(screen.getByText('Dashboard')).toBeInTheDocument()
  })
})
