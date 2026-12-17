# OpenTelemetry Industrial Collector

OpenTelemetry Collector distributions for industrial, OT, IIoT, and legacy environments, built with the [OpenTelemetry Collector Builder (OCB)](https://github.com/open-telemetry/opentelemetry-collector/tree/main/cmd/builder), plus the receivers and shared helpers developed in this org.

📦 **Latest release:** [v0.1.0](https://github.com/otel-industrial/otel-industrial-resources/releases/tag/v0.1.0), built against OpenTelemetry Collector v0.167.0.

> [!NOTE]
> Everything here is experimental and not yet validated against real hardware. Use a lab or non-production environment only.

## Distributions

| Manifest | Binary | For |
|---|---|---|
| [`modbus-edge-gateway.yaml`](manifests/modbus-edge-gateway.yaml) | `otelcol-modbus-edge` | Modbus TCP edge gateways |
| [`rockwell-ethernetip.yaml`](manifests/rockwell-ethernetip.yaml) | `otelcol-ethernetip` | Rockwell/Allen-Bradley EtherNet/IP cells |
| [`opcua-plant-floor.yaml`](manifests/opcua-plant-floor.yaml) | `otelcol-opcua` | OPC UA plant-floor servers |
| [`iiot-sparkplug.yaml`](manifests/iiot-sparkplug.yaml) | `otelcol-sparkplug` | MQTT: Sparkplug B, Sparkplug A, UNS, OPC UA PubSub JSON, plain JSON and text |
| [`industrial-gateway-full.yaml`](manifests/industrial-gateway-full.yaml) | `otelcol-industrial-gateway` | All four protocols in one multi-protocol gateway |

Prebuilt linux/amd64 and linux/arm64 binaries are attached to each [release](https://github.com/otel-industrial/otel-industrial-resources/releases). To build one yourself:

```sh
make -C otel-industrial-collector/manifests industrial-gateway-full          # from release tags
make -C otel-industrial-collector/manifests LOCAL=1 industrial-gateway-full  # from this checkout
```

## Components

| Path | What it is |
|---|---|
| [`receiver/modbusreceiver`](receiver/modbusreceiver) | Modbus TCP receiver, with a built-in simulator |
| [`receiver/ethernetipreceiver`](receiver/ethernetipreceiver) | EtherNet/IP (CIP) receiver, with a built-in simulator |
| [`receiver/mqttreceiver`](receiver/mqttreceiver) | MQTT receiver (embedded broker or subscriber), contributed from [jmacd/opentelemetry-mqtt-sparkplug](https://github.com/jmacd/opentelemetry-mqtt-sparkplug) |
| [`mqttdecoder/sparkplugb`](mqttdecoder/sparkplugb) | Stateful Sparkplug B decoder, built into the MQTT receiver's `NewFactory()` (part EPL-2.0) |
| [`extension/unsencodingextension`](extension/unsencodingextension) | Encoding extension for Unified Namespace topics and JSON payloads |
| [`extension/sparkplugaencodingextension`](extension/sparkplugaencodingextension) | Encoding extension for Sparkplug A (Kura) payloads |
| [`extension/opcuapubsubencodingextension`](extension/opcuapubsubencodingextension) | Encoding extension for OPC UA PubSub JSON messages |
| [`industrialscraper`](industrialscraper) | Shared helper module: reconnect backoff, per-device poll limiter, busy-device backoff |
| [`internal/tools`](internal/tools) | Pinned `mdatagen` for generated code (`make generate`) |

The OPC UA receiver comes from an external project: [bruegth/opentelemetry-collector-opcua-receiver](https://github.com/bruegth/opentelemetry-collector-opcua-receiver).

An end-to-end demo with simulated devices for all four protocols, Prometheus, Loki and Grafana is in [`examples/test-environment`](examples/test-environment).

## Contributing

Ideas, use cases, requirements, and feedback are welcome, especially:

- Industrial use cases, deployment patterns and reference architectures
- New protocol integrations and distributions
- Security, networking, and operational considerations
- Feedback from manufacturers, system integrators, vendors, and end users

Open an issue to start a discussion, or pick one labeled [help wanted](https://github.com/otel-industrial/otel-industrial-resources/issues?q=is%3Aopen+label%3A%22help+wanted%22).

## Releasing

The Go modules here are versioned and released together. See [docs/release.md](../docs/release.md).
