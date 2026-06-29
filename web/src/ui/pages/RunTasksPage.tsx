import { useState } from 'react'
import { useParams } from 'react-router-dom'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Button, Card, Descriptions, Empty, Flex, Result, Space, Spin, Table, Tabs, Tag, Typography, theme } from 'antd'
import { CheckCircleOutlined, PlayCircleOutlined, RotateLeftOutlined, ReloadOutlined, ExperimentOutlined } from '@ant-design/icons'
import { getJSON, Job, postJSON, RunDetail } from '../../api'
import { useToast } from '../components'
import { DiffViewer } from '../shared/DiffViewer'
import { PageHeader } from '../shared/PageHeader'
import { refresh } from '../utils'
import { useLanguage } from '../LanguageContext'

const { Text } = Typography

function tColor(v: string) {
  if (['completed', 'accepted', 'ready', 'pass'].includes(v)) return 'success'
  if (['failed', 'blocked', 'stopped', 'interrupted'].includes(v)) return 'error'
  if (['running', 'in_progress', 'queued'].includes(v)) return 'processing'
  if (['needs_human_decision', 'paused'].includes(v)) return 'warning'
  return 'default'
}

export function RunTasksPage() {
  const { runId = '' } = useParams()
  const qc = useQueryClient()
  const toast = useToast()
  const { t } = useLanguage()
  const [expandedTask, setExpandedTask] = useState<string | null>(null)

  const detail = useQuery({ queryKey: ['run', runId], queryFn: () => getJSON<RunDetail>(`/api/v1/runs/${runId}`), refetchInterval: refresh })
  const jobs = useQuery({
    queryKey: ['jobs'],
    queryFn: () => getJSON<{ jobs?: Job[] }>('/api/v1/jobs'),
    refetchInterval: refresh,
  })
  const taskGraph = useQuery({
    queryKey: ['task-graph', runId],
    queryFn: () => getJSON<{ missing?: boolean; data?: { tasks?: Array<{ id: string; title?: string; description?: string; depends_on?: string[]; risk_level?: string }> } }>(`/api/v1/runs/${runId}/task-graph`),
    enabled: !!runId,
  })

  const action = useMutation({
    mutationFn: ({ taskId, op }: { taskId: string; op: string }) => postJSON<Job>(`/api/v1/runs/${runId}/tasks/${taskId}/${op}`),
    onSuccess: () => { void qc.invalidateQueries(); toast.success(t('tasks.toast.action', '\u4efb\u52a1\u64cd\u4f5c\u5df2\u5f00\u59cb')) },
    onError: (err) => toast.error(err.message),
  })

  if (detail.isLoading) return <Flex justify="center" style={{ padding: 80 }}><Spin size="large" /></Flex>
  if (detail.isError) return <Result status="error" title={t('common.loadingFailed', '\u52a0\u8f7d\u5931\u8d25')} subTitle={detail.error?.message} />

  const run = detail.data!
  const tasks = run?.status_snapshot?.tasks ?? []
  const graphTasks = taskGraph.data?.data?.tasks ?? []
  const runStatus = run?.status_snapshot?.status || run?.status || 'new'
  const runBusy = (jobs.data?.jobs ?? []).some((job) => job.run_id === runId && job.status === 'running')

  const taskColumns = [
    { title: 'ID', dataIndex: 'id', key: 'id', render: (v: string) => <Text code style={{ fontSize: 12 }}>{v}</Text>, width: 120 },
    { title: t('common.status', '\u72b6\u6001'), dataIndex: 'status', key: 'status', render: (v: string) => <Tag color={tColor(v)}>{t(`status.${v}`, v)}</Tag>, width: 110 },
    { title: t('common.phase', '\u9636\u6bb5'), dataIndex: 'phase', key: 'phase', width: 90 },
    { title: t('tasks.attempts', '\u5c1d\u8bd5'), dataIndex: 'attempts', key: 'attempts', width: 80 },
    { title: t('common.review', '\u5ba1\u67e5'), dataIndex: 'review_verdict', key: 'review', render: (v: string) => v ? <Tag color={tColor(v)}>{t(`status.${v}`, v)}</Tag> : <Text type="secondary">-</Text>, width: 100 },
    {
      title: t('common.actions', '\u64cd\u4f5c'), key: 'actions', width: 130,
      render: (_: unknown, record: typeof tasks[number]) => {
        const canRun = ['pending', 'queued', 'interrupted'].includes(record.status)
        const canRetry = ['failed', 'blocked', 'interrupted'].includes(record.status)
        const canReview = ['completed', 'accepted'].includes(record.status)
        return (
          <Space size={4}>
            <Button title={t('tasks.runTask', '\u6267\u884c\u4efb\u52a1')} disabled={runBusy || action.isPending || !canRun} size="small" onClick={(e) => { e.stopPropagation(); action.mutate({ taskId: record.id, op: 'run' }) }} icon={<PlayCircleOutlined />} />
            <Button title={t('tasks.retryTask', '\u91cd\u8bd5\u4efb\u52a1')} disabled={runBusy || action.isPending || !canRetry} size="small" onClick={(e) => { e.stopPropagation(); action.mutate({ taskId: record.id, op: 'retry' }) }} icon={<RotateLeftOutlined />} />
            <Button title={t('tasks.reviewTask', '\u5ba1\u67e5\u4efb\u52a1')} disabled={runBusy || action.isPending || !canReview} size="small" onClick={(e) => { e.stopPropagation(); action.mutate({ taskId: record.id, op: 'review' }) }} icon={<CheckCircleOutlined />} />
          </Space>
        )
      },
    },
  ]

  return (
    <Flex vertical gap={16} style={{ paddingTop: 8 }}>
      <PageHeader title={t('tasks.title', '\u4efb\u52a1')} subtitle={`Run ${runId} - ${t(`status.${runStatus}`, runStatus)}`} />

      <Tabs
        items={[
          {
            key: 'execution', label: `${t('tasks.execution', '\u6267\u884c')} (${tasks.length})`,
            children: tasks.length ? (
              <Flex vertical gap={8}>
                <Table
                  columns={taskColumns}
                  dataSource={tasks}
                  rowKey="id"
                  size="small"
                  onRow={(record) => ({
                    onClick: () => setExpandedTask(expandedTask === record.id ? null : record.id),
                    style: { cursor: 'pointer' },
                  })}
                />
                {expandedTask && (
                  <TaskDetailPanel
                    runId={runId}
                    taskId={expandedTask}
                    onClose={() => setExpandedTask(null)}
                    onAction={(op) => action.mutate({ taskId: expandedTask, op })}
                    actionPending={action.isPending}
                    actionsDisabled={runBusy}
                  />
                )}
              </Flex>
            ) : <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description={t('tasks.empty', '\u8fd8\u6ca1\u6709\u4efb\u52a1\u3002')} />,
          },
          {
            key: 'graph', label: `${t('tasks.graph', '\u4efb\u52a1\u56fe')} (${graphTasks.length})`,
            children: taskGraph.isLoading ? <Spin /> : graphTasks.length ? (
              <Flex vertical gap={10}>
                {graphTasks.map((task) => (
                  <Card key={task.id} size="small" title={<Text code>{task.id}</Text>}>
                    <Text strong>{task.title}</Text>
                    <Descriptions size="small" column={2} style={{ marginTop: 8 }}>
                      <Descriptions.Item label={t('tasks.risk', '\u98ce\u9669')}><Tag color={task.risk_level === 'high' ? 'error' : 'default'}>{task.risk_level || t('common.unknown', '\u672a\u77e5')}</Tag></Descriptions.Item>
                      <Descriptions.Item label={t('tasks.depends', '\u4f9d\u8d56')}>{task.depends_on?.join(', ') || '-'}</Descriptions.Item>
                    </Descriptions>
                    <Text type="secondary">{task.description}</Text>
                  </Card>
                ))}
              </Flex>
            ) : <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description={t('tasks.noGraph', '\u8fd8\u6ca1\u6709\u4efb\u52a1\u56fe\u3002')} />,
          },
        ]}
      />
    </Flex>
  )
}

