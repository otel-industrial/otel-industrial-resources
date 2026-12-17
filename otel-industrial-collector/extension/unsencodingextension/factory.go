// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

// Package unsencodingextension decodes Unified Namespace (UNS) messages: the
// MQTT topic carries the ISA-95 hierarchy and the payload is JSON.
package unsencodingextension

import (
	"context"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/extension"
)

const typeStr = "uns_encoding"

// Config configures the UNS encoding extension.
type Config struct {
	// Levels names the leading topic levels, in order. Each becomes the
	// resource attribute industrial.facility.<level>. The remaining levels
	// form the tag name.
	Levels []string `mapstructure:"levels"`
}

// NewFactory returns the UNS encoding extension factory.
func NewFactory() extension.Factory {
	return extension.NewFactory(
		component.MustNewType(typeStr),
		createDefaultConfig,
		createExtension,
		component.StabilityLevelDevelopment,
	)
}

func createDefaultConfig() component.Config {
	return &Config{Levels: []string{"enterprise", "site", "area", "line", "cell"}}
}

func createExtension(_ context.Context, _ extension.Settings, cfg component.Config) (extension.Extension, error) {
	return &unsExtension{config: cfg.(*Config)}, nil
}
