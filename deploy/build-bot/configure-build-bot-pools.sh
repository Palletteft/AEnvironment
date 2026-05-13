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
POOL_WORKERS="${AENV_BUILD_BOT_POOL_WORKERS:-auto}"
SERVICE_USER="${BUILD_BOT_SERVICE_USER:-SDE}"
SERVICE_GROUP="${BUILD_BOT_SERVICE_GROUP:-toc}"
DOCKER_CREDENTIALS_FILE="${BUILD_BOT_DOCKER_CREDENTIALS_FILE:-}"
DISABLE_EXTRA_POOLS="${AENV_BUILD_BOT_DISABLE_EXTRA_POOLS:-1}"
MAX_POOL_CLEANUP="${AENV_BUILD_BOT_MAX_POOL_CLEANUP:-128}"
BUILD_BACKEND="${AENV_BUILD_BOT_BUILD_BACKEND:-}"

[[ "${POOL_COUNT}" =~ ^[0-9]+$ ]] || die "AENV_BUILD_BOT_POOL_COUNT must be numeric"
((POOL_COUNT > 0)) || die "AENV_BUILD_BOT_POOL_COUNT must be greater than 0"
[[ "${MAX_POOL_CLEANUP}" =~ ^[0-9]+$ ]] || die "AENV_BUILD_BOT_MAX_POOL_CLEANUP must be numeric"
((MAX_POOL_CLEANUP >= POOL_COUNT)) || MAX_POOL_CLEANUP="${POOL_COUNT}"
if [[ "${POOL_WORKERS}" == "auto" ]]; then
  if command -v nproc >/dev/null 2>&1; then
    cpu_count="$(nproc)"
  elif command -v getconf >/dev/null 2>&1; then
    cpu_count="$(getconf _NPROCESSORS_ONLN)"
  else
    cpu_count="1"
  fi
  POOL_WORKERS="$(awk -v cpu="${cpu_count}" -v pools="${POOL_COUNT}" 'BEGIN { v = cpu / pools; if (v < 1) v = 1; printf "%d", int(v == int(v) ? v : int(v) + 1) }')"
  log "Auto-selected ${POOL_WORKERS} worker(s) per pool from ${cpu_count} CPU(s) and ${POOL_COUNT} pool(s)"
else
  [[ "${POOL_WORKERS}" =~ ^[0-9]+$ ]] || die "AENV_BUILD_BOT_POOL_WORKERS must be numeric or auto"
  ((POOL_WORKERS > 0)) || die "AENV_BUILD_BOT_POOL_WORKERS must be greater than 0"
fi
TOTAL_WORKERS=$((POOL_COUNT * POOL_WORKERS))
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
After=network-online.target aenv-containerd@%i.service
Wants=network-online.target aenv-containerd@%i.service

[Service]
Type=notify
ExecStartPre=/bin/mkdir -p /run/aenv-docker /data/docker-%i
ExecStartPre=/bin/bash -lc 'ip link show aenvbr%i >/dev/null 2>&1 || ip link add name aenvbr%i type bridge; ip addr show dev aenvbr%i | grep -q "172.30.%i.1/24" || ip addr add 172.30.%i.1/24 dev aenvbr%i; ip link set aenvbr%i up'
ExecStart=/usr/bin/dockerd \
  --config-file=/dev/null \
  --containerd=/run/aenv-docker/containerd-%i/containerd.sock \
  --containerd-namespace=moby-%i \
  --containerd-plugins-namespace=plugins.moby-%i \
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

if [[ -f "${SCRIPT_DIR}/aenv-containerd@.service" ]]; then
  install -m 0644 "${SCRIPT_DIR}/aenv-containerd@.service" /etc/systemd/system/aenv-containerd@.service
else
  cat >/etc/systemd/system/aenv-containerd@.service <<'EOF'
[Unit]
Description=AEnv containerd pool %i
After=network.target dbus.service

