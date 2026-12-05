# OCB Manifests

Small, use-case-specific [OpenTelemetry Collector Builder](https://github.com/open-telemetry/opentelemetry-collector/tree/main/cmd/builder) (OCB) manifests for industrial and OT environments. Each builds a collector with only the components a given deployment needs. The result stays small enough for the limited compute, memory, and storage of industrial edge hardware. See [issue #1](https://github.com/otel-industrial/otel-industrial-resources/issues/1) for the motivation.

## Building

Install OCB and run it against a manifest:

```sh
# install the builder (matches the pinned collector version below)
go install go.opentelemetry.io/collector/cmd/builder@v0.163.0

# build a distribution
builder --config modbus-edge-gateway.yaml
```

The binary is written to the `output_path` set in the manifest (e.g. `./otelcol-modbus-edge`).

Or use the `Makefile`, which wraps the builder for every manifest:

```sh
make                       # build all distributions
make modbus-edge-gateway   # build one
make clean                 # remove build output
make LDFLAGS=              # keep symbols (unstripped, debuggable)
make LOCAL=1               # build the in-repo receivers from this checkout
```

The builder strips symbols (`-s -w`) by default; `make LDFLAGS=` keeps them for a debuggable build. The manifests pin the in-repo receivers by release tag, so `make LOCAL=1` is how to build them against local changes.

## Manifests

Minimal, single-protocol manifests plus one full multi-protocol gateway:

| Manifest                       | Target environment                             | Industrial receiver(s)             | Components |
| ------------------------------ | ---------------------------------------------- | ---------------------------------- | ---------- |
| `modbus-edge-gateway.yaml`     | Modbus TCP edge (water, HVAC, energy)          | Modbus                             | 8          |
| `rockwell-ethernetip.yaml`     | Rockwell / Allen-Bradley EtherNet/IP cells     | EtherNet/IP                        | 8          |
| `opcua-plant-floor.yaml`       | OPC UA plant floor (SCADA, discrete mfg)       | OPC UA (logs-only, alpha)          | 8          |
| `iiot-sparkplug.yaml`          | MQTT Sparkplug B broker / IIoT                 | Sparkplug                          | 8          |
| `bacnet-building-gateway.yaml` | Building automation (HVAC, lighting, metering) | BACnet/IP                          | 8          |
| `industrial-gateway-full.yaml` | Single mixed-protocol gateway box              | every receiver + host self-monitor | 17         |

"Components" counts receivers + processors + exporters + extensions (config providers excluded). Fewer components means a smaller, leaner binary.

### Shared baseline (minimal manifests)

Every minimal manifest carries the same lean baseline plus its one industrial receiver:

- **Processors:** `memory_limiter`, `batch`
- **Exporters:** `otlp`, `otlphttp`, `file`, `debug`
- **Extensions:** `file_storage`, a persistent send-queue that survives restarts and buffers telemetry across the intermittent uplink outages common in industrial sites
- **Providers:** `file`, `env`, `yaml`

The `file` exporter is a store-and-forward path for air-gapped sites with no outbound connection. It also captures full payloads to disk for debugging, where `debug` only tails to stderr.

### Full gateway

`industrial-gateway-full.yaml` is for a single box that talks to more than one kind of equipment at once. It bundles every industrial receiver plus the components left out of the minimal manifests: `hostmetrics` + `filelog` (gateway self-monitoring), `resource` + `filter` (source tagging and noise control), and the `health_check` extension. Use a minimal manifest instead whenever you only need one protocol.

`resourcedetection` is deliberately excluded, even here. A gateway polls remote devices, so it only describes the collector host, not the equipment the telemetry came from. That adds no source identity, and pulls in large cloud-vendor SDKs. Identify the source with the `resource` processor and operator-set attributes (site, line, asset) instead.

## Known receiver limitations

Current behaviors of the pinned upstream receivers, worth knowing before you deploy:

- **Sparkplug** runs its own MQTT broker: the collector is the broker that Sparkplug B nodes publish to. Subscribing to an external broker isn't supported yet. It also flushes on a fixed 30s interval and panics if a flush fails.
- **OPC UA** aborts collector startup if the server is unreachable. In `industrial-gateway-full` that stops every other protocol too, so one unreachable OPC UA server takes down the whole gateway. It also dials only the first address `localhost` resolves to, so prefer `127.0.0.1` where `::1` would be tried first.

## Optional components

The minimal manifests are deliberately spare. To add a common component, drop its `gomod` line into the relevant section and rebuild. Add only what the deployment needs, since every addition grows the binary.

```yaml
# receivers: host self-monitoring
  - gomod: github.com/open-telemetry/opentelemetry-collector-contrib/receiver/hostmetricsreceiver v0.163.0
  - gomod: github.com/open-telemetry/opentelemetry-collector-contrib/receiver/filelogreceiver v0.163.0

# processors: attribute enrichment and filtering
  - gomod: github.com/open-telemetry/opentelemetry-collector-contrib/processor/resourcedetectionprocessor v0.163.0
  - gomod: github.com/open-telemetry/opentelemetry-collector-contrib/processor/resourceprocessor v0.163.0
  - gomod: github.com/open-telemetry/opentelemetry-collector-contrib/processor/filterprocessor v0.163.0

# extensions: health/liveness endpoint
  - gomod: github.com/open-telemetry/opentelemetry-collector-contrib/extension/healthcheckextension v0.163.0
```

`resourcedetection` only helps when the collector runs on the machine that *is* the telemetry source (e.g. host self-monitoring). It is platform-dependent (a no-op where its detectors don't apply) and adds large cloud-vendor SDKs. For remote sources, tag with the `resource` processor instead.

OCB cannot merge or include one manifest from another. It takes a single `--config`. To layer a shared base with optional add-ons, you would merge the YAML yourself before invoking OCB (e.g. with `yq`). That is why these manifests are self-contained.

## Versions

All manifests pin collector **0.163.0** (stable modules **1.69.0**). `make update-otel` at the repo root bumps all of them together, and CI fails when they differ. See [docs/release.md](../../docs/release.md).

Two receivers are referenced by commit pseudo-version rather than a release tag, because their modules are untagged or tagged in a way Go cannot resolve for their path:

- OPC UA: the module lives in a subdirectory, so the repo's root `v0.x` tags don't apply to its path.
- Sparkplug: untagged.

These pins point at a specific commit and will drift over time. `make update-opcua` and `make update-sparkplug` at the repo root move them to the latest commit, or to `VERSION=<tag, branch, or commit>`.
