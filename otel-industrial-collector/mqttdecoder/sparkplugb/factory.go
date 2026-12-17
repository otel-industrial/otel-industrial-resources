// Package sparkplugb decodes Sparkplug B messages. It keeps the alias table
// from each BIRTH and the latest value of every metric, and exports a
// snapshot on a fixed interval.
package sparkplugb

import (
	"errors"
	"fmt"
	"time"

	"github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/mqttdecoder/sparkplugb/sparkplug"
	"github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/receiver/mqttreceiver/mqttcore/decoder"
)

// TypeStr is the decoder type used in the receiver's decoder.type setting.
const TypeStr = "sparkplug_b"

// Config configures the Sparkplug B decoder.
type Config struct {
	// HostID is the Primary Host Application ID. When set, the decoder
	// publishes a retained STATE/<host_id> ONLINE message on start.
	HostID string `mapstructure:"host_id"`
	// FlushInterval is how often the metric snapshot is exported.
	FlushInterval time.Duration `mapstructure:"flush_interval"`
	// Metrics, when set, limits exported device metrics to these names.
	Metrics []string `mapstructure:"metrics"`
	// ScopeName is the instrumentation scope of exported device metrics.
	ScopeName string `mapstructure:"scope_name"`
	// MetricNameTrimPrefix is removed from the start of device metric names.
	MetricNameTrimPrefix string `mapstructure:"metric_name_trim_prefix"`
	// DenyMetrics lists device metric names, as sent, that are dropped.
	DenyMetrics []string `mapstructure:"deny_metrics"`
	// NodePropertiesPrefix marks node metrics exported as resource attributes.
	NodePropertiesPrefix string `mapstructure:"node_properties_prefix"`
	// NodeControlPrefix marks node metrics that are dropped.
	NodeControlPrefix string `mapstructure:"node_control_prefix"`
	// DevicePropertiesPrefix marks device metrics exported as resource attributes.
	DevicePropertiesPrefix string `mapstructure:"device_properties_prefix"`
	// DeviceControlPrefix marks device metrics that are dropped.
	DeviceControlPrefix string `mapstructure:"device_control_prefix"`
}

type factory struct{}

// NewFactory returns the Sparkplug B decoder factory.
func NewFactory() decoder.Factory { return factory{} }

func (factory) Type() string { return TypeStr }

func (factory) CreateDefaultConfig() any {
	return &Config{
		FlushInterval:          30 * time.Second,
		ScopeName:              DefaultScopeName,
		NodePropertiesPrefix:   "Node Properties/",
		NodeControlPrefix:      "Node Control/",
		DevicePropertiesPrefix: "Device Properties/",
		DeviceControlPrefix:    "Device Control/",
	}
}

func (factory) TopicFilters(any) []string { return []string{sparkplug.BTopicPrefix + "/#"} }

func (factory) Create(set decoder.Settings, cfg any) (decoder.Decoder, error) {
	c, ok := cfg.(*Config)
	if !ok {
		return nil, fmt.Errorf("sparkplug_b: unexpected config type %T", cfg)
	}
	return newDecoder(set, *c), nil
}

// Validate checks the configuration.
func (c *Config) Validate() error {
	if c.FlushInterval <= 0 {
		return errors.New("flush_interval must be positive")
	}
	return nil
}

// DefaultScopeName is the instrumentation scope of exported device metrics
// unless scope_name is set.
const DefaultScopeName = "github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/receiver/mqttreceiver"
