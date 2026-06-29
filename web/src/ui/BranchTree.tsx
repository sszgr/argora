import { useMemo, useState } from 'react'
import type { CSSProperties } from 'react'
import { useQuery } from '@tanstack/react-query'
import { Alert, Empty, Flex, Spin, Tag, Typography } from 'antd'
import { BranchTreeNode, BranchTreeResponse, getJSON } from '../api'
import { refresh } from './utils'
import { useLanguage } from './LanguageContext'

const { Text } = Typography

function color(status: string) {
  if (['ready', 'accepted', 'frozen', 'submitted', 'pass', 'pass_with_notes', 'current'].includes(status)) return 'success'
  if (['blocked', 'failed', 'interrupted'].includes(status)) return 'error'
  if (['running', 'syncing', 'queued', 'pending'].includes(status)) return 'processing'
  return 'default'
}

export function BranchTree({ runId }: { runId: string }) {
  const { t } = useLanguage()
  const query = useQuery({
    queryKey: ['branches', runId],
    queryFn: () => getJSON<BranchTreeResponse>(`/api/v1/runs/${runId}/branches`),
    refetchInterval: refresh,
  })
  const nodes = useMemo(() => query.data?.nodes ?? [], [query.data?.nodes])
  const graphRows = useMemo(() => query.data?.graph?.rows ?? [], [query.data?.graph?.rows])
  const byId = useMemo(() => new Map(nodes.map((node) => [node.id, node])), [nodes])

  if (query.isLoading) return <Spin size="small" />
  if (query.isError) return <Alert type="error" message={query.error?.message || t('branches.error.load', '\u5206\u652f\u6811\u52a0\u8f7d\u5931\u8d25')} />
  if (!nodes.length && !graphRows.length) return <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description={t('branches.empty', '\u6ca1\u6709\u53ef\u7528\u5206\u652f\u3002')} />
  if (graphRows.length) return <CommitGraph rows={graphRows} error={query.data?.graph?.error} />

  const taskNodes = nodes.filter((node) => node.kind === 'task')
  const finalNode = byId.get('final')
  const graphNodes = [
    byId.get('project-head'),
    byId.get('integration'),
    ...taskNodes,
    finalNode,
  ].filter(Boolean) as BranchTreeNode[]

  return (
    <BranchGraph nodes={graphNodes} />
  )
}

function propagateLabels(rows: BranchGraphRow[]): Map<string, Set<string>> {
  const labels = new Map<string, Set<string>>()
  // Pass 1: newest-to-oldest — propagate child labels to parents
  for (let i = 0; i < rows.length; i++) {
    const row = rows[i]
    const mine = labels.get(row.sha) ?? new Set()
    for (const label of row.labels ?? []) {
      mine.add(label)
    }
    labels.set(row.sha, mine)
    for (const parent of row.parents ?? []) {
      if (!parent) continue
      const parentLabels = labels.get(parent) ?? new Set()
      for (const label of mine) {
        parentLabels.add(label)
      }
      labels.set(parent, parentLabels)
    }
  }
  // Pass 2: newest-to-oldest — rows without labels inherit from their parents
  for (let i = 0; i < rows.length; i++) {
    const mine = labels.get(rows[i].sha)
    if (!mine || mine.size > 0) continue
    for (const parent of rows[i].parents ?? []) {
      if (!parent) continue
      const parentLabels = labels.get(parent)
      if (parentLabels) {
        for (const label of parentLabels) {
          mine.add(label)
        }
      }
    }
  }
  return labels
}

