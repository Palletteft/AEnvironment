#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "${SCRIPT_DIR}/../.." && pwd)"

DEPLOY_ROOT="${BUILD_BOT_DEPLOY_ROOT:-/data/build-bot}"
TARGET_REPO="${BUILD_BOT_DEPLOY_REPO:-${DEPLOY_ROOT}/repo}"
ENV_FILE="${BUILD_BOT_DEPLOY_ENV_FILE:-${DEPLOY_ROOT}/config/build-bot.env}"
SERVICE_NAME="${BUILD_BOT_SERVICE_NAME:-build-bot.service}"
SERVICE_TARGET="${BUILD_BOT_SERVICE_TARGET:-/etc/systemd/system/${SERVICE_NAME}}"
BUILD_USER="${BUILD_BOT_BUILD_USER:-${SUDO_USER:-}}"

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
DOCKER_HUB_ENV_FILE="${BUILD_BOT_DOCKER_HUB_ENV_FILE:-${REPO_ROOT}/build-bot/docker-hub.env}"
if [[ -f "${DOCKER_HUB_ENV_FILE}" ]]; then
  set -a
  # shellcheck disable=SC1090
  source "${DOCKER_HUB_ENV_FILE}"
  set +a
fi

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
BUILD_OUTPUT_DIR="$(mktemp -d /tmp/build-bot-server.XXXXXX)"
BUILD_OUTPUT="${BUILD_OUTPUT_DIR}/server"
GO_BUILD_ENV=()
if [[ -n "${BUILD_BOT_GOWORK:-}" ]]; then
	GO_BUILD_ENV+=(GOWORK="${BUILD_BOT_GOWORK}")
fi
if [[ "${EUID}" -eq 0 && -n "${BUILD_USER}" && "${BUILD_USER}" != "root" ]] && id -u "${BUILD_USER}" >/dev/null 2>&1; then
	echo "Building build-bot as ${BUILD_USER}."
	chown "${BUILD_USER}" "${BUILD_OUTPUT_DIR}"
	sudo -H -u "${BUILD_USER}" env \
		GOCACHE="${BUILD_BOT_GO_CACHE:-/tmp/aenv-go-build-cache-${BUILD_USER}}" \
		"${GO_BUILD_ENV[@]}" \
		go build -o "${BUILD_OUTPUT}" .
else
	env "${GO_BUILD_ENV[@]}" go build -o "${BUILD_OUTPUT}" .
fi
install -m 0755 "${BUILD_OUTPUT}" server
rm -rf "${BUILD_OUTPUT_DIR}"
popd >/dev/null

sudo install -m 0644 "${SCRIPT_DIR}/build-bot.service" "${SERVICE_TARGET}"
sudo systemctl daemon-reload
sudo systemctl enable "${SERVICE_NAME}"

if [[ -n "${DOCKER_HUB_USERNAME:-}" && -n "${DOCKER_HUB_PASSWORD:-}" ]]; then
  SERVICE_USER="$(awk -F= '/^User=/{print $2}' "${SCRIPT_DIR}/build-bot.service" | tail -n1)"
  SERVICE_GROUP="$(awk -F= '/^Group=/{print $2}' "${SCRIPT_DIR}/build-bot.service" | tail -n1)"
  SERVICE_USER="${SERVICE_USER:-root}"
  SERVICE_GROUP="${SERVICE_GROUP:-${SERVICE_USER}}"
  echo "Logging in to Docker Hub as root and ${SERVICE_USER}."
  sudo install -d -m 0700 /root/.docker
  printf '%s' "${DOCKER_HUB_PASSWORD}" | sudo docker login -u "${DOCKER_HUB_USERNAME}" --password-stdin
  if id -u "${SERVICE_USER}" >/dev/null 2>&1; then
    SERVICE_HOME="$(getent passwd "${SERVICE_USER}" | cut -d: -f6)"
    if [[ -n "${SERVICE_HOME}" ]]; then
      sudo install -d -m 0700 -o "${SERVICE_USER}" -g "${SERVICE_GROUP}" "${SERVICE_HOME}/.docker"
      printf '%s' "${DOCKER_HUB_PASSWORD}" | sudo -H -u "${SERVICE_USER}" docker login -u "${DOCKER_HUB_USERNAME}" --password-stdin
    fi
  fi
else
  echo "Skipping Docker Hub login; DOCKER_HUB_USERNAME/PASSWORD were not provided."
fi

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
