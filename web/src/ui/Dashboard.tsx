import { useState } from 'react'
import { Link, useNavigate } from 'react-router-dom'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { ArrowRightOutlined, BulbOutlined, PlayCircleOutlined, SearchOutlined } from '@ant-design/icons'
import { Button, Card, Col, Flex, Input, Result, Row, Spin, Statistic, Tag, Typography, theme } from 'antd'
import { getJSON, Job, postJSON, Run, RunDetail } from '../api'
import { useLanguage } from './LanguageContext'
import { useToast } from './components'
import { formatTokens, refresh } from './utils'

const { Text, Paragraph } = Typography

export function Dashboard() {
  const { token } = theme.useToken()
  const runs = useQuery({ queryKey: ['runs'], queryFn: () => getJSON<{ runs: Run[] }>('/api/v1/runs'), refetchInterval: refresh })
  const mission = useQuery({
    queryKey: ['mission-control'],
    queryFn: () => getJSON<{
      recommendation?: { run_id?: string; action?: string; label?: string; reason?: string }
      owner_actions?: Array<{ run_id: string; action: string; label: string; reason: string; blockers?: string[] }>
      active_jobs?: Job[]
      recent_events?: Array<{ type?: string; message?: string; time?: string; run_id?: string }>
    }>('/api/v1/mission-control'),
    refetchInterval: refresh,
  })
  const [search, setSearch] = useState('')
  const { t } = useLanguage()
  const newest = runs.data?.runs?.[0]
  const searchQuery = search.toLowerCase()
  const filtered = searchQuery
    ? (runs.data?.runs ?? []).filter((r) => r.id.toLowerCase().includes(searchQuery) || (r.summary || '').toLowerCase().includes(searchQuery) || (r.status || '').toLowerCase().includes(searchQuery))
    : (runs.data?.runs ?? [])

  const hasRuns = runs.data && runs.data.runs?.length > 0
  const isEmpty = runs.data && !runs.data.runs?.length

  const all = runs.data?.runs ?? []
  const running = all.filter((r) => ['running', 'in_progress'].includes(r.status || '')).length
  const completed = all.filter((r) => r.status === 'completed' || r.submit_status === 'submitted').length
  const needsDecision = all.reduce((sum, r) => sum + (r.pending_decisions || 0), 0)
  const totalTokens = all.reduce((sum, r) => sum + (r.token_usage?.total_tokens || 0), 0)

  return (
    <Flex vertical gap={14} style={{ paddingTop: 8 }}>
      <Row gutter={[12, 12]} align="stretch">
        <Col xs={24} lg={10}>
          <Card size="small" className="dashboard-work-panel" title={t('dashboard.nextAction', 'Next Owner Action')}>
            <Flex vertical gap={12}>
              <Flex align="center" gap={8} wrap>
                {mission.data?.active_jobs?.length ? <Tag color="processing">{mission.data.active_jobs.length} {t('dashboard.activeJobs', 'active jobs')}</Tag> : <Tag>{t('app.idle', 'Idle')}</Tag>}
                {needsDecision > 0 && <Tag color="warning">{needsDecision} {t('dashboard.pendingDecisions', 'pending decisions')}</Tag>}
              </Flex>
              <Flex vertical gap={4}>
                <Text strong className="dashboard-panel-title">
                  {mission.data?.recommendation?.label || t('dashboard.noImmediateDecision', 'No immediate owner decision')}
                </Text>
                <Paragraph type="secondary" ellipsis={{ rows: 3 }} style={{ margin: 0 }}>
                  {mission.data?.recommendation?.reason || t('dashboard.noImmediateDecisionHelp', 'Argora is ready for the next idea or for you to inspect recent work.')}
                </Paragraph>
              </Flex>
              <Flex gap={8} wrap>
                {mission.data?.recommendation?.run_id ? (
                  <Link to={`/runs/${mission.data.recommendation.run_id}`}>
                    <Button type="primary" icon={<ArrowRightOutlined />}>{t('dashboard.openRecommendedRun', 'Open recommended run')}</Button>
                  </Link>
                ) : newest ? (
                  <Link to={`/runs/${newest.id}`}>
                    <Button icon={<ArrowRightOutlined />}>{t('dashboard.openLatestRun', 'Open latest run')}</Button>
                  </Link>
                ) : (
                  <Link to="/ideas"><Button type="primary" icon={<BulbOutlined />}>{t('dashboard.openIdeas', 'Open Ideas')}</Button></Link>
                )}
                <Link to="/runs"><Button>{t('nav.work', 'Work')}</Button></Link>
              </Flex>
            </Flex>
          </Card>
        </Col>
        <Col xs={24} lg={14}>
          <Card size="small" className="dashboard-work-panel" title={t('dashboard.startIncrement', 'Start A Delivery Increment')}>
            <InlineRunCreator />
          </Card>
        </Col>
      </Row>

      {runs.isLoading && <Spin size="large" style={{ margin: '40px auto', display: 'block' }} />}
      {runs.isError && (
        <Result
          status="error"
          title="Failed to load data"
          subTitle={runs.error?.message ?? 'Unknown error'}
          extra={<Button onClick={() => runs.refetch()}>Retry</Button>}
        />
      )}

      {isEmpty && !runs.isLoading && (
        <Card size="small" className="dashboard-panel">
          <Flex vertical gap={12}>
            <Text strong>{t('dashboard.emptyTitle', 'Work queue is empty')}</Text>
            <Text type="secondary">
              {t('dashboard.emptyText', 'New delivery increments and owner decisions will appear here once an idea moves into execution.')}
            </Text>
          </Flex>
        </Card>
      )}

      {hasRuns && (
        <>
          <Row gutter={[12, 12]}>
            <Col xs={12} md={4}>
              <MetricCard title={t('dashboard.totalRuns', 'Total Runs')} value={all.length} />
            </Col>
            <Col xs={12} md={4}>
              <MetricCard title={t('dashboard.active', 'Active')} value={running} tone={running > 0 ? 'info' : undefined} />
            </Col>
            <Col xs={12} md={4}>
              <MetricCard title={t('dashboard.completed', 'Completed')} value={completed} tone={completed > 0 ? 'success' : undefined} />
            </Col>
            <Col xs={12} md={4}>
              <MetricCard title={t('dashboard.pendingDecisions', 'Pending Decisions')} value={needsDecision} tone={needsDecision > 0 ? 'warning' : undefined} />
            </Col>
            <Col xs={12} md={4}>
              <MetricCard title={t('dashboard.activeJobsTitle', 'Active Jobs')} value={mission.data?.active_jobs?.length ?? 0} tone={(mission.data?.active_jobs?.length ?? 0) > 0 ? 'info' : undefined} />
            </Col>
            <Col xs={12} md={4}>
              <MetricCard title={t('dashboard.tokens', 'Tokens')} value={formatTokens(totalTokens)} />
            </Col>
          </Row>

          {!!mission.data?.owner_actions?.length && (
            <Card size="small" title={t('dashboard.ownerActionQueue', 'Owner Action Queue')} className="dashboard-panel">
              <Flex vertical gap={10}>
                {mission.data.owner_actions.slice(0, 5).map((action) => (
                  <Flex key={`${action.run_id}-${action.action}`} justify="space-between" align="center" gap={12}>
                    <Flex vertical gap={2}>
                      <Text strong>{action.label}</Text>
                      <Text type="secondary">{action.reason}</Text>
                    </Flex>
                    <Link to={`/runs/${action.run_id}`}><Button size="small">{t('runs.open', 'Open')}</Button></Link>
                  </Flex>
                ))}
              </Flex>
            </Card>
          )}

          {all.length > 5 && (
            <Input
              prefix={<SearchOutlined />}
              value={search}
              onChange={(e) => setSearch(e.target.value)}
              placeholder="Filter runs by id, status, or summary..."
              allowClear
            />
          )}

          <Card size="small" title={t('dashboard.recentRuns', 'Recent Runs')} className="dashboard-panel">
            <Flex vertical>
              {filtered.slice(0, 8).map((run) => (
                <Link key={run.id} to={`/runs/${run.id}`} style={{ textDecoration: 'none', color: 'inherit' }}>
                  <Flex className="dashboard-run-row" justify="space-between" align="center" gap={12}>
                    <Flex vertical gap={2} style={{ minWidth: 0 }}>
                      <Flex align="center" gap={8} wrap>
                        <Text code>{run.id}</Text>
                        <StatusTag value={run.status || 'new'} />
                        {run.pending_decisions > 0 && <Tag color="warning">{run.pending_decisions} decisions</Tag>}
                      </Flex>
                      <Paragraph type="secondary" ellipsis={{ rows: 1 }} style={{ margin: 0 }}>
                        {run.summary || 'No summary'}
                      </Paragraph>
                    </Flex>
                    <Flex align="center" gap={8} wrap justify="flex-end">
                      {run.integration_status && <Tag>{run.integration_status}</Tag>}
                      <Tag>{formatTokens(run.token_usage?.total_tokens)} tokens</Tag>
                      <Text type="secondary" style={{ fontSize: 12 }}>
                        {run.started_at ? fmtTimeAgo(run.started_at) : run.last_event_at ? fmtTimeAgo(run.last_event_at) : ''}
                      </Text>
                    </Flex>
                  </Flex>
                </Link>
              ))}
            </Flex>
          </Card>

          {search && !filtered.length && <Text type="secondary">No runs match "{search}".</Text>}
          {newest && <RunSnapshot runId={newest.id} />}

          {!!mission.data?.recent_events?.length && (
            <Card size="small" title={t('dashboard.recentEvents', 'Recent Events')} className="dashboard-panel">
              <Flex vertical gap={8} style={{ maxHeight: 340, overflow: 'auto' }}>
                {mission.data.recent_events.slice(0, 15).map((ev, i) => (
                  <Flex key={`${ev.time}-${i}`} gap={12} align="flex-start" style={{
                    borderLeft: `3px solid ${token.colorBorder}`, padding: '8px 12px',
                    borderRadius: `0 ${token.borderRadius}px ${token.borderRadius}px 0`,
                    background: token.colorFillQuaternary,
                    ...(ev.type === 'error' ? { borderLeftColor: token.colorError } : ev.type === 'warning' ? { borderLeftColor: token.colorWarning } : {}),
                  }}>
                    <Text type="secondary" style={{ fontSize: 11, whiteSpace: 'nowrap', minWidth: 85, paddingTop: 1 }}>
                      {ev.time ? new Date(ev.time).toLocaleTimeString() : '-'}
                    </Text>
                    <Flex vertical gap={4} style={{ minWidth: 0 }}>
                      <Text style={{ fontSize: 13, lineHeight: 1.5 }}>{ev.message || ev.type}</Text>
                      {ev.run_id && <Text code style={{ fontSize: 11 }}>{ev.run_id}</Text>}
                    </Flex>
                  </Flex>
                ))}
              </Flex>
            </Card>
          )}
        </>
      )}
    </Flex>
  )
}

