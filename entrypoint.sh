#!/bin/bash
set -e

# Restore /root/.claude.json from volume backup if lost across container rebuilds.
CLAUDE_JSON="/root/.claude.json"
BACKUP_DIR="/root/.claude/backups"

mkdir -p "${PLAYWRIGHT_BROWSERS_PATH:-/argora-home/ms-playwright}"

if [ ! -s "$CLAUDE_JSON" ] && [ -d "$BACKUP_DIR" ]; then
    # Find the largest (most content-rich) backup.
    BEST=""
    BEST_SIZE=0
    for f in "$BACKUP_DIR"/.claude.json.backup.*; do
        [ -f "$f" ] || continue
        sz=$(stat -c%s "$f" 2>/dev/null || echo 0)
        if [ "$sz" -gt "$BEST_SIZE" ]; then
            BEST_SIZE=$sz
            BEST="$f"
        fi
    done
    if [ -n "$BEST" ]; then
        echo "entrypoint: restoring $BEST -> $CLAUDE_JSON ($BEST_SIZE bytes)"
        cp "$BEST" "$CLAUDE_JSON"
    fi
fi

exec argora "$@"
