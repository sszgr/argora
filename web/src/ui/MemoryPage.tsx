import { useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import {
  Alert,
  Button,
  Card,
  Empty,
  Flex,
  Input,
  List,
  Modal,
  Result,
  Select,
  Space,
  Spin,
  Tabs,
  Tag,
  Typography,
  theme,
} from 'antd'
import {
  ContextResponse,
  getJSON,
  ManagedMemoryFile,
  ManagedMemoryFileResponse,
  ManagedMemoryGroup,
  MemorySuggestion,
  postJSON,
  putJSON,
} from '../api'
import { useToast } from './components'
import { useLanguage } from './LanguageContext'

const { Text, Title } = Typography

const roles = ['planner', 'worker', 'reviewer', 'tester', 'integrator']
const scopes = ['global', 'project', 'role', 'guide'] as const

export function MemoryPage() {
  const qc = useQueryClient()
  const toast = useToast()
  const { t } = useLanguage()
  const [role, setRole] = useState('worker')

  const memory = useQuery({ queryKey: ['memory'], queryFn: () => getJSON<{ suggestions: MemorySuggestion[] }>('/api/v1/memory') })
  const files = useQuery({ queryKey: ['memory-files'], queryFn: () => getJSON<{ ok: boolean; groups: ManagedMemoryGroup[] }>('/api/v1/memory/files') })
  const context = useQuery({ queryKey: ['context', role], queryFn: () => getJSON<ContextResponse>(`/api/v1/context?role=${role}`) })

  const setStatus = useMutation({
    mutationFn: ({ id, status }: { id: string; status: 'accept' | 'reject' }) => postJSON(`/api/v1/memory/${id}/${status}`),
    onSuccess: (_, vars) => { void qc.invalidateQueries({ queryKey: ['memory'] }); toast.success(t('memory.toast.suggestion', '\u8bb0\u5fc6\u5efa\u8bae\u5df2\u5904\u7406: {status}', { status: vars.status })) },
    onError: (err) => toast.error(err.message),
  })

  if (memory.isLoading || files.isLoading) return <Flex justify="center" style={{ padding: 80 }}><Spin size="large" /></Flex>
  if (memory.isError) return <Result status="error" title={t('memory.error.suggestions', '\u8bb0\u5fc6\u5efa\u8bae\u52a0\u8f7d\u5931\u8d25')} subTitle={memory.error?.message} extra={<Button onClick={() => memory.refetch()}>{t('common.retry', '\u91cd\u8bd5')}</Button>} />
  if (files.isError) return <Result status="error" title={t('memory.error.files', '\u8bb0\u5fc6\u6587\u4ef6\u52a0\u8f7d\u5931\u8d25')} subTitle={files.error?.message} extra={<Button onClick={() => files.refetch()}>{t('common.retry', '\u91cd\u8bd5')}</Button>} />

  const groups = files.data?.groups ?? []
  const groupByScope = new Map(groups.map((group) => [group.scope, group]))

  return (
    <Flex vertical gap={14} style={{ paddingTop: 8 }}>
      <Flex justify="space-between" align="center" wrap="wrap" gap={8}>
        <div>
          <Title level={3} style={{ margin: 0 }}>{t('memory.title', '\u8bb0\u5fc6\u4e0e\u4e0a\u4e0b\u6587')}</Title>
          <Text type="secondary">{t('memory.subtitle', '\u68c0\u67e5\u548c\u7f16\u8f91 Argora \u6ce8\u5165\u7ed9 agents \u7684\u4e0a\u4e0b\u6587\u3002')}</Text>
        </div>
        <Button onClick={() => { void files.refetch(); void context.refetch(); void memory.refetch() }}>{t('common.refresh', '\u5237\u65b0')}</Button>
      </Flex>

      <Tabs
        items={[
          {
            key: 'suggestions',
            label: t('memory.suggestions', '\u5efa\u8bae'),
            children: <SuggestionsPanel suggestions={memory.data?.suggestions ?? []} pending={setStatus.isPending} onSetStatus={(id, status) => setStatus.mutate({ id, status })} />,
          },
          {
            key: 'context',
            label: t('memory.contextPreview', '\u4e0a\u4e0b\u6587\u9884\u89c8'),
            children: <ContextPanel role={role} onRoleChange={setRole} context={context.data?.context ?? ''} loading={context.isLoading} error={context.error?.message} />,
          },
          ...scopes.map((scope) => ({
            key: scope,
            label: groupByScope.get(scope)?.label ?? scope,
            children: <MemoryFilesPanel group={groupByScope.get(scope)} />,
          })),
        ]}
      />
    </Flex>
  )
}

function SuggestionsPanel({
  suggestions,
  pending,
  onSetStatus,
}: {
  suggestions: MemorySuggestion[]
  pending: boolean
  onSetStatus: (id: string, status: 'accept' | 'reject') => void
}) {
  const { t } = useLanguage()
  if (!suggestions.length) return <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description={t('memory.noSuggestions', '\u8fd8\u6ca1\u6709\u8bb0\u5fc6\u5efa\u8bae\u3002')} />
  return (
    <Flex vertical gap={12}>
      {suggestions.map((item) => (
        <Card key={item.id} size="small">
          <Flex justify="space-between" align="center" style={{ marginBottom: 8 }}>
            <Text strong>{item.id}</Text>
            <Tag>{t(`status.${item.status}`, item.status)}</Tag>
          </Flex>
          <Text type="secondary" style={{ marginBottom: 8, display: 'block' }}>{item.reason}</Text>
          <pre style={{ maxHeight: 200, fontSize: 13, overflow: 'auto' }}>{item.suggested_text}</pre>
          <Flex justify="space-between" align="center" style={{ marginTop: 8 }} wrap="wrap" gap={8}>
            <Text code>{item.target}</Text>
            <Space>
              <Button onClick={() => onSetStatus(item.id, 'accept')} loading={pending}>{t('memory.accept', '\u63a5\u53d7')}</Button>
              <Button onClick={() => onSetStatus(item.id, 'reject')} loading={pending}>{t('memory.reject', '\u62d2\u7edd')}</Button>
            </Space>
          </Flex>
        </Card>
      ))}
    </Flex>
  )
}

function ContextPanel({
  role,
  onRoleChange,
  context,
  loading,
  error,
}: {
  role: string
  onRoleChange: (role: string) => void
  context: string
  loading: boolean
  error?: string
}) {
  const toast = useToast()
  const { t } = useLanguage()
  return (
    <Flex vertical gap={12}>
      <Flex justify="space-between" align="center" wrap="wrap" gap={8}>
        <Space>
          <Text strong>{t('common.role', '\u89d2\u8272')}</Text>
          <Select value={role} style={{ width: 180 }} options={roles.map((value) => ({ value, label: value }))} onChange={onRoleChange} />
        </Space>
        <Button
          onClick={() => {
            void navigator.clipboard.writeText(context)
            toast.success(t('memory.contextCopied', '\u4e0a\u4e0b\u6587\u5df2\u590d\u5236'))
          }}
          disabled={!context}
        >
          {t('memory.copyContext', '\u590d\u5236\u4e0a\u4e0b\u6587')}
        </Button>
      </Flex>
      {error && <Alert type="error" message={error} />}
      <Card size="small">
        {loading ? (
          <Flex justify="center" style={{ padding: 48 }}><Spin /></Flex>
        ) : context ? (
          <pre style={{ maxHeight: 560, overflow: 'auto', whiteSpace: 'pre-wrap', fontSize: 13, margin: 0 }}>{context}</pre>
        ) : (
          <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description={t('memory.noContext', '\u6ca1\u6709\u627e\u5230\u8fd9\u4e2a\u89d2\u8272\u7684\u4e0a\u4e0b\u6587\u6587\u4ef6\u3002')} />
        )}
      </Card>
    </Flex>
  )
}

function MemoryFilesPanel({ group }: { group?: ManagedMemoryGroup }) {
  const [selectedID, setSelectedID] = useState<string | undefined>()
  const { token } = theme.useToken()
  const { t } = useLanguage()

  if (!group || !group.files.length) return <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description={t('memory.noFiles', '\u8fd9\u4e2a\u5206\u7ec4\u6ca1\u6709\u914d\u7f6e\u6587\u4ef6\u3002')} />
  const selected = group.files.find((file) => file.id === selectedID) ?? group.files[0]

  return (
    <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fit, minmax(min(100%, 280px), 1fr))', gap: 14 }}>
      <Card size="small" styles={{ body: { padding: 0 } }}>
        <List
          dataSource={group.files}
          renderItem={(file) => (
            <List.Item
              onClick={() => setSelectedID(file.id)}
              style={{ cursor: 'pointer', padding: '10px 12px', background: selected.id === file.id ? token.colorPrimaryBg : undefined }}
            >
              <Flex vertical gap={2} style={{ minWidth: 0 }}>
                <Space>
                  <Text strong>{file.label}</Text>
                  {!file.exists && <Tag>{t('status.missing', '\u7f3a\u5931')}</Tag>}
                </Space>
                <Text type="secondary" ellipsis>{file.path}</Text>
              </Flex>
            </List.Item>
          )}
        />
      </Card>
      <MemoryFileEditor key={`${selected.scope}/${selected.id}`} file={selected} />
    </div>
  )
}

