import { useState } from 'react'
import { useParams } from 'react-router-dom'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Alert, Button, Card, Descriptions, Empty, Flex, Input, Result, Space, Spin, Tabs, Tag, Typography } from 'antd'
import { CheckCircleOutlined, FileTextOutlined, ReloadOutlined } from '@ant-design/icons'
import { getJSON, Job, postJSON, PRDReadinessResponse } from '../../api'
import { useToast } from '../components'
import { PageHeader } from '../shared/PageHeader'
import { MarkdownBlock } from '../shared/MarkdownBlock'
import { useLanguage } from '../LanguageContext'

const { Text } = Typography

type PRDResponse = {
  content?: string
  missing?: boolean
  path?: string
  metadata?: Record<string, string>
  revisions?: Array<{ id: string; current?: boolean; approved?: boolean; path?: string }>
  messages?: Array<{ role: string; content: string; revision?: string; time?: string }>
}

export function RunPRDPage() {
  const { runId = '' } = useParams()
  const toast = useToast()
  const qc = useQueryClient()
  const { t } = useLanguage()
  const prd = useQuery({ queryKey: ['prd', runId], queryFn: () => getJSON<PRDResponse>(`/api/v1/runs/${runId}/prd`), enabled: !!runId })
  const readiness = useQuery({ queryKey: ['prd-readiness', runId], queryFn: () => getJSON<PRDReadinessResponse>(`/api/v1/runs/${runId}/prd/readiness`), enabled: !!runId })
  const messages = useQuery({ queryKey: ['prd-messages', runId], queryFn: () => getJSON<{ messages?: { role: string; content: string; revision?: string; time?: string }[] }>(`/api/v1/runs/${runId}/prd/messages`), enabled: !!runId })
  const [reviseText, setReviseText] = useState('')

  const generate = useMutation({
    mutationFn: () => postJSON<Job>(`/api/v1/runs/${runId}/prd/generate`),
    onSuccess: () => { void qc.invalidateQueries(); toast.success(t('prd.toast.generate', 'PRD \u751f\u6210\u5df2\u5f00\u59cb')) },
    onError: (err) => toast.error(err.message),
  })
  const revise = useMutation({
    mutationFn: () => postJSON<Job>(`/api/v1/runs/${runId}/prd/revise`, { message: reviseText }),
    onSuccess: () => { setReviseText(''); void qc.invalidateQueries(); toast.success(t('prd.toast.revision', 'PRD \u4fee\u8ba2\u5df2\u5f00\u59cb')) },
    onError: (err) => toast.error(err.message),
  })
  const approve = useMutation({
    mutationFn: () => postJSON(`/api/v1/runs/${runId}/prd/approve`),
    onSuccess: () => { void qc.invalidateQueries(); toast.success(t('prd.toast.approved', 'PRD \u5df2\u6279\u51c6')) },
    onError: (err) => toast.error(err.message),
  })

  if (prd.isLoading || readiness.isLoading) return <Flex justify="center" style={{ padding: 80 }}><Spin size="large" /></Flex>
  if (prd.isError) return <Result status="error" title={t('prd.error.load', 'PRD \u52a0\u8f7d\u5931\u8d25')} subTitle={prd.error?.message} />
  if (readiness.isError) return <Result status="error" title={t('prd.error.readiness', 'PRD \u5c31\u7eea\u68c0\u67e5\u5931\u8d25')} subTitle={readiness.error?.message} />

  const rd = readiness.data
  const hasPRD = !!prd.data?.content
  const canApprove = hasPRD && rd?.readiness !== 'ready'

  return (
    <Flex vertical gap={16} style={{ paddingTop: 8 }}>
      <PageHeader
        title={t('prd.title', 'PRD \u5de5\u4f5c\u53f0')}
        subtitle={`Run ${runId}`}
        extra={
          <Space wrap>
            <Button onClick={() => generate.mutate()} loading={generate.isPending} type={!hasPRD ? 'primary' : 'default'} icon={<ReloadOutlined />}>
              {hasPRD ? t('common.regenerate', '\u91cd\u65b0\u751f\u6210') : t('prd.generate', '\u751f\u6210 PRD')}
            </Button>
            <Button type="primary" onClick={() => approve.mutate()} loading={approve.isPending} disabled={!canApprove} icon={<CheckCircleOutlined />}>
              {rd?.readiness === 'ready' ? t('common.approved', '\u5df2\u6279\u51c6') : t('prd.approve', '\u6279\u51c6 PRD')}
            </Button>
          </Space>
        }
      />

      <Card size="small">
        <Flex vertical gap={12}>
          <Flex justify="space-between" align="center" gap={12} wrap="wrap">
            <Flex vertical gap={4}>
              <Text type="secondary">{t('prd.implementationReadiness', '\u5b9e\u73b0\u5c31\u7eea\u72b6\u6001')}</Text>
              <Text strong>{rd?.next_action || 'inspect_prd'}</Text>
            </Flex>
            <Tag color={rd?.readiness === 'ready' ? 'success' : rd?.readiness === 'missing' ? 'warning' : 'processing'}>{t(`status.${rd?.readiness || 'unknown'}`, rd?.readiness || t('common.unknown', '\u672a\u77e5'))}</Tag>
          </Flex>
          <Descriptions column={{ xs: 1, sm: 2, lg: 4 }} size="small">
            <Descriptions.Item label={t('prd.currentRevision', '\u5f53\u524d\u4fee\u8ba2')}>{rd?.current_revision || '-'}</Descriptions.Item>
            <Descriptions.Item label={t('prd.approvedRevision', '\u5df2\u6279\u51c6\u4fee\u8ba2')}>{rd?.approved_revision || '-'}</Descriptions.Item>
            <Descriptions.Item label={t('common.approved', '\u5df2\u6279\u51c6')}>{rd?.has_approved_prd ? t('common.yes', '\u662f') : t('common.no', '\u5426')}</Descriptions.Item>
            <Descriptions.Item label={t('prd.staleApproval', '\u6279\u51c6\u5df2\u8fc7\u671f')}>{rd?.stale_approval ? t('common.yes', '\u662f') : t('common.no', '\u5426')}</Descriptions.Item>
          </Descriptions>
          {!!rd?.blockers?.length && <Alert type="warning" showIcon message={t('prd.blockers', 'PRD \u963b\u585e\u9879')} description={rd.blockers.join('; ')} />}
          {!!rd?.missing_sections?.length && <Alert type="info" showIcon message={t('prd.recommendedSections', '\u5efa\u8bae\u8865\u5f3a\u7684\u7ae0\u8282')} description={rd.missing_sections.join(', ')} />}
        </Flex>
      </Card>

      {!hasPRD ? (
        <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description={t('prd.empty', '\u8fd8\u6ca1\u6709 PRD\u3002\u53ef\u4ee5\u4ece\u5df2\u6279\u51c6\u65b9\u6848\u751f\u6210\u3002')} />
      ) : (
        <Tabs
          items={[
            { key: 'prd', label: <span><FileTextOutlined /> PRD</span>, children: <MarkdownBlock content={prd.data?.content || ''} /> },
            {
              key: 'revise', label: t('prd.revise', '\u4fee\u8ba2'),
              children: (
                <Flex vertical gap={12}>
                  <Input.TextArea value={reviseText} onChange={(e) => setReviseText(e.target.value)} rows={6} placeholder={t('prd.revisionPlaceholder', '\u544a\u8bc9 Product Agent \u6279\u51c6\u524d\u9700\u8981\u600e\u4e48\u6539...')} />
                  <Button onClick={() => revise.mutate()} loading={revise.isPending} disabled={!reviseText.trim()}>{t('prd.sendRevision', '\u53d1\u9001\u4fee\u8ba2')}</Button>
                </Flex>
              ),
            },
            {
              key: 'revisions', label: t('common.revisions', '\u4fee\u8ba2\u5386\u53f2'),
              children: (
                <Flex vertical gap={8}>
                  {(prd.data?.revisions ?? []).map((revision) => (
                    <Card key={revision.id} size="small">
                      <Flex justify="space-between" align="center" gap={8}>
                        <Text code>{revision.id}</Text>
                        <Space>{revision.current && <Tag>{t('common.current', '\u5f53\u524d')}</Tag>}{revision.approved && <Tag color="success">{t('common.approved', '\u5df2\u6279\u51c6')}</Tag>}</Space>
                      </Flex>
                      {revision.path && <Text type="secondary" style={{ wordBreak: 'break-all' }}>{revision.path}</Text>}
                    </Card>
                  ))}
                  {!prd.data?.revisions?.length && <Text type="secondary">{t('prd.noRevisions', '\u6682\u65e0\u4fee\u8ba2\u5386\u53f2\u3002')}</Text>}
                </Flex>
              ),
            },
            {
              key: 'messages', label: t('common.messages', '\u6d88\u606f'),
              children: messages.isLoading ? <Spin /> : (
                <Flex vertical gap={8}>
                  {(messages.data?.messages ?? []).map((m, i) => (
                    <Card key={`${m.time}-${i}`} size="small">
                      <Text strong>{m.role}</Text>
                      {m.revision && <Tag style={{ marginLeft: 8 }}>{t('common.revision', '\u4fee\u8ba2')} {m.revision}</Tag>}
                      <MarkdownBlock content={m.content} />
                    </Card>
                  ))}
                  {!messages.data?.messages?.length && <Text type="secondary">{t('prd.noMessages', '\u6682\u65e0\u6d88\u606f\u3002')}</Text>}
                </Flex>
              ),
            },
          ]}
        />
      )}
    </Flex>
  )
}
