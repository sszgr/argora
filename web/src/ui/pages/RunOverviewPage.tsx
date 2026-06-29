import { useEffect, useMemo } from 'react'
import { useNavigate, useParams } from 'react-router-dom'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Alert, Button, Card, Descriptions, Flex, Modal, Row, Col, Space, Spin, Steps, Tag, Tabs, Typography, theme } from 'antd'
import {
  ConsoleSqlOutlined, FolderOpenOutlined, HistoryOutlined, SafetyOutlined,
  PauseCircleOutlined, PlayCircleOutlined, StopOutlined, ExclamationCircleOutlined,
  ThunderboltOutlined, CheckCircleOutlined, ReloadOutlined, BranchesOutlined,
  FileDoneOutlined, ApartmentOutlined, ExperimentOutlined,
  DownloadOutlined, BulbOutlined, FileTextOutlined, OrderedListOutlined,
  SearchOutlined, SafetyCertificateOutlined,
} from '@ant-design/icons'
import { getJSON, Job, postJSON, ReleaseReadinessResponse, RunDetail, subscribeSSE } from '../../api'
import { useLanguage } from '../LanguageContext'
import { useToast } from '../components'
import { AgentLogs } from '../AgentLogs'
import { BranchTree } from '../BranchTree'
import { FileBrowser } from '../FileBrowser'
import { PageHeader } from '../shared/PageHeader'
import { StatusTag } from '../shared/StatusTag'
import { completedStages, currentStage, STAGES, StageKey } from '../runWorkspaceModel'
import { refresh } from '../utils'

const { Text } = Typography

const stageLabels: Record<StageKey, string> = {
  intake: 'Idea Intake', propose: 'Proposals', approve: 'Proposal Approval',
  prd: 'PRD', approve_prd: 'PRD Approval', plan: 'Work Queue',
  execute: 'Execute', integrate: 'Integrate', submit: 'Submit', learn: 'Learn',
}

interface ActionDef {
  label: string
  description: string
  mode: 'job' | 'sync' | 'none'
  action?: string
  to?: string
  danger?: boolean
  icon: React.ReactNode
}

const nextActionCopy: Record<string, ActionDef> = {
  answer_intake: { label: 'Confirm Direction', description: 'Answer intake questions or accept smart defaults before proposal generation.', mode: 'sync', to: 'intake', icon: <BulbOutlined /> },
  propose: { label: 'Generate Proposals', description: 'Generate proposal options from this run idea.', mode: 'job', action: 'propose', icon: <ThunderboltOutlined /> },
  approve_proposal: { label: 'Approve Proposal', description: 'Choose the exact proposal revision that becomes the strategic direction.', mode: 'sync', to: 'proposals', icon: <FileTextOutlined /> },
  generate_prd: { label: 'Generate PRD', description: 'Turn the approved proposal into a product requirements contract.', mode: 'job', action: 'prd/generate', icon: <FileTextOutlined /> },
  approve_prd: { label: 'Approve PRD', description: 'Review and approve the exact PRD revision before planning work.', mode: 'sync', to: 'prd', icon: <FileTextOutlined /> },
  plan: { label: 'Generate Work Queue', description: 'Turn the approved PRD into implementation tasks.', mode: 'job', action: 'plan', icon: <ApartmentOutlined /> },
  approve_tasks: { label: 'Approve Tasks', description: 'Allow execution of the current task graph.', mode: 'job', action: 'approve-tasks', danger: true, icon: <CheckCircleOutlined /> },
  approve_high_risk_work: { label: 'Review Risk Decision', description: 'Review high-risk work before execution can begin.', mode: 'sync', to: 'decisions', icon: <SafetyOutlined /> },
  inspect_decisions: { label: 'Open Decisions', description: 'Inspect pending owner decisions.', mode: 'sync', to: 'decisions', icon: <SafetyOutlined /> },
  run: { label: 'Run Approved Tasks', description: 'Dispatch workers, validation, reviews, and rework.', mode: 'job', action: 'run', icon: <PlayCircleOutlined /> },
  review: { label: 'Review All Tasks', description: 'Run AI review across all executed tasks.', mode: 'job', action: 'review', icon: <ExperimentOutlined /> },
  recover: { label: 'Recover Interrupted Run', description: 'Mark stale running tasks as interrupted.', mode: 'sync', action: 'recover', danger: true, icon: <ReloadOutlined /> },
  retry_failed_work: { label: 'Inspect Failed Work', description: 'Review the root failure, then retry or skip the failed work item.', mode: 'sync', to: 'work-queue', icon: <ReloadOutlined /> },
  resolve_queue_blockers: { label: 'Inspect Queue Blockers', description: 'Review blocked work items and choose a recovery action.', mode: 'sync', to: 'work-queue', icon: <SafetyOutlined /> },
  integrate: { label: 'Prepare Integration', description: 'Assemble accepted task branches into the final worktree.', mode: 'sync', action: 'integrate', icon: <BranchesOutlined /> },
  report: { label: 'Generate Final Report', description: 'Summarize results, risks, and memory suggestions.', mode: 'sync', action: 'report', icon: <FileDoneOutlined /> },
  resolve_final_submit: { label: 'Resolve Final Submit', description: 'Review the final-submit decision before local submit.', mode: 'sync', to: 'final-acceptance', icon: <CheckCircleOutlined /> },
  submit: { label: 'Submit Final Branch', description: 'Merge the owner-approved final branch.', mode: 'sync', action: 'submit', danger: true, icon: <BranchesOutlined /> },
  done: { label: 'Run Complete', description: 'Final branch submitted. Ready for review.', mode: 'none', icon: <CheckCircleOutlined /> },
}

