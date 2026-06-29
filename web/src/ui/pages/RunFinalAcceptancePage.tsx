import { useParams, useNavigate } from 'react-router-dom'
import { useQuery } from '@tanstack/react-query'
import { Alert, Button, Card, Descriptions, Flex, Space, Spin, Tag, Typography, theme } from 'antd'
import { ArrowRightOutlined, CheckCircleOutlined, CloseCircleOutlined } from '@ant-design/icons'
import { DecisionSummaryResponse, getJSON, ReleaseReadinessResponse, SubmitReadinessResponse } from '../../api'
import { PageHeader } from '../shared/PageHeader'
import { refresh } from '../utils'
import { useLanguage } from '../LanguageContext'

const { Text, Paragraph } = Typography

interface GateItem {
  key: string; label: string; pass: boolean; detail: string
  action?: { label: string; to: string }
}

function buildGates(rd: SubmitReadinessResponse | undefined, finalSubmitDecision: { status: string; resolved_choice?: string } | undefined, t: (key: string, fallback: string, vars?: Record<string, string>) => string): GateItem[] {
  if (!rd) return []
  return [
    {
      key: 'run-status', label: t('final.gate.runCompleted', 'Run \u5df2\u5b8c\u6210'),
      pass: rd.run_status === 'completed',
      detail: rd.run_status ? `${t('common.status', '\u72b6\u6001')}: ${rd.run_status}` : t('common.unknown', '\u672a\u77e5'),
      action: !rd.run_status || rd.run_status !== 'completed' ? { label: t('final.openOverview', '\u6253\u5f00\u6982\u89c8'), to: 'overview' } : undefined,
    },
    {
      key: 'integration', label: t('final.gate.integrationReady', '\u96c6\u6210\u5df2\u5c31\u7eea'),
      pass: rd.integration === 'ready',
      detail: rd.integration ? `${t('common.status', '\u72b6\u6001')}: ${rd.integration}` : t('final.integrationMissing', '\u96c6\u6210\u62a5\u544a\u7f3a\u5931'),
      action: rd.integration !== 'ready' ? { label: t('final.openOverview', '\u6253\u5f00\u6982\u89c8'), to: 'overview' } : undefined,
    },
    {
      key: 'final-branch', label: t('final.gate.finalBranch', 'Final \u5206\u652f\u5df2\u5b58\u5728'),
      pass: rd.branch_exists === true,
      detail: rd.final_branch ? rd.final_branch : t('final.noFinalBranch', '\u6ca1\u6709 final \u5206\u652f'),
      action: !rd.branch_exists ? { label: t('final.openOverview', '\u6253\u5f00\u6982\u89c8'), to: 'overview' } : undefined,
    },
    {
      key: 'decision', label: t('final.gate.submitDecision', 'final-submit \u51b3\u7b56\u5df2\u89e3\u51b3\u4e3a submit'),
      pass: finalSubmitDecision?.status === 'resolved' && finalSubmitDecision?.resolved_choice === 'submit',
      detail: finalSubmitDecision
        ? finalSubmitDecision.status === 'resolved' && finalSubmitDecision.resolved_choice !== 'submit'
          ? t('final.decisionWrongChoice', '\u5df2\u89e3\u51b3\u4e3a "{choice}"\uff0c\u9700\u8981 "submit"\u3002', { choice: finalSubmitDecision.resolved_choice || '' })
          : `${t('final.choice', '\u9009\u62e9')}: ${finalSubmitDecision.resolved_choice || 'none'}`
        : t('final.noDecision', '\u6ca1\u627e\u5230\u51b3\u7b56'),
      action: { label: t('final.resolveDecisions', '\u5230\u51b3\u7b56\u9875\u5904\u7406'), to: 'decisions' },
    },
    {
      key: 'worktree', label: t('final.gate.worktreeClean', 'Worktree \u5e72\u51c0'),
      pass: rd.worktree_clean === true,
      detail: rd.worktree_clean ? t('final.noUncommitted', '\u6ca1\u6709\u672a\u63d0\u4ea4\u53d8\u66f4') : t('final.hasUncommitted', '\u5b58\u5728\u672a\u63d0\u4ea4\u53d8\u66f4'),
    },
  ]
}

