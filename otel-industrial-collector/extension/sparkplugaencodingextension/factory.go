// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

// Package sparkplugaencodingextension decodes Sparkplug A (Eclipse Kura
// payload) MQTT messages into metrics.
package sparkplugaencodingextension

import (
	"context"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/extension"
)

const typeStr = "sparkplug_a_encoding"

// Config configures the Sparkplug A encoding extension.
type Config struct{}

// NewFactory returns the Sparkplug A encoding extension factory.
func NewFactory() extension.Factory {
	return extension.NewFactory(
		component.MustNewType(typeStr),
		func() component.Config { return &Config{} },
		createExtension,
		component.StabilityLevelDevelopment,
	)
}

func createExtension(context.Context, extension.Settings, component.Config) (extension.Extension, error) {
	return &sparkplugAExtension{}, nil
}
