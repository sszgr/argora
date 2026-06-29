import { useMemo } from 'react'
import { useLocation, useNavigate, useParams } from 'react-router-dom'
import { Alert, Flex, Segmented, Typography } from 'antd'
import { PreviewPanel } from '../PreviewPanel'
import { PageHeader } from '../shared/PageHeader'
import { useLanguage } from '../LanguageContext'

const { Text } = Typography

const roots = [
  { label: 'Integration', value: 'integration' },
  { label: 'Final', value: 'final' },
]

export function RunPreviewPage() {
  const { runId = '' } = useParams()
  const location = useLocation()
  const navigate = useNavigate()
  const { t } = useLanguage()
  const params = new URLSearchParams(location.search)
  const root = params.get('root') || 'integration'
  const options = useMemo(() => roots.map((item) => ({ ...item, label: t(`preview.root.${item.value}`, item.label) })), [t])

  if (!runId) {
    return <Alert type="error" showIcon message={t('preview.missingRun', 'Run is missing.')} />
  }

  return (
    <Flex vertical gap={16}>
      <PageHeader
        title={t('preview.workspaceTitle', 'Preview Workspace')}
        subtitle={t('preview.workspaceSubtitle', 'Review the latest product state and turn owner feedback into durable Argora work.')}
        extra={(
          <Flex align="center" gap={10} wrap>
            <Text type="secondary">{t('preview.viewing', 'Viewing')}</Text>
            <Segmented
              value={root}
              options={options}
              onChange={(value) => {
                const next = new URLSearchParams(location.search)
                next.set('root', String(value))
                navigate(`${location.pathname}?${next.toString()}`, { replace: true })
              }}
            />
          </Flex>
        )}
      />
      <PreviewPanel runId={runId} root={root} workspace />
    </Flex>
  )
}
