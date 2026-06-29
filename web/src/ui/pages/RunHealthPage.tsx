import { useParams } from 'react-router-dom'
import { useQuery } from '@tanstack/react-query'
import { Card, Descriptions, Empty, Flex, Result, Spin, Table, Tag, Typography } from 'antd'
import { getJSON } from '../../api'
import { PageHeader } from '../shared/PageHeader'
import { refresh } from '../utils'
import { HostedPath } from '../shared/HostedPath'
import { useLanguage } from '../LanguageContext'

const { Text } = Typography

export function RunHealthPage() {
  const { runId = '' } = useParams()
  const { t } = useLanguage()
  const health = useQuery({ queryKey: ['health', runId], queryFn: () => getJSON<{
    run_id?: string; status?: string; phase?: string; pending_decisions?: number;
    submit_readiness?: { ready?: boolean; readiness?: string; blockers?: string[] }
    integration_state?: { integrated_count?: number; head_commit?: string; pending_sync?: string[]; repair_attempts?: number; blocker?: string }
  }>(`/api/v1/runs/${runId}/health`), enabled: !!runId, refetchInterval: refresh })

  const worktrees = useQuery({
    queryKey: ['worktrees-health', runId],
    queryFn: () => getJSON<{ items?: Array<{ task_id?: string; role?: string; path?: string; branch?: string; exists?: boolean; clean?: boolean }> }>(`/api/v1/runs/${runId}/worktrees/health`),
    enabled: !!runId,
  })

  const cleanup = useQuery({
    queryKey: ['cleanup', runId],
    queryFn: () => getJSON<{ orphan_worktrees?: string[]; jobs?: { count?: number } }>(`/api/v1/runs/${runId}/cleanup/preview`),
    enabled: !!runId,
  })

  if (health.isLoading) return <Flex justify="center" style={{ padding: 80 }}><Spin size="large" /></Flex>
  if (health.isError) return <Result status="error" title={t('health.error.load', '\u5065\u5eb7\u72b6\u6001\u52a0\u8f7d\u5931\u8d25')} subTitle={health.error?.message} />

  const h = health.data
  const wtItems = worktrees.data?.items ?? []
  const cu = cleanup.data
  const orphanWorktrees = (cu?.orphan_worktrees ?? []).filter(Boolean)

  const wtColumns = [
    { title: t('tasks.task', '\u4efb\u52a1'), dataIndex: 'task_id', key: 'task' },
    { title: t('common.role', '\u89d2\u8272'), dataIndex: 'role', key: 'role' },
    { title: t('common.branch', '\u5206\u652f'), dataIndex: 'branch', key: 'branch', render: (v: string) => <Text code>{v}</Text> },
    { title: t('health.exists', '\u5b58\u5728'), dataIndex: 'exists', key: 'exists', render: (v: boolean) => v ? <Tag color="success">{t('common.yes', '\u662f')}</Tag> : <Tag color="error">{t('common.no', '\u5426')}</Tag> },
    { title: t('health.clean', '\u5e72\u51c0'), dataIndex: 'clean', key: 'clean', render: (v: boolean) => v ? <Tag color="success">{t('status.clean', '\u5e72\u51c0')}</Tag> : <Tag color="warning">{t('status.dirty', '\u6709\u672a\u63d0\u4ea4\u53d8\u66f4')}</Tag> },
  ]

  return (
    <Flex vertical gap={16} style={{ paddingTop: 8 }}>
      <PageHeader title={t('health.title', '\u5065\u5eb7')} subtitle={`Run ${runId}`} />

      <Card size="small" title={t('common.status', '\u72b6\u6001')}>
        <Descriptions column={3} size="small">
          <Descriptions.Item label={t('health.runStatus', 'Run \u72b6\u6001')}><Tag>{t(`status.${h?.status || ''}`, h?.status || '-')}</Tag></Descriptions.Item>
          <Descriptions.Item label={t('common.phase', '\u9636\u6bb5')}>{h?.phase || '-'}</Descriptions.Item>
          <Descriptions.Item label={t('overview.decisions', '\u51b3\u7b56')}>{h?.pending_decisions ?? '-'}</Descriptions.Item>
          <Descriptions.Item label={t('submit.ready', '\u63d0\u4ea4\u5c31\u7eea')}>{h?.submit_readiness?.ready ? <Tag color="success">{t('common.yes', '\u662f')}</Tag> : <Tag color="warning">{t('common.no', '\u5426')}</Tag>}</Descriptions.Item>
          <Descriptions.Item label={t('common.ready', '\u5df2\u5c31\u7eea')} span={2}>{h?.submit_readiness?.readiness || '-'}</Descriptions.Item>
          <Descriptions.Item label={t('overview.integratedTasks', '\u5df2\u96c6\u6210\u4efb\u52a1')}>{h?.integration_state?.integrated_count ?? 0}</Descriptions.Item>
          <Descriptions.Item label="Integration HEAD" span={2}><Text code>{h?.integration_state?.head_commit || '-'}</Text></Descriptions.Item>
          <Descriptions.Item label={t('overview.integrationSync', '\u96c6\u6210\u540c\u6b65')}>{h?.integration_state?.pending_sync?.join(', ') || '-'}</Descriptions.Item>
          <Descriptions.Item label={t('health.repairAttempts', '\u4fee\u590d\u5c1d\u8bd5')}>{h?.integration_state?.repair_attempts ?? 0}</Descriptions.Item>
        </Descriptions>
        {h?.submit_readiness?.blockers?.length ? (
          <Flex vertical gap={4} style={{ marginTop: 8 }}>
            <Text strong>{t('common.blockers', '\u963b\u585e\u9879')}:</Text>
            {h.submit_readiness.blockers.map((b, i) => <Text key={i} type="danger">{b}</Text>)}
          </Flex>
        ) : null}
        {h?.integration_state?.blocker ? <Text type="danger">{h.integration_state.blocker}</Text> : null}
      </Card>

      <Card size="small" title={t('health.worktreeHealth', 'Worktree \u5065\u5eb7')}>
        {wtItems.length ? <Table columns={wtColumns} dataSource={wtItems} rowKey="task_id" size="small" /> : <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description={t('health.noWorktrees', '\u6ca1\u6709 worktree')} />}
      </Card>

      <Card size="small" title={t('health.cleanupPreview', '\u6e05\u7406\u9884\u89c8')}>
        {cu ? (
          <Flex vertical gap={8}>
            <Text>{t('health.orphanWorktrees', '\u5b64\u7acb worktree')}: {orphanWorktrees.length}</Text>
            <Text>{t('health.jobCount', 'Job \u6570\u91cf')}: {cu.jobs?.count ?? 0}</Text>
            {orphanWorktrees.map((w, index) => <HostedPath key={`${w}-${index}`} value={w} />)}
          </Flex>
        ) : <Spin size="small" />}
      </Card>
    </Flex>
  )
}
