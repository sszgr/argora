import { Typography, theme } from 'antd'
import { useMemo } from 'react'

const { Text } = Typography

type DiffLine = { type: 'hunk' | 'add' | 'del' | 'header' | 'context'; content: string; oldLine?: number; newLine?: number }

function parseDiff(raw: string): DiffLine[] {
  if (!raw) return []
  const lines = raw.split('\n')
  const result: DiffLine[] = []
  let oldLine = 0
  let newLine = 0

  for (const line of lines) {
    if (line.startsWith('diff ') || line.startsWith('index ') || line.startsWith('---') || line.startsWith('+++')) {
      result.push({ type: 'header', content: line })
      continue
    }
    if (line.startsWith('@@')) {
      const match = line.match(/@@ -(\d+)(?:,\d+)? \+(\d+)(?:,\d+)? @@/)
      if (match) {
        oldLine = parseInt(match[1], 10)
        newLine = parseInt(match[2], 10)
      }
      result.push({ type: 'hunk', content: line })
      continue
    }
    if (line.startsWith('+')) {
      result.push({ type: 'add', content: line, newLine: newLine++ })
      continue
    }
    if (line.startsWith('-')) {
      result.push({ type: 'del', content: line, oldLine: oldLine++ })
      continue
    }
    result.push({ type: 'context', content: line, oldLine: oldLine++, newLine: newLine++ })
  }
  return result
}

export function DiffViewer({ diff }: { diff: string }) {
  const { token } = theme.useToken()
  const parsed = useMemo(() => parseDiff(diff), [diff])

  if (!parsed.length) return <Text type="secondary">(empty diff)</Text>

  const lineStyle = (type: DiffLine['type']) => {
    const base = {
      fontFamily: token.fontFamilyCode,
      fontSize: 12,
      lineHeight: '1.7',
      whiteSpace: 'pre' as const,
      display: 'block',
      padding: '0 14px',
    }
    switch (type) {
      case 'add': return { ...base, background: 'rgba(61, 184, 158, 0.12)', color: '#8ed8c6' }
      case 'del': return { ...base, background: 'rgba(224, 85, 85, 0.12)', color: '#e88888' }
      case 'hunk': return { ...base, background: 'rgba(91, 155, 213, 0.08)', color: token.colorInfo }
      case 'header': return { ...base, background: 'rgba(141, 145, 160, 0.06)', color: token.colorTextSecondary, fontWeight: 600 }
      case 'context': return { ...base, color: token.colorText }
    }
  }

  const lineNumStyle = {
    fontFamily: token.fontFamilyCode,
    fontSize: 12,
    lineHeight: '1.7',
    color: token.colorTextQuaternary,
    userSelect: 'none' as const,
    textAlign: 'right' as const,
    minWidth: 48,
    padding: '0 8px',
    display: 'inline-block',
    borderRight: `1px solid ${token.colorBorderSecondary}`,
    marginRight: 10,
  }

  return (
    <div style={{
      maxHeight: 500,
      overflow: 'auto',
      border: `1px solid ${token.colorBorder}`,
      borderRadius: token.borderRadius,
      background: token.colorFillQuaternary,
    }}>
      {parsed.map((line, i) => (
        <div key={i} style={lineStyle(line.type)}>
          {(line.type === 'add' || line.type === 'del' || line.type === 'context') && (
            <>
              <span style={lineNumStyle}>{line.oldLine ?? ' '}</span>
              <span style={lineNumStyle}>{line.newLine ?? ' '}</span>
            </>
          )}
          {line.content}
        </div>
      ))}
    </div>
  )
}