function TaskDetailPanel({ runId, taskId, onClose, onAction, actionPending, actionsDisabled }: {
  runId: string; taskId: string; onClose: () => void; onAction: (op: string) => void; actionPending: boolean; actionsDisabled: boolean
}) {
  const { token } = theme.useToken()
  const { t } = useLanguage()
  return (
    <Card
      size="small"
      title={<Flex align="center" gap={8}><Text code>{taskId}</Text><Text type="secondary">{t('tasks.detail', '\u4efb\u52a1\u8be6\u60c5')}</Text></Flex>}
      extra={
        <Space>
          <Button size="small" disabled={actionsDisabled} onClick={() => onAction('run')} loading={actionPending} icon={<PlayCircleOutlined />}>{t('tasks.run', '\u6267\u884c')}</Button>
          <Button size="small" disabled={actionsDisabled} onClick={() => onAction('retry')} loading={actionPending} icon={<RotateLeftOutlined />}>{t('common.retry', '\u91cd\u8bd5')}</Button>
          <Button size="small" disabled={actionsDisabled} onClick={() => onAction('retry-validation')} loading={actionPending} icon={<ExperimentOutlined />}>{t('tasks.revalidate', '\u91cd\u65b0\u9a8c\u8bc1')}</Button>
          <Button size="small" disabled={actionsDisabled} onClick={() => onAction('retry-review')} loading={actionPending} icon={<ReloadOutlined />}>{t('tasks.rereview', '\u91cd\u65b0\u5ba1\u67e5')}</Button>
          <Button size="small" onClick={onClose}>{t('common.close', '\u5173\u95ed')}</Button>
        </Space>
      }
      style={{ borderColor: token.colorPrimary }}
    >
      <Tabs
        size="small"
        items={[
          { key: 'summary', label: t('common.summary', '\u6458\u8981'), children: <TaskSummaryPanel runId={runId} taskId={taskId} /> },
          { key: 'attempts', label: t('tasks.attempts', '\u5c1d\u8bd5'), children: <TaskAttemptsPanel runId={runId} taskId={taskId} /> },
          { key: 'diff', label: t('common.diff', 'Diff'), children: <TaskDiffPanel runId={runId} taskId={taskId} /> },
          { key: 'validation', label: t('common.validation', '\u9a8c\u8bc1'), children: <TaskValidationPanel runId={runId} taskId={taskId} /> },
          { key: 'review', label: t('common.review', '\u5ba1\u67e5'), children: <TaskReviewPanel runId={runId} taskId={taskId} /> },
        ]}
      />
    </Card>
  )
}

