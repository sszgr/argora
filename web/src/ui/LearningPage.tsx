import { Link } from 'react-router-dom'
import { useQuery } from '@tanstack/react-query'
import { Button, Card, Empty, Flex, List, Result, Spin, Tag, Typography } from 'antd'
import { BookOutlined, BulbOutlined } from '@ant-design/icons'
import { getJSON, Run } from '../api'
import { useLanguage } from './LanguageContext'
import { PageHeader } from './shared/PageHeader'
import { StatusTag } from './shared/StatusTag'
import { refresh } from './utils'

const { Paragraph, Text } = Typography

export function LearningPage() {
  const { t } = useLanguage()
  const runs = useQuery({ queryKey: ['runs'], queryFn: () => getJSON<{ runs: Run[] }>('/api/v1/runs'), refetchInterval: refresh })

  if (runs.isLoading) return <Flex justify="center" style={{ padding: 80 }}><Spin size="large" /></Flex>
  if (runs.isError) return <Result status="error" title={t('learning.error', 'Failed to load learning context')} subTitle={runs.error?.message} extra={<Button onClick={() => runs.refetch()}>{t('common.retry', 'Retry')}</Button>} />

  const all = runs.data?.runs ?? []
  const completed = all.filter((run) => run.has_report || run.status === 'completed' || run.submit_status === 'submitted')
  const withReports = all.filter((run) => run.has_report)

  return (
    <Flex vertical gap={14} style={{ paddingTop: 8 }}>
      <PageHeader
        title={t('learning.title', 'Learning')}
        subtitle={t('learning.subtitle', 'Run outcomes, reports, and memory suggestions that help Argora improve over time.')}
        extra={<Link to="/memory"><Button icon={<BookOutlined />}>{t('learning.openMemory', 'Memory Files')}</Button></Link>}
      />

      <Flex gap={12} wrap>
        <Card size="small" style={{ flex: '1 1 220px' }}>
          <Text type="secondary">{t('learning.completedRuns', 'Completed Runs')}</Text>
          <div style={{ fontSize: 28, fontWeight: 700 }}>{completed.length}</div>
        </Card>
        <Card size="small" style={{ flex: '1 1 220px' }}>
          <Text type="secondary">{t('learning.finalReports', 'Final Reports')}</Text>
          <div style={{ fontSize: 28, fontWeight: 700 }}>{withReports.length}</div>
        </Card>
        <Card size="small" style={{ flex: '1 1 220px' }}>
          <Text type="secondary">{t('learning.totalRuns', 'Total Runs')}</Text>
          <div style={{ fontSize: 28, fontWeight: 700 }}>{all.length}</div>
        </Card>
      </Flex>

      <Card size="small" title={t('learning.recentReports', 'Recent Report Sources')}>
        {!withReports.length ? (
          <Empty
            image={Empty.PRESENTED_IMAGE_SIMPLE}
            description={t('learning.empty', 'No final reports yet. Completed runs will appear here as learning sources.')}
          />
        ) : (
          <List
            dataSource={withReports.slice(0, 10)}
            renderItem={(run) => (
              <List.Item actions={[<Link key="open" to={`/runs/${run.id}`}><Button size="small">{t('runs.open', 'Open')}</Button></Link>]}>
                <List.Item.Meta
                  avatar={<BulbOutlined />}
                  title={<Flex align="center" gap={8} wrap><Text code>{run.id}</Text><StatusTag value={run.status || 'new'} />{run.submit_status && <Tag>{run.submit_status}</Tag>}</Flex>}
                  description={<Paragraph type="secondary" ellipsis={{ rows: 2 }} style={{ margin: 0 }}>{run.summary || 'No summary'}</Paragraph>}
                />
              </List.Item>
            )}
          />
        )}
      </Card>
    </Flex>
  )
}
