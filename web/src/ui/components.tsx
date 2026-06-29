import { Component } from 'react'
import type { ReactNode } from 'react'
import { App, Button, Result } from 'antd'

export class ErrorBoundary extends Component<{ children: ReactNode }, { error: Error | null }> {
  state = { error: null as Error | null }
  static getDerivedStateFromError(error: Error) { return { error } }
  render() {
    if (this.state.error) {
      return (
        <Result
          status="error"
          title="Something went wrong rendering this page."
          subTitle={this.state.error.message}
          extra={
            <Button type="primary" onClick={() => this.setState({ error: null })}>
              Try Again
            </Button>
          }
        />
      )
    }
    return this.props.children
  }
}

/** Convenience wrapper so callers don't need to import App.useApp each time. */
export function useToast() {
  const { message } = App.useApp()
  return {
    success: (text: string) => message.success(text),
    error: (text: string) => message.error(text),
  }
}