function CommitGraph({ rows, error }: {
  rows: NonNullable<NonNullable<BranchTreeResponse['graph']>['rows']>
  error?: string
}) {
  const allLabels = useMemo(() => propagateLabels(rows), [rows])
  const [hiddenBranches, setHiddenBranches] = useState<Set<string>>(new Set())

  const filteredRows = useMemo(() => {
    if (hiddenBranches.size === 0) return rows
    return rows.filter((row) => {
      const lbls = allLabels.get(row.sha)
      if (!lbls || lbls.size === 0) return true
      for (const label of lbls) {
        if (!hiddenBranches.has(label)) return true
      }
      return false
    })
  }, [rows, allLabels, hiddenBranches])

  const integrationSHAs = useMemo(() => {
    const set = new Set<string>()
    for (const [sha, lbls] of allLabels) {
      if (lbls.has('Integration')) set.add(sha)
    }
    return set
  }, [allLabels])

  const graph = useMemo(
    () => buildCommitTreeGraph(filteredRows, integrationSHAs),
    [filteredRows, integrationSHAs],
  )

  const toggleBranch = (label: string) => {
    setHiddenBranches((prev) => {
      const next = new Set(prev)
      if (next.has(label)) next.delete(label)
      else next.add(label)
      return next
    })
  }

  return (
    <Flex vertical gap={8}>
      {error && <Alert type="warning" showIcon message={error} />}
      {graph.legend.length > 1 && (
        <Flex gap={6} wrap="wrap" className="branch-log-legend">
          {graph.legend.map(({ label, colorIndex }) => {
            const hidden = hiddenBranches.has(label)
            return (
              <Flex
                key={label}
                gap={4}
                align="center"
                className={hidden ? 'branch-log-legend-item branch-log-legend-hidden' : 'branch-log-legend-item'}
                onClick={() => toggleBranch(label)}
                role="checkbox"
                aria-checked={!hidden}
                style={{ cursor: 'pointer' }}
              >
                <span
                  className="branch-log-legend-dot"
                  style={{ background: branchGraphColors[colorIndex % branchGraphColors.length] }}
                />
                <Text style={{ fontSize: 12 }}>{label}</Text>
              </Flex>
            )
          })}
        </Flex>
      )}
      <div
        className="branch-log-graph"
        role="list"
        style={{
          '--branch-log-lane-width': `${graph.width}px`,
          '--branch-log-row-height': `${graph.rowHeight}px`,
        } as CSSProperties}
      >
        <svg
          className="branch-log-svg"
          width={graph.width}
          height={graph.height}
          viewBox={`0 0 ${graph.width} ${graph.height}`}
          aria-hidden="true"
        >
          {graph.lines.map((line, index) => (
            <path
              key={index}
              className={`branch-log-svg-line branch-log-svg-line-${line.colorIndex % branchGraphColors.length}`}
              d={line.d}
            />
          ))}
          {graph.dots.map((dot) => (
            <circle
              key={dot.sha}
              className={`branch-log-svg-dot branch-log-svg-dot-${dot.colorIndex % branchGraphColors.length}`}
              cx={dot.x}
              cy={dot.y}
              r={4}
            />
          ))}
        </svg>
        {filteredRows.map((row) => (
          <div key={row.sha} className="branch-log-row" role="listitem">
            <div className="branch-log-content">
              <Flex gap={8} align="center" wrap="wrap">
                <Text className="branch-log-subject">{row.subject || '(no subject)'}</Text>
                {row.status && <Tag color={color(row.status)}>{row.status}</Tag>}
                {(row.labels ?? []).map((label) => (
                  <Tag
                    key={label}
                    style={{ cursor: 'pointer' }}
                    onClick={() => toggleBranch(label)}
                  >
                    {hiddenBranches.has(label) ? `+ ${label}` : label}
                  </Tag>
                ))}
              </Flex>
              <Flex gap={8} align="center" wrap="wrap" className="branch-log-meta">
                <Text code>{row.sha.slice(0, 8)}</Text>
                {row.refs && <Text type="secondary" ellipsis style={{ maxWidth: 520 }}>{row.refs}</Text>}
                {row.parents && row.parents.length > 1 && <Tag>merge</Tag>}
              </Flex>
            </div>
          </div>
        ))}
      </div>
    </Flex>
  )
}

type BranchGraphRow = NonNullable<NonNullable<BranchTreeResponse['graph']>['rows']>[number]

const branchGraphColors = [
  '#4a8ac4', '#d49320', '#2fa889', '#c86d3e', '#8b6bd6',
  '#6f8f3a', '#c45a7a', '#5fa8b3', '#b5834a', '#7a7a9a',
]

