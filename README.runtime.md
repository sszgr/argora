# Argora Runtime

This bundle builds an Ubuntu 22.04 runtime image with Argora, Codex CLI, Claude Code, Git, Bash, SSH client, Node.js 22, and ripgrep.

Build and start the Web console against a local project repository:

```bash
ARGORA_PROJECT_DIR=/path/to/project \
docker compose -f compose.runtime.yaml up --build
```

`Dockerfile.runtime` copies `bin/argora-linux-amd64` by default. For a staged hotfix binary, pass `--build-arg ARGORA_BINARY=argora-linux-amd64` when building the image.

Open `http://localhost:8080`.

When Argora Cloud starts the runtime with `ARGORA_CLOUD_PROJECT_ID`, the Web console runs in hosted mode. Hosted responses omit container filesystem paths, and agent command configuration remains platform-managed instead of editable from the project domain.

API keys may be passed through the environment:

```bash
OPENAI_API_KEY=... \
ANTHROPIC_API_KEY=... \
ARGORA_PROJECT_DIR=/path/to/project \
docker compose -f compose.runtime.yaml up --build
```

CLI diagnostics:

```bash
docker run --rm -it --entrypoint codex argora:runtime --version
docker run --rm -it --entrypoint claude argora:runtime --version
```
