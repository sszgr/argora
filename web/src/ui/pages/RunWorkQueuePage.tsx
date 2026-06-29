import { useState } from 'react'
import { useNavigate, useParams } from 'react-router-dom'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Alert, Button, Card, Descriptions, Empty, Flex, Input, Modal, Result, Space, Spin, Table, Tag, Typography, theme } from 'antd'
import { PauseCircleOutlined, PlayCircleOutlined, ReloadOutlined, StopOutlined, ClearOutlined, PlusOutlined } from '@ant-design/icons'
import { getJSON, postJSON } from '../../api'
import { useToast } from '../components'
import { PageHeader } from '../shared/PageHeader'
import { refresh } from '../utils'
import { useLanguage } from '../LanguageContext'

const { Text } = Typography

type WorkItem = {
  id: string; type?: string; title?: string; status?: string; assigned_role?: string; priority?: number
  worker?: string; phase?: string; task_id?: string; claimed_at?: string; started_at?: string
}

export function RunWorkQueuePage() {
  const { runId = '' } = useParams()
  const navigate = useNavigate()
  const qc = useQueryClient()
  const toast = useToast()
  const { t } = useLanguage()
  const [selectedItem, setSelectedItem] = useState<string | null>(null)
  const [addType, setAddType] = useState('')
  const [addTitle, setAddTitle] = useState('')

  const queue = useQuery({
    queryKey: ['work-queue', runId],
    queryFn: () => getJSON<{
      status?: string; items?: WorkItem[]
      health?: { recommended_next_action?: string; high_risk_waiting_count?: number; failed_count?: number; failed_items?: string[]; waiting_on_dependencies?: number; blockers?: string[] }
    }>(`/api/v1/runs/${runId}/work-queue`),
    enabled: !!runId,
    refetchInterval: refresh,
  })

  const control = useMutation({
    mutationFn: (op: string) => postJSON(`/api/v1/runs/${runId}/work-queue/${op}`),
    onSuccess: (_data, op) => { void qc.invalidateQueries(); toast.success(t('queue.toast.control', '\u5de5\u4f5c\u961f\u5217\u64cd\u4f5c\u5df2\u5b8c\u6210: {op}', { op })) },
    onError: (err) => toast.error(err.message),
  })

  const itemAction = useMutation({
    mutationFn: ({ itemId, op }: { itemId: string; op: string }) => postJSON(`/api/v1/runs/${runId}/work/${itemId}/${op}`),
    onSuccess: (_data, { op }) => { void qc.invalidateQueries(); toast.success(t('queue.toast.item', '\u5de5\u4f5c\u9879\u64cd\u4f5c\u5df2\u5b8c\u6210: {op}', { op })) },
    onError: (err) => toast.error(err.message),
  })

  const addItem = useMutation({
    mutationFn: () => postJSON(`/api/v1/runs/${runId}/work-queue/items`, { type: addType, title: addTitle }),
    onSuccess: () => { setAddType(''); setAddTitle(''); void qc.invalidateQueries(); toast.success(t('queue.toast.added', '\u5de5\u4f5c\u9879\u5df2\u6dfb\u52a0')) },
    onError: (err) => toast.error(err.message),
  })

  if (queue.isLoading) return <Flex justify="center" style={{ padding: 80 }}><Spin size="large" /></Flex>
  if (queue.isError) return <Result status="error" title={t('queue.error.load', '\u5de5\u4f5c\u961f\u5217\u52a0\u8f7d\u5931\u8d25')} subTitle={queue.error?.message} />

  const data = queue.data
  const items = data?.items ?? []
  const needsRiskDecision = data?.health?.recommended_next_action === 'approve_high_risk_work'
  const hasFailedWork = data?.health?.recommended_next_action === 'retry_failed_work'

  const columns = [
    { title: 'ID', dataIndex: 'id', key: 'id', render: (v: string) => <Text code style={{ fontSize: 12 }}>{v}</Text>, width: 140 },
    { title: t('common.title', '\u6807\u9898'), dataIndex: 'title', key: 'title', ellipsis: true },
    { title: t('common.type', '\u7c7b\u578b'), dataIndex: 'type', key: 'type', width: 200 },
    { title: t('common.status', '\u72b6\u6001'), dataIndex: 'status', key: 'status', render: (v: string) => <Tag>{t(`status.${v}`, v)}</Tag>, width: 100 },
    { title: t('queue.assigned', '\u5206\u914d\u7ed9'), dataIndex: 'assigned_role', key: 'role', width: 200 },
    { title: t('common.priority', '\u4f18\u5148\u7ea7'), dataIndex: 'priority', key: 'priority', width: 80 },
  ]

  return (
    <Flex vertical gap={16} style={{ paddingTop: 8 }}>
      <PageHeader title={t('queue.title', '\u5de5\u4f5c\u961f\u5217')} subtitle={`Run ${runId} - ${t('common.status', '\u72b6\u6001')}: ${t(`status.${data?.status || 'unknown'}`, data?.status || t('common.unknown', '\u672a\u77e5'))}`}
        extra={
          <Space wrap>
            <Button size="small" onClick={() => control.mutate('recover')} icon={<ReloadOutlined />}>{t('queue.recover', '\u6062\u590d')}</Button>
            <Button size="small" onClick={() => control.mutate('pause')} icon={<PauseCircleOutlined />}>{t('overview.pause', '\u6682\u505c')}</Button>
            <Button size="small" onClick={() => control.mutate('resume')} icon={<PlayCircleOutlined />}>{t('overview.resume', '\u7ee7\u7eed')}</Button>
            <Button size="small" danger onClick={() => control.mutate('stop')} icon={<StopOutlined />}>{t('overview.stop', '\u505c\u6b62')}</Button>
            <Button size="small" onClick={() => control.mutate('clear')} icon={<ClearOutlined />}>{t('queue.clearDone', '\u6e05\u7406\u5df2\u5b8c\u6210')}</Button>
            <AddItemModal
              type={addType} title_={addTitle}
              onTypeChange={setAddType} onTitleChange={setAddTitle}
              onAdd={() => addItem.mutate()} loading={addItem.isPending}
            />
          </Space>
        }
      />

      {needsRiskDecision && (
        <Alert
          type="warning"
          showIcon
          message={t('queue.ownerDecisionRequired', '\u6267\u884c\u524d\u9700\u8981 owner \u51b3\u7b56')}
          description={t('queue.highRiskWaiting', '{count} \u4e2a\u9ad8\u98ce\u9669\u5de5\u4f5c\u9879\u6b63\u5728\u7b49\u5f85\u6279\u51c6\u3002', { count: String(data?.health?.high_risk_waiting_count ?? 0) })}
          action={<Button size="small" onClick={() => navigate(`/runs/${runId}/decisions`)}>{t('queue.openDecisions', '\u6253\u5f00\u51b3\u7b56')}</Button>}
        />
      )}
      {hasFailedWork && (
        <Alert
          type="error"
          showIcon
          message={t('queue.rootFailed', '\u6839\u5de5\u4f5c\u9879\u5931\u8d25')}
          description={t('queue.failedDescription', '{items} \u5931\u8d25\u3002{count} \u4e2a\u4e0b\u6e38\u5de5\u4f5c\u9879\u6b63\u5728\u7b49\u5f85\u4f9d\u8d56\u3002', { items: data?.health?.failed_items?.join(', ') || t('queue.workItem', '\u5de5\u4f5c\u9879'), count: String(data?.health?.waiting_on_dependencies ?? 0) })}
          action={<Button size="small" onClick={() => setSelectedItem(data?.health?.failed_items?.[0] ?? null)}>{t('queue.inspectFailed', '\u68c0\u67e5\u5931\u8d25\u9879')}</Button>}
        />
      )}

      {items.length ? (
        <Flex vertical gap={8}>
          <Table
            columns={columns}
            dataSource={items}
            rowKey="id"
            size="small"
            onRow={(record) => ({
              onClick: () => setSelectedItem(selectedItem === record.id ? null : record.id),
              style: { cursor: 'pointer' },
            })}
          />
          {selectedItem && (
            <WorkItemDetail
              runId={runId}
              itemId={selectedItem}
              item={items.find((it) => it.id === selectedItem)}
              onClose={() => setSelectedItem(null)}
              onAction={(op) => itemAction.mutate({ itemId: selectedItem, op })}
              actionPending={itemAction.isPending}
            />
          )}
        </Flex>
      ) : (
        <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description={t('queue.empty', '\u5de5\u4f5c\u961f\u5217\u4e3a\u7a7a\u3002')} />
      )}
    </Flex>
  )
}

