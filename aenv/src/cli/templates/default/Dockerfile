ARG AENV_BASE_REGISTRY=harbor.shopeemobile.com
ARG AENV_BASE_IMAGE=sts_ai_agent_sandbox/base
ARG AENV_BASE_VERSION=v0.1.2

FROM ${AENV_BASE_REGISTRY}/${AENV_BASE_IMAGE}:${AENV_BASE_VERSION}

WORKDIR /home/user
ENV PYTHONPATH=/home/user

COPY servers.yaml /home/user/.mcp-gateway/servers.yaml

COPY . .
RUN python3 -m pip install --no-cache-dir -r /home/user/requirements.txt
ENTRYPOINT ["/bin/sh", "-c", "python3 /home/user/health_server.py & python3 -m aenv.main /home/user/src"]  
