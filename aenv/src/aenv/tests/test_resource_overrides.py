import asyncio
from unittest.mock import AsyncMock, Mock, patch

from aenv.client.scheduler_client import AEnvSchedulerClient
from aenv.core.environment import Environment
from aenv.core.models import EnvInstance


def test_scheduler_client_create_env_instance_includes_resource_overrides():
    async def run():
        client = AEnvSchedulerClient("https://example.com")
        await client.connect()

        response = Mock()
        response.json.return_value = {
            "success": True,
            "data": {
                "id": "instance-1",
                "status": "Running",
                "created_at": "2026-04-09 10:00:00",
                "updated_at": "2026-04-09 10:00:00",
                "ip": "sandbox.example.com",
                "port": "8081",
            },
        }

        with patch.object(
            client._client,
            "post",
            AsyncMock(return_value=response),
        ) as mock_post:
            await client.create_env_instance(
                name="demo@1.0.0",
                ttl="30m",
                cpu="2C",
                memory="4Gi",
                environment_variables={"FOO": "bar"},
            )

        payload = mock_post.await_args.kwargs["json"]
        assert mock_post.await_args.args[0] == "/env-instance"
        assert payload["cpu"] == "2C"
        assert payload["memory"] == "4Gi"
        await client.close()

    asyncio.run(run())


def test_scheduler_client_update_environment_warm_pool_size():
    async def run():
        client = AEnvSchedulerClient("https://example.com")
        await client.connect()

        response = Mock()
        response.status_code = 200
        response.text = ""
        response.json.return_value = {
            "success": True,
            "data": {
                "name": "demo",
                "version": "1.0.0",
                "deployConfig": {"warm_pool_size": 3},
            },
        }

        with patch.object(
            client._client,
            "put",
            AsyncMock(return_value=response),
        ) as mock_put:
            data = await client.update_environment_warm_pool_size(
                "demo",
                "1.0.0",
                3,
            )

        assert data["deployConfig"]["warm_pool_size"] == 3
        assert mock_put.await_args.args[0] == "/env/demo/1.0.0/warm-pool"
        assert mock_put.await_args.kwargs["json"] == {"warm_pool_size": 3}
        await client.close()

    asyncio.run(run())


def test_environment_create_env_instance_passes_resource_overrides():
    async def run():
        env = Environment("demo@1.0.0", instance_id="", cpu="2C", memory="4Gi")
        env._client = AsyncMock()
        env._client.create_env_instance.return_value = EnvInstance(
            id="instance-1",
            status="Running",
            created_at="2026-04-09 10:00:00",
            updated_at="2026-04-09 10:00:00",
            ip="sandbox.example.com",
            port="8081",
        )
        env.wait_for_ready = AsyncMock()

        await env._create_env_instance()

        env._client.create_env_instance.assert_awaited_once_with(
            name="demo@1.0.0",
            datasource="",
            instance_id=None,
            cpu="2C",
            memory="4Gi",
            environment_variables={"envNAME": "demo", "envversion": "1.0.0"},
            arguments=[],
            ttl="30m",
            owner=None,
        )
        assert env.instance_id == "instance-1"
        assert env._owns_instance is True

    asyncio.run(run())


def test_environment_normalizes_blank_instance_id():
    env = Environment("demo@1.0.0", instance_id="   ")

    assert env.instance_id is None
    assert env._owns_instance is True
