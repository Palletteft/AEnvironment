#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ENV_FILE="${BUILD_BOT_ENV_FILE:-/data/build-bot/config/build-bot.env}"

if [[ -f "${ENV_FILE}" ]]; then
  set -a
  # shellcheck disable=SC1090
  source "${ENV_FILE}"
  set +a
fi

PORT="${BUILD_BOT_PORT:-8089}"
WORKERS="${BUILD_BOT_WORKERS:-auto}"
WORKER_PER_CPU="${BUILD_BOT_WORKER_PER_CPU:-1.2}"
WORK_DIR="${BUILD_BOT_WORK_DIR:-/data/build-bot/workspace}"
STORE_DIR="${BUILD_BOT_STORE_DIR:-/data/build-bot/tasks}"
LOG_DIR="${BUILD_BOT_LOG_DIR:-/data/build-bot/log}"
ENVHUB_BASE="${BUILD_BOT_ENVHUB:-https://compass.llm.shopee.io/aenv-envhub}"
TASK_TIMEOUT="${BUILD_BOT_TASK_TIMEOUT:-90m}"
AENV_VENV="${BUILD_BOT_AENV_VENV:-/data/build-bot/repo/.venv}"
EXTRA_PATH="${BUILD_BOT_EXTRA_PATH:-${HOME}/go/bin:${HOME}/.local/bin:${HOME}/bin}"
COSIGN_COMMAND="${BUILD_BOT_COSIGN_COMMAND:-cosign}"
COSIGN_KEY="${BUILD_BOT_COSIGN_KEY:-}"
DISK_SOFT_PERCENT="${BUILD_BOT_DISK_SOFT_PERCENT:-80}"
DISK_HARD_PERCENT="${BUILD_BOT_DISK_HARD_PERCENT:-90}"
DISK_RESUME_PERCENT="${BUILD_BOT_DISK_RESUME_PERCENT:-70}"
POST_BUILD_GC_PERCENT="${BUILD_BOT_POST_BUILD_GC_PERCENT:-75}"
GC_INTERVAL="${BUILD_BOT_GC_INTERVAL:-5m}"
GC_IDLE_FOR="${BUILD_BOT_GC_IDLE_FOR:-1m}"
GC_TARGET_PERCENT="${BUILD_BOT_GC_TARGET_PERCENT:-70}"
DOCKER_POOLS_JSON="${BUILD_BOT_DOCKER_POOLS_JSON:-}"

: "${BUILD_BOT_PIPELINE_API_KEY:?BUILD_BOT_PIPELINE_API_KEY is required}"

if [[ "${WORKERS}" == "auto" ]]; then
  if ! [[ "${WORKER_PER_CPU}" =~ ^[0-9]+([.][0-9]+)?$ ]]; then
    echo "BUILD_BOT_WORKER_PER_CPU must be a positive number, got ${WORKER_PER_CPU}" >&2
    exit 1
  fi
  if command -v nproc >/dev/null 2>&1; then
    CPU_COUNT="$(nproc)"
  elif command -v getconf >/dev/null 2>&1; then
    CPU_COUNT="$(getconf _NPROCESSORS_ONLN)"
  else
    CPU_COUNT="1"
  fi
  WORKERS="$(awk -v cpu="${CPU_COUNT}" -v ratio="${WORKER_PER_CPU}" 'BEGIN { v = cpu * ratio; if (v < 1) v = 1; printf "%d", int(v == int(v) ? v : int(v) + 1) }')"
fi
if ! [[ "${WORKERS}" =~ ^[0-9]+$ ]] || [[ "${WORKERS}" -lt 1 ]]; then
  echo "BUILD_BOT_WORKERS must be auto or a positive integer, got ${WORKERS}" >&2
  exit 1
fi

mkdir -p "${WORK_DIR}" "${STORE_DIR}" "${LOG_DIR}"
export PATH="${AENV_VENV}/bin:${EXTRA_PATH}:/usr/local/bin:/usr/bin:/bin:${PATH}"

EXTRA_ARGS=()
if [[ -n "${DOCKER_POOLS_JSON}" ]]; then
  EXTRA_ARGS+=(--docker-pools-json "${DOCKER_POOLS_JSON}")
fi

exec "${ROOT_DIR}/server" \
  --port "${PORT}" \
  --workers "${WORKERS}" \
  --work-dir "${WORK_DIR}" \
  --store-dir "${STORE_DIR}" \
  --envhub "${ENVHUB_BASE}" \
  --task-timeout "${TASK_TIMEOUT}" \
  --pipeline-api-key "${BUILD_BOT_PIPELINE_API_KEY}" \
  --sandbox-api-key "${SANDBOX_API_KEY:-}" \
  --sandbox-api-url "${SANDBOX_API_URL:-}" \
  --cosign-command "${COSIGN_COMMAND}" \
  --cosign-key "${COSIGN_KEY}" \
  --disk-soft-percent "${DISK_SOFT_PERCENT}" \
  --disk-hard-percent "${DISK_HARD_PERCENT}" \
  --disk-resume-percent "${DISK_RESUME_PERCENT}" \
  --post-build-gc-percent "${POST_BUILD_GC_PERCENT}" \
  --gc-interval "${GC_INTERVAL}" \
  --gc-idle-for "${GC_IDLE_FOR}" \
  --gc-target-percent "${GC_TARGET_PERCENT}" \
  "${EXTRA_ARGS[@]}" \
  "$@"
