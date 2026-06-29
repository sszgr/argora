# Argora

[English](./README.md) | **中文**

Argora 是一个本地优先的多智能体软件工程控制平面。

它把一个想法推进为可审阅的方案、产品需求、任务队列、隔离的 agent
工作树、验证结果、代码审查、集成输出、最终报告和记忆更新建议。

```text
想法 -> 方案 -> PRD -> 工作队列 -> Agent 任务 -> 审查 -> 集成 -> 报告
```

Argora 不是单个 coding agent。它是 coding agent 之上的工作流层：判断工作何时可以开始，约束任务执行边界，记录证据，路由审查和返工，并在真正需要 owner 决策时等待人工确认。

## 快速启动 Web 控制台

先初始化 Argora，再启动本地 Web 控制台。项目 id 是可选的：如果希望显式指定稳定 id，可以传入；否则 Argora 会从目录名推导。当前目录还不是 Git 仓库时，`argora init` 会自动创建本地 Git 仓库，并写入本地 Git 作者身份。

```bash
argora init [project-id]
argora web --addr :8080
```

然后打开 `http://localhost:8080`。

## 状态

Argora v0.1.0 是开源的本地 alpha 版本。

它适合用于实验、本地工作流试用和早期反馈。不要把 v0.1.0 当作无人值守的生产自动化系统。

当前版本重点包括：

- 本地 CLI 工作流
- 持久化的 `.argora/` 文件系统产物
- Codex 和 Claude CLI 适配器
- 每个任务一个分支、一个工作树
- 验证命令记录
- 由 reviewer 驱动的返工流程
- 集成准备
- owner 批准后的本地 submit
- 最终报告和待处理的记忆建议
- 用于检查和 owner 工作流测试的本地 Web 控制台

Argora v0.1.0 不会：

- 推送到远程仓库
- 自动创建 Pull Request
- 自动合并到 `main`
- 自动应用长期记忆更新
- 作为托管的多用户服务运行
- 替代最终 submit 决策中的人工审查

## 截图

Owner 控制台：

![Argora owner dashboard](./docs/assets/screenshots/dashboard.png)

Run 概览和证据浏览：

![Argora run overview](./docs/assets/screenshots/overriew.png)

记忆和上下文管理：

![Argora memory and context](./docs/assets/screenshots/memory.png)

最终验收门禁：

![Argora final acceptance](./docs/assets/screenshots/final_acceptance.png)

## 产品想法

Argora 正在朝“自主 AI 软件公司”的模型演进。人类是 owner：提供意图、优先级、批准和最终决策。Argora 负责运营执行：生成方案、起草产品需求、规划任务、调度 agent、验证、审查、返工、准备集成、生成报告，并提出学习建议。

owner 不应该需要监督每个任务。Argora 应该持续推进，直到工作完成、被暂停、被停止、等待批准门禁，或遇到无法安全解决的阻塞。

## 环境要求

- 与 `go.mod` 中版本兼容的 Go
- Git
- Bash 或 POSIX 风格 shell，用于项目自动化示例
- Codex CLI 可通过 `codex` 调用，或 Claude Code 可通过 `claude` 调用，用于智能方案、规划、worker 和审查阶段
- 开发或重新构建 Web 控制台时需要 Node.js 和 npm
- Docker，可选，用于容器化本地运行环境

检查 agent CLI 是否可用：

```bash
codex exec --help
claude -p --help
```

## 从源码安装

直接运行：

```bash
go run ./cmd/argora --help
```

构建本地二进制：

```bash
mkdir -p bin
go build -o bin/argora ./cmd/argora
./bin/argora --help
```

带版本元数据构建：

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

如果 `bin/argora` 已加入 `PATH`，下面示例可以直接使用 `argora`。

## CLI 快速开始

为当前目录初始化 Argora。项目 id 是可选的；如果目录名已经适合作为项目 id，可以省略。

```bash
argora init [project-id]
```

任务执行要求仓库至少有一个 commit。

```bash
git add .
git commit -m "init"
```

从一条内联想法创建 run：

```bash
argora propose "add a small README improvement"
```

检查 run：

```bash
argora runs list
argora runs show <run-id>
argora proposals list <run-id>
argora proposals show <run-id> proposal-a
```

