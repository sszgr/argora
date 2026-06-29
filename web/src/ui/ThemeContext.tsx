import { createContext, useContext, useState, useCallback, type ReactNode } from 'react'
import { ConfigProvider } from 'antd'
import { ThemeMode, themeConfigs } from './theme'

const THEME_KEY = 'argora-theme'

function getSavedTheme(): ThemeMode {
  try {
    const saved = localStorage.getItem(THEME_KEY)
    if (saved === 'light' || saved === 'dark') return saved
  } catch { /* */ }
  return 'light'
}

interface ThemeCtx {
  mode: ThemeMode
  toggle: () => void
}
const ThemeContext = createContext<ThemeCtx>({ mode: 'dark', toggle: () => {} })
export const useThemeMode = () => useContext(ThemeContext)

export function ThemeProvider({ children }: { children: ReactNode }) {
  const [mode, setMode] = useState<ThemeMode>(getSavedTheme)

  const toggle = useCallback(() => {
    setMode((prev) => {
      const next: ThemeMode = prev === 'dark' ? 'light' : 'dark'
      try { localStorage.setItem(THEME_KEY, next) } catch { /* */ }
      document.documentElement.setAttribute('data-theme', next)
      return next
    })
  }, [])

  // Apply data-theme on mount
  if (typeof document !== 'undefined') {
    document.documentElement.setAttribute('data-theme', mode)
  }

  const config = themeConfigs[mode]

  return (
    <ThemeContext.Provider value={{ mode, toggle }}>
      <ConfigProvider
        theme={{
          algorithm: config.algorithm,
          token: config.tokens,
          components: config.components,
        }}
      >
        {children}
      </ConfigProvider>
    </ThemeContext.Provider>
  )
}