function buildCommitTreeGraph(rows: BranchGraphRow[], integrationSHAs?: Set<string>) {
  const rowHeight = 42
  const laneStep = 16
  const lanePad = 6

  if (!rows.length) {
    return { rowHeight, width: lanePad * 2 + laneStep, height: 0, lines: [], dots: [], legend: [] }
  }

  const rowBySHA = new Map(rows.map((r, i) => [r.sha, i]))
  const n = rows.length
  const colorCount = branchGraphColors.length
  const isIntegration = integrationSHAs ?? new Set<string>()

  // Lane columns — never spliced. null = dead lane (reusable slot).
  let nextLaneId = 0
  const cols: Array<{ sha: string; laneId: number } | null> = []

  const commitCol = new Array(n).fill(-1)
  const commitColor = new Array(n).fill(0)
  const rowLanes: Array<Array<{ sha: string; col: number; colorIndex: number; laneId: number }>> =
    rows.map(() => [])

  // Phase 1: Lane assignment (top-to-bottom, newest-to-oldest)
  // Reserve col 0 for integration main line
  if (cols.length === 0) {
    cols.push(null)
  }

  for (let i = 0; i < n; i++) {
    const sha = rows[i].sha
    const parents = rows[i].parents ?? []

    // Find or assign column; integration lineage gets col 0
    let col: number
    if (isIntegration.has(sha)) {
      col = 0
    } else {
      col = cols.findIndex((c, j) => j >= 1 && c !== null && c.sha === sha)
      if (col < 0) {
        col = cols.findIndex((c, j) => j >= 1 && c === null)
        if (col < 0) {
          col = cols.length
          cols.push(null)
        }
      }
    }

    const laneId = cols[col]?.laneId ?? nextLaneId++
    const colorIndex = col % colorCount
    cols[col] = { sha, laneId }
    commitCol[i] = col
    commitColor[i] = colorIndex

    // Clear stale duplicate SHA entries from other columns
    for (let j = 0; j < cols.length; j++) {
      if (j !== col && cols[j] !== null && cols[j]!.sha === sha) {
        cols[j] = null
      }
    }

    // Record all active lanes at this row
    for (let j = 0; j < cols.length; j++) {
      const entry = cols[j]
      if (entry !== null) {
        rowLanes[i].push({ sha: entry.sha, col: j, colorIndex: j % colorCount, laneId: entry.laneId })
      }
    }

    // Advance lanes for next row
    if (parents.length === 0) {
      cols[col] = null
    } else {
      const firstParent = parents[0]
      const firstParentCol = cols.findIndex(c => c !== null && c.sha === firstParent)
      if (firstParentCol >= 0 && firstParentCol !== col) {
        // Integration lane reclaims a parent that was placed elsewhere by a task branch
        if (col === 0 && isIntegration.has(firstParent)) {
          cols[firstParentCol] = null
          cols[0] = { sha: firstParent, laneId }
        } else {
          cols[col] = null
        }
      } else {
        cols[col] = { sha: firstParent, laneId }
      }
      for (let p = 1; p < parents.length; p++) {
        const parentSha = parents[p]
        if (!parentSha || cols.some(c => c !== null && c.sha === parentSha)) continue
        let emptyCol = cols.findIndex(c => c === null)
        if (emptyCol < 0) {
          emptyCol = cols.length
          cols.push(null)
        }
        cols[emptyCol] = { sha: parentSha, laneId: nextLaneId++ }
      }
    }
  }

  // Phase 2: Generate SVG elements
  const maxCol = Math.max(1, cols.length)
  const width = lanePad * 2 + maxCol * laneStep
  const height = n * rowHeight
  const xFor = (col: number) => lanePad + col * laneStep + laneStep / 2
  const yFor = (row: number) => row * rowHeight + rowHeight / 2

  const lines: Array<{ d: string; colorIndex: number }> = []
  const dots: Array<{ sha: string; x: number; y: number; colorIndex: number }> = []

  // A. Vertical lane lines
  for (let i = 0; i < n - 1; i++) {
    const curLaneIds = new Map(rowLanes[i].map(l => [l.laneId, l]))
    const nextLaneIds = new Set(rowLanes[i + 1].map(l => l.laneId))
    const y0 = yFor(i)
    const y1 = yFor(i + 1)

    for (const [laneId, lane] of curLaneIds) {
      if (nextLaneIds.has(laneId)) {
        lines.push({
          d: `M ${xFor(lane.col)} ${y0} L ${xFor(lane.col)} ${y1}`,
          colorIndex: lane.colorIndex,
        })
      }
    }
  }

  // B. Commit dots
  for (let i = 0; i < n; i++) {
    dots.push({
      sha: rows[i].sha,
      x: xFor(commitCol[i]),
      y: yFor(i),
      colorIndex: commitColor[i],
    })
  }

  // C. Fork/merge curves
  for (let i = 0; i < n; i++) {
    const col = commitCol[i]
    const cx = xFor(col)
    const cy = yFor(i)
    const parents = rows[i].parents ?? []

    for (const parentSha of parents) {
      if (!parentSha) continue
      const parentRow = rowBySHA.get(parentSha)
      if (parentRow == null || parentRow <= i) continue

      const parentLane = rowLanes[parentRow].find(l => l.sha === parentSha)
      if (!parentLane || parentLane.col === col) continue

      const px = xFor(parentLane.col)
      const py = yFor(parentRow)
      const dy = Math.min(36, Math.max(20, (py - cy) * 0.38))
      lines.push({
        d: `M ${cx} ${cy} C ${cx} ${cy + dy * 0.5}, ${px} ${py - dy * 0.5}, ${px} ${py}`,
        colorIndex: parentLane.colorIndex,
      })
    }
  }

  // Phase 3: Build legend from original row labels (not propagated)
  const labelColor = new Map<string, number>()
  const labelOrder: string[] = []
  for (let i = 0; i < n; i++) {
    for (const label of rows[i].labels ?? []) {
      if (!labelColor.has(label)) {
        labelColor.set(label, commitColor[i])
        labelOrder.push(label)
      }
    }
  }
  // Sort: Integration and Project HEAD first, then task labels
  const priority = (l: string) => {
    if (l === 'Integration') return 0
    if (l === 'Project HEAD') return 1
    return 2
  }
  labelOrder.sort((a, b) => priority(a) - priority(b) || a.localeCompare(b))
  const legend = labelOrder.map(label => ({ label, colorIndex: labelColor.get(label)! }))

  return { rowHeight, width, height, lines, dots, legend }
}

