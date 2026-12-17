// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

// Package mqttcore is the MQTT receiver without any decoders. A distribution
// picks the decoders it builds in with NewFactoryWithOptions.
package mqttcore

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/config/confignet"
	"go.opentelemetry.io/collector/confmap"
	"go.opentelemetry.io/collector/consumer"
	"go.opentelemetry.io/collector/receiver"

	"github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/receiver/mqttreceiver/mqttcore/decoder"
)

const (
	typeStr             = "mqtt"
	scopeName           = "github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/receiver/mqttreceiver"
	defaultBindEndpoint = "localhost:1883"
	defaultTransport    = "tcp"
)

// FactoryOption configures the decoders a factory offers.
type FactoryOption func(*factory)

// WithDecoders registers decoder factories. mqttcore has no default
// decoders, so the factory offers only the decoders registered. When the same
// type is registered more than once, the last registration wins.
//
// The mqttreceiver package has the default decoders, and its own WithDecoders
// and WithAdditionalDecoders options to change them.
func WithDecoders(factories ...decoder.Factory) FactoryOption {
	return func(f *factory) {
		f.register(factories)
	}
}

// WithAdditionalDecoders registers decoder factories, the same as
// WithDecoders, since mqttcore has no default decoders to add to.
func WithAdditionalDecoders(factories ...decoder.Factory) FactoryOption {
	return WithDecoders(factories...)
}

type factory struct {
	decoders map[string]decoder.Factory
}

func (f *factory) register(factories []decoder.Factory) {
	for _, d := range factories {
		f.decoders[d.Type()] = d
	}
}

// NewFactory creates a factory for the MQTT receiver with no decoders.
func NewFactory() receiver.Factory {
	return NewFactoryWithOptions()
}

// NewFactoryWithOptions creates a factory for the MQTT receiver with only the
// decoders the options register.
func NewFactoryWithOptions(options ...FactoryOption) receiver.Factory {
	f := &factory{decoders: map[string]decoder.Factory{}}
	for _, opt := range options {
		opt(f)
	}

	return receiver.NewFactory(
		component.MustNewType(typeStr),
		createDefaultConfig,
		receiver.WithMetrics(f.createMetricsReceiver, component.StabilityLevelAlpha),
		receiver.WithLogs(f.createLogsReceiver, component.StabilityLevelDevelopment),
	)
}

func createDefaultConfig() component.Config {
	return &Config{
		Mode: ModeClient,
		Broker: BrokerConfig{
			AddrConfig: confignet.AddrConfig{
				Endpoint:  defaultBindEndpoint,
				Transport: defaultTransport,
			},
		},
		Client: ClientConfig{
			SessionExpiry: time.Hour,
			KeepAlive:     30 * time.Second,
		},
	}
}

// receivers holds one receiver per config, shared by the logs and metrics
// pipelines so they use one broker or one subscription.
var receivers = struct {
	mu sync.Mutex
	m  map[*Config]*mqttReceiver
}{m: map[*Config]*mqttReceiver{}}

func (f *factory) getReceiver(set receiver.Settings, cfg *Config) (*mqttReceiver, error) {
	receivers.mu.Lock()
	defer receivers.mu.Unlock()
	r, ok := receivers.m[cfg]
	if !ok {
		var dec *resolvedDecoder
		if cfg.Decoder != nil {
			var err error
			if dec, err = f.resolveDecoder(cfg); err != nil {
				return nil, err
			}
		}
		r = newReceiver(set, cfg, dec, func() {
			receivers.mu.Lock()
			defer receivers.mu.Unlock()
			delete(receivers.m, cfg)
		})
		receivers.m[cfg] = r
	}
	return r, nil
}

// resolvedDecoder is a decoder factory with its unmarshaled, validated config.
type resolvedDecoder struct {
	factory decoder.Factory
	config  any
}

// resolveDecoder finds the configured decoder and builds its config.
func (f *factory) resolveDecoder(c *Config) (*resolvedDecoder, error) {
	dc := c.Decoder
	raw := dc.Config
	df, ok := f.decoders[dc.Type]
	if !ok {
		return nil, fmt.Errorf("unknown decoder type %q", dc.Type)
	}
	cfg := df.CreateDefaultConfig()
	if err := confmap.NewFromStringMap(raw).Unmarshal(cfg); err != nil {
		return nil, fmt.Errorf("decoder %q: %w", dc.Type, err)
	}
	if err := confmap.Validate(cfg); err != nil {
		return nil, fmt.Errorf("decoder %q: %w", dc.Type, err)
	}
	return &resolvedDecoder{factory: df, config: cfg}, nil
}

func (f *factory) createMetricsReceiver(
	_ context.Context,
	set receiver.Settings,
	cfg component.Config,
	next consumer.Metrics,
) (receiver.Metrics, error) {
	c := cfg.(*Config)
	if c.Decoder == nil {
		if charset, _, _ := c.payloadMode(); charset != nil {
			return nil, errors.New("raw passthrough produces logs only; set decoder or encoding to receive metrics")
		}
	}
	r, err := f.getReceiver(set, c)
	if err != nil {
		return nil, err
	}
	r.setMetrics(next)
	return r, nil
}

func (f *factory) createLogsReceiver(
	_ context.Context,
	set receiver.Settings,
	cfg component.Config,
	next consumer.Logs,
) (receiver.Logs, error) {
	r, err := f.getReceiver(set, cfg.(*Config))
	if err != nil {
		return nil, err
	}
	r.setLogs(next)
	return r, nil
}
