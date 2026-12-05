package bacnetreceiver

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/confmap"
	"go.opentelemetry.io/collector/confmap/confmaptest"

	"github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/receiver/bacnetreceiver/internal/metadata"
)

func TestLoadConfig(t *testing.T) {
	cm, err := confmaptest.LoadConf(filepath.Join("testdata", "config.yaml"))
	require.NoError(t, err)

	cfg := createDefaultConfig().(*Config)
	sub, err := cm.Sub(component.NewID(metadata.Type).String())
	require.NoError(t, err)
	require.NoError(t, sub.Unmarshal(cfg))
	require.NoError(t, confmap.Validate(cfg))

	assert.Equal(t, "192.168.1.20:47808", cfg.Endpoint)
	assert.Equal(t, uint32(1234), cfg.DeviceInstance)
	assert.Equal(t, "ahu-1", cfg.DeviceName)
	assert.Equal(t, 30*time.Second, cfg.CollectionInterval)
	assert.Equal(t, 3, cfg.RPMTimeoutsBeforeFallback)
	assert.Equal(t, []ObjectConfig{
		{Type: "analog-input", Instance: 1, Name: "supply_temp"},
		{Type: "binary-value", Instance: 3},
	}, cfg.Objects)
}

func TestValidate(t *testing.T) {
	valid := func() *Config {
		cfg := createDefaultConfig().(*Config)
		cfg.Endpoint = "192.168.1.20:47808"
		cfg.DeviceInstance = 1234
		cfg.Objects = []ObjectConfig{{Type: "analog-input", Instance: 1}}
		return cfg
	}
	tests := []struct {
		name    string
		mutate  func(*Config)
		wantErr string
	}{
		{name: "valid", mutate: func(*Config) {}},
		{name: "default port", mutate: func(c *Config) { c.Endpoint = "192.168.1.20" }},
		{name: "missing endpoint", mutate: func(c *Config) { c.Endpoint = "" }, wantErr: "endpoint must be specified"},
		{name: "IPv6 literal", mutate: func(c *Config) { c.Endpoint = "[::1]:47808" }, wantErr: "IPv4"},
		{name: "bad port", mutate: func(c *Config) { c.Endpoint = "host:99999" }, wantErr: "endpoint"},
		{name: "device instance too large", mutate: func(c *Config) { c.DeviceInstance = 4194303 }, wantErr: "device_instance"},
		{name: "no objects", mutate: func(c *Config) { c.Objects = nil }, wantErr: "at least one object"},
		{name: "unsupported type", mutate: func(c *Config) { c.Objects[0].Type = "trend-log" }, wantErr: `unsupported type "trend-log"`},
		{name: "object instance too large", mutate: func(c *Config) { c.Objects[0].Instance = 4194303 }, wantErr: "instance"},
		{name: "duplicate object", mutate: func(c *Config) {
			c.Objects = append(c.Objects, ObjectConfig{Type: "analog-input", Instance: 1})
		}, wantErr: "duplicate"},
		{name: "zero request timeout", mutate: func(c *Config) { c.RequestTimeout = 0 }, wantErr: "request_timeout"},
		{name: "negative rpm timeout limit", mutate: func(c *Config) { c.RPMTimeoutsBeforeFallback = -1 }, wantErr: "rpm_timeouts_before_fallback"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := valid()
			tt.mutate(cfg)
			err := cfg.Validate()
			if tt.wantErr == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorContains(t, err, tt.wantErr)
		})
	}
}

func TestAddressDefaultsPort(t *testing.T) {
	cfg := createDefaultConfig().(*Config)
	cfg.Endpoint = "10.0.0.5"
	assert.Equal(t, "10.0.0.5:47808", cfg.address())
	cfg.Endpoint = "10.0.0.5:47809"
	assert.Equal(t, "10.0.0.5:47809", cfg.address())
}
