import { expect, test } from '@playwright/test'
import { spawn, spawnSync, type ChildProcessWithoutNullStreams } from 'node:child_process'
import { mkdtempSync, rmSync, writeFileSync, mkdirSync, existsSync } from 'node:fs'
import { tmpdir } from 'node:os'
import path from 'node:path'
import net from 'node:net'

const runId = '2026-05-23-000000-run'

let tempRoot = ''
let repoDir = ''
let homeDir = ''
let baseURL = ''
let server: ChildProcessWithoutNullStreams | undefined

test.beforeAll(async () => {
  tempRoot = mkdtempSync(path.join(tmpdir(), 'argora-web-e2e-'))
  repoDir = path.join(tempRoot, 'repo')
  homeDir = path.join(tempRoot, 'home')
  createFixtureProject(repoDir, homeDir)

  const binary = findArgoraBinary()
  const port = await freePort()
  baseURL = `http://127.0.0.1:${port}`
  server = spawn(binary, ['web', '--addr', `127.0.0.1:${port}`], {
    cwd: repoDir,
    env: { ...process.env, ARGORA_HOME: homeDir },
    windowsHide: true,
  })

  await waitForServer(`${baseURL}/api/v1/project`, server)
  await waitForFixtureRun()
})

test.afterAll(async () => {
  if (server && !server.killed) {
    server.kill()
    await Promise.race([
      new Promise((resolve) => server?.once('exit', resolve)),
      new Promise((resolve) => setTimeout(resolve, 2_000)),
    ])
  }
  await new Promise((resolve) => setTimeout(resolve, 1_000))
  if (tempRoot) {
    try {
      rmSync(tempRoot, { recursive: true, force: true, maxRetries: 10, retryDelay: 300 })
    } catch (error) {
      console.warn(`temporary e2e fixture cleanup skipped: ${String(error)}`)
    }
  }
})

/* ── helpers ── */

async function open(page: import('@playwright/test').Page, route: string) {
  await page.goto(`${baseURL}${route}`, { waitUntil: 'domcontentloaded', timeout: 10_000 })
  await expect(page.locator('#root')).not.toBeEmpty()
}

async function see(page: import('@playwright/test').Page, text: string) {
  // Find visible matches only — on mobile the sider is hidden so menu items won't match
  const visible = page.getByText(text, { exact: false }).filter({ visible: true }).first()
  await expect(visible).toBeVisible({ timeout: 8_000 })
}

async function noOverflow(page: import('@playwright/test').Page) {
  const has = await page.evaluate(() => {
    const doc = document.documentElement
    return doc.scrollWidth > doc.clientWidth + 1 || document.body.scrollWidth > document.body.clientWidth + 1
  })
  expect(has, 'page should not overflow horizontally').toBe(false)
}

/* ── Page rendering tests ── */

const allPages: Array<[string, string]> = [
  ['/', 'Mission Control'],
  ['/runs', 'Auto-Run'],
  [`/runs/${runId}`, runId],
  [`/runs/${runId}/proposals`, 'Proposal Board'],
  [`/runs/${runId}/prd`, 'PRD Studio'],
  [`/runs/${runId}/design`, 'Design'],
  [`/runs/${runId}/tasks`, 'Tasks'],
  [`/runs/${runId}/work-queue`, 'Work Queue'],
  [`/runs/${runId}/decisions`, 'Decision Center'],
  [`/runs/${runId}/health`, 'Health'],
  [`/runs/${runId}/inspect`, 'Evidence Inspector'],
  [`/runs/${runId}/final-acceptance`, 'Final Acceptance'],
  [`/runs/${runId}/submit`, 'Submit'],
  ['/ideas', 'Save Idea'],
  ['/memory', 'Memory & Context'],
  ['/settings', 'Project Settings'],
]

