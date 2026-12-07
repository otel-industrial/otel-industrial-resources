package ethernetipreceiver

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/confmap"
	"go.opentelemetry.io/collector/confmap/confmaptest"

	"github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/industrialscraper"
	"github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/receiver/ethernetipreceiver/internal/metadata"
)

func TestConfigValidate(t *testing.T) {
	tests := []struct {
		name    string
		cfg     Config
		wantErr string
	}{
		{
			name:    "missing host",
			cfg:     Config{RequestTimeout: 5 * time.Second, Host: "", Tags: []string{"TagA"}},
			wantErr: "host must be specified",
		},
		{
			name:    "missing tags",
			cfg:     Config{RequestTimeout: 5 * time.Second, Host: "127.0.0.1", Tags: nil},
			wantErr: "at least one tag must be specified",
		},
		{
			name: "valid config",
			cfg:  Config{RequestTimeout: 5 * time.Second, Host: "127.0.0.1", Tags: []string{"TagA"}},
		},
		{
			name:    "port out of range",
			cfg:     Config{RequestTimeout: 5 * time.Second, Host: "127.0.0.1", Port: 70000, Tags: []string{"TagA"}},
			wantErr: "is not a valid TCP port",
		},
		{
			name: "valid config with unset port",
			cfg:  Config{RequestTimeout: 5 * time.Second, Host: "127.0.0.1", Port: 0, Tags: []string{"TagA"}},
		},
		{
			name:    "zero request_timeout",
			cfg:     Config{Host: "127.0.0.1", Tags: []string{"TagA"}},
			wantErr: "request_timeout must be a positive duration",
		},
		{
			name:    "negative request_timeout",
			cfg:     Config{RequestTimeout: -time.Second, Host: "127.0.0.1", Tags: []string{"TagA"}},
			wantErr: "request_timeout must be a positive duration",
		},
		{
			name: "valid config with non-default port",
			cfg:  Config{RequestTimeout: 5 * time.Second, Host: "127.0.0.1", Port: 44819, Tags: []string{"TagA"}},
		},
		// gologix splits a port out of the host, and Port then silently
		// replaces it, so a port in host is rejected.
		{
			name:    "host with a port",
			cfg:     Config{RequestTimeout: 5 * time.Second, Host: "192.168.1.10:44818", Tags: []string{"TagA"}},
			wantErr: `host "192.168.1.10:44818" must not include a port`,
		},
		{
			name:    "hostname with a port",
			cfg:     Config{RequestTimeout: 5 * time.Second, Host: "plc-line1:2222", Tags: []string{"TagA"}},
			wantErr: "must not include a port",
		},
		{
			name:    "bracketed IPv6 host with a port",
			cfg:     Config{RequestTimeout: 5 * time.Second, Host: "[fe80::1]:44818", Tags: []string{"TagA"}},
			wantErr: "must not include a port",
		},
		{
			name:    "host with an empty port",
			cfg:     Config{RequestTimeout: 5 * time.Second, Host: "192.168.1.10:", Tags: []string{"TagA"}},
			wantErr: "must not include a port",
		},
		{
			name: "valid config with an IPv6 host",
			cfg:  Config{RequestTimeout: 5 * time.Second, Host: "fe80::1", Tags: []string{"TagA"}},
		},
		{
			name: "valid config with a hostname",
			cfg:  Config{RequestTimeout: 5 * time.Second, Host: "plc-line1.example.internal", Tags: []string{"TagA"}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.cfg.Validate()
			if tt.wantErr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tt.wantErr)
			} else {
				assert.NoError(t, err)
			}
		})
	}
}

func TestLoadConfig(t *testing.T) {
	cm, err := confmaptest.LoadConf(filepath.Join("testdata", "config.yaml"))
	require.NoError(t, err)

	t.Run("defaults", func(t *testing.T) {
		cfg := loadConfig(t, cm, component.NewID(metadata.Type))

		assert.Equal(t, "192.168.1.10", cfg.Host)
		assert.Equal(t, []string{"temperature"}, cfg.Tags)
		assert.Equal(t, uint(44818), cfg.Port)
		assert.Empty(t, cfg.DeviceName)
		assert.Equal(t, 5*time.Second, cfg.RequestTimeout)
		assert.Equal(t, industrialscraper.DefaultBackOffConfig(), cfg.ReconnectOnFailure)
		assert.Equal(t, time.Duration(0), cfg.Timeout)
		assert.Equal(t, time.Minute, cfg.CollectionInterval)
		assert.Equal(t, time.Second, cfg.InitialDelay)
		assert.True(t, cfg.Metrics.EthernetipDeviceUp.Enabled)
		assert.True(t, cfg.Metrics.EthernetipTagValue.Enabled)
		assert.True(t, cfg.ResourceAttributes.EthernetipDeviceName.Enabled)
	})

	t.Run("all_settings", func(t *testing.T) {
		cfg := loadConfig(t, cm, component.NewIDWithName(metadata.Type, "all_settings"))

		assert.Equal(t, "plc-line1.example.internal", cfg.Host)
		assert.Equal(t, uint(44818), cfg.Port)
		assert.Equal(t, "line1-plc", cfg.DeviceName)
		assert.Equal(t, []string{"temperature", "pumpstatus", "flow_rate"}, cfg.Tags)
		assert.Equal(t, 2*time.Second, cfg.RequestTimeout)
		assert.Equal(t, 15*time.Second, cfg.ReconnectOnFailure.InitialInterval)
		assert.Equal(t, 2*time.Minute, cfg.ReconnectOnFailure.MaxInterval)
		assert.Equal(t, 10*time.Minute, cfg.ReconnectOnFailure.MaxElapsedTime)
		assert.Equal(t, 20*time.Second, cfg.Timeout)
		assert.Equal(t, 30*time.Second, cfg.CollectionInterval)
		assert.Equal(t, 5*time.Second, cfg.InitialDelay)
		assert.True(t, cfg.Metrics.EthernetipTagValue.Enabled)
		assert.False(t, cfg.ResourceAttributes.EthernetipDeviceName.Enabled)
	})
}

// loadConfig unmarshals the named receiver section of cm over the factory
// defaults and checks that the result passes Validate.
func loadConfig(t *testing.T, cm *confmap.Conf, id component.ID) *Config {
	t.Helper()

	cfg := NewFactory().CreateDefaultConfig().(*Config)
	sub, err := cm.Sub(id.String())
	require.NoError(t, err)
	require.NoError(t, sub.Unmarshal(cfg))
	require.NoError(t, cfg.Validate())
	return cfg
}