批准一个方案，生成计划，并批准任务图：

```bash
argora proposals approve <run-id> proposal-a
argora plan <run-id>
argora approve-tasks <run-id>
```

执行实现、验证、审查和有界返工：

```bash
argora run <run-id>
argora status <run-id>
argora history <run-id>
```

准备最终集成输出：

```bash
argora integrate <run-id>
```

submit 和 integrate 是刻意分开的。检查最终输出并决定提交后：

```bash
argora decisions resolve <run-id> final-submit --choice submit
argora submit <run-id>
```

生成最终报告：

```bash
argora report <run-id>
```

更短的 alpha smoke 路径：

```bash
argora auto "add a small README improvement"
```

`auto` 适合快速试跑本地工作流；正常工作流会显式保留方案、任务、最终 submit 和记忆决策。

## 想法和方案

想法可以在成为 run 之前保存和修订：

```bash
argora ideas create "rough product thought" --title "Working title"
argora ideas list
argora ideas show <idea-id>
argora ideas revise <idea-id> "more mature version of the idea"
argora ideas propose <idea-id>
```

方案工作区可以独立审阅和修订：

```bash
argora proposals list <run-id>
argora proposals show <run-id> proposal-a
argora proposals revise <run-id> proposal-a --file revised-proposal.md
argora proposals review <run-id> proposal-a
argora proposals approve <run-id> proposal-a
```

Argora 会把实现挡在显式批准门禁之后。被选中的方案和已批准的产品需求会成为规划和执行的契约。

## PRD 和工作队列

Argora 将实现建模为产品契约之后的排队工作。

常用命令：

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

为了兼容早期 alpha 流程，部分 run 仍可能从已批准方案直接进入规划。较新的流程应优先使用：批准方案、批准 PRD，然后再规划。

## 本地 Web 控制台

启动本地 Web 控制台：

```bash
argora init
argora web --addr :8080
```

打开 `http://localhost:8080`。

Web 控制台读写的仍然是和 CLI 相同的持久化产物。它是本地单用户 alpha 界面，用于检查 run、方案、任务、分支 diff、验证输出、审查输出、集成状态、owner 决策、报告和记忆建议。

Web 控制台不会 push，不会创建 Pull Request，不会替代 CLI 工作流，也不会把 Argora 变成托管服务。

前端开发：

```bash
npm --prefix web install
npm --prefix web run dev
```

Vite dev server 会把 `/api` 代理到 `http://127.0.0.1:8080`，所以需要在另一个终端保持下面命令运行：

```bash
argora web --addr 127.0.0.1:8080
```

将生产前端构建到 Go 嵌入的静态资源中：

```bash
npm --prefix web run build
go build -o bin/argora ./cmd/argora
```

## Docker

从源码构建本地镜像：

```bash
docker build \
  --build-arg VERSION=dev \
  --build-arg COMMIT=$(git rev-parse --short HEAD) \
  --build-arg BUILD_TIME=$(date -u +"%Y-%m-%dT%H:%M:%SZ") \
  -t argora:local .
```

针对当前项目目录运行本地 Web 控制台：

```bash
docker run --rm -it \
  -p 8080:8080 \
  -p 18080-18120:18080-18120 \
  -v "$PWD":/workspace \
  -v argora-home:/argora-home \
  argora:local
```

然后打开 `http://localhost:8080`。

镜像使用 `argora` 作为 entrypoint，因此可以直接传入 CLI 命令：

```bash
docker run --rm -it \
  -v "$PWD":/workspace \
  -v argora-home:/argora-home \
  argora:local version
```

runtime 镜像包含 Argora、Git、Bash、CA 证书、SSH client、Node.js、Codex CLI、Claude Code 和 ripgrep。runtime-only 镜像细节见 [`README.runtime.md`](README.runtime.md)。

## 安全模型

Argora 的设计目标是可检查、由 owner 控制：

