import { useEffect, useMemo, useState } from 'react'
import { Link, Navigate, Route, Routes, useLocation, useNavigate } from 'react-router-dom'
import { useQuery } from '@tanstack/react-query'
import { Badge, Breadcrumb, Button, Drawer, Flex, Grid, Layout, Menu, Modal, Space, Spin, Tag, Typography, theme } from 'antd'
import type { MenuProps } from 'antd'
import {
  BulbOutlined,
  CheckCircleOutlined,
  DashboardOutlined,
  KeyOutlined,
  SaveOutlined,
  SettingOutlined,
  ThunderboltOutlined,
  ToolOutlined,
  CheckSquareOutlined,
  SunOutlined,
  MoonOutlined,
  MenuOutlined,
} from '@ant-design/icons'
import { getJSON, Job, ProjectResponse } from '../api'
import { useLanguage } from './LanguageContext'
import { useThemeMode } from './ThemeContext'
import { ErrorBoundary } from './components'
import { Dashboard } from './Dashboard'
import { DecisionsInboxPage } from './DecisionsInboxPage'
import { IdeasPage } from './IdeasPage'
import { LearningPage } from './LearningPage'
import { MemoryPage } from './MemoryPage'
import { NotFound } from './NotFound'
import { SettingsPage } from './SettingsPage'
import { refresh } from './utils'

import { RunListPage } from './pages/RunListPage'
import { RunOverviewPage } from './pages/RunOverviewPage'
import { RunIntakePage } from './pages/RunIntakePage'
import { RunProposalsPage } from './pages/RunProposalsPage'
import { RunPRDPage } from './pages/RunPRDPage'
import { RunDesignPage } from './pages/RunDesignPage'
import { RunTasksPage } from './pages/RunTasksPage'
import { RunWorkQueuePage } from './pages/RunWorkQueuePage'
import { RunHealthPage } from './pages/RunHealthPage'
import { RunInspectPage } from './pages/RunInspectPage'
import { RunSubmitPage } from './pages/RunSubmitPage'
import { RunDecisionsPage } from './pages/RunDecisionsPage'
import { RunFinalAcceptancePage } from './pages/RunFinalAcceptancePage'
import { RunPreviewPage } from './pages/RunPreviewPage'

const { Text } = Typography

type MenuItem = Required<MenuProps>['items'][number]

const RUN_SUB_PAGES: Record<string, { label: string }> = {
  '': { label: 'Overview' },
  intake: { label: 'Intake' },
  proposals: { label: 'Proposals' },
  prd: { label: 'PRD' },
  design: { label: 'Design' },
  tasks: { label: 'Tasks' },
  'work-queue': { label: 'Work Queue' },
  preview: { label: 'Preview' },
  decisions: { label: 'Decisions' },
  health: { label: 'Health' },
  inspect: { label: 'Inspect' },
  'final-acceptance': { label: 'Final Acceptance' },
  submit: { label: 'Submit' },
}

const RUN_NAV_GROUPS = [
  {
    label: 'Workflow',
    items: [
      { key: '', label: 'Overview' },
      { key: 'intake', label: 'Idea Intake' },
      { key: 'proposals', label: 'Proposals' },
      { key: 'prd', label: 'PRD' },
      { key: 'design', label: 'Design' },
    ],
  },
  {
    label: 'Execution',
    items: [
      { key: 'work-queue', label: 'Work Queue' },
      { key: 'tasks', label: 'Task Graph' },
      { key: 'preview', label: 'Preview' },
      { key: 'decisions', label: 'Decisions' },
    ],
  },
  {
    label: 'Release',
    items: [
      { key: 'health', label: 'Health' },
      { key: 'inspect', label: 'Evidence' },
      { key: 'final-acceptance', label: 'Final Acceptance' },
      { key: 'submit', label: 'Submit' },
    ],
  },
]

function RunBreadcrumb({ runId, currentPage }: { runId: string; currentPage?: string }) {
  const page = RUN_SUB_PAGES[currentPage || '']
  const items = [
    { title: <Link to="/runs">Runs</Link>, key: 'runs' },
    { title: <Link to={`/runs/${runId}`}><Text code style={{ fontSize: 12 }}>{runId}</Text></Link>, key: 'run' },
  ]
  if (page && currentPage) {
    items.push({ title: <Text type="secondary">{page.label}</Text>, key: 'page' })
  }
  return <Breadcrumb items={items} style={{ fontSize: 13 }} />
}

