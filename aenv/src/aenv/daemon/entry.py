import asyncio
import os

from aenv.daemon.client import default_socket_path
from aenv.daemon.server import AEnvDaemonServer
from cli.utils.dns_cache import install_dns_cache


def main():
    install_dns_cache()
    idle_timeout = float(os.environ.get("AENV_DAEMON_IDLE_TIMEOUT", "60"))
    server = AEnvDaemonServer(
        socket_path=default_socket_path(),
        idle_timeout=idle_timeout,
    )
    asyncio.run(server.serve())


if __name__ == "__main__":
    main()
