import { useMemo, useState } from 'react'
import { useNavigate } from 'react-router-dom'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { BulbOutlined, CheckCircleOutlined, MessageOutlined, PlayCircleOutlined, PlusOutlined } from '@ant-design/icons'
import { Alert, Button, Card, Col, Divider, Empty, Flex, Input, List, Result, Row, Segmented, Space, Spin, Tag, Typography, theme } from 'antd'
import { getJSON, Idea, Job, postJSON } from '../api'
import { useLanguage } from './LanguageContext'
import { useToast } from './components'

const { Paragraph, Text, Title } = Typography

const DEPTH_OPTIONS = [
  { label: 'Prototype', value: 'prototype' },
  { label: 'MVP', value: 'mvp' },
  { label: 'Standard', value: 'standard' },
  { label: 'Production', value: 'production' },
]

function recommendationFor(depth: string) {
  switch (depth) {
    case 'prototype':
      return {
        title: 'Prove the core path',
        budget: '1-2 tasks',
        success: 'One narrow path works well enough to validate the idea.',
        deferred: ['full edge-case handling', 'broad settings', 'polish beyond the core path'],
      }
    case 'standard':
      return {
        title: 'Deliver a complete local feature',
        budget: '4-6 tasks',
        success: 'The approved increment is complete, reviewed, tested, and maintainable.',
        deferred: ['production hardening', 'large adjacent features', 'long-term automation expansion'],
      }
    case 'production':
      return {
        title: 'Prepare a hardened delivery',
        budget: '6+ tasks',
        success: 'Release risks, compatibility, validation, and operational concerns are explicitly handled.',
        deferred: ['unapproved product expansion', 'future roadmap items'],
      }
    default:
      return {
        title: 'Ship the smallest useful increment',
        budget: '2-4 tasks',
        success: 'A real user can complete the core workflow while nonessential work is deferred.',
        deferred: ['nice-to-have UI polish', 'advanced configuration', 'secondary workflows'],
      }
  }
}

