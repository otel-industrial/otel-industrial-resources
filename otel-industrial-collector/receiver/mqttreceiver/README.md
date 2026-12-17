# MQTT Receiver

An OpenTelemetry Collector receiver for MQTT. It runs an embedded broker or
subscribes to an external one. It passes payloads through as raw log records,
or decodes them with encoding extensions or stateful decoders such as
Sparkplug B.

Contributed from
[jmacd/opentelemetry-mqtt-sparkplug](https://github.com/jmacd/opentelemetry-mqtt-sparkplug)
at commit `8b7172ee0f9e550a7e06b784a17ac15d30326164`.

## Configuration

```yaml
receivers:
  mqtt:
    client:
      endpoint: mqtt://localhost:1883
      client_id: otelcol-1
    topics: ["plant/#"]
```

The receiver subscribes to an external broker by default. To run the
embedded broker in its place, set `mode: broker`:

```yaml
receivers:
  mqtt:
    mode: broker
    broker:
      endpoint: "localhost:1883"
    topics: ["plant/#"]
```

With neither `decoder` nor `encoding` set to an extension, the receiver passes
each message through as one log record. This is the same as the tcplog,
udplog and filelog receivers.

| Setting | Default | Description |
| --- | --- | --- |
| `mode` | `client` | `client` subscribes to an external broker. `broker` runs an embedded MQTT broker. |
| `broker.endpoint` | `localhost:1883` | Listen address in broker mode. Used only with `mode: broker`. |
| `client.endpoint` | none | Broker URL in client mode, such as `tls://emqx:8883`. Required in client mode. |
| `client.client_id` | none | MQTT client ID. Required in client mode; it keys the persistent session. |
| `client.username`, `client.password` | none | Broker credentials. |
| `client.tls` | none | Standard collector TLS client settings. |
| `client.session_expiry` | `1h` | How long the broker keeps the session, and queues QoS 1 messages, after a disconnect. |
| `client.keep_alive` | `30s` | MQTT keep-alive. |
| `client.shared_group` | none | Subscribe through `$share/<group>/` to split messages across collectors. Not with a decoder. |
| `topics` | decoder default | Topic filters. Required without a decoder. |
| `decoder.type`, `decoder.config` | none | A stateful protocol decoder and its settings. |
| `encoding` | `utf-8` | A charset for raw passthrough, or an encoding extension ID. Set `decoder` or `encoding`, not both. |

Messages are subscribed at QoS 1 and acknowledged only after the pipeline
accepts them. A payload that cannot be decoded is logged and acknowledged, so
it is not redelivered. In broker mode a pipeline error rejects the publish
with an MQTT v5 reason code. Each message's topic, QoS, retain flag, client
ID, content type and user properties (`mqtt.topic`, `mqtt.qos`,
`mqtt.retain`, `mqtt.client_id`, `mqtt.content_type`,
`mqtt.user_property.<name>`) are in the request context as client metadata.
An encoding extension that
implements the contrib message decoder interfaces also gets them through
`encoding.WithMessageMetadata`. Other encoding extensions, such as
`json_log_encoding` and `text_encoding`, get only the payload.

### Raw passthrough

Raw passthrough produces logs only. A metrics pipeline needs a decoder or an
encoding extension. One message is one log record, and newlines in the
payload do not split it.

The body is the payload as a string, decoded with the charset in `encoding`.
The charset names follow the tcplog receiver:

| `encoding` | Body |
| --- | --- |
| `utf-8` (default), `utf8`, `ascii`, `us-ascii` | The payload as UTF-8. Invalid bytes become U+FFFD. |
| `utf-8-raw`, `utf8-raw` | The payload bytes unchanged, as a string. |
| `nop` | The payload bytes unchanged, as a string. |
| `utf-16`, `utf16` | The payload as UTF-16 little-endian. |
| any other IANA name, such as `shift_jis` | The payload decoded from that charset. |

The body is always a string, as in the tcplog receiver. With `nop` and
`utf-8-raw` it holds the payload bytes unchanged, so it can contain invalid
UTF-8. It is never a bytes value.

The `encoding` setting holds either a charset or an encoding extension ID, as
in tcplog:

1. A charset name from the table above, compared without regard to case,
   selects raw passthrough with that charset. So does an empty value.
2. Any other value is an encoding extension ID, such as `json_log_encoding`
   or `text_encoding/lines`.

An extension whose ID is also a charset name, such as an extension named
`utf8` or `ascii`, cannot be selected: the receiver reads the name as a
charset and passes payloads through raw. Give such an extension a name, for
example `text_encoding/utf8`.

Each record has these attributes:

| Attribute | Type | Description |
| --- | --- | --- |
| `mqtt.topic` | string | The message topic. |
| `mqtt.qos` | int | The QoS the message was delivered with. |
| `mqtt.retain` | bool | True for a retained message. |
| `mqtt.client_id` | string | The publishing client ID, in broker mode. |
| `mqtt.content_type` | string | The MQTT v5 content type, when set. |
| `mqtt.user_property.<name>` | string, or a list of strings for a repeated name | MQTT v5 user properties. |

### Encoding extensions

Client mode with an encoding extension:

```yaml
extensions:
  json_log_encoding:

receivers:
  mqtt:
    mode: client
    client:
      endpoint: tls://emqx.example.com:8883
      client_id: otelcol-1
    topics: [plant/+/logs]
    encoding: json_log_encoding
```

## Decoders

Stateful protocols use a decoder, set with `decoder.type`.

| Decoder | `decoder.type` | Module | License |
| --- | --- | --- | --- |
| [Sparkplug B](../../mqttdecoder/sparkplugb) | `sparkplug_b` | `mqttdecoder/sparkplugb` | Apache-2.0 and EPL-2.0 |

A decoder type that the factory does not have is an error when the receiver
is created.

### Choosing the decoders

The receiver has two entry points, in the style of the contrib lookup
processor.

**`mqttreceiver`: the default decoders, minus or plus some.** `NewFactory()`
offers every default decoder, Sparkplug B included. The collector builder
(ocb) calls it, so the OpenTelemetry Industrial distributions have every
decoder. A distribution that registers its components in Go code can change
the set with `NewFactoryWithOptions`:

- `WithDecoders(...)` removes the default decoders and offers the ones listed.
  Later calls add to the list.
- `WithAdditionalDecoders(...)` adds decoders to the defaults. A decoder with
  the type of a default decoder replaces it.

The order of the options does not change the result, and when a type is
registered more than once, the last registration wins.

```go
import (
	"github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/receiver/mqttreceiver"
)

// The default decoders plus a custom one.
mqtt := mqttreceiver.NewFactoryWithOptions(
	mqttreceiver.WithAdditionalDecoders(mydecoder.NewFactory()),
)
factories.Receivers[mqtt.Type()] = mqtt
```

The `mqttreceiver` package imports every default decoder, so a binary that
uses it links all of them, Sparkplug B and its EPL-2.0 code included, even when
`WithDecoders` leaves them out.

**`mqttcore`: no decoders at all.** [`mqttcore`](mqttcore) is the receiver
itself: the transports, raw passthrough, encoding extensions, configuration
and the decoder interface. It imports no decoders, so a binary built from it
links none of them. Use it for a minimal distribution, or one that must not
include EPL-2.0 code. It has no default decoders; register the ones you want:

```go
import (
	"github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/receiver/mqttreceiver/mqttcore"
)

// Raw passthrough and encoding extensions, with no decoders.
mqtt := mqttcore.NewFactory()

// Or with only the decoders listed.
mqtt = mqttcore.NewFactoryWithOptions(mqttcore.WithDecoders(mydecoder.NewFactory()))
factories.Receivers[mqtt.Type()] = mqtt
```

In `mqttcore`, `WithDecoders` and `WithAdditionalDecoders` do the same thing,
since there are no defaults to replace. A binary built from `mqttcore` without
Sparkplug B does not contain the `mqttdecoder/sparkplugb` module, so
`go version -m` does not list it and it is not in the distribution's go.mod or
go.sum.

Apache-2.0 decoders that join the defaults go in `decoders/<name>`, one
package each, so a distribution can pass them to either entry point. There
are none yet.

The collector builder (ocb) calls a package's `NewFactory()`, so an ocb
manifest has three choices:

- `.../receiver/mqttreceiver`: every default decoder.
- `.../receiver/mqttreceiver/mqttcore`: no decoders, with no wrapper needed.
- A wrapper package of your own, for a custom decoder set. See
  [Custom decoder sets](docs/custom-decoders.md), which also shows the
  manifest entries.

### Migrating from the Sparkplug-only receiver

The receiver this one was contributed from decoded only Sparkplug B, and was
configured with settings that are gone. A configuration that still has them
fails to load. Replace them as follows, and add `decoder.type: sparkplug_b`:

| Old setting | New setting |
| --- | --- |
| `broker.self_hosted: true` (run the embedded broker; it was required) | `mode: broker`. Set it explicitly, since the default is `client`. |
| `broker.host_id` | `decoder.config.host_id` |
| `metrics` | `decoder.config.metrics` |

Before:

```yaml
receivers:
  mqtt:
    broker:
      endpoint: localhost:1883
      self_hosted: true
      host_id: otelcol-primary
    metrics: [temperature]
```

After:

```yaml
receivers:
  mqtt:
    mode: broker
    broker:
      endpoint: localhost:1883
    decoder:
      type: sparkplug_b
      config:
        host_id: otelcol-primary
        metrics: [temperature]
```

Without a decoder, the receiver passes payloads through as raw log records,
so a configuration that only drops the old settings does not decode Sparkplug
B. Without `mode: broker`, the receiver runs as a client and fails validation
for want of `client.endpoint`.

## License

This module is licensed under the [Apache License 2.0](LICENSE). The
`mqttreceiver` package links the Sparkplug B decoder, which is partly under
EPL-2.0; the `mqttcore` package does not.
See [NOTICE](NOTICE) for attribution.