- 实现不能在计划批准前开始
- 可执行工作来自结构化任务图或工作队列
- 每个任务运行在隔离的 Git 工作树和任务分支中
- worker 必须遵守 `allowed_files` 和 `forbidden_files`
- 验证命令会被记录为 `pass`、`fail` 或 `blocked`
- 失败的验证不能被标记为通过
- reviewer 检查代码和结果；默认不直接重写实现
- reviewer 不能审查自己生成的代码
- 集成准备可以创建或重置 `argora/<run-id>/final`
- `argora submit` 是唯一 owner 批准后的本地合并路径
- Argora 不会推送到远程仓库
- 记忆建议会保持 pending，直到被显式 accept 或 reject
- `memory accept` 和 `memory reject` 只更新建议状态；不会直接应用长期记忆修改

建议先在不含敏感信息的仓库中试用。Agent CLI 可能会根据自身配置和 Argora 提供的任务上下文读取文件、运行命令并生成日志。

## 文件和产物

Argora 将用户级配置存储在：

```text
~/.argora/
```

项目级持久化状态存储在：

```text
<repo>/.argora/
```

`argora init` 会通过 `.git/info/exclude` 将 `.argora/` 排除在普通 Git 跟踪之外，因此 run 产物默认保持本地化。

重要项目产物包括：

```text
.argora/project.json
.argora/config.toml
.argora/ideas/
.argora/memory/
.argora/runs/<run-id>/
```

一个 run 可能包含：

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

常用证据文件：

- `events.ndjson`：追加式 run 时间线
- `agent-logs/*.json`：结构化 agent 调用记录
- `tests/<task-id>-test.json`：验证命令输出和状态
- `reviews/<task-id>-review.json`：审查结论
- `attempts/<task-id>/`：worker、验证、审查和返工历史
- `decisions/final-submit.json`：最终 owner 批准门禁
- `integration-report.md`：集成准备状态和阻塞项
- `final-report.md`：最终 run 总结和待处理记忆建议

## 配置

Argora 会读取 `~/.argora/config.toml` 中的全局默认值，再叠加 `<repo>/.argora/config.toml`。

项目配置示例：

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

Codex 和 Claude 是智能适配器。方案生成、任务图生成、worker 执行和审查需要启用一个智能适配器。

custom command 适配器仅用于 worker。它是确定性工具或外部 agent CLI 的命令包装器，本身不是智能规划或审查 agent。

## 命令参考

项目和想法命令：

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

Run 生命周期：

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

PRD 和规划：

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

执行、审查、集成和报告：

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

决策和记忆：

```bash
argora decisions list <run-id>
argora decisions show <run-id> <decision-id>
argora decisions resolve <run-id> <decision-id> --choice <choice-id>
argora memory list
argora memory accept <memory-id>
argora memory reject <memory-id>
```

## 失败恢复

- 验证失败：检查 `tests/<task-id>-test.json`、`tests/<task-id>-test.md`、`results/<task-id>-result.md` 和 `attempts/<task-id>/`。
- 审查要求修改：检查 `reviews/<task-id>-review.json` 和任务 attempt 历史。
- 任务阻塞或边界问题：检查 `run-status.json`、`events.ndjson` 和任务工作树路径。
- run 被暂停或停止：检查 `run-control.json`。
- 集成阻塞：检查 `integration-report.md`。
- submit 阻塞：检查 `git status`、final-submit 决策和集成报告。

## 开发

运行 Go 测试：

```bash
go test ./...
```

运行 Web 检查：

```bash
npm --prefix web ci
npm --prefix web run lint
npm --prefix web run test
npm --prefix web run build
```

构建 CLI：

```bash
go build -o bin/argora ./cmd/argora
```

v0.1.x 建议发布检查：

```bash
go test ./... -count=1 -timeout 20m
npm --prefix web run lint
npm --prefix web run test
npm --prefix web run build
go build -o bin/argora ./cmd/argora
```

如果改动涉及工作流行为，并且本地 agent 环境可用，还应运行隔离 fake-agent smoke 以及真实 Codex 或 Claude smoke。

## 开源说明

Argora 还很早期。最有价值的贡献是小而可检查的改动，让本地工作流更安全、更清晰、更容易验证：

- 文档和示例
- 发布 smoke 测试
- agent 适配器可靠性
- 验证和审查证据质量
- 工作队列正确性
- 本地 Web 控制台检查流程
- 安全和产物卫生

公开仓库前，请确认 release artifacts、生成文件、本地 `.argora/` 状态、测试 home、临时目录和 secrets 没有被提交。

## License

Argora 使用 [Apache License 2.0](./LICENSE) 许可。
