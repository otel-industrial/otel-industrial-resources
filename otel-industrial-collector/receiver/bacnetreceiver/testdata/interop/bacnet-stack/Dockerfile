# bacnet-stack 1.4.2 fixture peer: device 1234, six objects, BACnet/IP on UDP 47808.
# Build: docker build -t bacnet-stack-peer .
# Run:   docker run --rm -p 127.0.0.1:47901:47808/udp bacnet-stack-peer
# Tools: docker build --target tools -t bacnet-stack-tools .   (bacrp, bacrpm)

# debian:bookworm-slim, index digest observed 2026-12-02 (pinned below)
ARG DEBIAN_IMAGE=debian:bookworm-slim@sha256:e67eeead736ff7bbe258ef088bff683635c561b1fcfefad0806c1df4ab49ce0e

FROM ${DEBIAN_IMAGE} AS build
ARG BACNET_TAG=bacnet-stack-1.4.2
ARG BACNET_SHA=0682428c867c50895844d914e0f70be5c67ec917
RUN apt-get update \
 && apt-get install -y --no-install-recommends build-essential git ca-certificates \
 && rm -rf /var/lib/apt/lists/*
RUN git clone --quiet --depth 1 --branch "${BACNET_TAG}" \
      https://github.com/bacnet-stack/bacnet-stack /src \
 && test "$(git -C /src rev-parse HEAD)" = "${BACNET_SHA}" \
 || { echo "bacnet-stack tag ${BACNET_TAG} does not match ${BACNET_SHA}" >&2; exit 1; }
# Replace the stock server demo main.c with the fixture device; keeps the stock
# object files and build flags.
COPY fixture_main.c /src/apps/server/main.c
WORKDIR /src
RUN make server readprop readpropm \
 && mkdir /out && cp bin/bacserv bin/bacrp bin/bacrpm /out/ \
 && strip /out/*

FROM ${DEBIAN_IMAGE} AS tools
COPY --from=build /out/bacrp /out/bacrpm /usr/local/bin/

FROM ${DEBIAN_IMAGE} AS runtime
COPY --from=build /out/bacserv /usr/local/bin/bacserv
# Bind the second (broadcast) socket to 0.0.0.0 so datagrams port-forwarded by
# rootless podman (pasta delivers them to the namespace loopback) are received.
ENV BACNET_IP_BROADCAST_BIND_ADDR=0.0.0.0
EXPOSE 47808/udp
ENTRYPOINT ["/usr/local/bin/bacserv"]
CMD ["1234"]
