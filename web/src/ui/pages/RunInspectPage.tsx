import { useState } from 'react'
import { useParams } from 'react-router-dom'
import { useQuery } from '@tanstack/react-query'
import { Button, Card, Descriptions, Empty, Flex, Spin, Tabs, Tag, Typography, theme } from 'antd'
import { BranchesOutlined, CommentOutlined, ConsoleSqlOutlined, FolderOpenOutlined, HistoryOutlined, OrderedListOutlined, ReadOutlined, SafetyOutlined } from '@ant-design/icons'
import { getJSON, RunEvidenceResponse, SubmitReadinessResponse } from '../../api'
import { AgentLogs } from '../AgentLogs'
import { BranchTree } from '../BranchTree'
import { FileBrowser } from '../FileBrowser'
import { DiffViewer } from '../shared/DiffViewer'
import { PageHeader } from '../shared/PageHeader'
import { MarkdownBlock } from '../shared/MarkdownBlock'
import { HostedPath } from '../shared/HostedPath'
import { useLanguage } from '../LanguageContext'

const { Text } = Typography

export function RunInspectPage() {
  const { runId = '' } = useParams()
  const { t } = useLanguage()
  const evidence = useQuery({ queryKey: ['evidence', runId], queryFn: () => getJSON<RunEvidenceResponse>(`/api/v1/runs/${runId}/evidence`), enabled: !!runId })

  return (
    <Flex vertical gap={16} style={{ paddingTop: 8 }}>
      <PageHeader title={t('inspect.title', '\u8bc1\u636e\u68c0\u67e5')} subtitle={`Run ${runId}`} />

      <Card size="small">
        <Tabs
          size="small"
          destroyOnHidden
          items={[
            { key: 'summary', label: <span><SafetyOutlined /> {t('common.summary', '\u6458\u8981')}</span>, children: <SummaryPanel evidence={evidence.data} loading={evidence.isLoading} /> },
            { key: 'branches', label: <span><BranchesOutlined /> {t('overview.branches', '\u5206\u652f')}</span>, children: <BranchTree runId={runId} /> },
            { key: 'events', label: <span><ConsoleSqlOutlined /> {t('common.events', '\u4e8b\u4ef6')}</span>, children: <EventsPanel runId={runId} /> },
            { key: 'files', label: <span><FolderOpenOutlined /> {t('common.files', '\u6587\u4ef6')}</span>, children: <FileBrowser runId={runId} /> },
            { key: 'logs', label: <span><HistoryOutlined /> Agent Logs</span>, children: <AgentLogs runId={runId} /> },
            { key: 'preview-feedback', label: <span><CommentOutlined /> {t('preview.feedback', 'Preview Feedback')}</span>, children: <JSONPanel data={evidence.data?.preview_feedback} loading={evidence.isLoading} empty={t('preview.noFeedback', 'No feedback yet.')} /> },
            { key: 'queue', label: <span><OrderedListOutlined /> {t('queue.title', '\u5de5\u4f5c\u961f\u5217')}</span>, children: <JSONPanel data={evidence.data?.work_queue} loading={evidence.isLoading} empty={t('inspect.noQueueEvidence', '\u6ca1\u6709\u5de5\u4f5c\u961f\u5217\u8bc1\u636e\u3002')} /> },
            { key: 'submit', label: <span><SafetyOutlined /> {t('submit.readiness', '\u63d0\u4ea4\u5c31\u7eea')}</span>, children: <SubmitReadinessPanel readiness={evidence.data?.submit_readiness} loading={evidence.isLoading} /> },
            { key: 'diff', label: <span><BranchesOutlined /> Final Diff</span>, children: <DiffPanel runId={runId} /> },
            { key: 'report', label: <span><ReadOutlined /> {t('common.report', '\u62a5\u544a')}</span>, children: <ReportPanel runId={runId} /> },
          ]}
        />
      </Card>
    </Flex>
  )
}