for (const viewport of [
  { name: 'desktop', width: 1440, height: 900 },
  { name: 'mobile', width: 375, height: 720 },
]) {
  test.describe(`${viewport.name} viewport`, () => {
    test.beforeEach(async ({ page }) => {
      await page.setViewportSize(viewport)
      await page.route('https://fonts.googleapis.com/**', (route) => route.abort())
      await page.route('https://fonts.gstatic.com/**', (route) => route.abort())
    })

    for (const [route, heading] of allPages) {
      test(`render ${route}`, async ({ page }) => {
        await open(page, route)
        await see(page, heading)
        await see(page, 'Owner Console')
        if (viewport.name === 'desktop') await noOverflow(page)
      })
    }

    /* ── Interaction tests (desktop only) ── */
    if (viewport.name === 'desktop') {
      test('theme toggle switches light/dark', async ({ page }) => {
        await open(page, '/')
        const html = page.locator('html')
        await expect(html).toHaveAttribute('data-theme', 'light')
        const toggleBtn = page.getByRole('button', { name: /switch to dark/i }).first()
        const toggleExists = await toggleBtn.isVisible().catch(() => false)
        if (toggleExists) {
          await toggleBtn.click()
          await expect(html).toHaveAttribute('data-theme', 'dark')
          await page.getByRole('button', { name: /switch to light/i }).first().click()
          await expect(html).toHaveAttribute('data-theme', 'light')
        }
      })

      test('dashboard shows mission control elements', async ({ page }) => {
        await open(page, '/')
        await see(page, 'Mission Control')
        await see(page, 'Total Runs')
        await see(page, 'Active')
        await see(page, 'Completed')
        await see(page, 'Pending Decisions')
        await see(page, runId)
      })

      test('run list shows runs table', async ({ page }) => {
        await open(page, '/runs')
        await see(page, runId)
        await expect(page.locator('.ant-table')).toBeVisible()
      })

      test('run overview has events and steps', async ({ page }) => {
        await open(page, `/runs/${runId}`)
        await see(page, 'Next Action')
        await see(page, 'Events')
        await see(page, 'Files')
      })

      test('proposals page shows proposal list', async ({ page }) => {
        await open(page, `/runs/${runId}/proposals`)
        await see(page, 'Proposal A')
        await see(page, 'AI Review')
        await see(page, 'Approve Proposal')
      })

      test('PRD page shows content', async ({ page }) => {
        await open(page, `/runs/${runId}/prd`)
        await see(page, 'PRD Document')
      })

      test('design page shows brief', async ({ page }) => {
        await open(page, `/runs/${runId}/design`)
        await see(page, 'Experience Direction')
      })

      test('tasks page shows execution and graph tabs', async ({ page }) => {
        await open(page, `/runs/${runId}/tasks`)
        await expect(page.locator('.ant-tabs-tab').filter({ hasText: 'Execution' })).toBeVisible()
        await expect(page.locator('.ant-tabs-tab').filter({ hasText: 'Task Graph' })).toBeVisible()
      })

      test('work queue page shows items and controls', async ({ page }) => {
        await open(page, `/runs/${runId}/work-queue`)
        await see(page, 'Recover')
        await see(page, 'Pause')
        await see(page, 'Resume')
      })

      test('decisions page shows pending decision', async ({ page }) => {
        await open(page, `/runs/${runId}/decisions`)
        await see(page, 'Pending Decisions')
        await see(page, 'final-submit')
      })

      test('health page loads', async ({ page }) => {
        await open(page, `/runs/${runId}/health`)
        await see(page, 'Health')
      })

      test('inspect page shows tabs', async ({ page }) => {
        await open(page, `/runs/${runId}/inspect`)
        await see(page, 'Summary')
        await see(page, 'Events')
        await see(page, 'Files')
      })

      test('final acceptance shows gate checklist', async ({ page }) => {
        await open(page, `/runs/${runId}/final-acceptance`)
        await see(page, 'Submit Gates')
        await see(page, 'Proceed to Submit')
        await see(page, 'Inspect Evidence')
      })

      test('submit page shows merge details and acceptance gate', async ({ page }) => {
        await open(page, `/runs/${runId}/submit`)
        await see(page, 'Merge Details')
        await see(page, 'Not ready')
        await see(page, 'Go to Final Acceptance')
      })

      test('ideas page shows creation form', async ({ page }) => {
        await open(page, '/ideas')
        await see(page, 'Save Idea')
      })

      test('memory page shows tabs', async ({ page }) => {
        await open(page, '/memory')
        await see(page, 'Suggestions')
        await see(page, 'Context Preview')
      })

      test('settings page shows agent cards', async ({ page }) => {
        await open(page, '/settings')
        await see(page, 'Codex')
        await see(page, 'Claude')
        await see(page, 'Custom')
      })

      test('keyboard shortcuts modal opens', async ({ page }) => {
        await open(page, '/')
        await page.keyboard.press('?')
        await see(page, 'Keyboard Shortcuts')
        await see(page, 'Go to Dashboard')
        await page.keyboard.press('Escape')
      })

      test('navigation via sider menu', async ({ page }) => {
        await open(page, '/')
        await see(page, 'Dashboard')
        // Click Runs in the menu
        const runsItem = page.locator('.ant-menu-item').filter({ hasText: 'Run List' }).first()
        const runsVisible = await runsItem.isVisible().catch(() => false)
        if (runsVisible) {
          await runsItem.click()
          await see(page, 'Run ID')
        }
      })

      // Resolve the final-submit decision so submit button enables
      test('resolve final-submit decision via UI', async ({ page }) => {
        await open(page, `/runs/${runId}/decisions`)
        await see(page, 'final-submit')
        // Click the recommended choice button
        const submitBtn = page.getByRole('button', { name: 'Submit' }).first()
        const visible = await submitBtn.isVisible().catch(() => false)
        if (visible) {
          await submitBtn.click()
          // Confirm modal
          const confirmBtn = page.getByRole('button', { name: 'OK' }).first()
          const confirmVisible = await confirmBtn.isVisible({ timeout: 3000 }).catch(() => false)
          if (confirmVisible) {
            await confirmBtn.click()
          }
        }
      })

      test('404 page renders for unknown route', async ({ page }) => {
        await open(page, '/this-page-does-not-exist')
        await see(page, 'Page not found')
      })
    }
  })
}

