#!/usr/bin/env bash
set -euo pipefail

log() {
  printf '[aenv-build-bot-pools] %s\n' "$*"
}

die() {
  printf '[aenv-build-bot-pools] ERROR: %s\n' "$*" >&2
  exit 1
}

if [[ "${EUID}" -ne 0 ]]; then
  die "Run as root because this script installs systemd services and starts dockerd instances"
fi

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
DEPLOY_ROOT="${BUILD_BOT_DEPLOY_ROOT:-/data/build-bot}"
REPO_ROOT="${BUILD_BOT_DEPLOY_REPO:-${DEPLOY_ROOT}/repo}"
BASE_ENV_FILE="${BUILD_BOT_BASE_ENV_FILE:-${DEPLOY_ROOT}/config/build-bot.env}"
POOL_COUNT="${AENV_BUILD_BOT_POOL_COUNT:-4}"
POOL_WORKERS="${AENV_BUILD_BOT_POOL_WORKERS:-8}"
SERVICE_USER="${BUILD_BOT_SERVICE_USER:-SDE}"
SERVICE_GROUP="${BUILD_BOT_SERVICE_GROUP:-toc}"

[[ "${POOL_COUNT}" =~ ^[0-9]+$ ]] || die "AENV_BUILD_BOT_POOL_COUNT must be numeric"
((POOL_COUNT > 0)) || die "AENV_BUILD_BOT_POOL_COUNT must be greater than 0"
[[ "${POOL_WORKERS}" =~ ^[0-9]+$ ]] || die "AENV_BUILD_BOT_POOL_WORKERS must be numeric"
((POOL_WORKERS > 0)) || die "AENV_BUILD_BOT_POOL_WORKERS must be greater than 0"
[[ -f "${BASE_ENV_FILE}" ]] || die "Base env file not found: ${BASE_ENV_FILE}"
[[ -x "${REPO_ROOT}/build-bot/server" ]] || die "build-bot server binary not found: ${REPO_ROOT}/build-bot/server"

if ! id -u "${SERVICE_USER}" >/dev/null 2>&1; then
  die "Service user ${SERVICE_USER} does not exist"
fi
if ! getent group "${SERVICE_GROUP}" >/dev/null 2>&1; then
  SERVICE_GROUP="$(id -gn "${SERVICE_USER}")"
fi
SERVICE_HOME="$(getent passwd "${SERVICE_USER}" | cut -d: -f6)"
[[ -n "${SERVICE_HOME}" ]] || die "Cannot resolve home for ${SERVICE_USER}"

set -a
# shellcheck disable=SC1090
source "${BASE_ENV_FILE}"
set +a

if [[ -f "${SCRIPT_DIR}/aenv-docker@.service" ]]; then
  install -m 0644 "${SCRIPT_DIR}/aenv-docker@.service" /etc/systemd/system/aenv-docker@.service
else
  cat >/etc/systemd/system/aenv-docker@.service <<'EOF'
[Unit]
Description=AEnv Docker daemon pool %i
After=network-online.target containerd.service
Wants=network-online.target containerd.service

[Service]
Type=notify
ExecStartPre=/bin/mkdir -p /run/aenv-docker /data/docker-%i
ExecStartPre=/bin/bash -lc 'ip link show aenvbr%i >/dev/null 2>&1 || ip link add name aenvbr%i type bridge; ip addr show dev aenvbr%i | grep -q "172.30.%i.1/24" || ip addr add 172.30.%i.1/24 dev aenvbr%i; ip link set aenvbr%i up'
ExecStart=/usr/bin/dockerd \
  --host=unix:///run/aenv-docker/docker-%i.sock \
  --data-root=/data/docker-%i \
  --exec-root=/run/aenv-docker/exec-%i \
  --pidfile=/run/aenv-docker/docker-%i.pid \
  --bridge=aenvbr%i \
  --fixed-cidr=172.30.%i.0/24 \
  --default-address-pool=base=172.31.%i.0/24,size=24
Restart=always
RestartSec=5
LimitNOFILE=1048576
LimitNPROC=infinity
TasksMax=infinity

[Install]
WantedBy=multi-user.target
EOF
fi

cat >/etc/systemd/system/build-bot.service <<'EOF'
[Unit]
Description=AEnvironment build-bot
After=network-online.target aenv-docker@1.service aenv-docker@2.service aenv-docker@3.service aenv-docker@4.service
Wants=network-online.target

[Service]
Type=simple
User=SDE
Group=toc
WorkingDirectory=/data/build-bot/repo/build-bot
EnvironmentFile=/data/build-bot/config/build-bot.env
ExecStartPre=/bin/bash -lc 'mkdir -p "${BUILD_BOT_WORK_DIR}" "${BUILD_BOT_STORE_DIR}" "${BUILD_BOT_LOG_DIR}"'
ExecStart=/bin/bash -lc 'if [[ -x /data/build-bot/repo/build-bot/start-prod.sh ]]; then exec /data/build-bot/repo/build-bot/start-prod.sh; fi; export PATH="${BUILD_BOT_AENV_VENV}/bin:${BUILD_BOT_EXTRA_PATH}:/usr/local/bin:/usr/bin:/bin:${PATH}"; exec /data/build-bot/repo/build-bot/server --port "${BUILD_BOT_PORT}" --workers "${BUILD_BOT_WORKERS}" --work-dir "${BUILD_BOT_WORK_DIR}" --store-dir "${BUILD_BOT_STORE_DIR}" --envhub "${BUILD_BOT_ENVHUB}" --task-timeout "${BUILD_BOT_TASK_TIMEOUT}" --pipeline-api-key "${BUILD_BOT_PIPELINE_API_KEY}" --docker-pools-json "${BUILD_BOT_DOCKER_POOLS_JSON}"'
Restart=always
RestartSec=5
TimeoutStopSec=120
KillSignal=SIGTERM

