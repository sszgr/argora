import { CSSProperties, KeyboardEvent, useEffect, useMemo, useRef, useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Alert, Button, Card, Dropdown, Empty, Flex, Input, Select, Spin, Tag, Typography, theme } from 'antd'
import { CheckCircleOutlined, DownOutlined, ExportOutlined, PlayCircleOutlined, QuestionCircleOutlined, ReloadOutlined, SendOutlined, StopOutlined } from '@ant-design/icons'
import { getJSON, postJSON, PreviewFeedback, PreviewSession } from '../api'
import { useLanguage } from './LanguageContext'
import { useToast } from './components'
import { refresh } from './utils'

const { Text } = Typography

function statusColor(status?: string) {
  if (status === 'running') return 'success'
  if (status === 'starting' || status === 'stopping') return 'processing'
  if (status === 'failed') return 'error'
  return 'default'
}

function isPreviewEmbeddable(session?: PreviewSession) {
  return session?.status === 'running' && session.reachable !== false && !!session.url
}

export function PreviewPanel({ runId, root, workspace = false }: { runId: string; root: string; workspace?: boolean }) {
  const { t } = useLanguage()
  const { token } = theme.useToken()
  const toast = useToast()
  const qc = useQueryClient()
  const [selectedId, setSelectedId] = useState<string>()
  const [message, setMessage] = useState('')
  const autoStartAttempted = useRef(false)
  const query = useQuery({
    queryKey: ['previews', runId],
    queryFn: () => getJSON<{ previews: PreviewSession[] }>(`/api/v1/runs/${runId}/preview`),
    refetchInterval: refresh,
  })
  const sessions = useMemo(() => (query.data?.previews ?? []).filter((session) => session.root === root), [query.data?.previews, root])
  const feedbackQuery = useQuery({
    queryKey: ['preview-feedback', runId, root, activePreviewID(selectedId, sessions)],
    queryFn: () => getJSON<{ feedback: PreviewFeedback[] }>(`/api/v1/runs/${runId}/preview/feedback?root=${encodeURIComponent(root)}&limit=50`),
    enabled: !!runId,
    refetchInterval: refresh,
  })
  const preferred = useMemo(() => {
    return sessions.find(isPreviewEmbeddable) ?? sessions.find((session) => session.status === 'running') ?? sessions[0]
  }, [sessions])
  const active = useMemo(() => {
    if (selectedId) return sessions.find((session) => session.id === selectedId) ?? preferred
    return preferred
  }, [preferred, selectedId, sessions])
  const start = useMutation({
    mutationFn: () => postJSON<{ preview: PreviewSession }>(`/api/v1/runs/${runId}/preview/start`, { root }),
    onSuccess: (data) => {
      setSelectedId(data.preview.id)
      toast.success(t('preview.started', 'Preview started'))
      void qc.invalidateQueries({ queryKey: ['previews', runId] })
    },
    onError: (err) => toast.error(err.message),
  })
  const stop = useMutation({
    mutationFn: (id: string) => postJSON<{ preview: PreviewSession }>(`/api/v1/runs/${runId}/preview/${id}/stop`, {}),
    onSuccess: () => {
      toast.success(t('preview.stopping', 'Preview stopping'))
      void qc.invalidateQueries({ queryKey: ['previews', runId] })
    },
    onError: (err) => toast.error(err.message),
  })
  const submitFeedback = useMutation({
    mutationFn: () => postJSON<{ feedback: PreviewFeedback }>(`/api/v1/runs/${runId}/preview/feedback`, {
      root,
      preview_id: active?.id,
      url: active?.url,
      message: message.trim(),
      viewport: { width: window.innerWidth, height: window.innerHeight },
    }),
    onSuccess: () => {
      setMessage('')
      toast.success(t('preview.feedbackSaved', 'Feedback saved'))
      void qc.invalidateQueries({ queryKey: ['preview-feedback', runId] })
    },
    onError: (err) => toast.error(err.message),
  })
  const triage = useMutation({
    mutationFn: ({ id, action }: { id: string; action: string }) => postJSON<{ feedback: PreviewFeedback }>(`/api/v1/runs/${runId}/preview/feedback/${id}/triage`, { action }),
    onSuccess: () => {
      toast.success(t('preview.feedbackTriaged', 'Feedback triaged'))
      void qc.invalidateQueries({ queryKey: ['preview-feedback', runId] })
      void qc.invalidateQueries({ queryKey: ['run', runId] })
      void qc.invalidateQueries({ queryKey: ['work-queue', runId] })
    },
    onError: (err) => toast.error(err.message),
  })

  useEffect(() => {
    if (query.isLoading || query.isError || autoStartAttempted.current || start.isPending) return
    if (sessions.some((session) => session.status === 'running' || session.status === 'starting')) return
    autoStartAttempted.current = true
    start.mutate()
  }, [query.isError, query.isLoading, sessions, start])

  const sendFeedback = () => {
    if (!message.trim() || submitFeedback.isPending) return
    submitFeedback.mutate()
  }

  const handleComposerKeyDown = (event: KeyboardEvent<HTMLTextAreaElement>) => {
    if (event.key !== 'Enter' || event.shiftKey) return
    event.preventDefault()
    sendFeedback()
  }

  if (query.isLoading) return <Spin size="small" />
  if (query.isError) return <Alert type="error" showIcon message={query.error?.message || t('preview.loadFailed', 'Preview state could not be loaded.')} />

  const body = (
    <Flex vertical gap={workspace ? 0 : 12} className={workspace ? 'preview-workspace' : undefined}>
      {!workspace && <Card size="small" styles={{ body: { padding: undefined } }}>
        <Flex gap={10} wrap="wrap" align="center" justify="space-between">
          <Flex gap={8} wrap="wrap" align="center">
            <Button type="primary" icon={<PlayCircleOutlined />} loading={start.isPending} onClick={() => start.mutate()}>
              {sessions.some((session) => session.status === 'running') ? t('preview.restart', 'Restart preview') : t('preview.start', 'Start preview')}
            </Button>
          </Flex>
          <Flex gap={8} wrap="wrap" align="center">
            <Tag>{root}</Tag>
            {active && <Tag color={statusColor(active.status)}>{active.status}</Tag>}
            {active?.url && (
              <Button size="small" icon={<ExportOutlined />} href={active.url} target="_blank" rel="noreferrer">
                {t('preview.open', 'Open')}
              </Button>
            )}
            {active?.status === 'running' && (
              <Button size="small" danger icon={<StopOutlined />} loading={stop.isPending} onClick={() => stop.mutate(active.id)}>
                {t('preview.stop', 'Stop')}
              </Button>
            )}
          </Flex>
        </Flex>
      </Card>}

      {!sessions.length && start.isPending ? (
        <Flex justify="center" style={{ padding: 80 }}><Spin /></Flex>
      ) : !sessions.length ? (
        <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description={t('preview.empty', 'No preview has been started for this branch yet.')} />
      ) : (
          <Flex vertical gap={workspace ? 0 : 10}>
          {!workspace && <Flex gap={8} wrap="wrap" align="center">
            <Select
              size="small"
              style={{ minWidth: 260 }}
              value={active?.id}
              onChange={setSelectedId}
              options={sessions.map((session) => ({
                value: session.id,
                label: `${session.status}${session.reachable === false ? ' / unreachable' : ''} | ${session.port ?? '-'} | ${session.started_at ?? ''}`,
              }))}
            />
            <Text type="secondary" style={{ fontSize: 12 }}>{active?.config_source || '-'}</Text>
          </Flex>}
          {active?.error && (
            <Alert
              type="error"
              showIcon
              message={active.error}
              description={<PreviewLogTails session={active} />}
            />
          )}
          <Flex gap={workspace ? 0 : 12} align="stretch" wrap={workspace ? false : 'wrap'} className={workspace ? 'preview-stage-shell' : undefined} style={workspace ? {
            borderColor: token.colorBorderSecondary,
            background: token.colorBgContainer,
          } : undefined}>
            <div className={workspace ? 'preview-stage' : undefined} style={{ flex: '1 1 620px', minWidth: 0, background: workspace ? '#fff' : undefined }}>
              {workspace ? (
                <PreviewToolbar
                  active={active}
                  root={root}
                  sessions={sessions}
                  startPending={start.isPending}
                  stopPending={stop.isPending}
                  onStart={() => start.mutate()}
                  onRefresh={() => void query.refetch()}
                  onStop={(id) => stop.mutate(id)}
                />
              ) : null}
              {workspace ? (
                <Flex align="center" justify="space-between" className="preview-browser-bar">
                  <Flex align="center" gap={8} style={{ minWidth: 0 }}>
                    <span className="preview-browser-dot preview-browser-dot-red" />
                    <span className="preview-browser-dot preview-browser-dot-yellow" />
                    <span className="preview-browser-dot preview-browser-dot-green" />
                    <Text type="secondary" ellipsis className="preview-browser-url">{active?.url || t('preview.waitingForUrl', 'Waiting for preview URL')}</Text>
                  </Flex>
                  <Tag color={statusColor(active?.status)}>{active?.status || 'idle'}</Tag>
                </Flex>
              ) : null}
              {isPreviewEmbeddable(active) ? (
                <iframe
                  key={active.id}
                  title={t('preview.title', 'Preview')}
                  src={active.url}
                  className={workspace ? 'preview-frame' : undefined}
                  style={{ width: '100%', minHeight: workspace ? undefined : 720, border: workspace ? 0 : '1px solid #d9d9d9', borderRadius: workspace ? 0 : 8, background: '#fff' }}
                  allow="clipboard-read; clipboard-write; fullscreen"
                />
              ) : (
                <Flex align="center" justify="center" className={workspace ? 'preview-recovery' : undefined} style={{ minHeight: workspace ? undefined : 240, padding: 24 }}>
                  <Alert
                    type={active?.status === 'failed' || active?.reachable === false ? 'warning' : 'info'}
                    showIcon
                    message={active?.reachable === false ? t('preview.unreachable', 'Preview is not reachable.') : t('preview.notRunning', 'Select or start a running preview to embed it here.')}
                    description={<Flex vertical gap={8}>
                      {active?.health_error ? <Text type="secondary">{active.health_error}</Text> : null}
                      <Button type="primary" icon={<ReloadOutlined />} loading={start.isPending} onClick={() => start.mutate()}>
                        {t('preview.restart', 'Restart preview')}
                      </Button>
                    </Flex>}
                  />
                </Flex>
              )}
            </div>
            <Card
              size="small"
              title={workspace ? t('preview.chat', 'Chat') : t('preview.feedback', 'Owner Feedback')}
              extra={workspace ? <PreviewChatStatus active={active} pending={submitFeedback.isPending || triage.isPending} /> : undefined}
              className={workspace ? 'preview-feedback-panel' : undefined}
              bordered={!workspace}
              style={{ flex: workspace ? '0 0 390px' : '0 1 360px', minWidth: 280, borderRadius: workspace ? 0 : undefined, borderTop: 0, borderBottom: 0, borderRight: 0 }}
              styles={{ body: { height: workspace ? '100%' : undefined, overflow: 'hidden', padding: workspace ? 0 : undefined } }}
            >
              <Flex vertical gap={10} className={workspace ? 'preview-chat' : undefined}>
                {!workspace && <Flex vertical gap={4} className="preview-session-meta">
                  <Text type="secondary">{t('preview.command', 'Command')}</Text>
                  <Text code ellipsis={{ tooltip: active?.command }}>{active?.command || '-'}</Text>
                  <Text type="secondary">{t('preview.url', 'URL')}</Text>
                  <Text code copyable={!!active?.url} ellipsis={{ tooltip: active?.url }}>{active?.url || '-'}</Text>
                </Flex>}
                <div className="preview-message-list">
                  {feedbackQuery.isLoading ? <Spin size="small" /> : null}
                  {!feedbackQuery.isLoading && !(feedbackQuery.data?.feedback ?? []).length ? (
                    <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description={t('preview.noFeedback', 'No feedback yet.')} />
                  ) : null}
                  {workspace && (submitFeedback.isPending || triage.isPending) ? (
                    <div className="preview-assistant-message">
                      <Text type="secondary">{t('preview.agentStreaming', 'Argora is updating the conversation...')}</Text>
                      <span className="preview-stream-caret" />
                    </div>
                  ) : null}
                  {(feedbackQuery.data?.feedback ?? []).map((item) => (
                    <Card key={item.id} size="small" className={`preview-feedback-item ${workspace ? 'preview-feedback-chat-bubble' : ''}`}>
                      <Flex vertical gap={8}>
                        <Flex justify="space-between" gap={8}>
                          <Tag>{item.status}</Tag>
                          <Text type="secondary" style={{ fontSize: 12 }}>{item.created_at}</Text>
                        </Flex>
                        <Text style={{ whiteSpace: 'pre-wrap' }}>{item.message}</Text>
                        <Flex gap={6} wrap="wrap">
                          <Tag>{item.root}</Tag>
                          {item.preview_id && <Tag>{item.preview_id}</Tag>}
                          {item.derived_work_id && <Tag color="processing">Work: {item.derived_work_id}</Tag>}
                          {item.decision_id && <Tag color="warning">Decision: {item.decision_id}</Tag>}
                        </Flex>
                        <FeedbackActions loading={triage.isPending} onAction={(action) => triage.mutate({ id: item.id, action })} />
                      </Flex>
                    </Card>
                  ))}
                </div>
                <div className="preview-composer">
                  <Input.TextArea
                    value={message}
                    onChange={(event) => setMessage(event.target.value)}
                    onKeyDown={handleComposerKeyDown}
                    disabled={submitFeedback.isPending}
                    autoSize={{ minRows: workspace ? 1 : 2, maxRows: workspace ? 3 : 6 }}
                    placeholder={t('preview.feedbackPlaceholder', 'Describe what should change in this preview...')}
                  />
                  <Button
                    type="primary"
                    shape="circle"
                    icon={<SendOutlined />}
                    disabled={!message.trim()}
                    loading={submitFeedback.isPending}
                    onClick={sendFeedback}
                    aria-label={t('preview.sendFeedback', 'Send feedback')}
                  />
                </div>
              </Flex>
            </Card>
          </Flex>
        </Flex>
      )}
    </Flex>
  )

  if (!workspace) return body
  return <div className="preview-workspace-page">{body}</div>
}