function SummaryPanel({ evidence, loading }: { evidence?: RunEvidenceResponse; loading: boolean }) {
  const { t } = useLanguage()
  if (loading) return <Spin size="small" />
  if (!evidence) return <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description={t('inspect.noSummary', '\u6ca1\u6709\u53ef\u7528\u8bc1\u636e\u6458\u8981\u3002')} />
  const runtime = evidence.runtime
  return (
    <Flex vertical gap={14}>
      <Descriptions column={{ xs: 1, sm: 2 }} size="small">
        <Descriptions.Item label={t('overview.nextAction', '\u4e0b\u4e00\u6b65')}>{runtime?.owner_next_action_label || runtime?.next_action || '-'}</Descriptions.Item>
        <Descriptions.Item label={t('inspect.recoverable', '\u53ef\u6062\u590d')}>{runtime?.recoverable ? <Tag color="warning">{t('common.yes', '\u662f')}</Tag> : <Tag>{t('common.no', '\u5426')}</Tag>}</Descriptions.Item>
        <Descriptions.Item label={t('overview.integration', '\u96c6\u6210')}>{evidence.integration?.readiness || '-'}</Descriptions.Item>
        <Descriptions.Item label={t('overview.integratedTasks', '\u5df2\u96c6\u6210\u4efb\u52a1')}>{evidence.integration_state?.integrated_count ?? 0}</Descriptions.Item>
        <Descriptions.Item label="Integration HEAD"><Text code>{evidence.integration_state?.head_commit || '-'}</Text></Descriptions.Item>
        <Descriptions.Item label={t('overview.integrationSync', '\u96c6\u6210\u540c\u6b65')}>{evidence.integration_state?.pending_sync?.join(', ') || '-'}</Descriptions.Item>
        <Descriptions.Item label={t('inspect.latestEvent', '\u6700\u65b0\u4e8b\u4ef6')}>{evidence.latest_event?.type || '-'}</Descriptions.Item>
        <Descriptions.Item label={t('preview.feedback', 'Preview Feedback')}>{evidence.preview_feedback?.length ?? 0}</Descriptions.Item>
      </Descriptions>
      {evidence.integration_state?.blocker && <Text type="danger">{evidence.integration_state.blocker}</Text>}
      {runtime?.owner_next_action_reason && <Text>{runtime.owner_next_action_reason}</Text>}
      {!!runtime?.blockers?.length && (
        <Flex vertical gap={4}>
          <Text strong>{t('common.blockers', '\u963b\u585e\u9879')}</Text>
          {runtime.blockers.map((blocker) => <Text key={blocker} type="danger">{blocker}</Text>)}
        </Flex>
      )}
      {!!evidence.artifacts && (
        <Flex vertical gap={4}>
          <Text strong>{t('inspect.artifactLinks', '\u4ea7\u7269\u94fe\u63a5')}</Text>
          {Object.entries(evidence.artifacts).map(([key, path]) => (
            <Flex key={key} gap={6} wrap="wrap"><Text>{key}:</Text><HostedPath value={path} /></Flex>
          ))}
        </Flex>
      )}
    </Flex>
  )
}

function SubmitReadinessPanel({ readiness, loading }: { readiness?: SubmitReadinessResponse; loading: boolean }) {
  const { t } = useLanguage()
  if (loading) return <Spin size="small" />
  if (!readiness) return <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description={t('inspect.noSubmitEvidence', '\u6ca1\u6709\u63d0\u4ea4\u5c31\u7eea\u8bc1\u636e\u3002')} />
  return (
    <Flex vertical gap={10}>
      <Descriptions column={{ xs: 1, sm: 2 }} size="small">
        <Descriptions.Item label={t('common.ready', '\u5df2\u5c31\u7eea')}><Tag color={readiness.ready ? 'success' : 'warning'}>{readiness.ready ? t('common.yes', '\u662f') : t('common.no', '\u5426')}</Tag></Descriptions.Item>
        <Descriptions.Item label={t('common.status', '\u72b6\u6001')}>{readiness.readiness || '-'}</Descriptions.Item>
        <Descriptions.Item label={t('submit.finalBranch', 'Final \u5206\u652f')}><Text code style={{ wordBreak: 'break-all' }}>{readiness.final_branch || '-'}</Text></Descriptions.Item>
        <Descriptions.Item label={t('overview.decisions', '\u51b3\u7b56')}>{readiness.decision_choice || readiness.decision || '-'}</Descriptions.Item>
      </Descriptions>
      {!!readiness.blockers?.length && readiness.blockers.map((blocker) => <Text key={blocker} type="danger">{blocker}</Text>)}
    </Flex>
  )
}

