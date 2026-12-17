# MQTT / Sparkplug Receiver

| Status        |           |
| ------------- |-----------|
| Stability     | [alpha]: metrics |
| Distributions | `iiot-sparkplug`, `industrial-gateway-full` |
| Code owners   | [@jmacd](https://github.com/jmacd), [@Dylan-M](https://github.com/Dylan-M) |

[alpha]: https://github.com/open-telemetry/opentelemetry-collector/blob/main/docs/component-stability.md#alpha

An OpenTelemetry Collector receiver for the [Eclipse Sparkplug](https://sparkplug.eclipse.org/specification/) specification, which defines an MQTT topic namespace, payload encoding, and session state management for IIoT edge nodes and devices.

The receiver runs an embedded MQTT broker that Sparkplug edge nodes publish to, acting as the Sparkplug primary host application. It tracks node and device births and deaths, resolves metric aliases, and reports the latest value of each Sparkplug metric as an OpenTelemetry metric every 30 seconds, along with a `staleness` metric giving the seconds since each device last sent data.

This component was donated from [jmacd/opentelemetry-mqtt-sparkplug](https://github.com/jmacd/opentelemetry-mqtt-sparkplug) ([#101](https://github.com/otel-industrial/otel-industrial-resources/issues/101)).

## Configuration

The component type is `sparkplug`.

| Setting | Default | Description |
|---|---|---|
| `broker.endpoint` | `localhost:1883` | Address the embedded MQTT broker listens on. |
| `broker.transport` | `tcp` | Listener transport. Only `tcp` is supported. |
| `broker.self_hosted` | `false` | Must be `true`: the receiver runs the broker. Subscribing to an external broker is not implemented yet. |
| `broker.host_id` | | Sparkplug host application ID, published as `STATE/<host_id>`. Required when `self_hosted` is `true`. |
| `metrics` | all | Optional list of Sparkplug metric names to report. |

```yaml
receivers:
  sparkplug:
    broker:
      endpoint: 0.0.0.0:1883
      transport: tcp
      self_hosted: true
      host_id: otelcol-primary

exporters:
  debug:
    verbosity: detailed

service:
  pipelines:
    metrics:
      receivers: [sparkplug]
      exporters: [debug]
```

The [test environment](../../examples/test-environment) runs this receiver with a simulated Sparkplug edge node.

## Layout

| Path | What it is |
|---|---|
| `config.go`, `factory.go`, `receiver.go` | The receiver |
| `internal/sparkplug` | Sparkplug topic parsing and the Sparkplug v3.0.0 payload schema (`sparkplug_3.proto`) |
| `internal/sparkplug/proto` | Go code generated from `sparkplug_3.proto` |
| `internal/sparkplug/sparkplugclient` | Minimal Sparkplug edge node client, used by the tests and the simulator |
| `internal/otlp` | Sparkplug session state and alias tracking |
| `cmd/simulator` | Sparkplug edge node simulator for the test environment |

To regenerate the payload code after changing `internal/sparkplug/sparkplug_3.proto`:

```sh
cd internal/sparkplug
protoc --go_out=proto --go_opt=paths=source_relative sparkplug_3.proto
```

## License

This component is licensed under the Apache License 2.0, except for `internal/sparkplug/sparkplug_3.proto` and the Go code generated from it, `internal/sparkplug/proto/sparkplug_3.pb.go`, which remain under the [Eclipse Public License 2.0](LICENSE.EPL-2.0). See [NOTICE](NOTICE) for third-party attribution and source availability.
