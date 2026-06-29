import { Link } from 'react-router-dom'
import { Button, Result, theme } from 'antd'
import { QuestionCircleOutlined } from '@ant-design/icons'

export function NotFound() {
  const { token } = theme.useToken()
  return (
    <Result
      icon={<QuestionCircleOutlined style={{ fontSize: 48, color: token.colorTextQuaternary }} />}
      title="Page not found"
      subTitle="The page you're looking for doesn't exist. It may have been moved or the run ID might be incorrect."
      extra={<Link to="/"><Button type="primary">Back to Dashboard</Button></Link>}
      style={{ paddingBlock: token.paddingLG * 2 }}
    />
  )
}
