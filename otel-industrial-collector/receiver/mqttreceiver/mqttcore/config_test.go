// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package mqttcore

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/confmap"
	"go.opentelemetry.io/collector/confmap/confmaptest"
)

// validConfig is a valid config in the default mode, client, with the
// settings that mode requires.
func validConfig(mod func(*Config)) *Config {
	c := createDefaultConfig().(*Config)
	c.Client.Endpoint = "mqtt://broker:1883"
	c.Client.ClientID = "otelcol"
	c.Topics = []string{"plant/#"}
	if mod != nil {
		mod(c)
	}
	return c
}

func encodingID() string { return "json_log_encoding" }

func clientMode(c *Config) {
	c.Mode = ModeClient
	c.Client.Endpoint = "mqtt://broker:1883"
	c.Client.ClientID = "otelcol"
}

func TestValidate(t *testing.T) {
	cases := map[string]struct {
		cfg     *Config
		wantErr string
	}{
		"raw passthrough": {cfg: validConfig(nil)},
		"raw passthrough with a charset": {
			cfg: validConfig(func(c *Config) { c.Encoding = "nop" }),
		},
		"raw passthrough without topics": {
			cfg:     validConfig(func(c *Config) { c.Topics = nil }),
			wantErr: "topics",
		},
		"decoder without topics": {
			cfg: validConfig(func(c *Config) { c.Topics = nil; c.Decoder = &DecoderConfig{Type: "sparkplug_b"} }),
		},
		"unknown mode": {
			cfg:     validConfig(func(c *Config) { c.Mode = "bridge" }),
			wantErr: "mode",
		},
		"default mode without client endpoint": {
			cfg:     validConfig(func(c *Config) { c.Client.Endpoint = "" }),
			wantErr: "client.endpoint",
		},
		"default mode without client id": {
			cfg:     validConfig(func(c *Config) { c.Client.ClientID = "" }),
			wantErr: "client.client_id",
		},
		"empty mode without client endpoint": {
			cfg:     validConfig(func(c *Config) { c.Mode = ""; c.Client.Endpoint = "" }),
			wantErr: "client.endpoint",
		},
		"empty mode without client id": {
			cfg:     validConfig(func(c *Config) { c.Mode = ""; c.Client.ClientID = "" }),
			wantErr: "client.client_id",
		},
		"empty mode with client settings": {
			cfg: validConfig(func(c *Config) { c.Mode = "" }),
		},
		"broker mode without client settings": {
			cfg: validConfig(func(c *Config) {
				c.Mode = ModeBroker
				c.Client.Endpoint = ""
				c.Client.ClientID = ""
			}),
		},
		"client mode": {cfg: validConfig(clientMode)},
		"client mode without endpoint": {
			cfg:     validConfig(func(c *Config) { clientMode(c); c.Client.Endpoint = "" }),
			wantErr: "endpoint",
		},
		"client mode without client id": {
			cfg:     validConfig(func(c *Config) { clientMode(c); c.Client.ClientID = "" }),
			wantErr: "client_id",
		},
		"decoder and encoding": {
			cfg: validConfig(func(c *Config) {
				c.Decoder = &DecoderConfig{Type: "sparkplug_b"}
				c.Encoding = encodingID()
				c.Topics = []string{"a/#"}
			}),
			wantErr: "both",
		},
		"encoding without topics": {
			cfg:     validConfig(func(c *Config) { c.Encoding = encodingID(); c.Topics = nil }),
			wantErr: "topics",
		},
		"encoding with topics": {
			cfg: validConfig(func(c *Config) { c.Encoding = encodingID(); c.Topics = []string{"plant/#"} }),
		},
		"shared group with stateful decoder": {
			cfg: validConfig(func(c *Config) {
				clientMode(c)
				c.Client.SharedGroup = "otel"
				c.Decoder = &DecoderConfig{Type: "sparkplug_b"}
			}),
			wantErr: "shared_group",
		},
		"shared group with raw passthrough": {
			cfg: validConfig(func(c *Config) { clientMode(c); c.Client.SharedGroup = "otel" }),
		},
		"shared group with encoding": {
			cfg: validConfig(func(c *Config) {
				clientMode(c)
				c.Client.SharedGroup = "otel"
				c.Encoding = encodingID()
				c.Topics = []string{"plant/#"}
			}),
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			err := confmap.Validate(tc.cfg)
			if tc.wantErr == "" {
				assert.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.wantErr)
		})
	}
}

func TestLoadConfig(t *testing.T) {
	cm, err := confmaptest.LoadConf(filepath.Join("testdata", "config.yaml"))
	require.NoError(t, err)

	sub, err := cm.Sub("mqtt/client")
	require.NoError(t, err)
	cfg := createDefaultConfig().(*Config)
	require.NoError(t, sub.Unmarshal(cfg))
	require.NoError(t, confmap.Validate(cfg))
	assert.Equal(t, ModeClient, cfg.Mode)
	assert.Equal(t, "tls://emqx.example.com:8883", cfg.Client.Endpoint)
	assert.Equal(t, "otelcol-1", cfg.Client.ClientID)
	assert.Equal(t, time.Hour, cfg.Client.SessionExpiry)
	assert.Equal(t, "otel", cfg.Client.SharedGroup)
	assert.Equal(t, []string{"plant/+/logs"}, cfg.Topics)
	assert.Equal(t, encodingID(), cfg.Encoding)

	sub, err = cm.Sub("mqtt/decoder")
	require.NoError(t, err)
	cfg = createDefaultConfig().(*Config)
	require.NoError(t, sub.Unmarshal(cfg))
	require.NoError(t, confmap.Validate(cfg))
	assert.Equal(t, ModeBroker, cfg.Mode)
	assert.Equal(t, "sparkplug_b", cfg.Decoder.Type)
	assert.Equal(t, "primary", cfg.Decoder.Config["host_id"])

	// With no mode set, the receiver is a client, and a client needs an
	// endpoint and a client ID.
	sub, err = cm.Sub("mqtt/default")
	require.NoError(t, err)
	cfg = createDefaultConfig().(*Config)
	require.NoError(t, sub.Unmarshal(cfg))
	assert.Equal(t, ModeClient, cfg.Mode)
	err = confmap.Validate(cfg)
	assert.ErrorContains(t, err, "client.endpoint is required")
	assert.ErrorContains(t, err, "mode: broker", "the error says how to run the embedded broker")

	// Settings of the Sparkplug-only receiver are rejected rather than
	// silently switching it to raw passthrough.
	sub, err = cm.Sub("mqtt/legacy")
	require.NoError(t, err)
	cfg = createDefaultConfig().(*Config)
	assert.ErrorContains(t, sub.Unmarshal(cfg), "self_hosted")
}

func TestDefaultConfig(t *testing.T) {
	cfg := createDefaultConfig().(*Config)
	assert.Equal(t, ModeClient, cfg.Mode)
	assert.Equal(t, time.Hour, cfg.Client.SessionExpiry)
	assert.Equal(t, 30*time.Second, cfg.Client.KeepAlive)
}