function AddItemModal({ type, title_, onTypeChange, onTitleChange, onAdd, loading }: {
  type: string; title_: string; onTypeChange: (v: string) => void; onTitleChange: (v: string) => void; onAdd: () => void; loading: boolean
}) {
  const [open, setOpen] = useState(false)
  const { t } = useLanguage()
  return (
    <>
      <Button size="small" icon={<PlusOutlined />} onClick={() => setOpen(true)}>{t('queue.addItem', '\u6dfb\u52a0\u5de5\u4f5c\u9879')}</Button>
      <Modal title={t('queue.addWorkItem', '\u6dfb\u52a0\u5de5\u4f5c\u9879')} open={open} onCancel={() => setOpen(false)} onOk={() => { onAdd(); setOpen(false) }} okText={t('queue.add', '\u6dfb\u52a0')} confirmLoading={loading}>
        <Flex vertical gap={12} style={{ marginTop: 16 }}>
          <Input value={type} onChange={(e) => onTypeChange(e.target.value)} placeholder={t('queue.typePlaceholder', '\u7c7b\u578b\uff08\u4f8b\u5982 review, fix, test\uff09')} />
          <Input value={title_} onChange={(e) => onTitleChange(e.target.value)} placeholder={t('common.title', '\u6807\u9898')} />
        </Flex>
      </Modal>
    </>
  )
}

