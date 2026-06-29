import { useMemo, useState } from 'react'
import { useParams, useNavigate } from 'react-router-dom'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Button, Card, Empty, Flex, Modal, Result, Space, Spin, Tag, Typography, theme } from 'antd'
import { CheckCircleOutlined, ExclamationCircleOutlined, ReloadOutlined } from '@ant-design/icons'
import { Decision, DecisionSummaryResponse, getJSON, postJSON } from '../../api'
import { useToast } from '../components'
import { PageHeader } from '../shared/PageHeader'
import { HostedPath } from '../shared/HostedPath'
import { useLanguage } from '../LanguageContext'

const { Text, Paragraph } = Typography

const dangerousChoices = new Set(['submit', 'approve', 'skip', 'cancel', 'stop'])

export function RunDecisionsPage() {
  const { runId = '' } = useParams()
  const navigate = useNavigate()
  const qc = useQueryClient()
  const toast = useToast()
  const { t } = useLanguage()
  const [modal, modalCtx] = Modal.useModal()
  const summary = useQuery({
    queryKey: ['decision-summary', runId],
    queryFn: () => getJSON<DecisionSummaryResponse>(`/api/v1/runs/${runId}/decisions/summary`),
    enabled: !!runId,
  })

  const resolve = useMutation({
    mutationFn: ({ decision, choice }: { decision: Decision; choice: string }) => postJSON(`/api/v1/runs/${runId}/decisions/${decision.id}/resolve`, { choice, note: 'Resolved from Argora Web Decision Center' }),
    onSuccess: () => { void qc.invalidateQueries(); toast.success(t('decisions.toast.resolved', '\u51b3\u7b56\u5df2\u89e3\u51b3')) },
    onError: (err) => toast.error(err.message),
  })

  const { pending, resolved } = useMemo(() => {
    const decisions = summary.data?.decisions ?? []
    return {
      pending: decisions.filter((d) => d.status === 'pending'),
      resolved: decisions.filter((d) => d.status === 'resolved'),
    }
  }, [summary.data?.decisions])

  const choose = (decision: Decision, choice: string) => {
    const run = () => resolve.mutate({ decision, choice })
    if (dangerousChoices.has(choice)) {
      modal.confirm({
        title: t('decisions.confirmTitle', '\u5c06 {id} \u89e3\u51b3\u4e3a {choice}\uff1f', { id: decision.id, choice }),
        icon: <ExclamationCircleOutlined />,
        content: decision.impact_by_choice?.[choice] || decision.after_choice_behavior || decision.reason,
        okButtonProps: { danger: choice === 'submit' || choice === 'cancel' },
        onOk: run,
      })
      return
    }
    run()
  }

  if (summary.isLoading) return <Flex justify="center" style={{ padding: 80 }}><Spin size="large" /></Flex>
  if (summary.isError) return <Result status="error" title={t('decisions.error.load', '\u51b3\u7b56\u52a0\u8f7d\u5931\u8d25')} subTitle={summary.error?.message} />

  return (
    <Flex vertical gap={16} style={{ paddingTop: 8 }}>
      {modalCtx}
      <PageHeader
        title={t('decisions.title', '\u51b3\u7b56\u4e2d\u5fc3')}
        subtitle={`Run ${runId}`}
        extra={
          <Space>
            <Button icon={<ReloadOutlined />} onClick={() => qc.invalidateQueries({ queryKey: ['decision-summary', runId] })}>{t('common.refresh', '\u5237\u65b0')}</Button>
            <Button onClick={() => navigate(`/runs/${runId}`)}>{t('decisions.backOverview', '\u8fd4\u56de\u6982\u89c8')}</Button>
          </Space>
        }
      />

      <Card size="small">
        <Flex gap={8} wrap align="center">
          <Tag color={pending.length ? 'warning' : 'success'} style={{ cursor: 'default' }}>{pending.length} {t('common.pending', '\u5f85\u5904\u7406')}</Tag>
          <Tag style={{ cursor: 'default' }}>{resolved.length} {t('common.resolved', '\u5df2\u89e3\u51b3')}</Tag>
          <Tag style={{ cursor: 'default' }}>{summary.data?.total ?? 0} {t('common.total', '\u603b\u6570')}</Tag>
          {summary.data?.recommended && <Tag color="processing">{t('decisions.recommended', '\u63a8\u8350')}: {summary.data.recommended.recommended_choice || summary.data.recommended.id}</Tag>}
          {pending.length === 0 && resolved.length > 0 && (
            <Tag color="success">{t('decisions.allResolved', '\u6240\u6709\u51b3\u7b56\u5df2\u89e3\u51b3')}</Tag>
          )}
        </Flex>
      </Card>

      <DecisionSection title={t('decisions.pendingTitle', '\u5f85\u5904\u7406\u51b3\u7b56')} decisions={pending} onChoose={choose} resolving={resolve.isPending} empty={
        <Flex vertical align="center" gap={12}>
          <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description={t('decisions.noPending', '\u6ca1\u6709\u5f85\u5904\u7406\u7684 owner \u51b3\u7b56\u3002')} />
          {resolved.length > 0 && (
            <Text type="secondary">{t('decisions.readyNext', '\u6240\u6709\u51b3\u7b56\u90fd\u5df2\u89e3\u51b3\uff0c\u53ef\u4ee5\u7ee7\u7eed\u4e0b\u4e00\u6b65\u3002')}</Text>
          )}
        </Flex>
      } />
      <DecisionSection title={t('decisions.resolvedTitle', '\u5df2\u89e3\u51b3\u51b3\u7b56')} decisions={resolved} onChoose={choose} resolving={resolve.isPending} empty={t('decisions.noResolved', '\u8fd8\u6ca1\u6709\u5df2\u89e3\u51b3\u51b3\u7b56\u3002')} readonly />
    </Flex>
  )
}