const dangerousActions = new Set(['submit', 'approve-tasks', 'recover', 'stop'])

function tgColor(s: string | undefined) {
  if (!s) return 'default'
  if (['completed', 'accepted', 'ready', 'submitted', 'pass'].includes(s)) return 'success'
  if (['failed', 'blocked', 'stopped', 'interrupted'].includes(s)) return 'error'
  if (['running', 'in_progress', 'queued'].includes(s)) return 'processing'
  return 'default'
}

export function RunOverviewPage() {
  const { runId = '' } = useParams()
  const navigate = useNavigate()
  const qc = useQueryClient()
  const toast = useToast()
  const [modal, modalCtx] = Modal.useModal()
  const { token } = theme.useToken()
  const { t } = useLanguage()

  const detail = useQuery({ queryKey: ['run', runId], queryFn: () => getJSON<RunDetail>(`/api/v1/runs/${runId}`), refetchInterval: refresh })
  const releaseReadiness = useQuery({
    queryKey: ['release-readiness', runId],
    queryFn: () => getJSON<ReleaseReadinessResponse>(`/api/v1/runs/${runId}/release/readiness`),
    enabled: !!runId,
    refetchInterval: refresh,
  })
  const events = useQuery({ queryKey: ['events', runId, 30], queryFn: () => getJSON<{ events: Array<Record<string, string>> }>(`/api/v1/runs/${runId}/events?limit=30`), refetchInterval: refresh })
  const latestEvents = useMemo(() => (events.data?.events ?? []).slice(-30).reverse(), [events.data?.events])

  useEffect(() => {
    if (!runId) return
    const ctrl = subscribeSSE(
      `/api/v1/runs/${runId}/stream`,
      () => { void qc.invalidateQueries({ queryKey: ['events', runId] }); void qc.invalidateQueries({ queryKey: ['run', runId] }) },
      () => undefined,
    )
    return () => ctrl.abort()
  }, [runId, qc])

  const runAction = useMutation({
    mutationFn: ({ action }: { action: string }) => postJSON<Job>(`/api/v1/runs/${runId}/${action}`),
    onSuccess: (_data, { action }) => {
      void qc.invalidateQueries()
      toast.success(`Action "${action}" started`)
    },
    onError: (err) => toast.error(err.message),
  })

  const execute = (action: string, label: string) => {
    if (dangerousActions.has(action)) {
      modal.confirm({
        title: t('overview.confirmTitle', `Execute "${label}"?`, { label }),
        icon: <ExclamationCircleOutlined />,
        content: t('overview.confirmContent', 'This action may have significant consequences. Are you sure?'),
        okButtonProps: { danger: true },
        okText: label,
        onOk: () => runAction.mutate({ action }),
      })
      return
    }
    runAction.mutate({ action })
  }

  const activate = (def: ActionDef) => {
    if (def.to) {
      navigate(`/runs/${runId}/${def.to}`)
      return
    }
    if (def.action) execute(def.action, def.label)
  }

  if (detail.isLoading) return <Flex justify="center" style={{ padding: 80 }}><Spin size="large" /></Flex>
  if (detail.isError) return <Flex justify="center" style={{ padding: 80 }}><Text type="danger">{detail.error?.message ?? 'Unknown error'}</Text></Flex>

  const run = detail.data!
  const activeStage = currentStage(run)
  const statusVal = run?.status_snapshot?.status || run?.status || 'new'
  const nextKey = run?.runtime?.next_action || 'propose'
  const action = nextActionCopy[nextKey] ?? nextActionCopy.propose
  const actionLabel = t(`run.action.${nextKey}.label`, action.label)
  const actionDescription = t(`run.action.${nextKey}.description`, action.description)
  const doneStages = completedStages(run)
  const decisions = run?.pending_decisions_detail ?? []
  const isRunning = statusVal === 'running' || statusVal === 'in_progress'
  const directionLinks = [
    { key: 'intake', label: t('nav.intake', 'Intake'), icon: <BulbOutlined /> },
    { key: 'proposals', label: t('nav.proposals', 'Proposals'), icon: <FileTextOutlined /> },
    { key: 'prd', label: t('nav.prd', 'PRD'), icon: <FileTextOutlined /> },
    { key: 'design', label: t('nav.design', 'Design'), icon: <ExperimentOutlined /> },
    { key: 'decisions', label: t('nav.decisions', 'Decisions'), icon: <SafetyOutlined /> },
  ]
  const workLinks = [
    { key: 'tasks', label: t('nav.tasks', 'Tasks'), icon: <ApartmentOutlined /> },
    { key: 'work-queue', label: t('nav.workQueue', 'Queue'), icon: <OrderedListOutlined /> },
    { key: 'preview', label: t('nav.preview', 'Preview'), icon: <PlayCircleOutlined /> },
    { key: 'health', label: t('nav.health', 'Health'), icon: <SafetyCertificateOutlined /> },
    { key: 'inspect', label: t('nav.inspect', 'Evidence'), icon: <SearchOutlined /> },
  ]

  return (
    <Flex vertical gap={16} style={{ paddingTop: 8 }}>
      {modalCtx}
      <PageHeader
        title={runId}
        subtitle={run?.summary || 'No summary'}
        extra={
          <Space wrap>
            <StatusTag value={statusVal} />
            <Button
              size="small"
              icon={<PauseCircleOutlined />}
              disabled={!isRunning}
              loading={runAction.isPending}
              onClick={() => execute('pause', t('overview.pause', 'Pause'))}
            >
              {t('overview.pause', 'Pause')}
            </Button>
            <Button
              size="small"
              icon={<PlayCircleOutlined />}
              disabled={statusVal !== 'paused'}
              loading={runAction.isPending}
              onClick={() => execute('resume', t('overview.resume', 'Resume'))}
            >
              {t('overview.resume', 'Resume')}
            </Button>
            <Button
              size="small"
              danger
              icon={<StopOutlined />}
              disabled={!isRunning && statusVal !== 'paused'}
              loading={runAction.isPending}
              onClick={() => execute('stop', t('overview.stop', 'Stop'))}
            >
              {t('overview.stop', 'Stop')}
            </Button>
          </Space>
        }
      />

      <Row gutter={16}>
        <Col xs={24} md={8}>
          <Card size="small">
            <Flex vertical gap={12}>
              <Card size="small" styles={{ header: { background: token.colorPrimaryBg } }} title={t('overview.nextAction', 'Next Action')}>
                <Flex vertical gap={10}>
                  <Flex vertical gap={4}>
                    <Text strong style={{ fontSize: 16 }}>{actionLabel}</Text>
                    <Text type="secondary">{actionDescription}</Text>
                  </Flex>
                  {action.mode !== 'none' && (action.action || action.to) && (
                    <Button
                      type="primary"
                      danger={action.danger}
                      icon={action.icon}
                      loading={runAction.isPending}
                      onClick={() => activate({ ...action, label: actionLabel })}
                      block
                    >
                      {actionLabel}
                    </Button>
                  )}
                  {action.mode === 'none' && (
                    <Tag color="success" style={{ alignSelf: 'flex-start' }}>{t('overview.complete', 'Complete')}</Tag>
                  )}
                </Flex>
              </Card>

              {run?.runtime?.recoverable && <Alert message={t('overview.recoveryNeeded', 'Recovery needed')} type="warning" showIcon icon={<SafetyOutlined />} />}

              <Steps
                direction="vertical" size="small"
                current={STAGES.indexOf(activeStage)}
                items={STAGES.map((s) => ({ title: t(`run.stage.${s}`, stageLabels[s]), status: doneStages.includes(s) ? 'finish' : undefined }))}
              />

              <Flex vertical gap={8} className="run-workspace-shortcuts">
                <Text strong>{t('overview.workspaceShortcuts', 'Workspace')}</Text>
                <Flex vertical gap={8}>
                  <Flex gap={6} wrap>
                    {directionLinks.map((link) => (
                      <Button key={link.key} size="small" icon={link.icon} onClick={() => navigate(`/runs/${runId}/${link.key}`)}>
                        {link.label}
                      </Button>
                    ))}
                  </Flex>
                  <Flex gap={6} wrap>
                    {workLinks.map((link) => (
                      <Button key={link.key} size="small" icon={link.icon} onClick={() => navigate(`/runs/${runId}/${link.key}`)}>
                        {link.label}
                      </Button>
                    ))}
                  </Flex>
                </Flex>
              </Flex>

              <Descriptions column={1} size="small" colon={false}>
                <Descriptions.Item label={t('overview.phase', 'Phase')}>{run?.status_snapshot?.phase || run?.phase || '-'}</Descriptions.Item>
                <Descriptions.Item label={t('overview.ownerLanguage', 'Owner language')}>
                  {run?.language?.missing ? '-' : <Tag>{run?.language?.owner_language || '-'}</Tag>}
                </Descriptions.Item>
                <Descriptions.Item label={t('overview.decisions', 'Decisions')}>{decisions.length}</Descriptions.Item>
                <Descriptions.Item label={t('overview.submit', 'Submit')}><Tag color={tgColor(run?.submit?.status)}>{run?.submit?.status || 'not_submitted'}</Tag></Descriptions.Item>
                <Descriptions.Item label={t('overview.integration', 'Integration')}><Tag color={tgColor(run?.integration?.readiness)}>{run?.integration?.readiness || 'not prepared'}</Tag></Descriptions.Item>
                <Descriptions.Item label={t('overview.integratedTasks', 'Integrated tasks')}>{run?.integration_state?.integrated_count ?? 0}</Descriptions.Item>
                <Descriptions.Item label={t('overview.integrationSync', 'Integration sync')}>{run?.integration_state?.pending_sync?.length ? `${run.integration_state.pending_sync.length} ${t('runs.pending', 'pending')}` : 'up to date'}</Descriptions.Item>
              </Descriptions>
              {run?.integration_state?.blocker && <Alert type="error" showIcon message="Integration blocked" description={run.integration_state.blocker} />}
              <Card size="small" title={t('overview.latestProduct', 'Latest Product')}>
                <Flex vertical gap={8}>
                  <Descriptions column={1} size="small" colon={false}>
                    <Descriptions.Item label="Integration HEAD"><Text code>{run?.integration_state?.head_commit || '-'}</Text></Descriptions.Item>
                    <Descriptions.Item label="Final HEAD"><Text code>{run?.submit?.commit || (releaseReadiness.data?.submit_readiness?.final_branch && run?.submit?.status === 'submitted' ? run.submit.commit : '') || '-'}</Text></Descriptions.Item>
                    <Descriptions.Item label={t('overview.submitted', 'Submitted')}>
                      {releaseReadiness.data?.submitted_commit
                        ? <Text>Submitted locally to {releaseReadiness.data.submitted_to_branch || 'current branch'} - {t('overview.notPushed', 'not pushed')}</Text>
                        : <Text type="secondary">{t('overview.notSubmitted', 'Not submitted')}</Text>}
                    </Descriptions.Item>
                  </Descriptions>
                  <Space wrap>
                    <Button size="small" icon={<DownloadOutlined />} disabled={!run?.integration_state?.head_commit} href={`/api/v1/runs/${runId}/exports/integration.zip`}>
                      {t('overview.downloadLatest', 'Download latest')}
                    </Button>
                    <Button size="small" icon={<DownloadOutlined />} disabled={!run?.integration?.final_branch && run?.submit?.status !== 'submitted'} href={`/api/v1/runs/${runId}/exports/final.zip`}>
                      {t('overview.downloadFinal', 'Download final')}
                    </Button>
                  </Space>
                </Flex>
              </Card>

              {run?.runtime?.allowed_owner_actions?.length ? (
                <Card size="small" title={t('overview.allowedActions', 'Allowed Actions')}>
                  <Flex gap={6} wrap>
                    {run.runtime.allowed_owner_actions.map((act) => {
                      const def = nextActionCopy[act]
                      if (!def || def.mode === 'none') return null
                      return (
                        <Button
                          key={act}
                          size="small"
                          danger={def.danger}
                          icon={def.icon}
                          loading={runAction.isPending}
                          onClick={() => activate({ ...def, label: t(`run.action.${act}.label`, def.label) })}
                        >
                          {t(`run.action.${act}.label`, def.label)}
                        </Button>
                      )
                    })}
                  </Flex>
                </Card>
              ) : null}
            </Flex>
          </Card>
        </Col>

        <Col xs={24} md={16}>
          <Card size="small">
            <Tabs size="small" destroyOnHidden items={[
              {
                key: 'events', label: t('overview.events', 'Events'), icon: <ConsoleSqlOutlined />,
                children: !latestEvents.length ? <Text type="secondary">{t('overview.noEvents', 'No events yet.')}</Text> : (
                  <Flex vertical gap={10} style={{ maxHeight: 420, overflow: 'auto' }}>
                    {latestEvents.map((ev, i) => (
                      <Flex key={`${ev.time}-${i}`} gap={0} style={{
                        borderLeft: `3px solid ${token.colorPrimary}`,
                        background: token.colorFillQuaternary,
                        borderRadius: `0 ${token.borderRadius}px ${token.borderRadius}px 0`,
                      }}>
                        <Flex vertical gap={6} style={{ flex: 1, padding: '10px 14px', minWidth: 0 }}>
                          <Flex justify="space-between" align="center" gap={8}>
                            <Text strong style={{ fontSize: 13 }}>{ev.type || '-'}</Text>
                            <Tag style={{ flexShrink: 0 }}>{ev.status || '-'}</Tag>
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
                ),
              },
              { key: 'files', label: t('overview.files', 'Files'), icon: <FolderOpenOutlined />, children: <FileBrowser runId={runId} /> },
              { key: 'branches', label: t('overview.branches', 'Branches'), icon: <BranchesOutlined />, children: <BranchTree runId={runId} /> },
              { key: 'logs', label: t('overview.logs', 'Logs'), icon: <HistoryOutlined />, children: <AgentLogs runId={runId} /> },
            ]} />
          </Card>
        </Col>
      </Row>
    </Flex>
  )
}
