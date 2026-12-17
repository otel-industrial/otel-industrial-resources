// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package mqttreceiver

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/confmap"
	"go.opentelemetry.io/collector/consumer/consumertest"
	"go.opentelemetry.io/collector/receiver/receivertest"
)

func TestNewFactoryType(t *testing.T) {
	assert.Equal(t, component.MustNewType("mqtt"), NewFactory().Type())
}

// Sparkplug B decoder settings are checked when the receiver is created, so
// creating it shows that the factory has the decoder.
func TestNewFactoryHasSparkplugB(t *testing.T) {
	f := NewFactory()
	cfg := f.CreateDefaultConfig()
	require.NoError(t, confmap.NewFromStringMap(map[string]any{
		"mode": "broker",
		"decoder": map[string]any{
			"type":   "sparkplug_b",
			"config": map[string]any{"host_id": "primary", "flush_interval": "5s"},
		},
	}).Unmarshal(cfg))
	require.NoError(t, cfg.(interface{ Validate() error }).Validate())

	_, err := f.CreateMetrics(context.Background(), receivertest.NewNopSettings(f.Type()), cfg, consumertest.NewNop())
	assert.NoError(t, err)

	// A new config, since the factory shares one receiver per config.
	cfg = f.CreateDefaultConfig()
	require.NoError(t, confmap.NewFromStringMap(map[string]any{
		"decoder": map[string]any{"type": "sparkplug_b", "config": map[string]any{"no_such_setting": true}},
	}).Unmarshal(cfg))
	_, err = f.CreateMetrics(context.Background(), receivertest.NewNopSettings(f.Type()), cfg, consumertest.NewNop())
	assert.ErrorContains(t, err, "no_such_setting", "the sparkplug_b decoder checks its own settings")
}
