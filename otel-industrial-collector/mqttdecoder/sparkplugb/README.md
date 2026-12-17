# Sparkplug B Decoder

A stateful decoder for the [MQTT receiver](../../receiver/mqttreceiver)
(`decoder.type: sparkplug_b`). The receiver's `NewFactory()` includes it. It
is a separate module so that a distribution that builds the receiver from
`mqttcore` can leave out its EPL-2.0 code; see
[Choosing the decoders](../../receiver/mqttreceiver/README.md#choosing-the-decoders).

Contributed from
[jmacd/opentelemetry-mqtt-sparkplug](https://github.com/jmacd/opentelemetry-mqtt-sparkplug)
at commit `8b7172ee0f9e550a7e06b784a17ac15d30326164`.

The decoder keeps each node's BIRTH alias table and the latest
value of every metric, and exports a snapshot every `flush_interval`.

| Setting | Default | Description |
| --- | --- | --- |
| `host_id` | none | Primary Host Application ID. When set, the decoder publishes a retained `STATE/<host_id>` `ONLINE` message. |
| `flush_interval` | `30s` | How often the snapshot is exported. |
| `metrics` | all | Device metric names, after renaming, to export. |
| `scope_name` | the receiver's module path | Instrumentation scope of device metrics. |
| `metric_name_trim_prefix` | none | Removed from the start of device metric names. |
| `deny_metrics` | none | Device metric names, as sent, to drop. |
| `node_properties_prefix`, `device_properties_prefix` | `Node Properties/`, `Device Properties/` | Metrics with this prefix become resource attributes. Empty turns it off. |
| `node_control_prefix`, `device_control_prefix` | `Node Control/`, `Device Control/` | Metrics with this prefix are dropped. Empty turns it off. |

The settings the contributed receiver hard-coded for Opto 22 groov EPIC
controllers:

```yaml
decoder:
  type: sparkplug_b
  config:
    scope_name: OptoMMP/Modules/Channels
    metric_name_trim_prefix: OptoMMP/Modules/Channels/
    deny_metrics:
      - Device Properties/Tag Access Time Ms
      - Device Properties/Write Queue Depth
      - Device Properties/Max Scan Time Ms
```

## License

This module is licensed under the [Apache License 2.0](LICENSE),
except for [`sparkplug/proto/sparkplug_3.proto`](sparkplug/proto/sparkplug_3.proto)
and its generated Go code,
[`sparkplug/proto/sparkplug_3.pb.go`](sparkplug/proto/sparkplug_3.pb.go),
which remain under the
[Eclipse Public License 2.0](LICENSE.EPL-2.0). Both license files are at the
module root so that license scanners such as lichen, which read only the
module root, see both.
See [NOTICE](NOTICE) for third-party attribution and source availability.
