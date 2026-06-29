import { useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { ConsoleSqlOutlined } from '@ant-design/icons'
import { Alert, Button, Card, Empty, Flex, Spin, Table, Tag, Typography } from 'antd'
import { AgentLogDetailResponse, AgentLogListResponse, getJSON } from '../api'
import { useLanguage } from './LanguageContext'

const { Text } = Typography

export function AgentLogs({ runId, taskLabels = {} }: { runId: string; taskLabels?: Record<string, string> }) {
  const [selectedLog, setSelectedLog] = useState<string | null>(null)
  const [cursor, setCursor] = useState<string>('')
  const { t } = useLanguage()

  const list = useQuery({
    queryKey: ['agent-logs', runId, cursor],
    queryFn: () => getJSON<AgentLogListResponse>(`/api/v1/runs/${runId}/agent-logs?limit=80${cursor ? `&cursor=${encodeURIComponent(cursor)}` : ''}`),
  })

  if (list.isLoading) return <Spin size="small" />
  if (list.isError) return <Alert type="error" message={t('logs.error.load', 'Agent \u65e5\u5fd7\u52a0\u8f7d\u5931\u8d25')} description={list.error?.message} />

  const logs = list.data?.logs ?? []

  if (!logs.length) return <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description={t('logs.empty', '\u8fd8\u6ca1\u6709 agent \u8c03\u7528\u65e5\u5fd7\u3002')} />

  const columns = [
    {
      title: t('logs.invocation', '\u8c03\u7528'), key: 'id',
      render: (_: unknown, record: typeof logs[number]) => <Text code>{compactInvocationID(record.id)}</Text>,
    },
    { title: t('common.role', '\u89d2\u8272'), dataIndex: 'role', key: 'role', render: (v: string) => v || '-' },
    {
      title: t('logs.workItem', '\u5de5\u4f5c\u9879'), key: 'task',
      render: (_: unknown, record: typeof logs[number]) => record.task_id ? (
        <Flex vertical gap={0}>
          <Text strong>{taskLabels[record.task_id] || record.task_id}</Text>
          <Text code style={{ fontSize: 11 }}>{record.task_id}</Text>
        </Flex>
      ) : <Text type="secondary">Run-level</Text>,
    },
    {
      title: t('common.status', '\u72b6\u6001'), key: 'status',
      render: (_: unknown, record: typeof logs[number]) => record.invalid ? <Tag color="warning">invalid</Tag> : <Tag>{record.status ? t(`status.${record.status}`, record.status) : '-'}</Tag>,
    },
    {
      title: t('logs.duration', '\u8017\u65f6'), key: 'duration',
      render: (_: unknown, record: typeof logs[number]) => record.duration_ms != null ? `${(record.duration_ms / 1000).toFixed(1)}s` : '-',
    },
    { title: 'Adapter', dataIndex: 'adapter', key: 'adapter', render: (v: string) => v || '-' },
  ]

  return (
    <Flex vertical gap={8}>
      <Flex justify="space-between" align="center" gap={8}>
        <Text type="secondary">
          {t('logs.showing', '\u663e\u793a {count}/{total} \u6b21\u8c03\u7528', { count: String(list.data?.count ?? logs.length), total: String(list.data?.total ?? logs.length) })}
        </Text>
        <Button size="small" disabled={!list.data?.has_more} onClick={() => setCursor(list.data?.next_cursor || '')}>
          {t('tasks.loadOlder', '\u52a0\u8f7d\u66f4\u65e9\u8bb0\u5f55')}
        </Button>
      </Flex>
      <Table
        columns={columns} dataSource={logs} rowKey="id" size="small" pagination={false}
        onRow={(record) => ({
          onClick: () => setSelectedLog(selectedLog === record.id ? null : record.id),
          style: { cursor: 'pointer' },
        })}
      />
      {selectedLog && <LogDetail runId={runId} logId={selectedLog} onClose={() => setSelectedLog(null)} />}
    </Flex>
  )
}

function compactInvocationID(id: string) {
  return id.replace(/^\d{8}T\d{6}\.\d+-/, '')
}

function LogDetail({ runId, logId, onClose }: { runId: string; logId: string; onClose: () => void }) {
  const { t } = useLanguage()
  const detail = useQuery({
    queryKey: ['agent-log-detail', runId, logId],
    queryFn: () => getJSON<AgentLogDetailResponse>(`/api/v1/runs/${runId}/agent-logs/${logId}`),
  })

  return (
    <Card
      size="small"
      title={
        <Flex align="center" gap={8}>
          <ConsoleSqlOutlined />
          <Text strong>{logId}</Text>
          {detail.data?.output_artifact && <Text type="secondary" style={{ fontSize: 11 }}>Output: {detail.data.output_artifact.path}</Text>}
        </Flex>
      }
      extra={<Button size="small" onClick={onClose}>{t('common.close', '\u5173\u95ed')}</Button>}
    >
      {detail.isLoading ? <Spin size="small" /> : detail.isError ? <Alert type="error" message={detail.error?.message} /> : (
        <pre style={{ maxHeight: 400, margin: 0, fontSize: 12 }}>{JSON.stringify(detail.data?.log ?? {}, null, 2)}</pre>
      )}
    </Card>
  )
}
