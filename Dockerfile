ARG GO_VERSION=1.26.2

FROM golang:${GO_VERSION}-bookworm AS build

WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY . .

ARG VERSION=dev
ARG COMMIT=unknown
ARG BUILD_TIME=unknown
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build \
    -ldflags "-s -w -X argora/internal/cli.Version=${VERSION} -X argora/internal/cli.Commit=${COMMIT} -X argora/internal/cli.BuildTime=${BUILD_TIME}" \
    -o /out/argora ./cmd/argora

FROM ubuntu:22.04 AS runtime

ARG NODE_MAJOR=22
ARG CODEX_VERSION=latest
ARG CLAUDE_CODE_VERSION=latest

RUN apt-get update \
    && apt-get install -y --no-install-recommends \
        bash \
        ca-certificates \
        curl \
        git \
        gnupg \
        openssh-client \
        ripgrep \
    && curl -fsSL https://deb.nodesource.com/gpgkey/nodesource-repo.gpg.key \
        | gpg --dearmor -o /usr/share/keyrings/nodesource.gpg \
    && echo "deb [signed-by=/usr/share/keyrings/nodesource.gpg] https://deb.nodesource.com/node_${NODE_MAJOR}.x nodistro main" \
        > /etc/apt/sources.list.d/nodesource.list \
    && apt-get update \
    && apt-get install -y --no-install-recommends nodejs \
    && npm install -g \
        "@openai/codex@${CODEX_VERSION}" \
        "@anthropic-ai/claude-code@${CLAUDE_CODE_VERSION}" \
    && codex --version \
    && claude --version \
    && npm cache clean --force \
    && rm -rf /var/lib/apt/lists/*

COPY --from=build /out/argora /usr/local/bin/argora

ENV ARGORA_HOME=/argora-home \
    DISABLE_AUTOUPDATER=1
RUN mkdir -p /workspace /argora-home /root/.codex /root/.claude \
    && chmod 0777 /workspace /argora-home /root/.codex /root/.claude

WORKDIR /workspace
EXPOSE 8080 18080-18120
VOLUME ["/argora-home", "/root/.codex", "/root/.claude"]

ENTRYPOINT ["argora"]
CMD ["web", "--addr", "0.0.0.0:8080"]