[Service]
ExecStartPre=-/sbin/modprobe overlay
ExecStartPre=/bin/mkdir -p /run/aenv-docker/containerd-%i /data/containerd-%i/root /run/aenv-docker/containerd-%i/state
ExecStart=/usr/bin/containerd \
  --config /dev/null \
  --address /run/aenv-docker/containerd-%i/containerd.sock \
  --root /data/containerd-%i/root \
  --state /run/aenv-docker/containerd-%i/state \
  --log-level info
Type=notify
Delegate=yes
KillMode=process
Restart=always
RestartSec=5
LimitNPROC=infinity
LimitCORE=infinity
TasksMax=infinity
OOMScoreAdjust=-999

[Install]
WantedBy=multi-user.target
EOF
fi

after_units="network-online.target"
wants_units="network-online.target"
for i in $(seq 1 "${POOL_COUNT}"); do
  after_units+=" aenv-containerd@${i}.service"
  wants_units+=" aenv-containerd@${i}.service"
  after_units+=" aenv-docker@${i}.service"
  wants_units+=" aenv-docker@${i}.service"
done

cat >/etc/systemd/system/build-bot.service <<EOF
[Unit]
Description=AEnvironment build-bot
After=${after_units}
Wants=${wants_units}

[Service]
Type=simple
User=${SERVICE_USER}
Group=${SERVICE_GROUP}
WorkingDirectory=/data/build-bot/repo/build-bot
EnvironmentFile=/data/build-bot/config/build-bot.env
ExecStartPre=/bin/bash -lc 'mkdir -p "\${BUILD_BOT_WORK_DIR}" "\${BUILD_BOT_STORE_DIR}" "\${BUILD_BOT_LOG_DIR}"'
ExecStart=/bin/bash -lc 'if [[ -x /data/build-bot/repo/build-bot/start-prod.sh ]]; then exec /data/build-bot/repo/build-bot/start-prod.sh; fi; export PATH="\${BUILD_BOT_AENV_VENV}/bin:\${BUILD_BOT_EXTRA_PATH}:/usr/local/bin:/usr/bin:/bin:\${PATH}"; exec /data/build-bot/repo/build-bot/server --port "\${BUILD_BOT_PORT}" --workers "\${BUILD_BOT_WORKERS}" --work-dir "\${BUILD_BOT_WORK_DIR}" --store-dir "\${BUILD_BOT_STORE_DIR}" --envhub "\${BUILD_BOT_ENVHUB}" --task-timeout "\${BUILD_BOT_TASK_TIMEOUT}" --pipeline-api-key "\${BUILD_BOT_PIPELINE_API_KEY}" --docker-pools-json "\${BUILD_BOT_DOCKER_POOLS_JSON}"'
Restart=always
RestartSec=5
TimeoutStopSec=120
KillSignal=SIGTERM

[Install]
WantedBy=multi-user.target
EOF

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

  python3 - "${SERVICE_HOME}/.aenv/cli_config.json" "${pool_home}/.aenv/cli_config.json" "${docker_socket}" "${BUILD_BACKEND}" <<'PY'
import json
import os
import sys

src, dst, docker_socket, build_backend = sys.argv[1:5]
if os.path.exists(src):
    with open(src, "r", encoding="utf-8") as f:
        config = json.load(f)
else:
    config = {"global_mode": "local", "build_config": {"type": "local"}}
build = config.setdefault("build_config", {})
build_args = build.setdefault("build_args", {})
build_args["socket"] = docker_socket
if build_backend:
    build_args["backend"] = build_backend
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

  if [[ -n "${DOCKER_CREDENTIALS_FILE}" ]]; then
    [[ -f "${DOCKER_CREDENTIALS_FILE}" ]] || die "Docker credentials file not found: ${DOCKER_CREDENTIALS_FILE}"
    install -d -m 0700 -o "${SERVICE_USER}" -g "${SERVICE_GROUP}" "${pool_home}/.docker"
    python3 - "${DOCKER_CREDENTIALS_FILE}" "${pool_home}/.docker/config.json" <<'PY'
