// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

// Package opcuapubsubencodingextension decodes OPC UA PubSub JSON messages
// (OPC 10000-14) into metrics and logs.
package opcuapubsubencodingextension

import (
	"context"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/extension"
)

const typeStr = "opcua_pubsub_json_encoding"

// Config configures the OPC UA PubSub JSON encoding extension.
type Config struct{}

// NewFactory returns the OPC UA PubSub JSON encoding extension factory.
func NewFactory() extension.Factory {
	return extension.NewFactory(
		component.MustNewType(typeStr),
		func() component.Config { return &Config{} },
		createExtension,
		component.StabilityLevelDevelopment,
	)
}

func createExtension(context.Context, extension.Settings, component.Config) (extension.Extension, error) {
	return &pubsubExtension{}, nil
}
