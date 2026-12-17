// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package mqttsparkplugreceiver

import (
	"context"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/config/confignet"
	"go.opentelemetry.io/collector/consumer"
	"go.opentelemetry.io/collector/receiver"

	"github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/receiver/mqttsparkplugreceiver/internal/metadata"
)

const (
	defaultBindEndpoint = "localhost:1883"
	defaultTransport    = "tcp"
)

// NewFactory creates a factory for the sparkplug receiver.
func NewFactory() receiver.Factory {
	return receiver.NewFactory(
		metadata.Type,
		createDefaultConfig,
		receiver.WithMetrics(createMetricsReceiver, metadata.MetricsStability),
	)
}

func createDefaultConfig() component.Config {
	return &Config{
		Broker: BrokerConfig{
			AddrConfig: confignet.AddrConfig{
				Endpoint:  defaultBindEndpoint,
				Transport: defaultTransport,
			},
		},
	}
}

func createMetricsReceiver(
	_ context.Context,
	params receiver.Settings,
	cfg component.Config,
	consumer consumer.Metrics,
) (receiver.Metrics, error) {
	c := cfg.(*Config)
	err := c.validate()
	if err != nil {
		return nil, err
	}
	return New(params, *c, consumer)
}