import base64
import json
import os
import pathlib
import sys

src = pathlib.Path(sys.argv[1])
dst = pathlib.Path(sys.argv[2])
text = src.read_text(encoding="utf-8")

def load_config(raw):
    try:
        import yaml  # type: ignore

        return yaml.safe_load(raw) or {}
    except Exception:
        data = {}
        stack = [(0, data)]
        for line in raw.splitlines():
            stripped = line.split("#", 1)[0].rstrip()
            if not stripped or ":" not in stripped:
                continue
            indent = len(line) - len(line.lstrip(" "))
            key, value = stripped.strip().split(":", 1)
            value = value.strip()
            while stack and indent < stack[-1][0]:
                stack.pop()
            current = stack[-1][1]
            if value == "":
                child = {}
                current[key] = child
                stack.append((indent + 2, child))
            else:
                current[key] = value.strip("'\"")
        return data

data = load_config(text)
credentials = data.get("credentials", data) if isinstance(data, dict) else {}
if not isinstance(credentials, dict):
    raise SystemExit("credentials must be a mapping")
username = credentials.get("docker_username")
password = credentials.get("docker_password")
if not username or not password:
    raise SystemExit("credentials.docker_username/docker_password not found")

config = {}
if dst.exists():
    try:
        config = json.loads(dst.read_text(encoding="utf-8"))
    except Exception:
        config = {}
auths = config.setdefault("auths", {})
encoded = base64.b64encode(f"{username}:{password}".encode("utf-8")).decode("ascii")
for registry in ("https://index.docker.io/v1/", "docker.io"):
    auths[registry] = {"auth": encoded}
tmp = dst.with_suffix(".tmp")
tmp.write_text(json.dumps(config, indent=2) + "\n", encoding="utf-8")
os.replace(tmp, dst)
PY
    chown "${SERVICE_USER}:${SERVICE_GROUP}" "${pool_home}/.docker/config.json"
    chmod 0600 "${pool_home}/.docker/config.json"
    log "Installed Docker Hub auth for pool ${i}"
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
import json
import pathlib
import shlex
import sys

env_path = pathlib.Path(sys.argv[1])
json_path = pathlib.Path(sys.argv[2])
pools_json = json_path.read_text(encoding="utf-8").strip()
total_workers = str(sum(int(pool.get("workers", 0)) for pool in json.loads(pools_json)))
updates = {
    "BUILD_BOT_DOCKER_POOLS_JSON": pools_json,
    "BUILD_BOT_WORKERS": total_workers,
}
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
for i in $(seq 1 "${POOL_COUNT}"); do
  systemctl enable "aenv-containerd@${i}.service" >/dev/null
  systemctl restart "aenv-containerd@${i}.service"
  systemctl enable "aenv-docker@${i}.service" >/dev/null
  systemctl restart "aenv-docker@${i}.service"
done

if [[ "${DISABLE_EXTRA_POOLS}" == "1" && "${MAX_POOL_CLEANUP}" -gt "${POOL_COUNT}" ]]; then
  for i in $(seq $((POOL_COUNT + 1)) "${MAX_POOL_CLEANUP}"); do
    systemctl disable --now "aenv-docker@${i}.service" >/dev/null 2>&1 || true
    systemctl disable --now "aenv-containerd@${i}.service" >/dev/null 2>&1 || true
  done
fi

for i in $(seq 1 "${POOL_COUNT}"); do
  systemctl disable --now "build-bot@${i}.service" >/dev/null 2>&1 || true
done
systemctl enable build-bot.service >/dev/null
systemctl restart build-bot.service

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
log "DONE host=${host_ip} shared_build_bot=http://${host_ip}:${port} docker_pools=${POOL_COUNT} total_workers=${TOTAL_WORKERS}"
