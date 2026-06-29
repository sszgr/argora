import '@testing-library/jest-dom/vitest'
import { vi } from 'vitest'

Object.defineProperty(window, 'matchMedia', {
  writable: true,
  value: vi.fn().mockImplementation((query: string) => ({
    matches: queryMatchesViewport(query),
    media: query,
    onchange: null,
    addListener: vi.fn(),
    removeListener: vi.fn(),
    addEventListener: vi.fn(),
    removeEventListener: vi.fn(),
    dispatchEvent: vi.fn(),
  })),
})

const getComputedStyle = window.getComputedStyle

window.getComputedStyle = (element: Element) => getComputedStyle(element)

function queryMatchesViewport(query: string) {
  const min = query.match(/min-width:\s*(\d+)px/)
  if (min) return window.innerWidth >= Number(min[1])
  const max = query.match(/max-width:\s*(\d+)px/)
  if (max) return window.innerWidth <= Number(max[1])
  return false
}
