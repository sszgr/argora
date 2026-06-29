import { useNavigate, useParams } from 'react-router-dom'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Button, Card, Descriptions, Flex, Modal, Result, Spin, Typography, theme } from 'antd'
import { ArrowLeftOutlined, BranchesOutlined, CheckCircleOutlined, ExclamationCircleOutlined } from '@ant-design/icons'
import { DecisionSummaryResponse, getJSON, postJSON, SubmitReadinessResponse } from '../../api'
import { useToast } from '../components'
import { useLanguage } from '../LanguageContext'
import { PageHeader } from '../shared/PageHeader'
import { refresh } from '../utils'

const { Text, Paragraph } = Typography

export function RunSubmitPage() {
  const { runId = '' } = useParams()
  const navigate = useNavigate()
  const qc = useQueryClient()
  const toast = useToast()
  const [modal, modalCtx] = Modal.useModal()
  const { token } = theme.useToken()
  const { t } = useLanguage()

  const readiness = useQuery({ queryKey: ['submit-readiness', runId], queryFn: () => getJSON<SubmitReadinessResponse>(`/api/v1/runs/${runId}/submit/readiness`), enabled: !!runId, refetchInterval: refresh })
  const decisions = useQuery({ queryKey: ['decision-summary', runId], queryFn: () => getJSON<DecisionSummaryResponse>(`/api/v1/runs/${runId}/decisions/summary`), enabled: !!runId })

  const submit = useMutation({
    mutationFn: () => postJSON(`/api/v1/runs/${runId}/submit`),
    onSuccess: () => { void qc.invalidateQueries(); toast.success(t('submit.toast.completed', '\u63d0\u4ea4\u5df2\u5b8c\u6210\uff0cfinal \u5206\u652f\u5df2\u5408\u5e76\u5230\u5f53\u524d\u5206\u652f\u3002')) },
    onError: (err) => toast.error(err.message),
  })

  const rd = readiness.data
  const ready = rd?.ready === true
  const finalChoice = decisions.data?.decisions?.find((d) => d.id === 'final-submit')?.resolved_choice

  const handleSubmit = () => {
    modal.confirm({
      title: t('submit.confirmTitle', '\u63d0\u4ea4 Final \u5206\u652f\uff1f'),
      icon: <ExclamationCircleOutlined />,
      content: t('submit.confirmContent', '\u8fd9\u4f1a\u5c06 {branch} \u5408\u5e76\u5230\u5f53\u524d\u5206\u652f\u3002\u8bf7\u786e\u8ba4\u5df2\u5ba1\u9605\u6700\u7ec8\u62a5\u544a\u3002\u6b64\u64cd\u4f5c\u4e0d\u53ef\u64a4\u9500\u3002', { branch: rd?.final_branch || 'final branch' }),
      okButtonProps: { danger: true },
      okText: t('nav.submit', '\u63d0\u4ea4'),
      onOk: () => submit.mutate(),
    })
  }

  if (readiness.isLoading || decisions.isLoading) return <Flex justify="center" style={{ padding: 80 }}><Spin size="large" /></Flex>
  if (readiness.isError) return <Result status="error" title={t('submit.error.readiness', '\u63d0\u4ea4\u5c31\u7eea\u68c0\u67e5\u5931\u8d25')} subTitle={readiness.error?.message} />

  return (
    <Flex vertical gap={16} style={{ paddingTop: 8 }}>
      {modalCtx}
      <PageHeader
        title={t('nav.submit', '\u63d0\u4ea4')}
        subtitle={`Run ${runId} - ${t('submit.subtitle', '\u5c06 final \u5206\u652f\u5408\u5e76\u5230\u5f53\u524d\u5206\u652f')}`}
        extra={
          <Button onClick={() => navigate(`/runs/${runId}/final-acceptance`)} icon={<ArrowLeftOutlined />}>
            {t('submit.backAcceptance', '\u8fd4\u56de\u9a8c\u6536')}
          </Button>
        }
      />

      <Card
        size="small"
        title={t('submit.mergeDetails', '\u5408\u5e76\u8be6\u60c5')}
        extra={<Button size="small" onClick={() => navigate(`/runs/${runId}/inspect`)}>{t('submit.viewReport', '\u67e5\u770b\u62a5\u544a')}</Button>}
      >
        <Descriptions column={1} size="small" colon={false}>
          <Descriptions.Item label={t('submit.finalBranch', 'Final \u5206\u652f')}>
            <Text code style={{ wordBreak: 'break-all' }}>{rd?.final_branch || t('common.unknown', '\u672a\u77e5')}</Text>
          </Descriptions.Item>
          <Descriptions.Item label={t('health.runStatus', 'Run \u72b6\u6001')}>{rd?.run_status || t('common.unknown', '\u672a\u77e5')}</Descriptions.Item>
          <Descriptions.Item label={t('overview.integration', '\u96c6\u6210')}>{rd?.integration || t('common.unknown', '\u672a\u77e5')}</Descriptions.Item>
          <Descriptions.Item label={t('overview.decisions', '\u51b3\u7b56')}>{finalChoice || t('submit.unresolved', '\u672a\u89e3\u51b3')}</Descriptions.Item>
          <Descriptions.Item label="Worktree">{rd?.worktree_clean ? t('status.clean', '\u5e72\u51c0') : t('status.dirty', '\u6709\u672a\u63d0\u4ea4\u53d8\u66f4')}</Descriptions.Item>
        </Descriptions>
      </Card>

      <Card size="small" style={{ textAlign: 'center' }}>
        <Flex vertical gap={16} align="center">
          {ready ? (
            <CheckCircleOutlined style={{ color: token.colorSuccess, fontSize: 40 }} />
          ) : (
            <ExclamationCircleOutlined style={{ color: token.colorWarning, fontSize: 40 }} />
          )}
          <Flex vertical gap={4}>
            <Text strong style={{ fontSize: 16 }}>
              {ready ? t('submit.readyTitle', '\u5df2\u51c6\u5907\u597d\u63d0\u4ea4') : t('submit.notReadyTitle', '\u672a\u5c31\u7eea\uff0c\u95e8\u7981\u672a\u901a\u8fc7')}
            </Text>
            <Paragraph type="secondary" style={{ margin: 0 }}>
              {ready
                ? t('submit.readyDescription', '\u5c06 {branch} \u5408\u5e76\u5230\u5f53\u524d\u5206\u652f\u3002', { branch: rd?.final_branch || 'final branch' })
                : t('submit.notReadyDescription', '\u8bf7\u8fd4\u56de\u6700\u7ec8\u9a8c\u6536\u9875\u5904\u7406\u5269\u4f59\u95e8\u7981\u3002')}
            </Paragraph>
          </Flex>
          {ready ? (
            <Button type="primary" danger size="large" onClick={handleSubmit} loading={submit.isPending} icon={<BranchesOutlined />}>
              {t('submit.submitFinalBranch', '\u63d0\u4ea4 Final \u5206\u652f')}
            </Button>
          ) : (
            <Button type="primary" onClick={() => navigate(`/runs/${runId}/final-acceptance`)}>
              {t('submit.goAcceptance', '\u524d\u5f80\u6700\u7ec8\u9a8c\u6536')}
            </Button>
          )}
        </Flex>
      </Card>
    </Flex>
  )
}
