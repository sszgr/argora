import { useMutation, useQueryClient } from '@tanstack/react-query'
import { Button } from 'antd'
import { PlayCircleOutlined, RotateLeftOutlined } from '@ant-design/icons'
import { Job, postJSON } from '../../api'
import { useToast } from '../components'

type ActionDef = {
  label: string
  description: string
  mode: 'job' | 'sync' | 'proposal' | 'none'
  action?: string
  danger?: boolean
}

export function RunActionButton({
  runId,
  action,
  nextActionKey,
  confirmFn,
}: {
  runId: string
  action: ActionDef
  nextActionKey?: string
  confirmFn?: (actionName: string, title: string, message: string) => void
}) {
  const qc = useQueryClient()
  const toast = useToast()

  const jobAction = useMutation({
    mutationFn: (act: string) => postJSON<Job>(`/api/v1/runs/${runId}/${act}`),
    onSuccess: (_data, act) => { void qc.invalidateQueries(); toast.success(`${act} started`) },
    onError: (err) => toast.error(err.message),
  })
  const syncAction = useMutation({
    mutationFn: (act: string) => postJSON(`/api/v1/runs/${runId}/${act}`),
    onSuccess: (_data, act) => { void qc.invalidateQueries(); toast.success(`${act} completed`) },
    onError: (err) => toast.error(err.message),
  })

  const runNextAction = () => {
    if (action.mode === 'none') return
    if (!action.action) return
    if (action.danger && confirmFn) {
      confirmFn(action.action, action.label, action.description)
      return
    }
    if (action.mode === 'job') jobAction.mutate(action.action)
    else syncAction.mutate(action.action)
  }

  const pending = jobAction.isPending || syncAction.isPending

  return (
    <Button
      type="primary"
      danger={action.danger}
      block
      disabled={action.mode === 'none' || pending}
      loading={pending}
      onClick={runNextAction}
      icon={nextActionKey === 'recover' ? <RotateLeftOutlined /> : <PlayCircleOutlined />}
    >
      {action.label}
    </Button>
  )
}
