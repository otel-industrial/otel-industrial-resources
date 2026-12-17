# OpenTelemetry Industrial Projects

This directory maintains a community-curated catalog of OpenTelemetry projects, integrations, collectors, receivers, bridges, and related efforts focused on industrial, operational technology (OT), IoT, and legacy environments.

The goal is to help practitioners discover existing work, identify collaboration opportunities, avoid duplicated efforts, and better understand the current state of industrial observability within the OpenTelemetry ecosystem.

## Projects

🟡 Experimental (early, may still change)<br>🔵 Active Development (evolving, with a real project depending on it)

| Project | Description | Status | Author |
| --- | --- | --- | --- |
| [OpenTelemetry Industrial Collector](https://github.com/otel-industrial/otel-industrial-resources/tree/main/otel-industrial-collector/manifests) | Five OCB distributions for industrial edge deployments (Modbus, EtherNet/IP, OPC UA, Sparkplug B, and a full multi-protocol gateway), with linux/amd64 and linux/arm64 binaries. Developed in this org. | 🟡 Experimental, [v0.1.0](https://github.com/otel-industrial/otel-industrial-resources/releases/tag/v0.1.0) | [Dylan-M](https://github.com/Dylan-M) |
| [EtherNet/IP Receiver](https://github.com/otel-industrial/otel-industrial-resources/tree/main/otel-industrial-collector/receiver/ethernetipreceiver) | OpenTelemetry Collector receiver for EtherNet/IP (CIP) enabled industrial devices, e.g. Rockwell PLCs. Developed in this org. | 🟡 Experimental, [v0.1.0](https://github.com/otel-industrial/otel-industrial-resources/releases/tag/v0.1.0) | [lukaszciukaj](https://github.com/lukaszciukaj) |
| [Modbus Receiver](https://github.com/otel-industrial/otel-industrial-resources/tree/main/otel-industrial-collector/receiver/modbusreceiver) | OpenTelemetry Collector receiver for Modbus devices and industrial equipment. Developed in this org. | 🟡 Experimental, [v0.1.0](https://github.com/otel-industrial/otel-industrial-resources/releases/tag/v0.1.0) | [lukaszciukaj](https://github.com/lukaszciukaj) |
| [industrialscraper](https://github.com/otel-industrial/otel-industrial-resources/tree/main/otel-industrial-collector/industrialscraper) | Shared Go helper module for industrial receivers, complementing scraperhelper: connections with reconnect backoff, per-device poll limiting, partial scrape errors, byte-order decoding, block batching, and shared resource attributes. The Modbus and EtherNet/IP receivers use it. Developed in this org. Early: public API not yet stable, and resource-attribute names are provisional pending [#11](https://github.com/otel-industrial/otel-industrial-resources/issues/11). | 🟡 Experimental, [v0.1.0](https://github.com/otel-industrial/otel-industrial-resources/releases/tag/v0.1.0) | [Dylan-M](https://github.com/Dylan-M) |
| [OPC UA Receiver](https://github.com/bruegth/opentelemetry-collector-opcua-receiver) | OpenTelemetry Collector receiver for OPC UA servers and industrial systems (logs only for now). | 🟡 Experimental | [bruegth](https://github.com/bruegth) |
| [MQTT Receiver](https://github.com/otel-industrial/otel-industrial-resources/tree/main/otel-industrial-collector/receiver/mqttreceiver) | MQTT receiver with Sparkplug B and other payload support for OpenTelemetry Collector. Contributed to this org from [jmacd/opentelemetry-mqtt-sparkplug](https://github.com/jmacd/opentelemetry-mqtt-sparkplug). | 🔵 Active Development | [jmacd](https://github.com/jmacd) |
| [mqtt2otel](https://github.com/OSgAgA/mqtt2otel) | MQTT-to-OpenTelemetry bridge that transforms MQTT messages into OpenTelemetry metrics and logs. | 🟡 Experimental | [OSgAgA](https://github.com/OSgAgA) |

## Contributing

Are you working on an industrial OpenTelemetry project that is not listed here?

Please open an issue and include:

* Project name
* Repository URL
* Brief description
* Current status
* Primary maintainer or organization

Community contributions, corrections, and updates are welcome.

## Disclaimer

This catalog is maintained by the OpenTelemetry Industrial community and is intended as an informational resource. Inclusion in this list does not imply endorsement, official OpenTelemetry project status, or production readiness.
