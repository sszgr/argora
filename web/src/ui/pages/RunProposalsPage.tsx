import { useCallback, useEffect, useRef, useState } from 'react'
import { useParams } from 'react-router-dom'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Button, Card, Col, Empty, Flex, Input, Row, Space, Spin, Tag, Typography, theme } from 'antd'
import { CheckCircleOutlined, FileSearchOutlined, EditOutlined, LoadingOutlined } from '@ant-design/icons'
import { getJSON, Job, postJSON, Proposal, RunDetail } from '../../api'
import { useToast } from '../components'
import { PageHeader } from '../shared/PageHeader'
import { MarkdownBlock } from '../shared/MarkdownBlock'
import { StatusTag } from '../shared/StatusTag'
import { useLanguage } from '../LanguageContext'

const { Text, Paragraph } = Typography

export function RunProposalsPage() {
  const { runId = '' } = useParams()
  const qc = useQueryClient()
  const toast = useToast()
  const { t } = useLanguage()
  const proposals = useQuery({ queryKey: ['proposals', runId], queryFn: () => getJSON<{ proposals: Proposal[] }>(`/api/v1/runs/${runId}/proposals`), enabled: !!runId })
  const run = useQuery({ queryKey: ['run', runId], queryFn: () => getJSON<RunDetail>(`/api/v1/runs/${runId}`), enabled: !!runId })
  const { token } = theme.useToken()
  const [selected, setSelected] = useState('')
  const [reviseText, setReviseText] = useState('')
  const [streamContent, setStreamContent] = useState('')
  const [streaming, setStreaming] = useState(false)
  const streamRef = useRef<EventSource | null>(null)

  const stopStream = useCallback(() => {
    if (streamRef.current) { streamRef.current.close(); streamRef.current = null }
    setStreaming(false)
  }, [])

  useEffect(() => {
    return () => { if (streamRef.current) streamRef.current.close() }
  }, [])

  const proposalList = proposals.data?.proposals ?? []
  const proposalId = selected || proposalList[0]?.id || ''
  const proposal = useQuery({ queryKey: ['proposal', runId, proposalId], enabled: !!proposalId, queryFn: () => getJSON<{ proposal: Proposal }>(`/api/v1/runs/${runId}/proposals/${proposalId}`) })

  const reviewProposal = useMutation({
    mutationFn: () => postJSON<Job>(`/api/v1/runs/${runId}/proposals/${proposalId}/review`),
    onSuccess: () => { void qc.invalidateQueries(); toast.success(t('proposals.toast.review', '\u65b9\u6848 review \u5df2\u5f00\u59cb')) },
    onError: (err) => toast.error(err.message),
  })
  const approveProposal = useMutation({
    mutationFn: () => postJSON(`/api/v1/runs/${runId}/proposals/${proposalId}/approve`),
    onSuccess: () => { void qc.invalidateQueries(); toast.success(t('proposals.toast.approved', '\u65b9\u6848\u5df2\u6279\u51c6')) },
    onError: (err) => toast.error(err.message),
  })
  const reviseProposal = useMutation({
    mutationFn: () => postJSON<Job>(`/api/v1/runs/${runId}/proposals/${proposalId}/revise`, { message: reviseText }),
    onSuccess: (job) => {
      setReviseText('')
      setStreamContent('')
      if (job.id) {
        setStreaming(true)
        setStreamContent('')
        const es = new EventSource(`/api/v1/jobs/${job.id}/stream`)
        streamRef.current = es
        es.onopen = () => { /* connection established */ }
        es.onmessage = (e) => {
          setStreamContent((prev) => prev + (e.data || '').replace(/\\n/g, '\n'))
        }
        es.addEventListener('connected', () => { /* backend confirmed streaming */ })
        es.addEventListener('done', () => {
          stopStream()
          void qc.invalidateQueries()
          toast.success(t('proposals.toast.revision', '\u4fee\u8ba2\u8bf7\u6c42\u5df2\u5b8c\u6210'))
        })
        es.onerror = () => {
          if (es.readyState === EventSource.CLOSED) {
            stopStream()
            void qc.invalidateQueries()
          }
        }
      } else {
        void qc.invalidateQueries()
        toast.success(t('proposals.toast.revision', '\u4fee\u8ba2\u8bf7\u6c42\u5df2\u53d1\u9001'))
      }
    },
    onError: (err) => toast.error(err.message),
  })

  const selectedProposal = proposal.data?.proposal
  const nextLabel = run.data?.runtime?.owner_next_action_label || t('proposals.chooseDirection', '\u9009\u62e9\u65b9\u5411')
  const nextReason = run.data?.runtime?.owner_next_action_reason || t('proposals.nextReason', '\u5ba1\u9605\u65b9\u6848\u9009\u9879\uff0c\u9700\u8981\u65f6\u5148\u8bf7 AI review\uff0c\u7136\u540e\u6279\u51c6\u8981\u8f6c\u6210 PRD \u7684\u51c6\u786e\u65b9\u5411\u3002')

  return (
    <Flex vertical gap={16} style={{ paddingTop: 8 }}>
      <PageHeader
        title={t('proposals.title', '\u65b9\u6848\u9762\u677f')}
        subtitle={`Run ${runId}`}
        extra={
          <Space wrap>
            <Button onClick={() => reviewProposal.mutate()} disabled={!proposalId} loading={reviewProposal.isPending} icon={<FileSearchOutlined />}>AI Review</Button>
            <Button type="primary" onClick={() => approveProposal.mutate()} disabled={!proposalId} loading={approveProposal.isPending} icon={<CheckCircleOutlined />}>{t('proposals.approve', '\u6279\u51c6\u65b9\u6848')}</Button>
          </Space>
        }
      />

      <Card size="small">
        <Flex justify="space-between" align="flex-start" gap={16} wrap="wrap">
          <Flex vertical gap={4}>
            <Text type="secondary">{t('proposals.recommendedNext', '\u63a8\u8350\u4e0b\u4e00\u6b65')}</Text>
            <Text strong>{nextLabel}</Text>
            <Text type="secondary">{nextReason}</Text>
          </Flex>
          <StatusTag value={run.data?.runtime?.owner_next_action || 'inspect'} />
        </Flex>
      </Card>

      {proposals.isLoading ? <Spin /> : !proposalList.length ? (
        <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description={t('proposals.empty', '\u8fd8\u6ca1\u6709\u65b9\u6848\u3002')} />
      ) : (
        <Row gutter={[12, 12]}>
          <Col xs={24} lg={10} xl={9}>
            <Flex vertical gap={10}>
              {proposalList.map((p) => (
                <Card
                  key={p.id}
                  size="small"
                  hoverable
                  onClick={() => setSelected(p.id)}
                  style={{ borderColor: proposalId === p.id ? token.colorPrimary : undefined }}
                >
                  <Flex justify="space-between" align="flex-start" gap={10}>
                    <Flex vertical gap={4} style={{ minWidth: 0 }}>
                      <Text strong ellipsis title={p.title || p.id}>{p.title || p.id}</Text>
                      <Text code style={{ fontSize: 12, wordBreak: 'break-all' }}>{p.id}</Text>
                    </Flex>
                    <Tag>{t(`status.${p.status}`, p.status)}</Tag>
                  </Flex>
                  <Flex gap={6} wrap style={{ marginTop: 10 }}>
                    <Tag>{t('common.revision', '\u4fee\u8ba2')} {p.current_revision || '-'}</Tag>
                    <Tag>{p.reviews?.length ?? 0} {t('common.review', '\u5ba1\u67e5')}</Tag>
                    {p.status === 'approved' && <Tag color="success">{t('common.approved', '\u5df2\u6279\u51c6')}</Tag>}
                  </Flex>
                  {p.content && <Paragraph type="secondary" ellipsis={{ rows: 2 }} style={{ margin: '10px 0 0' }}>{p.content}</Paragraph>}
                </Card>
              ))}
            </Flex>
          </Col>
          <Col xs={24} lg={14} xl={15}>
            <Card size="small" title={selectedProposal?.title || proposalId || t('proposals.preview', '\u65b9\u6848\u9884\u89c8')}>
              {proposal.isLoading ? <Spin /> : selectedProposal ? (
                <Flex vertical gap={14}>
                  <Flex gap={8} wrap>
                    <Tag>{t(`status.${selectedProposal.status}`, selectedProposal.status)}</Tag>
                    <Tag>{t('common.revision', '\u4fee\u8ba2')} {selectedProposal.current_revision || '-'}</Tag>
                    <Tag>{selectedProposal.reviews?.length ?? 0} AI review</Tag>
                  </Flex>
                  <MarkdownBlock content={selectedProposal.content || t('common.empty', '\u6682\u65e0\u5185\u5bb9\u3002')} />
                  <Card size="small" title={<span><EditOutlined /> {t('proposals.requestRevision', '\u8bf7\u6c42\u4fee\u8ba2')}</span>}>
                    <Flex vertical gap={8}>
                      <Input.TextArea
                        value={reviseText}
                        onChange={(e) => setReviseText(e.target.value)}
                        rows={3}
                        placeholder={t('proposals.revisionPlaceholder', '\u63cf\u8ff0\u8fd9\u4e2a\u65b9\u6848\u9700\u8981\u600e\u4e48\u6539...')}
                      />
                      <Button
                        onClick={() => reviseProposal.mutate()}
                        loading={reviseProposal.isPending}
                        disabled={!reviseText.trim()}
                        icon={<EditOutlined />}
                      >
                        {t('proposals.sendRevision', '\u53d1\u9001\u4fee\u8ba2\u8bf7\u6c42')}
                      </Button>
                    </Flex>
                  </Card>
                  {streaming && (
                    <Card
                      size="small"
                      title={<span><LoadingOutlined spin style={{ marginRight: 6 }} />{t('proposals.streaming', 'AI 正在生成修订...')}</span>}
                      style={{ borderColor: token.colorPrimary }}
                    >
                      {streamContent ? (
                        <MarkdownBlock content={streamContent || t('common.empty', '等待输出...')} />
                      ) : (
                        <Flex align="center" gap={8}><Spin size="small" /><Text type="secondary">{t('proposals.waiting', '等待大模型输出...')}</Text></Flex>
                      )}
                    </Card>
                  )}
                  {!!selectedProposal.reviews?.length && (
                    <Flex vertical gap={8}>
                      <Text strong>AI Review</Text>
                      {selectedProposal.reviews.map((review) => (
                        <pre key={review.name} style={{ maxHeight: 220, overflow: 'auto', fontSize: 12 }}>{JSON.stringify(review.content ?? { path: review.path }, null, 2)}</pre>
                      ))}
                    </Flex>
                  )}
                </Flex>
              ) : <Text type="secondary">{t('proposals.select', '\u9009\u62e9\u4e00\u4e2a\u65b9\u6848\u67e5\u770b\u3002')}</Text>}
            </Card>
          </Col>
        </Row>
      )}
    </Flex>
  )
}
