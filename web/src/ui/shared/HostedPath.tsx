import { Typography } from 'antd'

const { Text } = Typography

export function HostedPath({ value }: { value?: string }) {
  if (!value || value === '[redacted-path]') {
    return <Text type="secondary">Path hidden in hosted mode</Text>
  }
  return <Text code style={{ wordBreak: 'break-all' }}>{value}</Text>
}
