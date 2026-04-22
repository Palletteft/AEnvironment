#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
PORT="${BUILD_BOT_PORT:-8089}"
WORKERS="${BUILD_BOT_WORKERS:-10}"
WORK_DIR="${BUILD_BOT_WORK_DIR:-${ROOT_DIR}/workspace}"
STORE_DIR="${BUILD_BOT_STORE_DIR:-${ROOT_DIR}/tasks}"
ENVHUB_BASE="${BUILD_BOT_ENVHUB:-https://compass.llm.test.shopee.io/aenv-envhub}"
TASK_TIMEOUT="${BUILD_BOT_TASK_TIMEOUT:-90m}"
AENV_VENV="${BUILD_BOT_AENV_VENV:-${ROOT_DIR}/../.venv}"
EXTRA_PATH="${BUILD_BOT_EXTRA_PATH:-${HOME}/go/bin:${HOME}/.local/bin:${HOME}/bin}"

if [[ -f "${AENV_VENV}/bin/activate" ]]; then
  # Keep `aenv` in PATH for build execution inside the worker subprocesses.
  # shellcheck disable=SC1090
  source "${AENV_VENV}/bin/activate"
fi

export PATH="${AENV_VENV}/bin:${EXTRA_PATH}:/usr/local/bin:/usr/bin:/bin:${PATH}"

if pids="$(lsof -t -iTCP:"${PORT}" -sTCP:LISTEN 2>/dev/null)"; then
  kill ${pids}
  sleep 2
  if pids="$(lsof -t -iTCP:"${PORT}" -sTCP:LISTEN 2>/dev/null)"; then
    kill -9 ${pids}
  fi
fi

: "${BUILD_BOT_PIPELINE_API_KEY:?BUILD_BOT_PIPELINE_API_KEY is required}"

mkdir -p "${WORK_DIR}" "${STORE_DIR}"
GOWORK=off go build -o "${ROOT_DIR}/server" "${ROOT_DIR}"

nohup "${ROOT_DIR}/server" \
  --port "${PORT}" \
  --workers "${WORKERS}" \
  --work-dir "${WORK_DIR}" \
  --store-dir "${STORE_DIR}" \
  --envhub "${ENVHUB_BASE}" \
  --task-timeout "${TASK_TIMEOUT}" \
  --pipeline-api-key="${BUILD_BOT_PIPELINE_API_KEY}" \
  "$@" \
  > "${ROOT_DIR}/server.log" 2>&1 &

echo "build-bot started on :${PORT} (pid $!)"