function MemoryFileEditor({ file }: { file: ManagedMemoryFile }) {
  const qc = useQueryClient()
  const toast = useToast()
  const { t } = useLanguage()
  const [drafts, setDrafts] = useState<Record<string, string>>({})
  const draftKey = `${file.scope}/${file.id}`
  const fileQuery = useQuery({
    queryKey: ['memory-file', file.scope, file.id],
    queryFn: () => getJSON<ManagedMemoryFileResponse>(`/api/v1/memory/files/${file.scope}/${file.id}`),
  })

  const loadedContent = fileQuery.data?.content ?? ''
  const draft = Object.prototype.hasOwnProperty.call(drafts, draftKey) ? drafts[draftKey] : loadedContent

  const save = useMutation({
    mutationFn: ({ confirm }: { confirm: boolean }) => putJSON(`/api/v1/memory/files/${file.scope}/${file.id}`, { content: draft, confirm }),
    onSuccess: async () => {
      toast.success(t('memory.fileSaved', '\u8bb0\u5fc6\u6587\u4ef6\u5df2\u4fdd\u5b58'))
      await qc.invalidateQueries({ queryKey: ['memory-files'] })
      await qc.invalidateQueries({ queryKey: ['memory-file', file.scope, file.id] })
      await qc.invalidateQueries({ queryKey: ['context'] })
    },
    onError: (err) => toast.error(err.message),
  })

  const dirty = draft !== (fileQuery.data?.content ?? '')
  const saveFile = () => {
    if (file.needs_confirm) {
      Modal.confirm({
        title: t('memory.confirmSave', '\u4fdd\u5b58 {label}\uff1f', { label: file.label }),
        content: file.warning || t('memory.gitTrackedWarning', '\u8fd9\u4e2a\u9879\u76ee\u6307\u5357\u53ef\u80fd\u88ab git \u8ffd\u8e2a\u3002'),
        okText: t('common.save', '\u4fdd\u5b58'),
        onOk: () => save.mutate({ confirm: true }),
      })
      return
    }
    save.mutate({ confirm: false })
  }

  return (
    <Card
      size="small"
      title={<Space><span>{file.label}</span>{!fileQuery.data?.exists && <Tag>{t('memory.willCreate', '\u5c06\u521b\u5efa')}</Tag>}</Space>}
      extra={<Text type="secondary" ellipsis style={{ maxWidth: 420 }}>{file.path}</Text>}
    >
      {file.warning && <Alert type="warning" message={file.warning} style={{ marginBottom: 12 }} />}
      {fileQuery.isLoading ? (
        <Flex justify="center" style={{ padding: 48 }}><Spin /></Flex>
      ) : fileQuery.isError ? (
        <Result status="error" title={t('memory.error.file', '\u6587\u4ef6\u52a0\u8f7d\u5931\u8d25')} subTitle={fileQuery.error.message} extra={<Button onClick={() => fileQuery.refetch()}>{t('common.retry', '\u91cd\u8bd5')}</Button>} />
      ) : (
        <Flex vertical gap={10}>
          <Input.TextArea
            value={draft}
            onChange={(event) => setDrafts((current) => ({ ...current, [draftKey]: event.target.value }))}
            autoSize={{ minRows: 16, maxRows: 30 }}
            style={{ fontFamily: 'ui-monospace, SFMono-Regular, Consolas, monospace', fontSize: 13 }}
          />
          <Flex justify="space-between" align="center" wrap="wrap" gap={8}>
            <Text type={dirty ? 'warning' : 'secondary'}>{dirty ? t('memory.unsavedChanges', '\u6709\u672a\u4fdd\u5b58\u53d8\u66f4') : t('memory.saved', '\u5df2\u4fdd\u5b58')}</Text>
            <Space>
              <Button
                onClick={() => setDrafts((current) => {
                  const next = { ...current }
                  delete next[draftKey]
                  return next
                })}
                disabled={!dirty || save.isPending}
              >
                {t('common.discard', '\u653e\u5f03')}
              </Button>
              <Button type="primary" onClick={saveFile} disabled={!dirty} loading={save.isPending}>{t('common.save', '\u4fdd\u5b58')}</Button>
            </Space>
          </Flex>
        </Flex>
      )}
    </Card>
  )
}
