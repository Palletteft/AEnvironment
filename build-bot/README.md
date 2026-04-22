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
  The current default is `10`. Adjust it via the env file if the host or workload changes.
- `BUILD_BOT_WORK_DIR`
- `BUILD_BOT_STORE_DIR`
- `BUILD_BOT_ENVHUB`
- `BUILD_BOT_TASK_TIMEOUT`
- `BUILD_BOT_AENV_VENV`
- `BUILD_BOT_EXTRA_PATH`
- `BUILD_BOT_PIPELINE_API_KEY`

## Recommended remote layout

For the current production host, prefer placing runtime state on `/data`:

- repo checkout: `/data/build-bot/repo`
- env file: `/data/build-bot/config/build-bot.env`
- logs: `/data/build-bot/log`
- tasks: `/data/build-bot/tasks`
- workspace: `/data/build-bot/workspace`

This avoids filling `/home` and `/`.

## Remote deployment

The repo includes deployment assets under [deploy/build-bot](../deploy/build-bot):

- `build-bot.service`
- `build-bot.env.example`
- `install.sh`

Typical flow on the remote host:

1. Check out or sync the `AEnvironment` repo.
2. Copy `deploy/build-bot/build-bot.env.example` to `/data/build-bot/config/build-bot.env` and fill the secrets.
3. Run `deploy/build-bot/install.sh`.
4. Verify with `systemctl status build-bot` and `curl http://127.0.0.1:8089/api/tasks?page=1&limit=1`.
