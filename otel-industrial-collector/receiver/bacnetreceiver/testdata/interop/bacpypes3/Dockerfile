# python:3.12.16-slim-bookworm, index digest observed 2026-12-03 (pinned below).
# podman 4.9.3 rejects a digest written directly in FROM, so the pinned
# reference lives in an ARG that FROM expands.
ARG PYTHON_IMAGE=docker.io/library/python:3.12.16-slim-bookworm@sha256:44cf1793efa7c7a476bb0f2cff81443f4a072c90c1cb127e2924933daa3e8c64

FROM ${PYTHON_IMAGE}
RUN pip install --no-cache-dir bacpypes3==0.1.0
COPY device.py /app/device.py
EXPOSE 47808/udp
CMD ["python", "-u", "/app/device.py"]
