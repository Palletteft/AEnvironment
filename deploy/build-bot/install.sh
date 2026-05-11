#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "${SCRIPT_DIR}/../.." && pwd)"

DEPLOY_ROOT="${BUILD_BOT_DEPLOY_ROOT:-/data/build-bot}"
TARGET_REPO="${BUILD_BOT_DEPLOY_REPO:-${DEPLOY_ROOT}/repo}"
ENV_FILE="${BUILD_BOT_DEPLOY_ENV_FILE:-${DEPLOY_ROOT}/config/build-bot.env}"
SERVICE_NAME="${BUILD_BOT_SERVICE_NAME:-build-bot.service}"
SERVICE_TARGET="${BUILD_BOT_SERVICE_TARGET:-/etc/systemd/system/${SERVICE_NAME}}"

mkdir -p "${DEPLOY_ROOT}/backup" "${DEPLOY_ROOT}/config" "${DEPLOY_ROOT}/log" "${DEPLOY_ROOT}/tasks" "${DEPLOY_ROOT}/workspace"

if [[ ! -f "${ENV_FILE}" ]]; then
  cp "${REPO_ROOT}/build-bot/build-bot.env.example" "${ENV_FILE}"
  echo "Created ${ENV_FILE}. Fill BUILD_BOT_PIPELINE_API_KEY before starting the service."
fi

set -a
# shellcheck disable=SC1090
source "${ENV_FILE}"
set +a

BUILD_BOT_PORT="${BUILD_BOT_PORT:-8089}"

sudo systemctl stop "${SERVICE_NAME}" || true
sudo env \
  AENV_CONFIGURE_DOCKER_STORAGE="${AENV_CONFIGURE_DOCKER_STORAGE:-1}" \
  AENV_DOCKER_DATA_ROOT="${AENV_DOCKER_DATA_ROOT:-/data/docker/docker}" \
  AENV_CONTAINERD_ROOT="${AENV_CONTAINERD_ROOT:-/data/docker/containerd}" \
  AENV_CREATE_DOCKER_STORAGE_BASE="${AENV_CREATE_DOCKER_STORAGE_BASE:-0}" \
  bash "${SCRIPT_DIR}/configure-docker-storage.sh"

rsync -a --delete \
  --exclude '.git/' \
  --exclude '.idea/' \
  --exclude '.pytest_cache/' \
  --exclude '.venv/' \
  --exclude '__pycache__/' \
  --exclude 'build-bot/server' \
  --exclude 'build-bot/server.log' \
  --exclude 'build-bot/tasks/' \
  --exclude 'build-bot/workspace/' \
  "${REPO_ROOT}/" "${TARGET_REPO}/"

pushd "${TARGET_REPO}/build-bot" >/dev/null
GOWORK=off go build -o server .
popd >/dev/null

sudo install -m 0644 "${SCRIPT_DIR}/build-bot.service" "${SERVICE_TARGET}"
sudo systemctl daemon-reload
sudo systemctl enable "${SERVICE_NAME}"
if pids="$(lsof -t -iTCP:"${BUILD_BOT_PORT}" -sTCP:LISTEN 2>/dev/null)"; then
  sudo kill ${pids} || true
  sleep 2
  if pids="$(lsof -t -iTCP:"${BUILD_BOT_PORT}" -sTCP:LISTEN 2>/dev/null)"; then
    sudo kill -9 ${pids} || true
  fi
fi
sudo systemctl restart "${SERVICE_NAME}"
sudo systemctl --no-pager --full status "${SERVICE_NAME}" || true

echo
echo "Waiting for health endpoint on :${BUILD_BOT_PORT} ..."
for _ in $(seq 1 45); do
  if curl -fsS "http://127.0.0.1:${BUILD_BOT_PORT}/api/tasks?page=1&limit=1" >/dev/null; then
    echo "Health probe succeeded: http://127.0.0.1:${BUILD_BOT_PORT}/api/tasks?page=1&limit=1"
    exit 0
  fi
  sleep 2
done

echo "Health probe failed: http://127.0.0.1:${BUILD_BOT_PORT}/api/tasks?page=1&limit=1" >&2
exit 1
