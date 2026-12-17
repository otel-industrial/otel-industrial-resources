# Custom decoder sets

The [MQTT receiver](../README.md) chooses its decoders in Go code, with the
options described in
[Choosing the decoders](../README.md#choosing-the-decoders). This page shows
how to build a collector with a custom decoder set using the collector
builder (ocb).

## Why a wrapper package

The collector builder (ocb) calls only `<package>.NewFactory()`, and cannot
pass options. For a custom decoder set, write a small wrapper package whose
`NewFactory()` applies the options, and give that package to ocb.

## No decoders: no wrapper needed

`mqttcore.NewFactory()` is the receiver with no decoders: raw passthrough and
encoding extensions only. Point ocb at the `mqttcore` package of the
`mqttreceiver` module with `import`:

```yaml
receivers:
  - gomod: github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/receiver/mqttreceiver v0.1.0
    import: github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/receiver/mqttreceiver/mqttcore
```

The binary links no decoders, so it contains no EPL-2.0 code from them.

## Only your decoders

A wrapper on [`mqttcore`](../mqttcore) links none of the default decoders:

```go
// Package mymqtt is the MQTT receiver with only my decoders.
package mymqtt

import (
	"go.opentelemetry.io/collector/receiver"

	"github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/receiver/mqttreceiver/mqttcore"

	"example.com/mydecoder"
)

// NewFactory returns the MQTT receiver factory with my decoders.
func NewFactory() receiver.Factory {
	return mqttcore.NewFactoryWithOptions(
		mqttcore.WithDecoders(mydecoder.NewFactory()),
	)
}
```

## The default decoders plus yours

A wrapper on `mqttreceiver` keeps every default decoder and adds yours:

```go
import "github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/receiver/mqttreceiver"

func NewFactory() receiver.Factory {
	return mqttreceiver.NewFactoryWithOptions(
		mqttreceiver.WithAdditionalDecoders(mydecoder.NewFactory()),
	)
}
```

## Which to build on

- Build on `mqttcore` when the set must leave out default decoders for
  licensing, or for a minimal binary. Importing `mqttreceiver` links every
  default decoder, Sparkplug B and its EPL-2.0 code included, even when
  `WithDecoders` drops them.
- Build on `mqttreceiver` with `WithAdditionalDecoders` for the default
  decoders plus your own.

## The ocb manifest

List the wrapper in place of `mqttreceiver`. These fields are those of ocb
v0.167.0. A published module:

```yaml
receivers:
  - gomod: example.com/mymqtt v0.1.0
```

A local checkout, which ocb wires in with a `replace` directive:

```yaml
receivers:
  - gomod: example.com/mymqtt v0.1.0
    path: ../mymqtt
```

`path` is relative to the directory ocb runs in. Add `import` only when the
package is not at the root of its module, for example
`import: example.com/collector/mymqtt` with
`gomod: example.com/collector v0.1.0`. `name` is not needed: ocb renames
packages whose names clash.