/* ── fixture helpers ── */

function createFixtureProject(repo: string, home: string) {
  const now = '2026-05-23T00:00:00Z'
  const memory = path.join(repo, '.argora')
  const run = path.join(memory, 'runs', runId)
  mkdirSync(run, { recursive: true })
  mkdirSync(home, { recursive: true })

  writeFileSync(path.join(repo, 'README.md'), '# Fixture\n')
  spawnSync('git', ['init'], { cwd: repo, stdio: 'ignore' })
  spawnSync('git', ['config', 'user.email', 'argora@example.test'], { cwd: repo, stdio: 'ignore' })
  spawnSync('git', ['config', 'user.name', 'Argora E2E'], { cwd: repo, stdio: 'ignore' })
  spawnSync('git', ['add', 'README.md'], { cwd: repo, stdio: 'ignore' })
  spawnSync('git', ['commit', '-m', 'initial fixture'], { cwd: repo, stdio: 'ignore' })

  writeJSON(path.join(home, 'registry.json'), {
    projects: [{
      id: 'fixture',
      name: 'Fixture Project',
      repo_path: repo,
      memory_path: memory,
      created_at: now,
      updated_at: now,
    }],
  })
  writeFileSync(path.join(home, 'config.toml'), [
    'default_agent = "codex"',
    'max_parallel_tasks = 1',
    '',
    '[paths]',
    `worktrees_dir = "${slash(path.join(memory, 'worktrees'))}"`,
    '',
    '[agents.codex]',
    'enabled = true',
    'binary = "codex"',
    '',
  ].join('\n'))

  writeFileSync(path.join(run, 'idea.md'), '# Idea\n\nCreate a fixture owner console smoke run.\n')
  writeFileSync(path.join(run, 'source-idea.json'), '{\n  "type": "inline"\n}\n')
  writeProposals(run, now)
  writeFileSync(path.join(run, 'approved-plan.md'), '# Approved Proposal\n\nVerify the CEO console routes.\n')
  writePRD(run, now)
  writeQueue(run, now)
  writeDecisions(run, now)
  writeFileSync(path.join(run, 'integration-report.md'), '# Integration\n\nReadiness: ready\n')
  writeFileSync(path.join(run, 'final-report.md'), '# Final Report\n\nFixture report for browser smoke.\n')
  writeJSON(path.join(run, 'run-status.json'), {
    run_id: runId,
    status: 'completed',
    phase: 'completed',
    started_at: now,
    finished_at: now,
    last_event_at: now,
    tasks: [{ id: 'task-001', status: 'accepted', attempts: 1, review_verdict: 'accept', started_at: now, finished_at: now, last_event_at: now, duration_ms: 1 }],
  })
  writeFileSync(path.join(run, 'events.ndjson'), `${JSON.stringify({ time: now, type: 'run_completed', run_id: runId, status: 'completed' })}\n`)
}

function writeProposals(run: string, now: string) {
  const proposalDir = path.join(run, 'proposals', 'proposal-a')
  mkdirSync(path.join(proposalDir, 'revisions'), { recursive: true })
  mkdirSync(path.join(proposalDir, 'reviews'), { recursive: true })
  writeFileSync(path.join(proposalDir, 'proposal.md'), '# Proposal A\n\nUse existing evidence to verify the console.\n')
  writeFileSync(path.join(proposalDir, 'revisions', '001.md'), '# Proposal A\n\nUse existing evidence to verify the console.\n')
  writeJSON(path.join(proposalDir, 'metadata.json'), {
    id: 'proposal-a',
    title: 'Proposal A',
    current_revision: '001',
    status: 'draft',
    created_at: now,
    updated_at: now,
  })
}

