#!/usr/bin/env bash
set -euo pipefail

if [[ "${PIRTEN_HANDOFF_AUTO_CONTINUE:-1}" == "0" && "${1:-start}" =~ ^(start|resume)$ ]]; then
    printf '%s\n' 'PIRTEN_HANDOFF_AUTO_CONTINUE=0，已保留 HANDOFF.md 并跳过自动续接。'
    exit 0
fi

if ! command -v python3 >/dev/null 2>&1; then
    printf '%s\n' '找不到 python3，无法管理后台续接。' >&2
    exit 127
fi

exec python3 -I "$(dirname -- "${BASH_SOURCE[0]}")/handoff.py" "$@"