function EventsPanel({ runId }: { runId: string }) {
  const { token } = theme.useToken()
  const { t } = useLanguage()
  const [cursor, setCursor] = useState('')
  const events = useQuery({
    queryKey: ['events', runId, 80, cursor],
    queryFn: () => getJSON<{ events: Array<Record<string, string>>; count?: number; total?: number; has_more?: boolean; next_cursor?: string }>(`/api/v1/runs/${runId}/events?limit=80${cursor ? `&cursor=${encodeURIComponent(cursor)}` : ''}`),
  })
  if (events.isLoading) return <Spin size="small" />
  if (events.isError) return <Text type="secondary">{t('inspect.failedLoadEvents', '\u4e8b\u4ef6\u52a0\u8f7d\u5931\u8d25')}</Text>
  const latest = (events.data?.events ?? []).slice(-80).reverse()
  if (!latest.length) return <Text type="secondary">{t('overview.noEvents', '\u6682\u65e0\u4e8b\u4ef6\u3002')}</Text>
  return (
    <Flex vertical gap={10}>
      <Flex justify="space-between" align="center" gap={8}>
        <Text type="secondary">{t('inspect.showingEvents', '\u663e\u793a {count}/{total} \u4e2a\u4e8b\u4ef6', { count: String(events.data?.count ?? latest.length), total: String(events.data?.total ?? latest.length) })}</Text>
        <Button size="small" disabled={!events.data?.has_more} onClick={() => setCursor(events.data?.next_cursor || '')}>{t('tasks.loadOlder', '\u52a0\u8f7d\u66f4\u65e9\u8bb0\u5f55')}</Button>
      </Flex>
      <Flex vertical gap={10} style={{ maxHeight: 520, overflow: 'auto' }}>
        {latest.map((ev, i) => (
          <Flex key={`${ev.time}-${i}`} style={{
            borderLeft: `3px solid ${token.colorPrimary}`,
            background: token.colorFillQuaternary,
            borderRadius: `0 ${token.borderRadius}px ${token.borderRadius}px 0`,
          }}>
            <Flex vertical gap={6} style={{ flex: 1, padding: '10px 14px', minWidth: 0 }}>
              <Flex justify="space-between" align="center" gap={8}>
                <Text strong style={{ fontSize: 13 }}>{ev.type || '-'}</Text>
                {ev.status && <Tag style={{ flexShrink: 0 }}>{ev.status}</Tag>}
              </Flex>
              {ev.message && (
                <Text type="secondary" style={{ fontSize: 13, lineHeight: 1.5, wordBreak: 'break-word' }}>
                  {ev.message}
                </Text>
              )}
              <Text type="secondary" style={{ fontSize: 11 }}>{ev.time || '-'}</Text>
            </Flex>
          </Flex>
        ))}
      </Flex>
    </Flex>
  )
}

function DiffPanel({ runId }: { runId: string }) {
  const { t } = useLanguage()
  const diff = useQuery({ queryKey: ['final-diff', runId], queryFn: () => getJSON<{ diff?: string; missing?: boolean }>(`/api/v1/runs/${runId}/final/diff`) })
  if (diff.isLoading) return <Spin size="small" />
  if (diff.isError) return <Text type="secondary">{t('inspect.diffUnavailable', 'Diff \u4e0d\u53ef\u7528')}</Text>
  if (diff.data?.missing) return <Text type="secondary">{t('inspect.finalMissing', 'Final \u5206\u652f\u7f3a\u5931\u3002')}</Text>
  return <DiffViewer diff={diff.data?.diff || ''} />
}

function ReportPanel({ runId }: { runId: string }) {
  const { t } = useLanguage()
  const report = useQuery({ queryKey: ['report', runId], queryFn: () => fetch(`/api/v1/runs/${runId}/report`).then((r) => r.text()) })
  if (report.isLoading) return <Spin size="small" />
  if (report.isError) return <Text type="secondary">{t('inspect.reportUnavailable', '\u62a5\u544a\u4e0d\u53ef\u7528')}</Text>
  return <MarkdownBlock content={report.data || '(empty)'} />
}

function JSONPanel({ data, loading, empty }: { data?: unknown; loading: boolean; empty: string }) {
  if (loading) return <Spin size="small" />
  if (!data) return <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description={empty} />
  return <pre style={{ maxHeight: 520, overflow: 'auto', fontSize: 12 }}>{JSON.stringify(data, null, 2)}</pre>
}
