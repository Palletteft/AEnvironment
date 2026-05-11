#!/usr/bin/env bash
set -euo pipefail

log() {
  printf '[build-bot-docker-storage] %s\n' "$*"
}

die() {
  printf '[build-bot-docker-storage] ERROR: %s\n' "$*" >&2
  exit 1
}

have() {
  command -v "$1" >/dev/null 2>&1
}

if [[ "${AENV_CONFIGURE_DOCKER_STORAGE:-1}" != "1" ]]; then
  log "Skipping docker storage configuration because AENV_CONFIGURE_DOCKER_STORAGE is not 1"
  exit 0
fi

if [[ "${EUID}" -ne 0 ]]; then
  die "Run as root because this script writes /etc/docker and /etc/containerd"
fi

docker_data_root="${AENV_DOCKER_DATA_ROOT:-/data/docker/docker}"
containerd_root="${AENV_CONTAINERD_ROOT:-/data/docker/containerd}"
docker_data_base="$(dirname "$(dirname "${docker_data_root}")")"
containerd_base="$(dirname "$(dirname "${containerd_root}")")"

if [[ "${AENV_CREATE_DOCKER_STORAGE_BASE:-0}" != "1" ]]; then
  if [[ ! -d "${docker_data_base}" ]]; then
    die "Docker storage base ${docker_data_base} does not exist. Mount the data disk first, or set AENV_CREATE_DOCKER_STORAGE_BASE=1 to allow creating it."
  fi
  if [[ ! -d "${containerd_base}" ]]; then
    die "containerd storage base ${containerd_base} does not exist. Mount the data disk first, or set AENV_CREATE_DOCKER_STORAGE_BASE=1 to allow creating it."
  fi
fi

log "Configuring docker data-root=${docker_data_root} and containerd root=${containerd_root}"
install -d -m 0711 "$(dirname "${docker_data_root}")" "$(dirname "${containerd_root}")"
install -d -m 0711 "${docker_data_root}" "${containerd_root}"
install -d -m 0755 /etc/docker /etc/containerd

python3 - "${docker_data_root}" <<'PY'
import json
import os
import sys

path = "/etc/docker/daemon.json"
root = sys.argv[1]
config = {}
if os.path.exists(path) and os.path.getsize(path) > 0:
    with open(path, "r", encoding="utf-8") as f:
        config = json.load(f)
config["data-root"] = root
tmp = f"{path}.tmp"
with open(tmp, "w", encoding="utf-8") as f:
    json.dump(config, f, indent=2, sort_keys=True)
    f.write("\n")
os.replace(tmp, path)
PY

if [[ ! -s /etc/containerd/config.toml ]]; then
  if have containerd; then
    containerd config default >/etc/containerd/config.toml
  else
    cat >/etc/containerd/config.toml <<'EOF'
version = 2
root = "/var/lib/containerd"
state = "/run/containerd"
EOF
  fi
fi

python3 - "${containerd_root}" <<'PY'
import os
import re
import sys

path = "/etc/containerd/config.toml"
root = sys.argv[1]
with open(path, "r", encoding="utf-8") as f:
    text = f.read()
line = f'root = "{root}"'
if re.search(r'(?m)^root\s*=', text):
    text = re.sub(r'(?m)^root\s*=.*$', line, text, count=1)
else:
    text = line + "\n" + text
tmp = f"{path}.tmp"
with open(tmp, "w", encoding="utf-8") as f:
    f.write(text)
os.replace(tmp, path)
PY

systemctl stop docker >/dev/null 2>&1 || true
systemctl stop containerd >/dev/null 2>&1 || true
systemctl enable --now containerd >/dev/null 2>&1 || true
systemctl enable --now docker
docker info >/dev/null
log "Docker root dir: $(docker info --format '{{.DockerRootDir}}' 2>/dev/null || true)"
