# Argora

**English** | [中文](./README.zh-CN.md)

Argora is a local-first control plane for multi-agent software engineering.

It turns an idea into reviewable proposals, product requirements, queued tasks,
isolated agent worktrees, validation results, code review, integration output,
final reports, and memory update suggestions.

```text
Idea -> Proposals -> PRD -> Work Queue -> Agent Tasks -> Review -> Integration -> Report
```

Argora is not a single coding agent. It is the workflow layer around coding
agents: it decides when work is ready to start, keeps task execution bounded,
records evidence, routes review and rework, and waits for the owner at real
decision gates.

## Quick Start: Web Console

Initialize Argora, then start the local Web console. The project id is optional:
use it when you want to choose a stable id explicitly; otherwise Argora derives
one from the directory name. If the current directory is not already a Git
repository, `argora init` creates one and configures the local Git author
identity.

```bash
argora init [project-id]
argora web --addr :8080
```

Then open `http://localhost:8080`.

## Status

Argora v0.1.0 is an open-source local alpha.

Use it for experiments, local workflow trials, and early feedback. Do not treat
v0.1.0 as unattended production automation.

The current release focuses on:

- local CLI workflow
- durable `.argora/` filesystem artifacts
- Codex and Claude CLI adapters
- one branch and one worktree per task
- validation command recording
- reviewer-driven rework
- integration preparation
- owner-approved local submit
- final reports and pending memory suggestions
- a bundled local Web console for inspection and owner workflow testing

Argora v0.1.0 does not:

- push to remotes
- create pull requests automatically
- merge into `main` automatically
- apply long-term memory updates automatically
- run as a hosted multi-user service
- replace human review for final submit decisions

## Screenshots

Owner dashboard:

![Argora owner dashboard](./docs/assets/screenshots/dashboard.png)

Run overview and evidence browser:

![Argora run overview](./docs/assets/screenshots/overriew.png)

Memory and context management:

![Argora memory and context](./docs/assets/screenshots/memory.png)

Final acceptance gates:

![Argora final acceptance](./docs/assets/screenshots/final_acceptance.png)

## Product Idea

Argora is being built toward an autonomous AI software company model. The human
is the owner: they provide intent, priorities, approvals, and final decisions.
Argora handles operational execution: proposal generation, product requirement
drafting, task planning, agent dispatch, validation, review, rework, integration
preparation, reporting, and learning suggestions.

The owner should not need to supervise every task. Argora should continue until
work is complete, paused, stopped, waiting at an approval gate, or blocked by
something it cannot safely resolve.

## Requirements

- Go compatible with the version in `go.mod`
- Git
- Bash or a POSIX-like shell for project automation examples
- Codex CLI available as `codex`, or Claude Code available as `claude`, for
  intelligent proposal, planning, worker, and review phases
- Node.js and npm when developing or rebuilding the Web console
- Docker, optional, for containerized local runtime use

Check agent CLI availability:

```bash
codex exec --help
claude -p --help
```

## Install From Source

Run directly:

```bash
go run ./cmd/argora --help
```

Build a local binary:

```bash
mkdir -p bin
go build -o bin/argora ./cmd/argora
./bin/argora --help
```

Build with version metadata:

```bash
VERSION=v0.1.0
COMMIT=$(git rev-parse --short HEAD)
BUILD_TIME=$(date -u +"%Y-%m-%dT%H:%M:%SZ")

go build \
  -ldflags "-X argora/internal/cli.Version=$VERSION -X argora/internal/cli.Commit=$COMMIT -X argora/internal/cli.BuildTime=$BUILD_TIME" \
  -o bin/argora \
  ./cmd/argora

./bin/argora version
```

If `bin/argora` is on your `PATH`, the examples below can be run as `argora`.

## CLI Quick Start

Initialize Argora for the current directory. The project id is optional; omit it
when the directory name is a good project id.

```bash
argora init [project-id]
```

Task execution requires the repository to have at least one commit.

```bash
git add .
git commit -m "init"
```

Create a run from an inline idea:

```bash
argora propose "add a small README improvement"
```

Inspect the run:

```bash
argora runs list
argora runs show <run-id>
argora proposals list <run-id>
argora proposals show <run-id> proposal-a
```

Approve one proposal, plan work, and approve the task graph:

```bash
argora proposals approve <run-id> proposal-a
argora plan <run-id>
argora approve-tasks <run-id>
```

Run implementation, validation, review, and bounded rework:

```bash
argora run <run-id>
argora status <run-id>
argora history <run-id>
```

Prepare final integration output:

```bash
argora integrate <run-id>
```

Submit is intentionally separated from integration. After you inspect the final
output and choose to submit:

```bash
argora decisions resolve <run-id> final-submit --choice submit
argora submit <run-id>
```

Generate the final report:

```bash
argora report <run-id>
```

For a shorter alpha smoke path:

```bash
argora auto "add a small README improvement"
```