function TaskSummaryPanel({ runId, taskId }: { runId: string; taskId: string }) {
  const { t } = useLanguage()
  const query = useQuery({
    queryKey: ['task-summary', runId, taskId],
    queryFn: () => getJSON<{ amendments?: Array<{ id: string; status: string; risk_level?: string; requested_files?: string[]; reason?: string }>; [key: string]: unknown }>(`/api/v1/runs/${runId}/tasks/${taskId}/summary`),
  })
  if (query.isLoading) return <Spin size="small" />
  if (query.isError) return <Text type="secondary">{t('common.loadingFailed', '\u52a0\u8f7d\u5931\u8d25')}: {query.error?.message}</Text>
  return (
    <Flex vertical gap={10}>
      {!!query.data?.amendments?.length && (
        <Card size="small" title={t('tasks.boundaryAmendments', '\u4efb\u52a1\u8fb9\u754c\u4fee\u8ba2')}>
          <Flex vertical gap={8}>
            {query.data.amendments.map((amendment) => (
              <Flex key={amendment.id} vertical gap={4}>
                <Space wrap>
                  <Text code>{amendment.id}</Text>
                  <Tag color={amendment.status === 'owner_decision_required' ? 'warning' : 'processing'}>{amendment.status}</Tag>
                  <Tag>{amendment.risk_level || 'unknown'}</Tag>
                </Space>
                <Text type="secondary">{amendment.reason || t('tasks.amendmentRequested', '\u5df2\u8bf7\u6c42\u4efb\u52a1\u8fb9\u754c\u4fee\u8ba2\u3002')}</Text>
                <Text code style={{ fontSize: 12, whiteSpace: 'normal' }}>{amendment.requested_files?.join(', ') || '-'}</Text>
              </Flex>
            ))}
          </Flex>
        </Card>
      )}
      <pre style={{ maxHeight: 400, overflow: 'auto', fontSize: 12, margin: 0 }}>{JSON.stringify(query.data, null, 2)}</pre>
    </Flex>
  )
}

