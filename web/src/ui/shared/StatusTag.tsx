import { Tag } from 'antd'

const colorMap: Record<string, string> = {
  completed: 'success', accepted: 'success', ready: 'success', submitted: 'success', pass: 'success',
  failed: 'error', blocked: 'error', stopped: 'error', interrupted: 'error',
  running: 'processing', in_progress: 'processing', queued: 'processing',
  needs_human_decision: 'warning', paused: 'warning',
}

export function StatusTag({ value }: { value: string }) {
  return <Tag color={colorMap[value] || 'default'}>{value}</Tag>
}