function StatusTag({ value }: { value: string }) {
  const colorMap: Record<string, string> = {
    completed: 'success', accepted: 'success', ready: 'success', submitted: 'success', pass: 'success',
    failed: 'error', blocked: 'error', stopped: 'error', interrupted: 'error',
    running: 'processing', in_progress: 'processing',
    needs_human_decision: 'warning', paused: 'warning',
  }
  return <Tag color={colorMap[value] || 'default'}>{value}</Tag>
}

function MetricCard({ title, value, tone }: { title: string; value: string | number; tone?: 'info' | 'success' | 'warning' }) {
  const { token } = theme.useToken()
  const color = tone === 'info' ? token.colorInfo : tone === 'success' ? token.colorSuccess : tone === 'warning' ? token.colorWarning : token.colorText
  return (
    <Card size="small" className={`dashboard-metric-card ${tone ? `dashboard-metric-card-${tone}` : ''}`}>
      <Statistic
        title={<span className="dashboard-metric-title">{title}</span>}
        value={value}
        valueStyle={{ color, fontWeight: 700, fontSize: 22 }}
      />
    </Card>
  )
}

export function InlineRunCreator() {
  const [idea, setIdea] = useState('')
  const toast = useToast()
  const qc = useQueryClient()
  const navigate = useNavigate()
  const { language, t } = useLanguage()
  const mutation = useMutation({
    mutationFn: () => postJSON<Job>('/api/v1/runs', { idea, owner_language: language }),
    onSuccess: (data) => {
      setIdea('')
      void qc.invalidateQueries({ queryKey: ['jobs'] })
      void qc.invalidateQueries({ queryKey: ['runs'] })
      toast.success(`Run created: ${data.run_id || data.id}`)
      if (data.run_id) navigate(`/runs/${data.run_id}/intake`)
    },
    onError: (err) => toast.error(err.message),
  })
  return (
    <form onSubmit={(e) => { e.preventDefault(); if (idea.trim()) mutation.mutate() }} style={{ width: '100%', maxWidth: 560, flex: '1 1 360px' }}>
      <Flex vertical gap={8} className="dashboard-inline-idea-box">
        <Input.TextArea
          value={idea}
          onChange={(e) => setIdea(e.target.value)}
          placeholder={t('dashboard.newIdeaPlaceholder', 'New product idea')}
          autoSize={{ minRows: 2, maxRows: 5 }}
          style={{ flex: 1, minWidth: 0, resize: 'none', paddingInline: 14, paddingBlock: 10 }}
        />
        <Flex justify="flex-end">
          <Button type="primary" htmlType="submit" disabled={!idea.trim()} loading={mutation.isPending} icon={<PlayCircleOutlined />}>
            {mutation.isPending ? t('dashboard.working', 'Working...') : t('dashboard.propose', 'Propose')}
          </Button>
        </Flex>
      </Flex>
    </form>
  )
}

