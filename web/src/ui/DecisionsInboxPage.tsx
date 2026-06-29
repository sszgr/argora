import { Link } from 'react-router-dom'
import { useQuery } from '@tanstack/react-query'
import { Alert, Button, Card, Empty, Flex, List, Result, Spin, Tag, Typography } from 'antd'
import { ArrowRightOutlined, CheckSquareOutlined } from '@ant-design/icons'
import { getJSON, Job, Run } from '../api'
import { useLanguage } from './LanguageContext'
import { PageHeader } from './shared/PageHeader'
import { StatusTag } from './shared/StatusTag'
import { refresh } from './utils'

const { Paragraph, Text } = Typography

export function DecisionsInboxPage() {
  const { t } = useLanguage()
  const runs = useQuery({ queryKey: ['runs'], queryFn: () => getJSON<{ runs: Run[] }>('/api/v1/runs'), refetchInterval: refresh })
  const mission = useQuery({
    queryKey: ['mission-control'],
    queryFn: () => getJSON<{
      recommendation?: { run_id?: string; action?: string; label?: string; reason?: string }
      owner_actions?: Array<{ run_id: string; action: string; label: string; reason: string; blockers?: string[] }>
      active_jobs?: Job[]
    }>('/api/v1/mission-control'),
    refetchInterval: refresh,
  })

  if (runs.isLoading) return <Flex justify="center" style={{ padding: 80 }}><Spin size="large" /></Flex>
  if (runs.isError) return <Result status="error" title={t('decisions.error', 'Failed to load decisions')} subTitle={runs.error?.message} extra={<Button onClick={() => runs.refetch()}>{t('common.retry', 'Retry')}</Button>} />

  const allRuns = runs.data?.runs ?? []
  const pendingRuns = allRuns.filter((run) => (run.pending_decisions || 0) > 0)
  const ownerActions = mission.data?.owner_actions ?? []

  return (
    <Flex vertical gap={14} style={{ paddingTop: 8 }}>
      <PageHeader
        title={t('decisions.title', 'Decisions')}
        subtitle={t('decisions.subtitle', 'Owner-level approvals and blockers across active runs.')}
        extra={<Link to="/runs"><Button>{t('nav.work', 'Work')}</Button></Link>}
      />

      {mission.data?.recommendation?.run_id && (
        <Alert
          showIcon
          type="info"
          message={mission.data.recommendation.label}
          description={mission.data.recommendation.reason}
          action={<Link to={`/runs/${mission.data.recommendation.run_id}/decisions`}><Button size="small" icon={<ArrowRightOutlined />}>{t('runs.open', 'Open')}</Button></Link>}
        />
      )}

      <Card size="small" title={t('decisions.pending', 'Pending Decisions')}>
        {!pendingRuns.length ? (
          <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description={t('decisions.empty', 'No pending owner decisions.')} />
        ) : (
          <List
            dataSource={pendingRuns}
            renderItem={(run) => (
              <List.Item
                actions={[
                  <Link key="open" to={`/runs/${run.id}/decisions`}>
                    <Button size="small" type="primary" icon={<CheckSquareOutlined />}>{t('decisions.review', 'Review')}</Button>
                  </Link>,
                ]}
              >
                <List.Item.Meta
                  title={<Flex align="center" gap={8} wrap><Text code>{run.id}</Text><StatusTag value={run.status || 'new'} /><Tag color="warning">{run.pending_decisions} pending</Tag></Flex>}
                  description={<Paragraph type="secondary" ellipsis={{ rows: 2 }} style={{ margin: 0 }}>{run.summary || 'No summary'}</Paragraph>}
                />
              </List.Item>
            )}
          />
        )}
      </Card>

      {!!ownerActions.length && (
        <Card size="small" title={t('decisions.ownerActions', 'Owner Action Queue')}>
          <Flex vertical gap={10}>
            {ownerActions.map((action) => (
              <Flex key={`${action.run_id}-${action.action}`} justify="space-between" align="center" gap={12} wrap>
                <Flex vertical gap={2} style={{ minWidth: 0 }}>
                  <Text strong>{action.label}</Text>
                  <Text type="secondary">{action.reason}</Text>
                  <Text code style={{ fontSize: 12 }}>{action.run_id}</Text>
                </Flex>
                <Link to={`/runs/${action.run_id}/decisions`}><Button size="small">{t('runs.open', 'Open')}</Button></Link>
              </Flex>
            ))}
          </Flex>
        </Card>
      )}
    </Flex>
  )
}