function BranchGraph({ nodes }: { nodes: BranchTreeNode[] }) {
  return (
    <div className="branch-graph branch-graph-commit" role="list">
      {nodes.map((node, index) => (
        <div
          key={node.id}
          className="branch-graph-row"
          role="listitem"
        >
          <span className={`branch-graph-rail branch-graph-rail-${node.kind}`}>
            {index > 0 && <span className="branch-graph-line branch-graph-line-before" />}
            {index < nodes.length - 1 && <span className="branch-graph-line branch-graph-line-after" />}
            {node.kind === 'task' && <span className="branch-graph-elbow" />}
            <span className={`branch-graph-dot branch-graph-dot-${node.kind}`} />
          </span>
          <span className="branch-graph-content">
            <TreeTitle node={node} />
            <Flex gap={8} align="center" wrap="wrap" className="branch-graph-meta">
              {node.branch && <Text code ellipsis style={{ maxWidth: 260 }}>{node.branch}</Text>}
              {node.head_commit && <Text type="secondary" code>{node.head_commit.slice(0, 12)}</Text>}
              {node.validation && <Tag>{node.validation}</Tag>}
              {node.review && <Tag>{node.review}</Tag>}
            </Flex>
            {node.recent_commits?.slice(0, 2).map((commit) => (
              <Text key={commit.sha} type="secondary" ellipsis className="branch-graph-commit-line">
                <Text code>{commit.sha.slice(0, 8)}</Text> {commit.subject}
              </Text>
            ))}
          </span>
        </div>
      ))}
    </div>
  )
}

function TreeTitle({ node }: { node: BranchTreeNode }) {
  const { t } = useLanguage()
  return <Flex gap={6} align="center" wrap="wrap"><Text strong>{node.label}</Text><Tag color={color(node.status)}>{t(`status.${node.status}`, node.status)}</Tag></Flex>
}