function fmtTimeAgo(ts: string): string {
  const diff = Date.now() - new Date(ts).getTime()
  const mins = Math.floor(diff / 60000)
  if (mins < 1) return 'just now'
  if (mins < 60) return `${mins}m ago`
  const hours = Math.floor(mins / 60)
  if (hours < 24) return `${hours}h ago`
  return `${Math.floor(hours / 24)}d ago`
}

function RunSnapshot({ runId }: { runId: string }) {
  const detail = useQuery({ queryKey: ['run-snapshot', runId], queryFn: () => getJSON<RunDetail>(`/api/v1/runs/${runId}`), refetchInterval: refresh })
  return (
    <Card
      title="Latest Run Snapshot"
      extra={<Link to={`/runs/${runId}`}>Open workspace <ArrowRightOutlined /></Link>}
    >
      {detail.isLoading ? <Spin size="small" /> : (
        <Row gutter={[12, 12]}>
          <Col xs={12} md={6}>
            <Statistic title="Run" value={runId} valueStyle={{ fontSize: 18 }} />
          </Col>
          <Col xs={12} md={6}>
            <Statistic title="Status" value={detail.data?.status_snapshot?.status || '-'} valueStyle={{ fontSize: 18 }} />
          </Col>
          <Col xs={12} md={6}>
            <Statistic title="Integration" value={detail.data?.integration?.readiness || '-'} valueStyle={{ fontSize: 18 }} />
          </Col>
          <Col xs={12} md={6}>
            <Statistic title="Submit" value={detail.data?.submit?.status || '-'} valueStyle={{ fontSize: 18 }} />
          </Col>
        </Row>
      )}
    </Card>
  )
}
