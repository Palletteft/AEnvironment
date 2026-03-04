
ARG AENV_BASE_REGISTRY=harbor.test.shopeemobile.com
ARG AENV_BASE_IMAGE=ai-infra/base
ARG AENV_BASE_VERSION=0.2.1

FROM ${AENV_BASE_REGISTRY}/${AENV_BASE_IMAGE}:${AENV_BASE_VERSION}

WORKDIR /app
ENV PYTHONPATH=/app/src

COPY . .
RUN python3 -m pip install --no-cache-dir -r /app/requirements.txt
ENTRYPOINT ["/bin/bash", "-c"]
CMD ["python3 -m aenv.main /app/src"]
