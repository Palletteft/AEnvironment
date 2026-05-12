# build-bot

`build-bot` is the remote build worker used by `aenv build` when the client is configured to offload artifact builds to a dedicated host.

## Local development

```bash
cd build-bot
export BUILD_BOT_PIPELINE_API_KEY=...
./run.sh
```

Useful environment variables:

- `BUILD_BOT_PORT`
- `BUILD_BOT_WORKERS`
  The production default is `auto`, which uses `nproc * BUILD_BOT_WORKER_PER_CPU` rounded up.
- `BUILD_BOT_WORKER_PER_CPU`
  The production default is `1.2`.
- `BUILD_BOT_WORK_DIR`
- `BUILD_BOT_STORE_DIR`
- `BUILD_BOT_ENVHUB`
- `BUILD_BOT_TASK_TIMEOUT`
- `BUILD_BOT_AENV_VENV`
- `BUILD_BOT_EXTRA_PATH`
- `BUILD_BOT_PIPELINE_API_KEY`
- `BUILD_BOT_DOCKER_HUB_ENV_FILE`
  Optional Docker Hub credential file. The default production bootstrap path is
  `/data/build-bot/source/AEnvironment/build-bot/docker-hub.env`.
- `BUILD_BOT_DOCKER_HUB_ENV_ENC_FILE`
  Optional encrypted Docker Hub credential file. The default production path is
  `/data/build-bot/source/AEnvironment/build-bot/docker-hub.env.enc`.
- `BUILD_BOT_DOCKER_HUB_ENV_DECRYPT_KEY`
  Optional passphrase used to decrypt `BUILD_BOT_DOCKER_HUB_ENV_ENC_FILE`.

## Recommended remote layout

For the current production host, prefer placing runtime state on `/data`:

- repo checkout: `/data/build-bot/repo`
- env file: `/data/build-bot/config/build-bot.env`
- logs: `/data/build-bot/log`
- tasks: `/data/build-bot/tasks`
- workspace: `/data/build-bot/workspace`

This avoids filling `/home` and `/`.

Docker and containerd storage should also live on `/data` in production:

- Docker data-root: `/data/docker/docker`
- containerd root: `/data/docker/containerd`

The deploy script configures these paths by default. It requires `/data` to
already exist, then creates `/data/docker` as needed. Set
`AENV_CONFIGURE_DOCKER_STORAGE=0` to skip this step.

## Production startup

Production startup is maintained in this directory:

- `start-prod.sh`: starts the compiled `build-bot/server` with production flags.
- `build-bot.env.example`: default production environment file.

The default environment file path is `/data/build-bot/config/build-bot.env`.
Override it with `BUILD_BOT_ENV_FILE` when needed.

```bash
cd /data/build-bot/repo/build-bot
BUILD_BOT_ENV_FILE=/data/build-bot/config/build-bot.env ./start-prod.sh
```

## Remote deployment

The repo includes deployment assets under [deploy/build-bot](../deploy/build-bot):

- `build-bot.service`
- `install.sh`

Typical flow on the remote host:

1. Check out or sync the `AEnvironment` repo.
2. Copy `build-bot/build-bot.env.example` to `/data/build-bot/config/build-bot.env` and fill the secrets.
   For authenticated Docker Hub pulls, copy `build-bot/docker-hub.env.example`
   to `build-bot/docker-hub.env` in the `AEnvironment` checkout and fill
   `DOCKER_HUB_USERNAME` / `DOCKER_HUB_PASSWORD`. This file is git-ignored.
   Alternatively, keep only `build-bot/docker-hub.env.enc` in the checkout and
   set `BUILD_BOT_DOCKER_HUB_ENV_DECRYPT_KEY` during deployment.
3. Run `deploy/build-bot/install.sh`.
4. Verify with `systemctl status build-bot` and `curl http://127.0.0.1:8089/api/tasks?page=1&limit=1`.