export function IdeasPage() {
  const [title, setTitle] = useState('')
  const [text, setText] = useState('')
  const [selected, setSelected] = useState<string | null>(null)
  const qc = useQueryClient()
  const toast = useToast()
  const navigate = useNavigate()
  const { language, t } = useLanguage()
  const { token } = theme.useToken()
  const ideas = useQuery({ queryKey: ['ideas'], queryFn: () => getJSON<{ ideas: Idea[] }>('/api/v1/ideas') })
  const selectedIdea = useQuery({ queryKey: ['idea', selected], enabled: !!selected, queryFn: () => getJSON<{ idea: Idea }>(`/api/v1/ideas/${selected}`) })

  const create = useMutation({
    mutationFn: () => postJSON<{ idea: Idea }>('/api/v1/ideas', { title, text }),
    onSuccess: (data) => {
      setTitle(''); setText(''); setSelected(data.idea.id)
      void qc.invalidateQueries({ queryKey: ['ideas'] })
      toast.success('Idea saved')
    },
    onError: (err) => toast.error(err.message),
  })
  const propose = useMutation({
    mutationFn: (id: string) => postJSON<Job>(`/api/v1/ideas/${id}/propose`, { owner_language: language }),
    onSuccess: (data) => {
      void qc.invalidateQueries({ queryKey: ['jobs'] })
      void qc.invalidateQueries({ queryKey: ['runs'] })
      toast.success('Idea intake started')
      if (data.run_id) navigate(`/runs/${data.run_id}/intake`)
    },
    onError: (err) => toast.error(err.message),
  })

  if (ideas.isError) return <Result status="error" title="Failed to load ideas" subTitle={ideas.error?.message} extra={<Button onClick={() => ideas.refetch()}>Retry</Button>} />

  return (
    <Row gutter={16} style={{ paddingTop: 8 }} align="top">
      <Col xs={24} md={10} lg={8}>
        <Card title={t('ideas.title', 'Ideas')} size="small">
          <Flex vertical gap={10} style={{ marginBottom: 14 }}>
            <Input value={title} onChange={(e) => setTitle(e.target.value)} placeholder={t('ideas.titlePlaceholder', 'Title')} />
            <Input.TextArea value={text} onChange={(e) => setText(e.target.value)} placeholder={t('ideas.roughPlaceholder', 'Rough idea')} rows={7} />
            <Button type="primary" disabled={!text.trim()} loading={create.isPending} onClick={() => create.mutate()} icon={<BulbOutlined />} block>
              {create.isPending ? t('ideas.saving', 'Saving...') : t('ideas.save', 'Save Idea')}
            </Button>
          </Flex>

          {ideas.isLoading && <Spin size="small" />}

          {ideas.data && !ideas.data.ideas?.length && <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description={t('ideas.empty', 'No ideas saved yet.')} />}

          <List
            size="small"
            dataSource={ideas.data?.ideas ?? []}
            renderItem={(idea) => (
              <List.Item
                role="button"
                tabIndex={0}
                aria-selected={selected === idea.id}
                onClick={() => setSelected(idea.id)}
                onKeyDown={(e) => { if (e.key === 'Enter') setSelected(idea.id) }}
                style={{ cursor: 'pointer', background: selected === idea.id ? token.colorPrimaryBg : undefined }}
              >
                <List.Item.Meta title={idea.title} description={<span>{idea.id} - rev {idea.current_revision}</span>} />
              </List.Item>
            )}
          />
        </Card>
      </Col>

      <Col xs={24} md={14} lg={16}>
        <Card size="small">
          {selectedIdea.isLoading && <Spin size="small" />}
          {selectedIdea.isError && <Alert type="error" message={selectedIdea.error?.message ?? 'Failed to load idea'} />}
          {!selected && !selectedIdea.data && <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description={t('ideas.select', 'Select an idea')} />}
          {selectedIdea.data?.idea && <IdeaDetail key={selectedIdea.data.idea.id} idea={selectedIdea.data.idea} onPropose={() => propose.mutate(selectedIdea.data.idea.id)} proposing={propose.isPending} />}
        </Card>
      </Col>
    </Row>
  )
}
function IdeaDetail({ idea, onPropose, proposing }: { idea: Idea; onPropose: () => void; proposing: boolean }) {
  const [revision, setRevision] = useState(idea.content ?? '')
  const [conversationNote, setConversationNote] = useState('')
  const [depth, setDepth] = useState<string>('mvp')
  const qc = useQueryClient()
  const toast = useToast()
  const { t } = useLanguage()
  const recommendation = useMemo(() => recommendationFor(depth), [depth])
  const revise = useMutation({
    mutationFn: (nextText?: string) => postJSON(`/api/v1/ideas/${idea.id}/revise`, { text: nextText ?? revision }),
    onSuccess: () => { void qc.invalidateQueries({ queryKey: ['ideas'] }); void qc.invalidateQueries({ queryKey: ['idea', idea.id] }); toast.success('Revision saved') },
    onError: (err) => toast.error(err.message),
  })
  const addConversationNote = () => {
    const note = conversationNote.trim()
    if (!note) return
    const next = `${revision.trim()}\n\n## Owner Conversation\n\n- ${note}`.trim()
    setRevision(next)
    setConversationNote('')
  }
  const applyIncrement = () => {
    const next = `${revision.trim()}

## Recommended Increment

- Delivery depth: ${depth}
- Increment objective: ${recommendation.title}
- Scope budget: ${recommendation.budget}
- Success criteria: ${recommendation.success}
- Scope strategy: implement the smallest valuable approved increment; defer nonessential work instead of expanding the current run.
- Deferred scope: ${recommendation.deferred.join(', ')}
`.trim()
    setRevision(next)
    revise.mutate(next)
  }
  const startRecommended = async () => {
    const next = `${revision.trim()}

## Recommended Increment

- Delivery depth: ${depth}
- Increment objective: ${recommendation.title}
- Scope budget: ${recommendation.budget}
- Success criteria: ${recommendation.success}
- Scope strategy: implement the smallest valuable approved increment; defer nonessential work instead of expanding the current run.
- Deferred scope: ${recommendation.deferred.join(', ')}
`.trim()
    setRevision(next)
    await revise.mutateAsync(next)
    onPropose()
  }
  return (
    <Flex vertical gap={16}>
      <Flex justify="space-between" align="flex-start" gap={12} wrap>
        <Flex vertical gap={2}>
          <Title level={4} style={{ margin: 0 }}>{idea.title}</Title>
          <Text type="secondary">{idea.id} - revision {idea.current_revision}</Text>
        </Flex>
        <Button type="primary" onClick={() => void startRecommended()} loading={proposing || revise.isPending} icon={<PlayCircleOutlined />}>
          {proposing ? t('ideas.working', 'Working...') : t('ideas.advance', 'Advance Recommended Increment')}
        </Button>
      </Flex>

      <Flex className="idea-workbench" gap={16} align="stretch" wrap>
        <Flex vertical gap={12} className="idea-conversation-panel">
          <Flex align="center" gap={8}>
            <MessageOutlined />
            <Text strong>{t('ideas.workspace', 'Idea Workspace')}</Text>
          </Flex>
          <Paragraph type="secondary" style={{ margin: 0 }}>
            {t('ideas.workspaceHelp', 'Discuss the opportunity here. Argora turns owner notes into structured scope, decisions, and the next delivery increment.')}
          </Paragraph>
          <Input.TextArea
            value={conversationNote}
            onChange={(e) => setConversationNote(e.target.value)}
            placeholder={t('ideas.conversationPlaceholder', 'Add a decision, constraint, customer requirement, or scope note...')}
            rows={4}
          />
          <Button onClick={addConversationNote} disabled={!conversationNote.trim()} icon={<PlusOutlined />}>
            {t('ideas.addToIdea', 'Add to idea')}
          </Button>
          <Divider style={{ margin: '4px 0' }} />
          <Text strong>{t('ideas.deliveryDepth', 'Delivery Depth')}</Text>
          <Segmented block options={DEPTH_OPTIONS} value={depth} onChange={(value) => setDepth(String(value))} />
          <Flex vertical gap={8} className="idea-increment-card">
            <Flex justify="space-between" align="center" gap={8} wrap>
              <Text strong>{recommendation.title}</Text>
              <Tag color={depth === 'mvp' ? 'processing' : undefined}>{depth}</Tag>
            </Flex>
            <Space size={6} wrap>
              <Tag>{recommendation.budget}</Tag>
              <Tag icon={<CheckCircleOutlined />}>{t('ideas.increment', 'increment')}</Tag>
            </Space>
            <Text type="secondary">{recommendation.success}</Text>
            <Flex gap={6} wrap>
              {recommendation.deferred.map((item) => <Tag key={item}>{item}</Tag>)}
            </Flex>
            <Button onClick={applyIncrement} loading={revise.isPending}>
              {t('ideas.applyRecommendation', 'Apply recommendation')}
            </Button>
          </Flex>
        </Flex>

        <Flex vertical gap={10} className="idea-revision-panel">
          <Text strong>{t('ideas.structuredAsset', 'Structured idea asset')}</Text>
          <Input.TextArea value={revision} onChange={(e) => setRevision(e.target.value)} rows={18} />
          <Flex justify="space-between" gap={8} wrap>
            <Button onClick={() => revise.mutate(revision)} loading={revise.isPending} disabled={!revision.trim()}>
              {revise.isPending ? t('ideas.saving', 'Saving...') : t('ideas.saveRevision', 'Save Revision')}
            </Button>
            <Button onClick={onPropose} loading={proposing} icon={<PlayCircleOutlined />}>
              {t('ideas.generate', 'Generate Proposals Only')}
            </Button>
          </Flex>
        </Flex>
      </Flex>
    </Flex>
  )
}