`auto` is useful for exercising the local workflow, but the normal workflow keeps
proposal, task, final submit, and memory decisions explicit.

## Ideas And Proposals

Ideas can be saved and revised before they become runs:

```bash
argora ideas create "rough product thought" --title "Working title"
argora ideas list
argora ideas show <idea-id>
argora ideas revise <idea-id> "more mature version of the idea"
argora ideas propose <idea-id>
```

Proposal workspaces are independently reviewable and revisable:

```bash
argora proposals list <run-id>
argora proposals show <run-id> proposal-a
argora proposals revise <run-id> proposal-a --file revised-proposal.md
argora proposals review <run-id> proposal-a
argora proposals approve <run-id> proposal-a
```

Argora keeps implementation behind explicit approval gates. A selected proposal
and approved product requirements become the contract for planning and execution.

## PRD And Work Queue

Argora models implementation as a product contract followed by queued work.

Typical commands:

```bash
argora prd generate <run-id>
argora prd show <run-id>
argora prd revise <run-id> --file prd.md
argora prd approve <run-id> --revision <revision-id>

argora plan <run-id>
argora approve-tasks <run-id>
argora work list <run-id>
argora work pause <run-id>
argora work resume <run-id>
argora work clear <run-id>
```

For compatibility with early alpha flows, some runs may still move from approved
proposal directly into planning. Newer flows should prefer proposal approval,
PRD approval, then planning.

## Local Web Console

Start the local Web console:

```bash
argora web --addr :8080
```

Open `http://localhost:8080`.

The Web console reads and writes the same durable artifacts as the CLI. It is a
local single-user alpha surface for inspecting runs, proposals, tasks, branch
diffs, validation output, review output, integration state, owner decisions,
reports, and memory suggestions.

The Web console does not push, create pull requests, replace the CLI workflow,
or turn Argora into a hosted service.

Frontend development:

```bash
npm --prefix web install
npm --prefix web run dev
```

The Vite dev server proxies `/api` to `http://127.0.0.1:8080`, so keep this
running in another terminal:

```bash
argora web --addr 127.0.0.1:8080
```

Build the production frontend into Go-embedded static assets:

```bash
npm --prefix web run build
go build -o bin/argora ./cmd/argora
```

## Docker

Build a local image from source:

```bash
docker build \
  --build-arg VERSION=dev \
  --build-arg COMMIT=$(git rev-parse --short HEAD) \
  --build-arg BUILD_TIME=$(date -u +"%Y-%m-%dT%H:%M:%SZ") \
  -t argora:local .
```

Run the local Web console against the current project directory:

```bash
docker run --rm -it \
  -p 8080:8080 \
  -p 18080-18120:18080-18120 \
  -v "$PWD":/workspace \
  -v argora-home:/argora-home \
  argora:local
```

Then open `http://localhost:8080`.

The image uses `argora` as its entrypoint, so CLI commands can be passed as
arguments:

```bash
docker run --rm -it \
  -v "$PWD":/workspace \
  -v argora-home:/argora-home \
  argora:local version
```

The runtime image includes Argora, Git, Bash, CA certificates, SSH client,
Node.js, Codex CLI, Claude Code, and ripgrep. See
[`README.runtime.md`](README.runtime.md) for runtime-only image details.

## Safety Model

Argora is designed to be inspectable and owner-controlled:

- implementation cannot start before an approved plan exists
- executable work comes from a structured task graph or work queue
- each task runs in an isolated Git worktree and task branch
- workers must respect `allowed_files` and `forbidden_files`
- validation commands are recorded as `pass`, `fail`, or `blocked`
- failed validation must not be marked as passing
- reviewers inspect code and results; they do not directly rewrite
  implementation by default
- reviewers must not review code they generated
- integration preparation may create or reset `argora/<run-id>/final`
- `argora submit` is the only owner-approved local merge path
- Argora does not push to remotes
- memory suggestions stay pending until explicitly accepted or rejected
- `memory accept` and `memory reject` update suggestion status only; they do
  not directly apply long-term memory changes

Start with non-sensitive repositories. Agent CLIs may read files, run commands,
and generate logs according to their own configuration and the task context
Argora gives them.

## Files And Artifacts

Argora stores user-level configuration in:

```text
~/.argora/
```

Project-specific durable state is stored in:

```text
<repo>/.argora/
```

`argora init` excludes `.argora/` from normal Git tracking through
`.git/info/exclude` so run artifacts stay local by default.

Important project artifacts include:

```text
.argora/project.json
.argora/config.toml
.argora/ideas/
.argora/memory/
.argora/runs/<run-id>/
```

A run may contain:

```text
idea.md
proposals.md
proposals/
approved-plan.md
prd.md
approved-prd.md
task-graph.json
work-queue.json
tasks-approved.json
run-status.json
run-control.json
events.ndjson
agent-logs/
tasks/
results/
tests/
reviews/
attempts/
decisions/
integration-report.md
final-report.md
```

Useful evidence files:

- `events.ndjson`: append-only run timeline
- `agent-logs/*.json`: structured agent invocation records
- `tests/<task-id>-test.json`: validation command output and status
- `reviews/<task-id>-review.json`: review verdict
- `attempts/<task-id>/`: worker, validation, review, and rework history
- `decisions/final-submit.json`: final owner approval gate
- `integration-report.md`: integration readiness and blockers
- `final-report.md`: final run summary and pending memory suggestions

## Configuration

Argora reads global defaults from `~/.argora/config.toml`, then overlays
`<repo>/.argora/config.toml`.

Example project config:

```toml
default_agent = "codex"
max_parallel_tasks = 3
default_task_timeout_minutes = 45
require_plan_approval = true
require_task_approval = true
require_review = true
require_tests = true

[paths]
worktrees_dir = ".argora/worktrees"

[git]
branch_prefix = "argora"

[memory]
auto_apply = false

[agents.codex]
enabled = true
binary = "codex"
model = ""

[agents.claude]
enabled = false
binary = "claude"
model = ""
permission_mode = "plan"

[agents.custom]
enabled = false
command = ""
```

Codex and Claude are intelligent adapters. Proposal generation, task graph
generation, worker execution, and review require an enabled intelligent adapter.

The custom command adapter is worker-only. It is a command wrapper for
deterministic tools or external agent CLIs, not an intelligent planning or review
agent by itself.

## Command Reference

Project and idea commands:

```bash
argora init
argora init <project-id>
argora init --external-only
argora ideas create "rough idea"
argora ideas list
argora ideas show <idea-id>
argora ideas revise <idea-id> "revised idea"
argora ideas propose <idea-id>
argora projects list
argora projects current
argora projects remove <project-id>
argora version
argora doctor
```

Run lifecycle:

```bash
argora propose "short idea"
argora runs list
argora runs show <run-id>
argora proposals list <run-id>
argora proposals show <run-id> <proposal-id>
argora proposals revise <run-id> <proposal-id> --file proposal.md
argora proposals review <run-id> <proposal-id>
argora proposals approve <run-id> <proposal-id>
argora approve <run-id> --proposal A
argora approve <run-id> --file approved-plan.md
```

PRD and planning:

```bash
argora prd generate <run-id>
argora prd show <run-id>
argora prd revise <run-id> --file prd.md
argora prd approve <run-id> --revision <revision-id>
argora plan <run-id>
argora approve-tasks <run-id>
argora work list <run-id>
argora work pause <run-id>
argora work resume <run-id>
argora work clear <run-id>
```

Execution, review, integration, and reporting:

```bash
argora run <run-id>
argora run-task <run-id> <task-id>
argora review <run-id> --task <task-id>
argora status <run-id>
argora history <run-id>
argora doctor <run-id>
argora pause <run-id>
argora resume <run-id>
argora stop <run-id>
argora integrate <run-id>
argora submit <run-id>
argora report <run-id>
argora report latest
```

Decisions and memory:

```bash
argora decisions list <run-id>
argora decisions show <run-id> <decision-id>
argora decisions resolve <run-id> <decision-id> --choice <choice-id>
argora memory list
argora memory accept <memory-id>
argora memory reject <memory-id>
```

## Failure Recovery

- Validation failed: inspect `tests/<task-id>-test.json`,
  `tests/<task-id>-test.md`, `results/<task-id>-result.md`, and
  `attempts/<task-id>/`.
- Review requested changes: inspect `reviews/<task-id>-review.json` and the
  task attempt history.
- Task blocked or boundary issue: inspect `run-status.json`, `events.ndjson`,
  and the task worktree path.
- Run paused or stopped: inspect `run-control.json`.
- Integration blocked: inspect `integration-report.md`.
- Submit blocked: inspect `git status`, the final-submit decision, and the
  integration report.

## Development

Run the Go test suite:

```bash
go test ./...
```

Run Web checks:

```bash
npm --prefix web ci
npm --prefix web run lint
npm --prefix web run test
npm --prefix web run build
```

Build the CLI:

```bash
go build -o bin/argora ./cmd/argora
```

Suggested release checks for v0.1.x:

```bash
go test ./... -count=1 -timeout 20m
npm --prefix web run lint
npm --prefix web run test
npm --prefix web run build
go build -o bin/argora ./cmd/argora
```

For workflow changes, also run an isolated fake-agent smoke and a real Codex or
Claude smoke when the local agent environment is available.

## Open Source Notes

Argora is early. The best contributions are small, inspectable changes that make
the local workflow safer, clearer, and easier to verify:

- documentation and examples
- release smoke tests
- agent adapter reliability
- validation and review evidence quality
- work queue correctness
- local Web console inspection flows
- security and artifact hygiene

Before opening the repository publicly, make sure release artifacts, generated
files, local `.argora/` state, test homes, temporary directories, and secrets are
not committed.

## License

Argora is licensed under the [Apache License 2.0](./LICENSE).
