import { useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { CheckCircleOutlined } from '@ant-design/icons'
import { Button, Card, Flex, Form, Input, Result, Row, Col, Select, Spin, Switch, Tag, Typography } from 'antd'
import { AgentCheckResponse, AgentConfigSaveResponse, ConfigResponse, getJSON, LanguageConfigSaveResponse, postJSON } from '../api'
import { useLanguage } from './LanguageContext'
import { useToast } from './components'

const { Text, Title } = Typography

type AgentForm = ConfigResponse['config']

export function SettingsPage() {
  const settings = useQuery({ queryKey: ['config'], queryFn: () => getJSON<ConfigResponse>('/api/v1/config') })
  if (settings.isLoading) return <Flex justify="center" style={{ padding: 80 }}><Spin size="large" /></Flex>
  if (settings.isError) return <Result status="error" title="Failed to load" subTitle={settings.error?.message} extra={<Button onClick={() => settings.refetch()}>Retry</Button>} />
  if (!settings.data) return <Result status="error" title="Empty response" extra={<Button onClick={() => settings.refetch()}>Retry</Button>} />
  return <SettingsForm key={settings.data.path} initial={settings.data} />
}

function SettingsForm({ initial }: { initial: ConfigResponse }) {
  const qc = useQueryClient()
  const toast = useToast()
  const [form] = Form.useForm<AgentForm>()
  const [saved, setSaved] = useState(false)
  const { setLanguage, t } = useLanguage()

  const save = useMutation({
    mutationFn: async () => {
      await postJSON<AgentConfigSaveResponse>('/api/v1/config/agents', {
        default_agent: form.getFieldValue('default_agent'),
        agents: form.getFieldValue('agents'),
      })
      const languageResponse = await postJSON<LanguageConfigSaveResponse>('/api/v1/config/language', {
        owner_language: form.getFieldValue(['language', 'owner_language']),
        engineering_language: 'en-US',
      })
      return languageResponse
    },
    onSuccess: (data) => {
      form.setFieldsValue(data.config)
      const ownerLanguage = form.getFieldValue(['language', 'owner_language'])
      if (ownerLanguage === 'zh-CN' || ownerLanguage === 'en-US' || ownerLanguage === 'auto') setLanguage(ownerLanguage)
      void qc.invalidateQueries({ queryKey: ['config'] })
      void qc.invalidateQueries({ queryKey: ['project'] })
      setSaved(true)
      toast.success('Project settings saved')
      setTimeout(() => setSaved(false), 2000)
    },
    onError: (err) => toast.error(err.message),
  })

  return (
    <Flex vertical gap={16} style={{ paddingTop: 8 }}>
      <Flex justify="space-between" align="flex-start" gap={16}>
        <Flex vertical gap={2}>
          <Title level={3} style={{ margin: 0 }}>{t('settings.title', 'Project Settings')}</Title>
          <Text type="secondary">Agent configuration stored at <Text code>{initial.path}</Text></Text>
        </Flex>
        <Button type="primary" onClick={() => save.mutate()} loading={save.isPending} disabled={!form.isFieldsTouched()} icon={<CheckCircleOutlined />}>
          {saved ? t('settings.saved', 'Saved!') : t('settings.save', 'Save Settings')}
        </Button>
      </Flex>

      <Form form={form} layout="vertical" initialValues={initial.config}>
        <Card size="small">
          <Form.Item name={['language', 'owner_language']} label={t('settings.ownerLanguage', 'Default owner-facing language')}>
            <Select options={[
              { value: 'auto', label: t('settings.languageAuto', 'Auto') },
              { value: 'zh-CN', label: t('settings.languageChinese', 'Chinese') },
              { value: 'en-US', label: t('settings.languageEnglish', 'English') },
            ]} />
          </Form.Item>
          <Text type="secondary">{t('settings.languageHelp', 'Argora uses this language for owner-facing questions, proposals, and PRDs. Code, commands, paths, and JSON keys stay in English.')}</Text>
        </Card>

        <Card size="small" style={{ marginTop: 16 }}>
          <Form.Item name="default_agent" label={t('settings.agentsTitle', 'Default intelligent agent')}>
            <Select options={[
              { value: 'codex', label: 'Codex' },
              { value: 'claude', label: 'Claude' },
              { value: 'custom', label: 'Custom' },
            ]} />
          </Form.Item>
          <Text type="secondary">{t('settings.agentsHelp', 'The default agent used for proposal generation, task planning, implementation, and code review.')}</Text>
        </Card>

        <Row gutter={[14, 14]} style={{ marginTop: 16 }}>
          <Col xs={24} md={8}><AgentCard name="codex" title="Codex" /></Col>
          <Col xs={24} md={8}><AgentCard name="claude" title="Claude" /></Col>
          <Col xs={24} md={8}><AgentCard name="custom" title="Custom" /></Col>
        </Row>
      </Form>
    </Flex>
  )
}

function AgentCard({ name, title }: { name: 'codex' | 'claude' | 'custom'; title: string }) {
  const toast = useToast()
  const form = Form.useFormInstance()
  const enabled = Form.useWatch(['agents', name, 'enabled'], form)
  const [checkResult, setCheckResult] = useState<AgentCheckResponse | null>(null)
  const check = useMutation({
    mutationFn: () => postJSON<AgentCheckResponse>(`/api/v1/config/agents/${name}/check`),
    onSuccess: (data) => { setCheckResult(data); toast[data.ok ? 'success' : 'error'](data.message) },
    onError: (err) => toast.error(err.message),
  })

  return (
    <Card
      size="small"
      title={title}
      extra={
        <Form.Item name={['agents', name, 'enabled']} valuePropName="checked" style={{ margin: 0 }} noStyle>
          <Switch checkedChildren="On" unCheckedChildren="Off" />
        </Form.Item>
      }
    >
      {!enabled && <Text type="secondary">Enable to configure settings.</Text>}
      {enabled && (
        <>
          <Form.Item name={['agents', name, 'binary']} label="Binary" style={{ marginBottom: 12 }}>
            <Input placeholder={name} />
          </Form.Item>
          <Form.Item name={['agents', name, 'model']} label="Model" style={{ marginBottom: 12 }}>
            <Input placeholder="default" />
          </Form.Item>
          {name === 'claude' && (
            <Form.Item name={['agents', name, 'permission_mode']} label="Permission mode" style={{ marginBottom: 12 }}>
              <Input placeholder="default" />
            </Form.Item>
          )}
          {name === 'custom' && (
            <Form.Item name={['agents', name, 'command']} label="Command" style={{ marginBottom: 12 }}>
              <Input placeholder="./my-agent" />
            </Form.Item>
          )}
        </>
      )}
      <Flex justify="space-between" align="center">
        <Button onClick={() => check.mutate()} loading={check.isPending} disabled={!enabled} icon={<CheckCircleOutlined />} size="small">
          Check Agent
        </Button>
        {checkResult && <Tag color={checkResult.ok ? 'success' : 'error'}>{checkResult.ok ? 'available' : 'unavailable'}</Tag>}
      </Flex>
      {checkResult && <Text type="secondary" style={{ display: 'block', marginTop: 8, fontSize: 12 }}>{checkResult.message}{checkResult.output ? `: ${checkResult.output}` : ''}</Text>}
    </Card>
  )
}