function writePRD(run: string, now: string) {
  const prd = '# PRD\n\n## Problem\n\nNeed browser release confidence.\n\n## Users\n\nOwner operators.\n\n## Scope\n\nSmoke the CEO console.\n\n## Non-Goals\n\nNo agent execution.\n\n## User Flow\n\nOwner opens run pages.\n\n## Acceptance\n\nRoutes render without overflow.\n\n## Risks\n\nFixture can drift.\n\n## Open Questions\n\nNone.\n'
  mkdirSync(path.join(run, 'prd', 'revisions'), { recursive: true })
  writeFileSync(path.join(run, 'prd.md'), prd)
  writeFileSync(path.join(run, 'approved-prd.md'), prd)
  writeFileSync(path.join(run, 'prd', 'revisions', '001.md'), prd)
  writeJSON(path.join(run, 'prd', 'metadata.json'), {
    run_id: runId,
    status: 'approved',
    current_revision: '001',
    approved_revision: '001',
    source_proposal_id: 'proposal-a',
    created_at: now,
    updated_at: now,
    approved_at: now,
  })
}

function writeQueue(run: string, now: string) {
  writeJSON(path.join(run, 'task-graph.json'), {
    run_id: runId,
    tasks: [{
      id: 'task-001',
      title: 'Verify CEO console',
      description: 'Browser smoke fixture task.',
      assigned_agent: 'worker',
      dependencies: [],
      allowed_files: ['README.md'],
      forbidden_files: ['.env'],
      acceptance_criteria: ['Console loads'],
      validation_commands: ['echo ok'],
      risk_level: 'low',
    }],
  })
  writeJSON(path.join(run, 'work-queue.json'), {
    run_id: runId,
    status: 'completed',
    paused: false,
    stopped: false,
    version: 1,
    items: [{
      id: 'task-001',
      type: 'implementation',
      title: 'Verify CEO console',
      description: 'Browser smoke fixture task.',
      assigned_role: 'worker',
      status: 'accepted',
      priority: 1,
      depends_on: [],
      source_artifact: 'approved-prd.md',
      created_by: 'planner',
      created_at: now,
      updated_at: now,
      risk_level: 'low',
      allowed_files: ['README.md'],
      forbidden_files: ['.env'],
      acceptance_criteria: ['Console loads'],
      validation_commands: ['echo ok'],
      evidence: [{ type: 'review', path: 'reviews/task-001.json', summary: 'accepted', created_at: now }],
    }],
  })
}

function writeDecisions(run: string, now: string) {
  mkdirSync(path.join(run, 'decisions'), { recursive: true })
  writeJSON(path.join(run, 'decisions', 'final-submit.json'), {
    id: 'final-submit',
    type: 'final_submit',
    status: 'pending',
    title: 'Submit final branch',
    reason: 'Owner approval is required before submit.',
    recommended_choice: 'submit',
    confidence: 0.8,
    choices: [{ id: 'submit', label: 'Submit' }, { id: 'hold', label: 'Hold' }],
    impact: 'Submitting would merge the final branch after readiness passes.',
    evidence_artifacts: ['integration-report.md', 'final-report.md'],
    after_choice_behavior: 'Argora will submit only when readiness is ready.',
    blocks_run: true,
    created_at: now,
  })
}

function findArgoraBinary() {
  const candidates = [
    path.resolve(process.cwd(), '..', 'bin', 'argora.exe'),
    path.resolve(process.cwd(), '..', 'bin', 'argora'),
  ]
  const binary = candidates.find((candidate) => existsSync(candidate))
  if (!binary) throw new Error(`argora binary is missing. Build it before e2e: ${candidates.join(' or ')}`)
  return binary
}

function writeJSON(file: string, value: unknown) {
  mkdirSync(path.dirname(file), { recursive: true })
  writeFileSync(file, `${JSON.stringify(value, null, 2)}\n`)
}

function slash(value: string) { return value.replaceAll('\\', '/') }

async function freePort() {
  return new Promise<number>((resolve, reject) => {
    const socket = net.createServer()
    socket.on('error', reject)
    socket.listen(0, '127.0.0.1', () => {
      const address = socket.address()
      socket.close(() => {
        if (address && typeof address === 'object') resolve(address.port)
        else reject(new Error('failed to allocate port'))
      })
    })
  })
}

async function waitForServer(url: string, proc: ChildProcessWithoutNullStreams) {
  const deadline = Date.now() + 30_000
  let output = ''
  proc.stdout.on('data', (chunk) => { output += chunk.toString() })
  proc.stderr.on('data', (chunk) => { output += chunk.toString() })
  while (Date.now() < deadline) {
    if (proc.exitCode !== null) throw new Error(`argora web exited early (${proc.exitCode}):\n${output}`)
    try {
      const response = await fetch(url)
      if (response.ok) return
    } catch { /* not ready yet */ }
    await new Promise((resolve) => setTimeout(resolve, 250))
  }
  throw new Error(`timed out waiting for argora web:\n${output}`)
}

async function waitForFixtureRun() {
  const response = await fetch(`${baseURL}/api/v1/runs`)
  const text = await response.text()
  if (!response.ok || !text.includes(runId)) {
    throw new Error(`fixture run is not visible (${response.status}):\n${text}`)
  }
}