function PreviewToolbar({ active, root, sessions, startPending, stopPending, onStart, onRefresh, onStop }: {
  active?: PreviewSession
  root: string
  sessions: PreviewSession[]
  startPending: boolean
  stopPending: boolean
  onStart: () => void
  onRefresh: () => void
  onStop: (id: string) => void
}) {
  const { t } = useLanguage()
  const running = sessions.some((session) => session.status === 'running')
  const menuItems = [
    { key: 'refresh', icon: <ReloadOutlined />, label: t('common.refresh', 'Refresh') },
    ...(active?.status === 'running' ? [{ key: 'stop', danger: true, icon: <StopOutlined />, label: t('preview.stop', 'Stop') }] : []),
  ]
  return (
    <Flex align="center" justify="space-between" gap={12} className="preview-command-bar">
      <Flex align="center" gap={8} style={{ minWidth: 0 }}>
        <Button type="primary" icon={<PlayCircleOutlined />} loading={startPending} onClick={onStart}>
          {running ? t('preview.restart', 'Restart preview') : t('preview.start', 'Start preview')}
        </Button>
        {active?.url && (
          <Button icon={<ExportOutlined />} href={active.url} target="_blank" rel="noreferrer">
            {t('preview.open', 'Open')}
          </Button>
        )}
      </Flex>
      <Flex align="center" gap={8} style={{ minWidth: 0 }}>
        <Tag>{root}</Tag>
        {active && <Tag color={statusColor(active.status)}>{active.status}</Tag>}
        <Dropdown
          menu={{
            items: menuItems,
            onClick: ({ key }) => {
              if (key === 'refresh') onRefresh()
              if (key === 'stop' && active) onStop(active.id)
            },
          }}
          disabled={stopPending}
        >
          <Button icon={<DownOutlined />} />
        </Dropdown>
      </Flex>
    </Flex>
  )
}

