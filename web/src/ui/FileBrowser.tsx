import { useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { FileOutlined, FolderOutlined } from '@ant-design/icons'
import { Alert, Breadcrumb, Flex, Segmented, Spin, Table, Typography, theme } from 'antd'
import { FileContentResponse, FileTreeResponse, getJSON, TreeEntry } from '../api'
import { useLanguage } from './LanguageContext'

const { Text } = Typography

type RootOption = { value: string; label: string }

const defaultRoots: RootOption[] = [
  { value: 'run', label: 'Run' },
  { value: 'repo', label: 'Repo' },
  { value: 'integration', label: 'Integration' },
  { value: 'final', label: 'Final' },
]

export function FileBrowser({ runId, initialRoot = 'run', roots = defaultRoots }: { runId: string; initialRoot?: string; roots?: RootOption[] }) {
  const { token } = theme.useToken()
  const { t } = useLanguage()
  const [root, setRoot] = useState(initialRoot)
  const [dirPath, setDirPath] = useState('.')
  const [expandedFile, setExpandedFile] = useState<string | null>(null)

  const tree = useQuery({
    queryKey: ['file-tree', runId, root, dirPath],
    queryFn: () => getJSON<FileTreeResponse>(`/api/v1/runs/${runId}/files/tree?root=${encodeURIComponent(root)}&path=${encodeURIComponent(dirPath)}`),
  })

  const navigate = (entry: TreeEntry) => {
    if (entry.is_dir) { setDirPath(entry.path); setExpandedFile(null) }
    else setExpandedFile(expandedFile === entry.path ? null : entry.path)
  }
  const goUp = () => {
    if (dirPath === '.') return
    const parts = dirPath.split('/'); parts.pop()
    setDirPath(parts.length === 0 ? '.' : parts.join('/'))
    setExpandedFile(null)
  }

  const breadcrumbItems = dirPath === '.'
    ? [{ title: <code>root</code>, key: '.' }]
    : [
      { title: <a onClick={() => { setDirPath('.'); setExpandedFile(null) }}>root</a>, key: '.' },
      ...dirPath.split('/').map((seg) => ({
        title: <a onClick={() => { setDirPath(dirPath.split('/').slice(0, dirPath.split('/').indexOf(seg) + 1).join('/')); setExpandedFile(null) }}>{seg}</a>,
        key: seg,
      })),
    ]

  const columns = [
    {
      title: t('files.name', '\u540d\u79f0'),
      key: 'name',
      render: (_: unknown, entry: TreeEntry) => (
        <Flex align="center" gap={8} style={{ cursor: 'pointer' }} onClick={() => navigate(entry)}>
          {entry.is_dir ? <FolderOutlined style={{ color: token.colorInfo, fontSize: 16 }} /> : <FileOutlined style={{ color: token.colorTextSecondary, fontSize: 16 }} />}
          <a>{entry.name}</a>
        </Flex>
      ),
    },
    {
      title: t('files.size', '\u5927\u5c0f'),
      dataIndex: 'size',
      key: 'size',
      width: 120,
      render: (v: number, entry: TreeEntry) => (
        <Text type="secondary" style={{ fontSize: 12, fontFamily: 'monospace' }}>{entry.is_dir ? '' : formatSize(v)}</Text>
      ),
    },
  ]

  const dataSource = tree.data
    ? [
      ...(dirPath !== '.' ? [{ path: '..', name: '..', size: 0, is_dir: true }] : []),
      ...tree.data.entries,
    ]
    : []

  return (
    <Flex vertical gap={8}>
      <Flex justify="space-between" align="center">
        <Segmented
          size="small"
          value={root}
          onChange={(v) => { setRoot(String(v)); setDirPath('.'); setExpandedFile(null) }}
          options={roots}
        />
      </Flex>

      <Breadcrumb items={breadcrumbItems} style={{ fontSize: 13 }} />

      {tree.isLoading && <Spin size="small" />}
      {tree.isError && <Alert type="error" message={tree.error?.message ?? 'Unknown error'} />}

      {tree.data && (
        <Table
          columns={columns}
          dataSource={dataSource}
          rowKey="path"
          size="small"
          pagination={false}
          showHeader={false}
          expandable={
            expandedFile
              ? {
                  expandedRowRender: () => <FileContent runId={runId} root={root} path={expandedFile} />,
                  expandedRowKeys: [expandedFile],
                  showExpandColumn: false,
                }
              : undefined
          }
          onRow={(entry) => ({
            onClick: () => entry.name === '..' ? goUp() : navigate(entry),
            style: { cursor: 'pointer' },
          })}
          style={{ border: `1px solid ${token.colorBorder}`, borderRadius: 6 }}
        />
      )}
    </Flex>
  )
}

function FileContent({ runId, root, path }: { runId: string; root: string; path: string }) {
  const { token } = theme.useToken()
  const { t } = useLanguage()
  const content = useQuery({
    queryKey: ['file-content', runId, root, path],
    queryFn: () => getJSON<FileContentResponse>(`/api/v1/runs/${runId}/files/content?root=${encodeURIComponent(root)}&path=${encodeURIComponent(path)}`),
  })

  if (content.isLoading) return <Spin size="small" style={{ padding: 16 }} />
  if (content.isError) return <Text type="danger" style={{ padding: 16, display: 'block' }}>{content.error?.message}</Text>

  const lines = (content.data?.content || '').split('\n')

  return (
    <div style={{
      background: token.colorBgElevated, borderRadius: '0 0 6px 6px', border: `1px solid ${token.colorBorder}`,
      fontFamily: token.fontFamilyCode, fontSize: 12, lineHeight: 1.6, overflow: 'auto', maxHeight: 360,
    }}>
      <Flex align="center" gap={8} style={{ padding: '8px 16px', background: token.colorFillTertiary, borderBottom: `1px solid ${token.colorBorder}` }}>
        <FileOutlined style={{ color: token.colorTextSecondary }} />
        <Text style={{ fontFamily: token.fontFamilyCode, fontSize: 12 }}>{path.split('/').pop()}</Text>
        <Text type="secondary" style={{ fontSize: 11 }}>{t('files.lineCount', '{count} \u884c', { count: String(lines.length) })} - {formatSize(content.data?.size ?? 0)}</Text>
      </Flex>
      <table style={{ width: '100%', borderCollapse: 'collapse' }}>
        <tbody>
          {lines.map((line, i) => (
            <tr key={i} style={{ verticalAlign: 'top' }}>
              <td aria-hidden="true" style={{
                padding: '0 10px', textAlign: 'right', color: token.colorTextQuaternary,
                userSelect: 'none', minWidth: 50,
                borderRight: `1px solid ${token.colorBorderSecondary}`,
                fontFamily: token.fontFamilyCode, fontSize: 12,
              }}>
                {i + 1}
              </td>
              <td style={{ padding: '0 10px', whiteSpace: 'pre', fontFamily: token.fontFamilyCode, fontSize: 12 }}>
                {line || ' '}
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  )
}

function formatSize(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`
  return `${(bytes / (1024 * 1024)).toFixed(1)} MB`
}
