// Package decoder defines stateful protocol decoders for MQTT payloads that
// cannot be written as stateless encoding extensions, such as Sparkplug B.
package decoder

import (
	"context"

	"go.opentelemetry.io/collector/consumer"
	"go.uber.org/zap"

	"github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/receiver/mqttreceiver/mqttcore/transport"
)

// Settings are passed to a decoder when it is created.
type Settings struct {
	Logger *zap.Logger
	// Metrics and Logs are the next consumers. Either may be nil when the
	// receiver is not in a pipeline for that signal.
	Metrics consumer.Metrics
	Logs    consumer.Logs
}

// Host lets a decoder publish, for example a Sparkplug STATE or Rebirth
// request.
type Host interface {
	Publish(ctx context.Context, topic string, payload []byte, retain bool) error
}

// Decoder turns MQTT messages into telemetry and may keep state between
// messages. Handle may be called concurrently.
type Decoder interface {
	Start(ctx context.Context, host Host) error
	Handle(ctx context.Context, msg transport.Message) error
	Shutdown(ctx context.Context) error
}

// LifecycleHandler is implemented by decoders that track MQTT client
// connections. Only the broker transport reports them.
type LifecycleHandler interface {
	ClientConnected(clientID string)
	ClientDisconnected(clientID string)
}

// Factory creates one kind of decoder.
type Factory interface {
	// Type is the name used in the receiver's decoder.type setting.
	Type() string
	CreateDefaultConfig() any
	// TopicFilters returns the filters used when the receiver sets no topics.
	TopicFilters(cfg any) []string
	Create(set Settings, cfg any) (Decoder, error)
}