export function RunFinalAcceptancePage() {
  const { runId = '' } = useParams()
  const navigate = useNavigate()
  const { token } = theme.useToken()
  const { t } = useLanguage()

  const readiness = useQuery({ queryKey: ['submit-readiness', runId], queryFn: () => getJSON<SubmitReadinessResponse>(`/api/v1/runs/${runId}/submit/readiness`), enabled: !!runId, refetchInterval: refresh })
  const release = useQuery({ queryKey: ['release-readiness', runId], queryFn: () => getJSON<ReleaseReadinessResponse>(`/api/v1/runs/${runId}/release/readiness`), enabled: !!runId, refetchInterval: refresh })
  const decisions = useQuery({ queryKey: ['decision-summary', runId], queryFn: () => getJSON<DecisionSummaryResponse>(`/api/v1/runs/${runId}/decisions/summary`), enabled: !!runId })

  if (readiness.isLoading || decisions.isLoading || release.isLoading) return <Flex justify="center" style={{ padding: 80 }}><Spin size="large" /></Flex>

  const rd = readiness.data
  const rr = release.data
  const finalSubmitDecision = decisions.data?.decisions?.find((d) => d.id === 'final-submit')
  const gates = buildGates(rd, finalSubmitDecision, t)
  const allPass = gates.every((g) => g.pass)
  const passedCount = gates.filter((g) => g.pass).length
  const submitted = !!rr?.submitted_commit

  return (
    <Flex vertical gap={16} style={{ paddingTop: 8 }}>
      <PageHeader
        title={t('final.title', '\u6700\u7ec8\u9a8c\u6536')}
        subtitle={`Run ${runId} - ${t('final.subtitle', '\u672c\u5730 submit \u524d\u786e\u8ba4\u6240\u6709\u95e8\u7981')}`}
        extra={
          <Space wrap>
            <Button onClick={() => navigate(`/runs/${runId}/inspect`)}>{t('final.inspectEvidence', '\u68c0\u67e5\u8bc1\u636e')}</Button>
            <Button onClick={() => navigate(`/runs/${runId}/decisions`)}>{t('overview.decisions', '\u51b3\u7b56')}</Button>
            <Button onClick={() => { void navigate(0) }}>{t('common.refresh', '\u5237\u65b0')}</Button>
          </Space>
        }
      />

      {submitted && (
        <Alert
          type="success"
          showIcon
          message={t('final.submittedLocal', '\u5df2\u672c\u5730\u63d0\u4ea4\u5230 {branch}', { branch: rr?.submitted_to_branch || t('final.currentBranch', '\u5f53\u524d\u5206\u652f') })}
          description={t('final.submittedDescription', 'Submit commit {commit}\u3002\u8fd9\u4e2a\u72b6\u6001\u4e0d\u4f1a\u81ea\u52a8 push\u3002', { commit: rr?.submitted_commit || '-' })}
        />
      )}

      <Card size="small" title={t('final.releaseReadiness', '\u53d1\u5e03\u5c31\u7eea')}>
        <Flex vertical gap={10}>
          <Descriptions column={{ xs: 1, sm: 3 }} size="small">
            <Descriptions.Item label={t('final.engineering', '\u5de5\u7a0b')}><Tag color={rr?.test_ready ? 'success' : 'warning'}>{rr?.test_ready ? t('final.testReady', '\u6d4b\u8bd5\u5c31\u7eea') : t('status.blocked', '\u5df2\u963b\u585e')}</Tag></Descriptions.Item>
            <Descriptions.Item label={t('final.staging', '\u9884\u53d1')}><Tag color={rr?.staging_ready ? 'success' : 'warning'}>{rr?.staging_ready ? t('common.ready', '\u5df2\u5c31\u7eea') : t('final.needsWork', '\u9700\u8981\u5904\u7406')}</Tag></Descriptions.Item>
            <Descriptions.Item label={t('final.production', '\u751f\u4ea7')}><Tag color={rr?.production_ready ? 'success' : 'warning'}>{rr?.production_ready ? t('common.ready', '\u5df2\u5c31\u7eea') : t('final.manualGates', '\u9700\u8981\u4eba\u5de5\u95e8\u7981')}</Tag></Descriptions.Item>
          </Descriptions>
          {rr?.external_gates?.length ? (
            <Flex vertical gap={6}>
              {rr.external_gates.map((gate) => (
                <Alert key={gate.id} type="warning" showIcon message={`${gate.label}: ${gate.status}`} description={gate.requirement} />
              ))}
            </Flex>
          ) : (
            <Text type="secondary">{t('final.noExternalGates', '\u5f53\u524d\u8bc1\u636e\u672a\u68c0\u6d4b\u5230\u5916\u90e8\u670d\u52a1\u95e8\u7981\u3002')}</Text>
          )}
        </Flex>
      </Card>

      <Card size="small" title={<span><CheckCircleOutlined /> {t('final.submitGates', '\u63d0\u4ea4\u95e8\u7981')} ({passedCount}/{gates.length})</span>}>
        <Flex vertical gap={8}>
          {gates.map((gate) => (
            <Flex
              key={gate.key}
              justify="space-between" align="center" gap={12}
              style={{
                padding: '12px 16px', borderRadius: token.borderRadius,
                background: gate.pass ? token.colorSuccessBg : token.colorErrorBg,
                border: `1px solid ${gate.pass ? token.colorSuccessBorder : token.colorErrorBorder}`,
              }}
            >
              <Flex align="center" gap={12}>
                {gate.pass
                  ? <CheckCircleOutlined style={{ color: token.colorSuccess, fontSize: 18 }} />
                  : <CloseCircleOutlined style={{ color: token.colorError, fontSize: 18 }} />
                }
                <Flex vertical gap={2}>
                  <Text strong={!gate.pass} delete={gate.pass} style={{ fontSize: 15 }}>{gate.label}</Text>
                  <Text type="secondary" style={{ fontSize: 13 }}>{gate.detail}</Text>
                </Flex>
              </Flex>
              {!gate.pass && gate.action && (
                <Button
                  type="primary" size="small"
                  onClick={() => {
                    if (gate.action!.to === 'overview') navigate(`/runs/${runId}`)
                    else navigate(`/runs/${runId}/${gate.action!.to}`)
                  }}
                >
                  {gate.action.label}
                </Button>
              )}
            </Flex>
          ))}
        </Flex>
      </Card>

      <Card size="small" style={{ textAlign: 'center' }}>
        <Flex vertical gap={12} align="center">
          {allPass ? (
            <>
              <CheckCircleOutlined style={{ color: token.colorSuccess, fontSize: 32 }} />
              {submitted ? (
                <>
                  <Paragraph style={{ margin: 0 }}>{t('final.alreadySubmitted', '\u6700\u7ec8\u4ea7\u7269\u5df2\u672c\u5730 submit\u3002\u8fd9\u4e2a\u5b8c\u6210\u72b6\u6001\u4e3a\u53ea\u8bfb\u3002')}</Paragraph>
                  <Button size="large" onClick={() => navigate(`/runs/${runId}/inspect`)}>{t('final.inspectSubmitted', '\u68c0\u67e5\u5df2\u63d0\u4ea4\u8bc1\u636e')}</Button>
                </>
              ) : (
                <>
                  <Paragraph style={{ margin: 0 }}>{t('final.allPassed', '\u6240\u6709\u95e8\u7981\u5df2\u901a\u8fc7\uff0c\u53ef\u4ee5\u672c\u5730 submit\u3002')}</Paragraph>
                  <Button type="primary" size="large" icon={<ArrowRightOutlined />} onClick={() => navigate(`/runs/${runId}/submit`)}>
                    {t('final.proceedSubmit', '\u524d\u5f80\u63d0\u4ea4')}
                  </Button>
                </>
              )}
            </>
          ) : (
            <>
              <CloseCircleOutlined style={{ color: token.colorError, fontSize: 32 }} />
              <Paragraph type="secondary" style={{ margin: 0 }}>
                {t('final.gatesFailing', '\u8fd8\u6709 {count} \u4e2a\u95e8\u7981\u672a\u901a\u8fc7\u3002\u8bf7\u5148\u5728\u4e0a\u65b9\u5904\u7406\uff0c\u7136\u540e\u7ee7\u7eed\u3002', { count: String(gates.length - passedCount) })}
              </Paragraph>
              <Button disabled size="large" icon={<ArrowRightOutlined />}>{t('final.proceedSubmit', '\u524d\u5f80\u63d0\u4ea4')}</Button>
            </>
          )}
        </Flex>
      </Card>

      <Text type="secondary" style={{ textAlign: 'center', fontSize: 12 }}>
        {t('final.artifactsHintPrefix', '\u8be6\u7ec6\u4ea7\u7269\uff08diff\u3001\u6587\u4ef6\u3001\u62a5\u544a\uff09\u53ef\u5728')} <a onClick={() => navigate(`/runs/${runId}/inspect`)}>{t('nav.inspect', '\u68c0\u67e5')}</a> {t('final.artifactsHintSuffix', '\u9875\u67e5\u770b\u3002')}
      </Text>
    </Flex>
  )
}
