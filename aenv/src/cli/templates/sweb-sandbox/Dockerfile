ARG SWEB_SOURCE_IMAGE=xingyaoww/sweb.eval.x86_64.conan-io_s_conan-15185:latest
FROM ${SWEB_SOURCE_IMAGE} AS sweb

FROM harbor.shopeemobile.com/sts_ai_agent_sandbox/base:v0.1.2

WORKDIR /home/user

ENV PYTHONPATH=/home/user
ENV SWEB_HOME=/home/user/sweb
ENV TESTBED_PATH=/home/user/sweb/testbed
ENV CONDA_DIR=/opt/miniconda3
ENV PATH=/opt/miniconda3/bin:${PATH}

COPY servers.yaml /home/user/.mcp-gateway/servers.yaml
COPY requirements.txt /home/user/requirements.txt
COPY src /home/user/src

# Keep sandbox base as the runtime layer and copy the SWE-bench instance
# assets from the source image.
COPY --from=sweb /testbed /home/user/sweb/testbed
COPY --from=sweb /opt/miniconda3 /opt/miniconda3

RUN python3 -m pip install --no-cache-dir -r /home/user/requirements.txt && \
    mkdir -p /home/user/sweb

ENTRYPOINT ["/bin/sh", "-c", "python3 /home/user/health_server.py & exec python3 -m aenv.main /home/user/src"]