function WorkItemDetail({ runId, itemId, item, onClose, onAction, actionPending }: {
  runId: string; itemId: string; item?: WorkItem; onClose: () => void; onAction: (op: string) => void; actionPending: boolean
}) {
  const { token } = theme.useToken()
  const { t } = useLanguage()
  const detail = useQuery({
    queryKey: ['work-item', runId, itemId],
    queryFn: () => getJSON<Record<string, unknown>>(`/api/v1/runs/${runId}/work/${itemId}`),
  })

  const status = item?.status || 'unknown'
  const canClaim = status === 'queued'
  const canStart = status === 'claimed'
  const canComplete = status === 'started'
  const canBlock = ['queued', 'claimed', 'started'].includes(status)
  const canSkip = ['queued', 'claimed'].includes(status)
  const canRetry = ['completed', 'blocked', 'failed', 'skipped', 'not_needed'].includes(status)
  const canCancel = status !== 'cancelled'

  return (
    <Card
      size="small"
      title={<Flex align="center" gap={8}><Text code style={{ fontSize: 12 }}>{itemId}</Text><Tag>{t(`status.${status}`, status)}</Tag></Flex>}
      extra={<Button size="small" onClick={onClose}>{t('common.close', '\u5173\u95ed')}</Button>}
      style={{ borderColor: token.colorPrimary }}
    >
      <Flex vertical gap={12}>
        {item && (
          <Descriptions size="small" column={3}>
            <Descriptions.Item label={t('common.title', '\u6807\u9898')}>{item.title || '-'}</Descriptions.Item>
            <Descriptions.Item label={t('common.type', '\u7c7b\u578b')}>{item.type || '-'}</Descriptions.Item>
            <Descriptions.Item label={t('common.role', '\u89d2\u8272')}>{item.assigned_role || '-'}</Descriptions.Item>
            <Descriptions.Item label={t('common.priority', '\u4f18\u5148\u7ea7')}>{item.priority ?? '-'}</Descriptions.Item>
            <Descriptions.Item label="Worker">{item.worker || '-'}</Descriptions.Item>
            <Descriptions.Item label={t('common.phase', '\u9636\u6bb5')}>{item.phase || '-'}</Descriptions.Item>
            {item.task_id && <Descriptions.Item label={t('tasks.task', '\u4efb\u52a1')}><Text code style={{ fontSize: 12 }}>{item.task_id}</Text></Descriptions.Item>}
            {item.claimed_at && <Descriptions.Item label={t('queue.claimed', '\u5df2\u9886\u53d6')}>{new Date(item.claimed_at).toLocaleString()}</Descriptions.Item>}
            {item.started_at && <Descriptions.Item label={t('queue.started', '\u5df2\u5f00\u59cb')}>{new Date(item.started_at).toLocaleString()}</Descriptions.Item>}
          </Descriptions>
        )}
        <Space wrap>
          {canClaim && <Button size="small" onClick={() => onAction('claim')} loading={actionPending}>{t('queue.claim', '\u9886\u53d6')}</Button>}
          {canStart && <Button size="small" type="primary" onClick={() => onAction('start')} loading={actionPending} icon={<PlayCircleOutlined />}>{t('queue.start', '\u5f00\u59cb')}</Button>}
          {canComplete && <Button size="small" type="primary" onClick={() => onAction('complete')} loading={actionPending}>{t('queue.complete', '\u5b8c\u6210')}</Button>}
          {canBlock && <Button size="small" danger onClick={() => onAction('block')} loading={actionPending}>{t('queue.block', '\u963b\u585e')}</Button>}
          {canSkip && <Button size="small" onClick={() => onAction('skip')} loading={actionPending}>{t('queue.skip', '\u8df3\u8fc7')}</Button>}
          {canRetry && <Button size="small" onClick={() => onAction('retry')} loading={actionPending} icon={<ReloadOutlined />}>{t('common.retry', '\u91cd\u8bd5')}</Button>}
          {canCancel && <Button size="small" danger onClick={() => onAction('cancel')} loading={actionPending}>{t('common.cancel', '\u53d6\u6d88')}</Button>}
          <Button size="small" onClick={() => onAction('not-needed')} loading={actionPending}>{t('queue.notNeeded', '\u4e0d\u9700\u8981')}</Button>
          <Button size="small" onClick={() => onAction('follow-up')} loading={actionPending}>{t('queue.followUp', '\u8ddf\u8fdb')}</Button>
        </Space>
        {detail.data && (
          <pre style={{ maxHeight: 300, overflow: 'auto', fontSize: 12, margin: 0 }}>{JSON.stringify(detail.data, null, 2)}</pre>
        )}
      </Flex>
    </Card>
  )
}
