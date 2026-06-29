import { useMemo, useState } from 'react'
import { useNavigate, useParams } from 'react-router-dom'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { BulbOutlined, CheckCircleOutlined, FileTextOutlined, ReloadOutlined } from '@ant-design/icons'
import { Alert, Button, Card, Checkbox, Empty, Flex, Input, Radio, Result, Spin, Tag, Typography } from 'antd'
import { getJSON, IntakeAnswer, IntakeResponse, Job, postJSON } from '../../api'
import { useToast } from '../components'
import { refresh } from '../utils'
import { useLanguage } from '../LanguageContext'

const { Paragraph, Text, Title } = Typography

export function RunIntakePage() {
  const { runId = '' } = useParams()
  const navigate = useNavigate()
  const qc = useQueryClient()
  const toast = useToast()
  const { t } = useLanguage()
  const [answers, setAnswers] = useState<Record<string, string | string[]>>({})

  const intake = useQuery({
    queryKey: ['run-intake', runId],
    enabled: !!runId,
    queryFn: () => getJSON<IntakeResponse>(`/api/v1/runs/${runId}/intake`),
    refetchInterval: refresh,
  })

  const activeJobs = useQuery({
    queryKey: ['jobs'],
    queryFn: () => getJSON<{ jobs: Job[] }>('/api/v1/jobs'),
    refetchInterval: refresh,
  })
  const activeIntakeJob = (activeJobs.data?.jobs ?? []).find((job) => job.run_id === runId && job.status === 'running' && job.type.includes('intake'))

  const questions = useMemo(() => intake.data?.intake?.questions ?? [], [intake.data?.intake?.questions])

  const readyToAnswer = useMemo(() => {
    if (!questions.length) return false
    return questions.every((q) => {
      const value = answerValue(q, answers)
      if (q.type === 'multi_select') return Array.isArray(value) && value.length > 0
      return typeof value === 'string' && value.trim().length > 0
    })
  }, [answers, questions])

  const generate = useMutation({
    mutationFn: () => postJSON<Job>(`/api/v1/runs/${runId}/intake/generate`),
    onSuccess: () => { void qc.invalidateQueries({ queryKey: ['jobs'] }); toast.success(t('intake.toast.generate', '\u65b9\u5411\u95ee\u9898\u751f\u6210\u5df2\u5f00\u59cb')) },
    onError: (err) => toast.error(err.message),
  })
  const submitAnswers = useMutation({
    mutationFn: () => postJSON(`/api/v1/runs/${runId}/intake/answer`, { answers: toPayload(questions, answers) }),
    onSuccess: () => { void qc.invalidateQueries({ queryKey: ['run-intake', runId] }); toast.success(t('intake.toast.confirmed', '\u65b9\u5411\u5df2\u786e\u8ba4')) },
    onError: (err) => toast.error(err.message),
  })
  const useDefaults = useMutation({
    mutationFn: () => postJSON(`/api/v1/runs/${runId}/intake/default`),
    onSuccess: () => { void qc.invalidateQueries({ queryKey: ['run-intake', runId] }); toast.success(t('intake.toast.defaults', '\u5df2\u8bb0\u5f55\u667a\u80fd\u9ed8\u8ba4\u5047\u8bbe')) },
    onError: (err) => toast.error(err.message),
  })
  const propose = useMutation({
    mutationFn: () => postJSON<Job>(`/api/v1/runs/${runId}/propose`),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ['jobs'] })
      toast.success(t('proposals.toast.generate', '\u65b9\u6848\u751f\u6210\u5df2\u5f00\u59cb'))
      navigate(`/runs/${runId}/proposals`)
    },
    onError: (err) => toast.error(err.message),
  })

  if (intake.isError) {
    return <Result status="error" title={t('intake.error.load', '\u65b9\u5411\u786e\u8ba4\u52a0\u8f7d\u5931\u8d25')} subTitle={intake.error?.message} extra={<Button onClick={() => intake.refetch()}>{t('common.retry', '\u91cd\u8bd5')}</Button>} />
  }

  const status = intake.data?.intake?.status ?? intake.data?.status ?? 'missing'
  const isReady = intake.data?.ready === true

  return (
    <Flex vertical gap={16} style={{ paddingTop: 8 }}>
      <Flex justify="space-between" align="center" gap={16} wrap>
        <Flex vertical gap={2} style={{ minWidth: 0 }}>
          <Title level={3} style={{ margin: 0 }}>{t('intake.title', '\u65b9\u5411\u786e\u8ba4')}</Title>
          <Text type="secondary">{t('intake.subtitle', 'Argora \u4f1a\u5148\u628a\u60f3\u6cd5\u95ee\u6e05\u695a\uff0c\u518d\u6295\u5165 agent \u65f6\u95f4\u751f\u6210\u65b9\u6848\u3002')}</Text>
        </Flex>
        <Flex gap={8} wrap align="center">
          <Tag
            color={isReady ? 'success' : status === 'draft' ? 'warning' : 'default'}
            style={{ lineHeight: '22px', height: 24, paddingInline: 8, margin: 0 }}
          >
            {t(`status.${status}`, status)}
          </Tag>
          <Button icon={<ReloadOutlined />} onClick={() => generate.mutate()} loading={generate.isPending || !!activeIntakeJob}>
            {t('common.regenerate', '\u91cd\u65b0\u751f\u6210')}
          </Button>
        </Flex>
      </Flex>

      {activeIntakeJob && <Alert type="info" showIcon message={t('intake.agentWorking', 'Product Agent \u6b63\u5728\u51c6\u5907\u65b9\u5411\u95ee\u9898\u3002')} description={activeIntakeJob.id} />}

      {intake.isLoading ? <Spin size="large" /> : intake.data?.missing ? (
        <Card>
          <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description={t('intake.empty', '\u8fd8\u6ca1\u6709\u65b9\u5411\u95ee\u9898\u3002')} />
          <Flex justify="center" style={{ marginTop: 16 }}>
            <Button type="primary" icon={<BulbOutlined />} onClick={() => generate.mutate()} loading={generate.isPending || !!activeIntakeJob}>
              {t('intake.sharpen', '\u68b3\u7406\u60f3\u6cd5')}
            </Button>
          </Flex>
        </Card>
      ) : (
        <>
          {isReady && (
            <Alert
              type={intake.data?.intake?.defaulted ? 'warning' : 'success'}
              showIcon
              message={intake.data?.intake?.defaulted ? t('intake.defaultsRecorded', '\u667a\u80fd\u9ed8\u8ba4\u5df2\u4f5c\u4e3a\u5047\u8bbe\u8bb0\u5f55\u3002') : t('intake.confirmed', 'Owner \u65b9\u5411\u5df2\u786e\u8ba4\u3002')}
              description={t('intake.readyHelp', '\u51c6\u5907\u597d\u6bd4\u8f83\u5b9e\u73b0\u65b9\u5411\u65f6\uff0c\u5c31\u53ef\u4ee5\u751f\u6210\u65b9\u6848\u3002')}
            />
          )}

          <Flex vertical gap={12}>
            {questions.map((q, index) => (
              <Card key={q.id} size="small" title={<Flex gap={8} align="center"><Tag>{index + 1}</Tag><span>{q.label}</span></Flex>}>
                <Flex vertical gap={12}>
                  {q.reason && <Paragraph type="secondary" style={{ margin: 0 }}>{q.reason}</Paragraph>}
                  {q.type === 'single_select' && (
                    <Radio.Group
                      value={answerValue(q, answers) as string}
                      onChange={(e) => setAnswers((prev) => ({ ...prev, [q.id]: e.target.value }))}
                    >
                      <Flex vertical gap={8}>
                        {(q.choices ?? []).map((choice) => (
                          <Radio key={choice.id} value={choice.id}>
                            <Text strong={choice.id === q.recommended_choice}>{choice.label}</Text>
                            {choice.description && <Text type="secondary"> - {choice.description}</Text>}
                          </Radio>
                        ))}
                      </Flex>
                    </Radio.Group>
                  )}
                  {q.type === 'multi_select' && (
                    <Checkbox.Group
                      value={(answerValue(q, answers) as string[]) ?? []}
                      onChange={(values) => setAnswers((prev) => ({ ...prev, [q.id]: values.map(String) }))}
                    >
                      <Flex vertical gap={8}>
                        {(q.choices ?? []).map((choice) => (
                          <Checkbox key={choice.id} value={choice.id}>
                            <Text strong={choice.id === q.recommended_choice}>{choice.label}</Text>
                            {choice.description && <Text type="secondary"> - {choice.description}</Text>}
                          </Checkbox>
                        ))}
                      </Flex>
                    </Checkbox.Group>
                  )}
                  {q.type === 'short_text' && (
                    <Input.TextArea
                      rows={3}
                      value={(answerValue(q, answers) as string) ?? ''}
                      onChange={(e) => setAnswers((prev) => ({ ...prev, [q.id]: e.target.value }))}
                      placeholder={t('intake.shortTextPlaceholder', '\u7b80\u8981\u63cf\u8ff0 owner \u5c42\u9762\u7684\u65b9\u5411...')}
                    />
                  )}
                </Flex>
              </Card>
            ))}
          </Flex>

          <Card size="small">
            <Flex justify="space-between" align="center" gap={12} wrap>
              <Flex vertical gap={2}>
                <Text strong>{t('intake.readyTitle', '\u51c6\u5907\u751f\u6210\u65b9\u6848\u4e86\u5417\uff1f')}</Text>
                <Text type="secondary">{t('intake.readyDescription', '\u53ef\u4ee5\u56de\u7b54\u95ee\u9898\uff0c\u4e5f\u53ef\u4ee5\u8ba9 Argora \u7528\u4fdd\u5b88\u5047\u8bbe\u7ee7\u7eed\u3002')}</Text>
              </Flex>
              <Flex gap={8} wrap>
                <Button onClick={() => useDefaults.mutate()} loading={useDefaults.isPending}>
                  {t('intake.useDefaults', '\u4f7f\u7528\u667a\u80fd\u9ed8\u8ba4')}
                </Button>
                <Button icon={<CheckCircleOutlined />} disabled={!readyToAnswer || isReady} onClick={() => submitAnswers.mutate()} loading={submitAnswers.isPending}>
                  {t('intake.confirmDirection', '\u786e\u8ba4\u65b9\u5411')}
                </Button>
                <Button type="primary" icon={<FileTextOutlined />} disabled={!isReady} onClick={() => propose.mutate()} loading={propose.isPending}>
                  {t('proposals.generate', '\u751f\u6210\u65b9\u6848')}
                </Button>
              </Flex>
            </Flex>
          </Card>
        </>
      )}
    </Flex>
  )
}

function answerValue(question: { id: string; type: string; recommended_choice?: string; choices?: Array<{ id: string }> }, answers: Record<string, string | string[]>): string | string[] {
  const current = answers[question.id]
  if (current !== undefined) return current
  if (question.type === 'multi_select') return question.recommended_choice ? [question.recommended_choice] : []
  if (question.type === 'single_select') return question.recommended_choice ?? question.choices?.[0]?.id ?? ''
  return ''
}

function toPayload(questions: Array<{ id: string; type: string; recommended_choice?: string; choices?: Array<{ id: string }> }>, values: Record<string, string | string[]>): IntakeAnswer[] {
  return questions.map((question) => {
    const question_id = question.id
    const value = answerValue(question, values)
    if (Array.isArray(value)) return { question_id, values: value }
    return { question_id, value }
  })
}