function DecisionSection({ title, decisions, onChoose, resolving, empty, readonly }: { title: string; decisions: Decision[]; onChoose: (decision: Decision, choice: string) => void; resolving: boolean; empty: React.ReactNode; readonly?: boolean }) {
  return (
    <Card size="small" title={title}>
      {!decisions.length ? (typeof empty === 'string' ? <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description={empty} /> : empty) : (
        <Flex vertical gap={12}>
          {decisions.map((decision) => (
            <DecisionCard key={decision.id} decision={decision} onChoose={onChoose} resolving={resolving} readonly={readonly} />
          ))}
        </Flex>
      )}
    </Card>
  )
}

function DecisionCard({ decision, onChoose, resolving, readonly }: { decision: Decision; onChoose: (decision: Decision, choice: string) => void; resolving: boolean; readonly?: boolean }) {
  const { token } = theme.useToken()
  const { t } = useLanguage()
  const [changingResolution, setChangingResolution] = useState(false)
  const showChoices = !readonly || changingResolution
  return (
    <Card size="small" style={{ borderColor: decision.blocks_run ? token.colorWarning : undefined }}>
      <Flex vertical gap={10}>
        <Flex justify="space-between" align="flex-start" gap={12} wrap="wrap">
          <Flex vertical gap={2} style={{ minWidth: 0 }}>
            <Text strong>{decision.title || decision.id}</Text>
            <Text code style={{ fontSize: 12, wordBreak: 'break-all' }}>{decision.id}</Text>
          </Flex>
          <Space wrap>
            <Tag>{decision.type}</Tag>
            <Tag color={decision.status === 'pending' ? 'warning' : 'success'}>{t(`status.${decision.status}`, decision.status)}</Tag>
            {decision.blocks_run && <Tag color="error">{t('decisions.blocksRun', '\u963b\u585e run')}</Tag>}
          </Space>
        </Flex>
        <Paragraph type="secondary" style={{ margin: 0 }}>{decision.reason}</Paragraph>
        <Flex gap={8} wrap>
          {decision.recommended_choice && <Tag color="processing">{t('decisions.recommended', '\u63a8\u8350')}: {decision.recommended_choice}</Tag>}
          {typeof decision.confidence === 'number' && <Tag>{t('decisions.confidence', '\u4fe1\u5fc3')} {(decision.confidence * 100).toFixed(0)}%</Tag>}
          {decision.created_by && <Tag>{t('decisions.createdBy', '\u6765\u6e90')} {decision.created_by}</Tag>}
          {decision.resolved_choice && (
            <Tag color="success">{t('common.resolved', '\u5df2\u89e3\u51b3')}: {decision.resolved_choice}</Tag>
          )}
        </Flex>
        {decision.resolution_note && (
          <Flex vertical gap={2}>
            <Text type="secondary">{t('decisions.resolutionNote', '\u89e3\u51b3\u8bf4\u660e')}:</Text>
            <Text style={{ fontSize: 13 }}>{decision.resolution_note}</Text>
          </Flex>
        )}
        {decision.resolved_at && (
          <Text type="secondary" style={{ fontSize: 11 }}>{t('decisions.resolvedAt', '\u89e3\u51b3\u65f6\u95f4')}: {new Date(decision.resolved_at).toLocaleString()}</Text>
        )}
        {decision.impact && <Text>{decision.impact}</Text>}
        {decision.after_choice_behavior && <Text type="secondary">{decision.after_choice_behavior}</Text>}
        {!!decision.evidence_artifacts?.length && (
          <Flex vertical gap={2}>
            <Text type="secondary">{t('common.evidence', '\u8bc1\u636e')}</Text>
            {decision.evidence_artifacts.map((path, index) => <HostedPath key={`${path}-${index}`} value={path} />)}
          </Flex>
        )}
        {readonly && !changingResolution && (
          <Button size="small" onClick={() => setChangingResolution(true)} style={{ alignSelf: 'flex-start' }}>
            {t('decisions.changeResolution', '\u66f4\u6539\u51b3\u7b56')}
          </Button>
        )}
        {showChoices && (
          <Space wrap>
            {(decision.choices ?? []).length === 0 && (
              <Text type="secondary">{t('decisions.noChoices', '\u6ca1\u6709\u53ef\u7528\u9009\u9879\u3002')}</Text>
            )}
            {(decision.choices ?? []).map((choice) => {
              const isCurrent = decision.status === 'resolved' && choice.id === decision.resolved_choice
              return (
                <Button
                  key={choice.id}
                  type={choice.id === decision.recommended_choice && !isCurrent ? 'primary' : 'default'}
                  danger={choice.id === 'submit' || choice.id === 'cancel'}
                  loading={resolving}
                  onClick={() => onChoose(decision, choice.id)}
                  icon={choice.id === decision.recommended_choice && !isCurrent ? <CheckCircleOutlined /> : undefined}
                >
                  {t(`choice.${choice.id}`, choice.label || choice.id)}
                </Button>
              )
            })}
            {changingResolution && <Button size="small" onClick={() => setChangingResolution(false)}>{t('common.cancel', '\u53d6\u6d88')}</Button>}
          </Space>
        )}
      </Flex>
    </Card>
  )
}