[Install]
WantedBy=multi-user.target
EOF
sed -i.bak \
  -e "s/^User=.*/User=${SERVICE_USER}/" \
  -e "s/^Group=.*/Group=${SERVICE_GROUP}/" \
  /etc/systemd/system/build-bot.service

docker_pools_json="${DEPLOY_ROOT}/config/docker-pools.json"
for i in $(seq 1 "${POOL_COUNT}"); do
  pool_root="${DEPLOY_ROOT}/pools/${i}"
  pool_home="${pool_root}/home"
  docker_socket="unix:///run/aenv-docker/docker-${i}.sock"

  log "Preparing pool ${i}: docker=${docker_socket}"
  install -d -m 0755 -o "${SERVICE_USER}" -g "${SERVICE_GROUP}" \
    "${pool_root}/workspace" \
    "${pool_home}" \
    "${pool_home}/.aenv"

  python3 - "${SERVICE_HOME}/.aenv/cli_config.json" "${pool_home}/.aenv/cli_config.json" "${docker_socket}" <<'PY'
import json
import os
import sys

src, dst, docker_socket = sys.argv[1:4]
if os.path.exists(src):
    with open(src, "r", encoding="utf-8") as f:
        config = json.load(f)
else:
    config = {"global_mode": "local", "build_config": {"type": "local"}}
build = config.setdefault("build_config", {})
build.setdefault("build_args", {})["socket"] = docker_socket
tmp = f"{dst}.tmp"
with open(tmp, "w", encoding="utf-8") as f:
    json.dump(config, f, indent=2)
    f.write("\n")
os.replace(tmp, dst)
PY
  chown "${SERVICE_USER}:${SERVICE_GROUP}" "${pool_home}/.aenv/cli_config.json"
  chmod 0600 "${pool_home}/.aenv/cli_config.json"

  if [[ -d "${SERVICE_HOME}/.docker" ]]; then
    rm -rf "${pool_home}/.docker"
    cp -a "${SERVICE_HOME}/.docker" "${pool_home}/.docker"
    chown -R "${SERVICE_USER}:${SERVICE_GROUP}" "${pool_home}/.docker"
  fi
done

python3 - "${docker_pools_json}" "${DEPLOY_ROOT}" "${POOL_COUNT}" "${POOL_WORKERS}" <<'PY'
import json
import sys

path, deploy_root, pool_count, workers = sys.argv[1:5]
pools = []
for idx in range(1, int(pool_count) + 1):
    pools.append({
        "id": f"pool-{idx}",
        "socket": f"unix:///run/aenv-docker/docker-{idx}.sock",
        "work_dir": f"{deploy_root}/pools/{idx}/workspace",
        "home_dir": f"{deploy_root}/pools/{idx}/home",
        "workers": int(workers),
    })
with open(path, "w", encoding="utf-8") as f:
    json.dump(pools, f, separators=(",", ":"))
    f.write("\n")
PY
chmod 0600 "${docker_pools_json}"

python3 - "${BASE_ENV_FILE}" "${docker_pools_json}" <<'PY'
import pathlib
import shlex
import sys

env_path = pathlib.Path(sys.argv[1])
json_path = pathlib.Path(sys.argv[2])
pools_json = json_path.read_text(encoding="utf-8").strip()
updates = {"BUILD_BOT_DOCKER_POOLS_JSON": pools_json}
lines = env_path.read_text(encoding="utf-8").splitlines()
seen = set()
out = []
for line in lines:
    key = line.split("=", 1)[0] if "=" in line else ""
    if key in updates:
        out.append(f"{key}={shlex.quote(updates[key])}")
        seen.add(key)
    else:
        out.append(line)
for key, value in updates.items():
    if key not in seen:
        out.append(f"{key}={shlex.quote(value)}")
env_path.write_text("\n".join(out) + "\n", encoding="utf-8")
PY

systemctl daemon-reload
systemctl enable containerd >/dev/null 2>&1 || true
systemctl start containerd >/dev/null 2>&1 || true

for i in $(seq 1 "${POOL_COUNT}"); do
  systemctl enable --now "aenv-docker@${i}.service"
done

for i in $(seq 1 "${POOL_COUNT}"); do
  systemctl disable --now "build-bot@${i}.service" >/dev/null 2>&1 || true
done
systemctl enable --now build-bot.service

port="${BUILD_BOT_PORT:-8089}"
ok=0
for _ in $(seq 1 45); do
  if curl -fsS "http://127.0.0.1:${port}/api/tasks?page=1&limit=1" >/dev/null; then
    ok=1
    break
  fi
  sleep 2
done
[[ "${ok}" == "1" ]] || die "shared build-bot did not become ready on port ${port}"

host_ip="$(hostname -I 2>/dev/null | awk '{print $1}')"
[[ -n "${host_ip}" ]] || host_ip="$(hostname -f 2>/dev/null || hostname)"
log "DONE host=${host_ip} shared_build_bot=http://${host_ip}:${port} docker_pools=${POOL_COUNT}"
