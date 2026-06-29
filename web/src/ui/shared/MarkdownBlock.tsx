import ReactMarkdown from 'react-markdown'
import remarkGfm from 'remark-gfm'
import { theme } from 'antd'

export function MarkdownBlock({ content }: { content: string }) {
  const { token } = theme.useToken()
  return (
    <div style={{
      background: token.colorFillQuaternary,
      borderRadius: token.borderRadius,
      padding: 14,
      lineHeight: 1.6,
      overflow: 'auto',
    }}>
      <ReactMarkdown remarkPlugins={[remarkGfm]}>{content}</ReactMarkdown>
    </div>
  )
}
