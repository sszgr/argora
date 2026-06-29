import { useParams } from 'react-router-dom'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Alert, Button, Card, Empty, Flex, Radio, Result, Space, Spin, Tag, Typography } from 'antd'
import { CheckCircleOutlined, ExperimentOutlined, EyeOutlined, ReloadOutlined } from '@ant-design/icons'
import { getJSON, postJSON } from '../../api'
import { useToast } from '../components'
import { PageHeader } from '../shared/PageHeader'
import { MarkdownBlock } from '../shared/MarkdownBlock'
import { HostedPath } from '../shared/HostedPath'
import { useLanguage } from '../LanguageContext'

const { Text } = Typography

type DesignResponse = {
  ok: boolean
  missing: boolean
  approved: boolean
  relevant: boolean
  path: string
  approved_path: string
  content: string
  profile?: DesignSelection
}

type DesignSelection = {
  profile_id?: string
  name?: string
  path?: string
  selected_at?: string
}

type DesignProfile = {
  id: string
  name: string
  summary: string
  tags?: string[]
  recommended_for?: string[]
  risk_notes?: string[]
  builtin: boolean
}

type DesignProfilesResponse = {
  ok: boolean
  profiles: DesignProfile[]
}

export function RunDesignPage() {
  const { runId = '' } = useParams()
  const qc = useQueryClient()
  const toast = useToast()
  const { t } = useLanguage()

  const design = useQuery({
    queryKey: ['design', runId],
    queryFn: () => getJSON<DesignResponse>(`/api/v1/runs/${runId}/design`),
    enabled: !!runId,
  })

  const profiles = useQuery({
    queryKey: ['design-profiles'],
    queryFn: () => getJSON<DesignProfilesResponse>('/api/v1/design/profiles'),
  })

  const selectProfile = useMutation({
    mutationFn: (profile_id: string) => postJSON(`/api/v1/runs/${runId}/design/profile`, { profile_id }),
    onSuccess: () => { void qc.invalidateQueries(); toast.success(t('design.toast.profileSelected', 'Design profile selected')) },
    onError: (err) => toast.error(err.message),
  })

  const generate = useMutation({
    mutationFn: () => postJSON(`/api/v1/runs/${runId}/design/generate`),
    onSuccess: () => { void qc.invalidateQueries(); toast.success(t('design.toast.generate', '\u8bbe\u8ba1 brief \u5df2\u751f\u6210')) },
    onError: (err) => toast.error(err.message),
  })

  const approve = useMutation({
    mutationFn: () => postJSON(`/api/v1/runs/${runId}/design/approve`),
    onSuccess: () => { void qc.invalidateQueries(); toast.success(t('design.toast.approved', '\u8bbe\u8ba1 brief \u5df2\u6279\u51c6')) },
    onError: (err) => toast.error(err.message),
  })

  if (design.isLoading) return <Flex justify="center" style={{ padding: 80 }}><Spin size="large" /></Flex>
  if (design.isError) return <Result status="error" title={t('design.error.load', '\u8bbe\u8ba1 brief \u52a0\u8f7d\u5931\u8d25')} subTitle={design.error?.message} />

  const data = design.data

  return (
    <Flex vertical gap={16} style={{ paddingTop: 8 }}>
      <PageHeader
        title={t('design.title', '\u8bbe\u8ba1')}
        subtitle={`Run ${runId}`}
        extra={
          <Space>
            <Button onClick={() => generate.mutate()} loading={generate.isPending} icon={<ReloadOutlined />}>
              {data?.missing ? t('design.generateBrief', '\u751f\u6210 Brief') : t('common.regenerate', '\u91cd\u65b0\u751f\u6210')}
            </Button>
            <Button type="primary" disabled={data?.missing || data?.approved} onClick={() => approve.mutate()} loading={approve.isPending} icon={<CheckCircleOutlined />}>
              {data?.approved ? t('common.approved', '\u5df2\u6279\u51c6') : t('common.approve', '\u6279\u51c6')}
            </Button>
          </Space>
        }
      />

      {!data?.relevant && (
        <Alert
          type="info"
          showIcon
          icon={<ExperimentOutlined />}
          message={t('design.notRequiredTitle', '\u8bbe\u8ba1\u53ef\u80fd\u4e0d\u662f\u5fc5\u9700')}
          description={t('design.notRequiredDescription', 'Argora \u6ca1\u6709\u5728\u5f53\u524d\u4ea7\u7269\u4e2d\u68c0\u6d4b\u5230\u660e\u786e\u7684 UI\u3001UX\u3001\u524d\u7aef\u3001\u4eea\u8868\u76d8\u3001\u9875\u9762\u3001\u8868\u5355\u6216\u6e38\u620f\u8303\u56f4\u3002\u53ea\u6709\u5f53 owner \u9700\u8981\u660e\u786e\u4f53\u9a8c\u65b9\u5411\u65f6\u624d\u9700\u8981\u751f\u6210\u8bbe\u8ba1 brief\u3002')}
        />
      )}

      <Card size="small" title={t('design.profileTitle', 'Design Profile')} extra={data?.profile?.profile_id ? <Tag color="blue">{data.profile.profile_id}</Tag> : <Tag>{t('common.optional', 'Optional')}</Tag>}>
        {profiles.isLoading ? (
          <Spin />
        ) : profiles.isError ? (
          <Alert type="error" showIcon message={profiles.error?.message || t('design.profileLoadFailed', 'Design profiles could not be loaded.')} />
        ) : (
          <Flex vertical gap={12}>
            <Radio.Group
              value={data?.profile?.profile_id}
              onChange={(event) => selectProfile.mutate(event.target.value)}
              disabled={selectProfile.isPending}
              style={{ width: '100%' }}
            >
              <Flex vertical gap={10}>
                {(profiles.data?.profiles ?? []).map((profile) => (
                  <Radio.Button key={profile.id} value={profile.id} style={{ width: '100%', height: 'auto', padding: 0, borderRadius: 6 }}>
                    <Flex vertical gap={4} style={{ padding: 12 }}>
                      <Flex gap={8} align="center" wrap="wrap">
                        <Text strong>{profile.name}</Text>
                        <Tag>{profile.builtin ? t('design.builtin', 'Built-in') : t('design.projectProfile', 'Project')}</Tag>
                        {profile.tags?.slice(0, 3).map((tag) => <Tag key={tag}>{tag}</Tag>)}
                      </Flex>
                      <Text type="secondary">{profile.summary}</Text>
                    </Flex>
                  </Radio.Button>
                ))}
              </Flex>
            </Radio.Group>
            {data?.profile?.profile_id && (
              <Flex vertical gap={8}>
                <Space wrap>
                  <Button icon={<EyeOutlined />} href={`/api/v1/runs/${runId}/design/preview`} target="_blank">
                    {t('design.openPreview', 'Open Preview')}
                  </Button>
                  <Text type="secondary">{t('design.profileArtifact', 'Profile Artifact')}: <HostedPath value={data.profile.path} /></Text>
                </Space>
                <iframe
                  key={data.profile.profile_id}
                  title={t('design.previewTitle', 'Design profile preview')}
                  src={`/api/v1/runs/${runId}/design/preview?profile=${encodeURIComponent(data.profile.profile_id)}`}
                  style={{ width: '100%', minHeight: 360, border: '1px solid #d9d9d9', borderRadius: 8, background: '#fff' }}
                />
              </Flex>
            )}
          </Flex>
        )}
      </Card>

      <Card size="small" title={t('design.experienceDirection', '\u4f53\u9a8c\u65b9\u5411')} extra={<Tag color={data?.approved ? 'success' : 'default'}>{data?.approved ? t('status.approved', '\u5df2\u6279\u51c6') : t('status.draft', '\u8349\u7a3f')}</Tag>}>
        {data?.missing ? (
          <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description={t('design.empty', '\u8fd8\u6ca1\u6709\u8bbe\u8ba1 brief\u3002')} />
        ) : (
          <Flex vertical gap={10}>
            <Text type="secondary">{t('design.briefArtifact', 'Brief \u4ea7\u7269')}: <HostedPath value={data?.path} /></Text>
            <MarkdownBlock content={data?.content || ''} />
          </Flex>
        )}
      </Card>
    </Flex>
  )
}
