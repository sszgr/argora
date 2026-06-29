import { useState } from 'react'
import { Link } from 'react-router-dom'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { PlusOutlined, ThunderboltOutlined } from '@ant-design/icons'
import { Button, Flex, Input, Space, Table, Tag, Typography, theme } from 'antd'
import type { ColumnsType } from 'antd/es/table'
import { getJSON, Job, postJSON, Run } from '../../api'
import { useLanguage } from '../LanguageContext'
import { useToast } from '../components'
import { PageHeader } from '../shared/PageHeader'
import { StatusTag } from '../shared/StatusTag'
import { formatTokens, refresh } from '../utils'

const { Text } = Typography

export function RunListPage() {
  const runs = useQuery({ queryKey: ['runs'], queryFn: () => getJSON<{ runs: Run[] }>('/api/v1/runs'), refetchInterval: refresh })
  const [search, setSearch] = useState('')
  const [autoIdea, setAutoIdea] = useState('')
  const { token } = theme.useToken()
  const toast = useToast()
  const qc = useQueryClient()
  const { t } = useLanguage()

  const autoRun = useMutation({
    mutationFn: () => postJSON<Job>('/api/v1/runs/auto', { idea: autoIdea }),
    onSuccess: (data) => {
      setAutoIdea('')
      void qc.invalidateQueries({ queryKey: ['runs'] })
      toast.success(`Auto-run started: ${data.run_id || data.id}`)
    },
    onError: (err) => toast.error(err.message),
  })

  const data = runs.data?.runs ?? []

  const columns: ColumnsType<Run> = [
    {
      title: 'Run ID',
      dataIndex: 'id',
      key: 'id',
      width: 210,
      ellipsis: true,
      render: (id: string) => <Link to={`/runs/${id}`}><Text code ellipsis={{ tooltip: id }} style={{ display: 'block', maxWidth: 188 }}>{id}</Text></Link>,
    },
    { title: t('runs.col.summary', 'Summary'), dataIndex: 'summary', key: 'summary', ellipsis: true },
    { title: t('runs.col.status', 'Status'), dataIndex: 'status', key: 'status', render: (v: string) => <StatusTag value={v || 'new'} />, width: 110 },
    { title: t('runs.col.started', 'Started'), dataIndex: 'started_at', key: 'started_at', render: (v: string) => v ? new Date(v).toLocaleString() : '-', width: 180 },
    {
      title: t('runs.col.language', 'Language'),
      key: 'language',
      width: 88,
      render: (_, record) => record.language?.missing
        ? <Text type="secondary">-</Text>
        : <Tag>{record.language?.owner_language || '-'}</Tag>,
    },
    { title: t('runs.col.tokens', 'Tokens'), key: 'tokens', render: (_, record) => <Text>{formatTokens(record.token_usage?.total_tokens)}</Text>, width: 95 },
    { title: t('runs.col.decisions', 'Decisions'), dataIndex: 'pending_decisions', key: 'decisions', render: (v: number) => v > 0 ? <Text style={{ color: token.colorWarning }}>{v} {t('runs.pending', 'pending')}</Text> : '-', width: 120 },
    {
      title: '', key: 'actions', width: 80,
      render: (_, record) => <Link to={`/runs/${record.id}`}><Button size="small">{t('runs.open', 'Open')}</Button></Link>,
    },
  ]

  const filtered = search
    ? data.filter((r) => r.id.includes(search) || (r.summary || '').toLowerCase().includes(search.toLowerCase()))
    : data

  return (
    <Flex vertical gap={16} style={{ paddingTop: 8 }}>
      <PageHeader
        title={t('runs.title', 'Runs')}
        subtitle={t('runs.subtitle', 'All autonomous engineering runs across the project.')}
        extra={
          <Space>
            <Input.Search
              value={search}
              onChange={(e) => setSearch(e.target.value)}
              placeholder={t('runs.search', 'Search runs...')}
              allowClear
              style={{ width: 240 }}
            />
          </Space>
        }
      />

      <Flex gap={8}>
        <Input
          value={autoIdea}
          onChange={(e) => setAutoIdea(e.target.value)}
          placeholder={t('runs.autoPlaceholder', 'Describe an idea for auto-run...')}
          style={{ flex: 1 }}
          onPressEnter={() => { if (autoIdea.trim()) autoRun.mutate() }}
        />
        <Button
          type="primary"
          icon={<ThunderboltOutlined />}
          loading={autoRun.isPending}
          disabled={!autoIdea.trim()}
          onClick={() => autoRun.mutate()}
        >
          {t('runs.autoRun', 'Auto-Run')}
        </Button>
        <Link to="/ideas">
          <Button icon={<PlusOutlined />}>{t('runs.createFromIdea', 'Create from Idea')}</Button>
        </Link>
      </Flex>

      <Table
        columns={columns}
        dataSource={filtered}
        rowKey="id"
        size="middle"
        tableLayout="fixed"
        pagination={{ pageSize: 20 }}
      />
    </Flex>
  )
}
