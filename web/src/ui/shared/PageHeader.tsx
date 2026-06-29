import type { ReactNode } from 'react'
import { Flex, Typography, theme } from 'antd'

const { Title, Text } = Typography

export function PageHeader({ title, subtitle, extra }: { title: string; subtitle?: string; extra?: ReactNode }) {
  const { token } = theme.useToken()
  return (
    <Flex justify="space-between" align="flex-start" gap={16} style={{ marginBottom: 8, paddingBottom: 12, borderBottom: `1px solid ${token.colorBorderSecondary}` }}>
      <Flex vertical gap={2}>
        <Title level={3} style={{ margin: 0 }}>{title}</Title>
        {subtitle && <Text type="secondary" style={{ fontSize: 13 }}>{subtitle}</Text>}
      </Flex>
      {extra}
    </Flex>
  )
}