function RunLocalNav({ runId, currentPage }: { runId: string; currentPage?: string }) {
  const current = currentPage || ''
  return (
    <Flex className="run-local-nav" gap={12} align="center" wrap>
      {RUN_NAV_GROUPS.map((group) => (
        <Flex key={group.label} gap={4} align="center" wrap>
          <Text type="secondary" className="run-local-nav-label">{group.label}</Text>
          {group.items.map((item) => {
            const active = item.key === current
            return (
              <Link
                key={item.key || 'overview'}
                to={item.key ? `/runs/${runId}/${item.key}` : `/runs/${runId}`}
                className={active ? 'run-local-nav-link run-local-nav-link-active' : 'run-local-nav-link'}
              >
                {item.label}
              </Link>
            )
          })}
        </Flex>
      ))}
    </Flex>
  )
}

export function App() {
  const { token } = theme.useToken()
  const screens = Grid.useBreakpoint()
  const project = useQuery({ queryKey: ['project'], queryFn: () => getJSON<ProjectResponse>('/api/v1/project') })
  const jobs = useQuery({ queryKey: ['jobs'], queryFn: () => getJSON<{ jobs: Job[] }>('/api/v1/jobs'), refetchInterval: refresh })
  const [collapsed, setCollapsed] = useState(false)
  const [mobileMenuOpen, setMobileMenuOpen] = useState(false)
  const [showShortcuts, setShowShortcuts] = useState(false)
  const { language, setLanguage, t } = useLanguage()

  const navigate = useNavigate()
  const location = useLocation()
  const hosted = project.data?.hosted === true

  useEffect(() => {
    const current = { v: false }
    let timer: ReturnType<typeof setTimeout>
    const handler = (e: KeyboardEvent) => {
      if (e.ctrlKey || e.metaKey || e.altKey) return
      if ((e.target as HTMLElement).matches('input, textarea, select')) return
      if (e.key === '?') { setShowShortcuts((v) => !v); return }
      if (e.key === 'g') { current.v = true; clearTimeout(timer); timer = setTimeout(() => { current.v = false }, 500); return }
      if (current.v) {
        if (e.key === 'd') navigate('/')
        else if (e.key === 'i') navigate('/ideas')
        else if (e.key === 'm') navigate('/learning')
        else if (e.key === 's' && !hosted) navigate('/settings')
        else if (e.key === 'r') navigate('/runs')
        current.v = false
      }
    }
    window.addEventListener('keydown', handler)
    return () => { window.removeEventListener('keydown', handler); clearTimeout(timer) }
  }, [hosted, navigate])

  const { mode, toggle: toggleThemeMode } = useThemeMode()
  const backendOnline = !project.isError && project.data != null
  const activeJobs = (jobs.data?.jobs ?? []).filter((j) => j.status === 'running')
  const compactNav = screens.lg === false
  const navCollapsed = compactNav || collapsed

  const runIdMatch = location.pathname.match(/^\/runs\/([^/]+)/)
  const activeRunId = runIdMatch ? runIdMatch[1] : null
  const isRunPage = location.pathname.startsWith('/runs/')
  const currentRunPage = activeRunId ? (location.pathname.split('/')[3] || '') : undefined

  const selectedKeys = useMemo(() => {
    if (location.pathname === '/') return ['/']
    if (location.pathname === '/runs' || location.pathname.startsWith('/runs/')) {
      return ['/runs']
    }
    if (location.pathname.startsWith('/ideas')) return ['/ideas']
    if (location.pathname.startsWith('/decisions')) return ['/decisions']
    if (location.pathname.startsWith('/memory') || location.pathname.startsWith('/learning')) return ['/learning']
    if (location.pathname.startsWith('/settings')) return ['/settings']
    return ['/']
  }, [location.pathname])

  const menuItems: MenuItem[] = [
    { key: '/', icon: <DashboardOutlined />, label: t('nav.dashboard', 'Dashboard') },
    { key: '/ideas', icon: <BulbOutlined />, label: t('nav.ideas', 'Ideas') },
    { key: '/runs', icon: <ThunderboltOutlined />, label: t('nav.work', 'Work') },
    { key: '/decisions', icon: <CheckSquareOutlined />, label: t('nav.decisions', 'Decisions') },
    { key: '/learning', icon: <SaveOutlined />, label: t('nav.learning', 'Learning') },
    ...(!hosted ? [{ key: '/settings', icon: <SettingOutlined />, label: t('nav.settings', 'Settings') }] : []),
  ]

  const onMenuClick: MenuProps['onClick'] = ({ key }) => {
    setMobileMenuOpen(false)
    if (key === '/') navigate('/')
    else if (key === '/runs') navigate('/runs')
    else if (key === '/decisions') navigate('/decisions')
    else if (key === '/ideas') navigate('/ideas')
    else if (key === '/learning') navigate('/learning')
    else if (key === '/settings') navigate('/settings')
  }

  const siderBorder = `1px solid ${token.colorBorderSecondary}`

  return (
    <Layout style={{ minHeight: '100vh' }}>
      <Layout.Sider
        width={260}
        collapsible
        collapsed={navCollapsed}
        onCollapse={setCollapsed}
        breakpoint="lg"
        collapsedWidth={compactNav ? 0 : 80}
        style={{ borderRight: siderBorder, display: compactNav ? 'none' : undefined }}
      >
        <Flex vertical justify="space-between" style={{ height: '100%' }}>
          <Flex vertical gap={0} style={{ overflow: 'auto', flex: 1 }}>
            <Flex align="center" gap={10} style={{ padding: '16px 24px', borderBottom: siderBorder }}>
              <ToolOutlined style={{ fontSize: 20, color: token.colorPrimary }} />
              {!navCollapsed && (
              <Text strong style={{ fontSize: 19, color: token.colorPrimary, fontWeight: 700 }}>
                  Argora
                </Text>
              )}
            </Flex>

            <Menu
              mode="inline"
              selectedKeys={selectedKeys}
              items={menuItems}
              onClick={onMenuClick}
              style={{ borderInlineEnd: 'none' }}
            />
          </Flex>

          {!navCollapsed && (
            <Flex vertical gap={4} style={{ padding: '12px 24px', borderTop: siderBorder }}>
              {project.isLoading ? (
                <Space size={4}><Spin size="small" /><Text type="secondary" style={{ fontSize: 11 }}>Connecting...</Text></Space>
              ) : project.isError ? (
                <Text type="secondary" style={{ fontSize: 11 }}>Offline</Text>
              ) : (
                <>
                  <Text type="secondary" ellipsis style={{ fontSize: 11 }}>
                    {project.data?.project.name}{project.data?.project.repo_path ? ` · ${project.data.project.repo_path}` : ''}
                  </Text>
                  <Flex align="center" gap={6}>
                    <Badge status={backendOnline ? 'success' : 'default'} />
                    <Text type="secondary" style={{ fontSize: 11 }}>{backendOnline ? 'Online' : 'Connecting...'}</Text>
                  </Flex>
                </>
              )}
            </Flex>
          )}
        </Flex>
      </Layout.Sider>

      <Layout>
        <Layout.Header style={{ padding: '12px clamp(12px, 4vw, 24px)', height: 'auto' }}>
          <Flex vertical gap={8}>
            <Flex justify="space-between" align="center" gap={16} wrap>
              <Flex align="center" gap={8} style={{ minWidth: 0 }}>
                {compactNav && (
                  <Button
                    type="text"
                    icon={<MenuOutlined />}
                    onClick={() => setMobileMenuOpen(true)}
                    aria-label="Open navigation menu"
                  />
                )}
                <Flex vertical gap={0} style={{ minWidth: 0 }}>
                <Typography.Title level={3} style={{ margin: 0, fontWeight: 700 }}>
                  {t('app.title', 'Owner Console')}
                </Typography.Title>
                <Text type="secondary" style={{ fontSize: 13 }}>{t('app.subtitle', 'Plan, approve, execute, inspect, submit, and learn from one local workspace.')}</Text>
              </Flex>
              </Flex>
              <Space size={12} wrap>
                <Space size={4}>
                  <Badge status={backendOnline ? 'success' : 'default'} />
                  <Text type="secondary" style={{ fontSize: 12 }}>{backendOnline ? t('app.backendOnline', 'Backend online') : t('app.connecting', 'Connecting...')}</Text>
                </Space>
                <Button
                  size="small"
                  type="text"
                  onClick={() => setLanguage(language === 'zh-CN' ? 'en-US' : 'zh-CN')}
                  title="Switch language"
                  style={{ color: token.colorTextSecondary, minWidth: 38 }}
                >
                  {language === 'zh-CN' ? 'EN' : 'ZH'}
                </Button>
                <Button
                  size="small"
                  type="text"
                  icon={mode === 'dark' ? <SunOutlined /> : <MoonOutlined />}
                  onClick={toggleThemeMode}
                  title={mode === 'dark' ? 'Switch to light' : 'Switch to dark'}
                  style={{ color: token.colorTextSecondary }}
                />
                <Space size={4} wrap>
                  {activeJobs.length ? activeJobs.slice(0, 3).map((job) => (
                    <Tag key={job.id} icon={<span className="status-active" style={{ display: 'inline-block', width: 6, height: 6, borderRadius: '50%', background: token.colorInfo, marginRight: 4 }} />}>
                      {job.type}
                    </Tag>
                  )) : <Tag icon={<CheckCircleOutlined />}>{t('app.idle', 'Idle')}</Tag>}
                </Space>
              </Space>
            </Flex>
            {activeRunId && isRunPage && (
              <>
                <RunBreadcrumb runId={activeRunId} currentPage={currentRunPage} />
                <RunLocalNav runId={activeRunId} currentPage={currentRunPage} />
              </>
            )}
          </Flex>
        </Layout.Header>

        <Layout.Content style={{ padding: '0 clamp(12px, 4vw, 24px) 24px', minWidth: 0 }}>
          <ErrorBoundary>
            <Routes>
              <Route path="/" element={<Dashboard />} />
              <Route path="/runs" element={<RunListPage />} />
              <Route path="/runs/:runId" element={<RunOverviewPage />} />
              <Route path="/runs/:runId/intake" element={<RunIntakePage />} />
              <Route path="/runs/:runId/proposals" element={<RunProposalsPage />} />
              <Route path="/runs/:runId/prd" element={<RunPRDPage />} />
              <Route path="/runs/:runId/design" element={<RunDesignPage />} />
              <Route path="/runs/:runId/tasks" element={<RunTasksPage />} />
              <Route path="/runs/:runId/work-queue" element={<RunWorkQueuePage />} />
              <Route path="/runs/:runId/preview" element={<RunPreviewPage />} />
              <Route path="/runs/:runId/decisions" element={<RunDecisionsPage />} />
              <Route path="/runs/:runId/health" element={<RunHealthPage />} />
              <Route path="/runs/:runId/inspect" element={<RunInspectPage />} />
              <Route path="/runs/:runId/final-acceptance" element={<RunFinalAcceptancePage />} />
              <Route path="/runs/:runId/submit" element={<RunSubmitPage />} />
              <Route path="/ideas" element={<IdeasPage />} />
              <Route path="/decisions" element={<DecisionsInboxPage />} />
              <Route path="/memory" element={<MemoryPage />} />
              <Route path="/learning" element={<LearningPage />} />
              <Route path="/learning/*" element={<Navigate to="/learning" replace />} />
              {!hosted && <Route path="/settings" element={<SettingsPage />} />}
              <Route path="*" element={<NotFound />} />
            </Routes>
          </ErrorBoundary>
        </Layout.Content>
      </Layout>

      <Button
        size="small"
        onClick={() => setShowShortcuts(true)}
        icon={<KeyOutlined />}
        aria-label="Show keyboard shortcuts"
        style={{
          position: 'fixed', bottom: 24, left: collapsed ? 96 : 276, zIndex: 50,
          opacity: 0.4, transition: 'left .2s, opacity .2s',
          background: token.colorBgElevated, borderColor: token.colorBorder,
        }}
      >
        ?
      </Button>

      <Drawer
        title={<Text strong style={{ fontSize: 18, color: token.colorPrimary }}>Argora</Text>}
        placement="left"
        open={mobileMenuOpen}
        onClose={() => setMobileMenuOpen(false)}
        width={260}
        styles={{ body: { padding: 0 } }}
      >
        <Menu
          mode="inline"
          selectedKeys={selectedKeys}
          items={menuItems}
          onClick={onMenuClick}
          style={{ borderInlineEnd: 'none' }}
        />
      </Drawer>

      <Modal title="Keyboard Shortcuts" open={showShortcuts} onCancel={() => setShowShortcuts(false)} footer={null}>
        <Flex vertical gap={12}>
          {[
            ['Go to Dashboard', 'g d'], ['Go to Runs', 'g r'], ['Go to Ideas', 'g i'],
            ['Go to Learning', 'g m'], ...(!hosted ? [['Go to Settings', 'g s']] : []), ['Show shortcuts', '?'], ['Close overlay', 'Esc'],
          ].map(([label, keys]) => (
            <Flex key={label} justify="space-between" align="center">
              <span>{label}</span>
              <Space size={4}>
                {keys.split(' ').map((k) => <Tag key={k} style={{ fontFamily: token.fontFamilyCode, margin: 0 }}>{k}</Tag>)}
              </Space>
            </Flex>
          ))}
        </Flex>
      </Modal>
    </Layout>
  )
}