function TaskAttemptsPanel({ runId, taskId }: { runId: string; taskId: string }) {
  const { t } = useLanguage()
  const [cursor, setCursor] = useState('')
  const [selectedAttempt, setSelectedAttempt] = useState<string | null>(null)
  const query = useQuery({
    queryKey: ['task-attempts', runId, taskId, cursor],
    queryFn: () => getJSON<{ attempts?: Array<{ id: string; attempt?: number; status?: string; validation_status?: string }>; count?: number; total?: number; has_more?: boolean; next_cursor?: string }>(`/api/v1/runs/${runId}/tasks/${taskId}/attempts?limit=20${cursor ? `&cursor=${encodeURIComponent(cursor)}` : ''}`),
  })
  if (query.isLoading) return <Spin size="small" />
  if (query.isError) return <Text type="secondary">{t('common.loadingFailed', '\u52a0\u8f7d\u5931\u8d25')}: {query.error?.message}</Text>
  const attempts = query.data?.attempts ?? []
  return (
    <Flex vertical gap={8}>
      <Flex justify="space-between" align="center">
        <Text type="secondary">{t('tasks.showingAttempts', '\u663e\u793a {count}/{total} \u6b21\u5c1d\u8bd5', { count: String(query.data?.count ?? attempts.length), total: String(query.data?.total ?? attempts.length) })}</Text>
        <Button size="small" disabled={!query.data?.has_more} onClick={() => setCursor(query.data?.next_cursor || '')}>{t('tasks.loadOlder', '\u52a0\u8f7d\u66f4\u65e9\u8bb0\u5f55')}</Button>
      </Flex>
      <Table
        size="small"
        pagination={false}
        dataSource={attempts}
        rowKey="id"
        columns={[
          { title: t('tasks.attempt', '\u5c1d\u8bd5'), dataIndex: 'id', key: 'id', render: (v: string) => <Text code>{v}</Text> },
        ]}
        onRow={(record) => ({ onClick: () => setSelectedAttempt(selectedAttempt === record.id ? null : record.id), style: { cursor: 'pointer' } })}
      />
      {selectedAttempt && <AttemptDetail runId={runId} taskId={taskId} attemptId={selectedAttempt} />}
    </Flex>
  )
}

function AttemptDetail({ runId, taskId, attemptId }: { runId: string; taskId: string; attemptId: string }) {
  const { t } = useLanguage()
  const query = useQuery({
    queryKey: ['task-attempt-detail', runId, taskId, attemptId],
    queryFn: () => getJSON<Record<string, unknown>>(`/api/v1/runs/${runId}/tasks/${taskId}/attempts/${attemptId}`),
  })
  if (query.isLoading) return <Spin size="small" />
  if (query.isError) return <Text type="secondary">{t('tasks.failedLoadAttempt', '\u5c1d\u8bd5\u8bb0\u5f55\u52a0\u8f7d\u5931\u8d25')}: {query.error?.message}</Text>
  return <pre style={{ maxHeight: 360, overflow: 'auto', fontSize: 12, margin: 0 }}>{JSON.stringify(query.data, null, 2)}</pre>
}

function TaskDiffPanel({ runId, taskId }: { runId: string; taskId: string }) {
  const { t } = useLanguage()
  const query = useQuery({
    queryKey: ['task-diff', runId, taskId],
    queryFn: () => getJSON<{ diff?: string; branch?: string }>(`/api/v1/runs/${runId}/tasks/${taskId}/diff`),
  })
  if (query.isLoading) return <Spin size="small" />
  if (query.isError) return <Text type="secondary">{t('tasks.failedLoadDiff', 'Diff \u52a0\u8f7d\u5931\u8d25')}</Text>
  return <DiffViewer diff={query.data?.diff || ''} />
}

function TaskValidationPanel({ runId, taskId }: { runId: string; taskId: string }) {
  const { t } = useLanguage()
  const query = useQuery({
    queryKey: ['task-validation', runId, taskId],
    queryFn: () => getJSON<Record<string, unknown>>(`/api/v1/runs/${runId}/tasks/${taskId}/validation`),
  })
  if (query.isLoading) return <Spin size="small" />
  if (query.isError) return <Text type="secondary">{t('common.loadingFailed', '\u52a0\u8f7d\u5931\u8d25')}: {query.error?.message}</Text>
  return <pre style={{ maxHeight: 400, overflow: 'auto', fontSize: 12, margin: 0 }}>{JSON.stringify(query.data, null, 2)}</pre>
}

function TaskReviewPanel({ runId, taskId }: { runId: string; taskId: string }) {
  const { t } = useLanguage()
  const query = useQuery({
    queryKey: ['task-review', runId, taskId],
    queryFn: () => getJSON<Record<string, unknown>>(`/api/v1/runs/${runId}/tasks/${taskId}/review`),
  })
  if (query.isLoading) return <Spin size="small" />
  if (query.isError) return <Text type="secondary">{t('common.loadingFailed', '\u52a0\u8f7d\u5931\u8d25')}: {query.error?.message}</Text>
  return <pre style={{ maxHeight: 400, overflow: 'auto', fontSize: 12, margin: 0 }}>{JSON.stringify(query.data, null, 2)}</pre>
}