function FeedbackActions({ loading, onAction }: { loading: boolean; onAction: (action: string) => void }) {
  const { t } = useLanguage()
  return (
    <Dropdown
      menu={{
        items: [
          { key: 'follow_up_work', icon: <CheckCircleOutlined />, label: t('preview.queueFollowUp', 'Queue follow-up') },
          { key: 'owner_decision_required', icon: <QuestionCircleOutlined />, label: t('preview.askDecision', 'Ask decision') },
          { key: 'comment_only', label: t('preview.keepComment', 'Keep comment') },
        ],
        onClick: ({ key }) => onAction(String(key)),
      }}
    >
      <Button size="small" loading={loading}>
        {t('common.actions', 'Actions')} <DownOutlined />
      </Button>
    </Dropdown>
  )
}

function PreviewChatStatus({ active, pending }: { active?: PreviewSession; pending: boolean }) {
  const { t } = useLanguage()
  return (
    <Flex align="center" gap={8} className="preview-chat-status">
      <span className={pending ? 'preview-chat-dot preview-chat-dot-active' : 'preview-chat-dot'} />
      <Text type="secondary" ellipsis={{ tooltip: active?.url }} style={{ maxWidth: 180 }}>
        {pending ? t('preview.streaming', 'Streaming') : active?.url || t('preview.noSession', 'No session')}
      </Text>
    </Flex>
  )
}

function activePreviewID(selectedId: string | undefined, sessions: PreviewSession[]) {
  if (selectedId) return selectedId
  return sessions.find(isPreviewEmbeddable)?.id ?? sessions.find((session) => session.status === 'running')?.id ?? sessions[0]?.id ?? ''
}

function PreviewLogTails({ session }: { session: PreviewSession }) {
  const { t } = useLanguage()
  if (!session.stderr_tail && !session.stdout_tail) return null
  return (
    <Flex vertical gap={8}>
      {session.stderr_tail ? (
        <div>
          <Text strong>{t('preview.stderr', 'stderr')}</Text>
          <pre style={previewLogStyle}>{session.stderr_tail}</pre>
        </div>
      ) : null}
      {session.stdout_tail ? (
        <div>
          <Text strong>{t('preview.stdout', 'stdout')}</Text>
          <pre style={previewLogStyle}>{session.stdout_tail}</pre>
        </div>
      ) : null}
    </Flex>
  )
}

const previewLogStyle: CSSProperties = {
  margin: '4px 0 0',
  maxHeight: 180,
  overflow: 'auto',
  whiteSpace: 'pre-wrap',
  fontSize: 12,
}
