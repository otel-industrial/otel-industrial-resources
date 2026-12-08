# ulbios/bacnet interop peer. The module is created in the image: a go.mod
# in the repo would be treated as a repo module by multimod.
# golang:1.26-bookworm, index digest observed 2026-12-03 (pinned below)
ARG GOLANG_IMAGE=docker.io/library/golang:1.26-bookworm@sha256:ea47ee45f1284d60f9cc09cb2c3bb4f508c256b640bd8bb30342ff13d1adcb52
# gcr.io/distroless/static-debian12:nonroot, index digest observed 2026-12-03 (pinned below)
ARG RUNTIME_IMAGE=gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab

FROM ${GOLANG_IMAGE} AS build
WORKDIR /src
RUN go mod init example.com/ulbios-peer \
 && go mod edit -go=1.26.0 \
 && go get github.com/ulbios/bacnet@227d62272ce9cedcfe47c1621a8cb4e0d2470ee0
COPY main.go ./
RUN go mod tidy \
 && test "$(go list -m -f '{{.Version}}' github.com/ulbios/bacnet)" = "v0.0.0-20230910233229-227d62272ce9" \
 && CGO_ENABLED=0 go build -trimpath -ldflags='-s -w' -o /out/ulbios-peer .

FROM ${RUNTIME_IMAGE}
COPY --from=build /out/ulbios-peer /ulbios-peer
EXPOSE 47808/udp
ENTRYPOINT ["/ulbios-peer"]
