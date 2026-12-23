package sysfssensorsreceiver

import (
	"math"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/confmap"
	"go.opentelemetry.io/collector/confmap/confmaptest"

	"github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/receiver/sysfssensorsreceiver/internal/metadata"
)

func TestConfigValidate(t *testing.T) {
	tests := []struct {
		name    string
		mutate  func(*Config)
		wantErr string
	}{
		{
			name:   "defaults",
			mutate: func(*Config) {},
		},
		{
			name: "every valid option",
			mutate: func(c *Config) {
				c.IIO.SampleRate = 0
				c.Include = []Filter{{Subsystem: "iio", Device: "hts221*", Type: "*"}, {Subsystem: "hwmon"}, {}}
				c.Exclude = []Filter{{Device: "ucsi_[0-9]"}}
				c.Devices = []DeviceRule{
					{Match: Filter{Device: "a"}, Mode: "poll", SampleRate: 10000},
					{Match: Filter{Device: "b"}, Mode: "buffered", Statistics: []string{"min", "max", "mean", "rms", "peak_to_peak"}},
					{Match: Filter{Device: "c"}},
				}
			},
		},
		{
			name:   "hwmon only",
			mutate: func(c *Config) { c.IIO.Enabled = false },
		},
		{
			name:   "iio only",
			mutate: func(c *Config) { c.Hwmon.Enabled = false },
		},
		{
			name:    "empty root_path",
			mutate:  func(c *Config) { c.RootPath = "" },
			wantErr: "root_path: must not be empty",
		},
		{
			name:    "empty dev_path",
			mutate:  func(c *Config) { c.DevPath = "" },
			wantErr: "dev_path: must not be empty",
		},
		{
			name: "both subsystems disabled",
			mutate: func(c *Config) {
				c.Hwmon.Enabled = false
				c.IIO.Enabled = false
			},
			wantErr: "hwmon.enabled, iio.enabled: at least one subsystem must be enabled",
		},
		{
			name:    "negative iio sample rate",
			mutate:  func(c *Config) { c.IIO.SampleRate = -1 },
			wantErr: "iio.sample_rate: must be between 0 and 10000 Hz, got -1",
		},
		{
			name:    "iio sample rate above the maximum",
			mutate:  func(c *Config) { c.IIO.SampleRate = 10000.5 },
			wantErr: "iio.sample_rate: must be between 0 and 10000 Hz, got 10000.5",
		},
		{
			name:    "NaN iio sample rate",
			mutate:  func(c *Config) { c.IIO.SampleRate = math.NaN() },
			wantErr: "iio.sample_rate: must be a finite number, got NaN",
		},
		{
			name:    "infinite iio sample rate",
			mutate:  func(c *Config) { c.IIO.SampleRate = math.Inf(1) },
			wantErr: "iio.sample_rate: must be a finite number, got +Inf",
		},
		{
			name: "negative device sample rate",
			mutate: func(c *Config) {
				c.Devices = []DeviceRule{{}, {SampleRate: -5}}
			},
			wantErr: "devices[1].sample_rate: must be between 0 and 10000 Hz, got -5",
		},
		{
			name: "device sample rate above the maximum",
			mutate: func(c *Config) {
				c.Devices = []DeviceRule{{SampleRate: 20000}}
			},
			wantErr: "devices[0].sample_rate: must be between 0 and 10000 Hz, got 20000",
		},
		{
			name: "infinite device sample rate",
			mutate: func(c *Config) {
				c.Devices = []DeviceRule{{SampleRate: math.Inf(-1)}}
			},
			wantErr: "devices[0].sample_rate: must be a finite number, got -Inf",
		},
		{
			name:    "unknown include subsystem",
			mutate:  func(c *Config) { c.Include = []Filter{{Subsystem: "iio"}, {Subsystem: "thermal"}} },
			wantErr: `include[1].subsystem: unknown subsystem "thermal"; use "iio" or "hwmon"`,
		},
		{
			name:    "unknown exclude subsystem",
			mutate:  func(c *Config) { c.Exclude = []Filter{{Subsystem: "IIO"}} },
			wantErr: `exclude[0].subsystem: unknown subsystem "IIO"; use "iio" or "hwmon"`,
		},
		{
			name: "unknown device match subsystem",
			mutate: func(c *Config) {
				c.Devices = []DeviceRule{{}, {}, {Match: Filter{Subsystem: "power_supply"}}}
			},
			wantErr: `devices[2].match.subsystem: unknown subsystem "power_supply"; use "iio" or "hwmon"`,
		},
		{
			name:    "malformed include device glob",
			mutate:  func(c *Config) { c.Include = []Filter{{Device: "hts221["}} },
			wantErr: `include[0].device: malformed pattern "hts221["`,
		},
		{
			name:    "malformed exclude type glob",
			mutate:  func(c *Config) { c.Exclude = []Filter{{}, {Type: `temp\`}} },
			wantErr: `exclude[1].type: malformed pattern "temp\\"`,
		},
		{
			name: "malformed device match glob",
			mutate: func(c *Config) {
				c.Devices = []DeviceRule{{Match: Filter{Device: "[]a"}}}
			},
			wantErr: `devices[0].match.device: malformed pattern "[]a"`,
		},
		{
			name: "unknown mode",
			mutate: func(c *Config) {
				c.Devices = []DeviceRule{{}, {Mode: "interrupt"}}
			},
			wantErr: `devices[1].mode: unknown mode "interrupt"; use "poll" or "buffered"`,
		},
		{
			name: "unknown statistic",
			mutate: func(c *Config) {
				c.Devices = []DeviceRule{{}, {}, {Statistics: []string{"min", "avg"}}}
			},
			wantErr: `devices[2].statistics: unknown statistic "avg"`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := NewFactory().CreateDefaultConfig().(*Config)
			tt.mutate(cfg)
			err := cfg.Validate()
			if tt.wantErr == "" {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.wantErr)
		})
	}
}

func TestConfigValidateReportsEveryError(t *testing.T) {
	cfg := NewFactory().CreateDefaultConfig().(*Config)
	cfg.RootPath = ""
	cfg.Devices = []DeviceRule{{Mode: "fast", Statistics: []string{"median"}}}

	err := cfg.Validate()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "root_path: must not be empty")
	assert.Contains(t, err.Error(), `devices[0].mode: unknown mode "fast"`)
	assert.Contains(t, err.Error(), `devices[0].statistics: unknown statistic "median"`)
}

func TestLoadConfig(t *testing.T) {
	cm, err := confmaptest.LoadConf(filepath.Join("testdata", "config.yaml"))
	require.NoError(t, err)

	t.Run("defaults", func(t *testing.T) {
		cfg := loadConfig(t, cm, component.NewID(metadata.Type))
		assert.Equal(t, NewFactory().CreateDefaultConfig(), cfg)
		require.NoError(t, confmap.Validate(cfg))
	})

	t.Run("all_settings", func(t *testing.T) {
		cfg := loadConfig(t, cm, component.NewIDWithName(metadata.Type, "all_settings"))

		want := NewFactory().CreateDefaultConfig().(*Config)
		want.CollectionInterval = 30 * time.Second
		want.InitialDelay = 2 * time.Second
		want.RootPath = "/host/sys"
		want.DevPath = "/host/dev"
		want.Hwmon = HwmonConfig{Enabled: true}
		want.IIO = IIOConfig{Enabled: true, SampleRate: 20}
		want.Include = []Filter{
			{Subsystem: "iio", Device: "hts221*", Type: "*"},
			{Subsystem: "hwmon"},
		}
		want.Exclude = []Filter{{Subsystem: "hwmon", Device: "ucsi_*"}}
		want.Devices = []DeviceRule{
			{
				Match:      Filter{Device: "lsm9ds1_accel"},
				Mode:       "buffered",
				SampleRate: 400,
				Statistics: []string{"min", "max", "mean", "rms", "peak_to_peak"},
			},
			{
				Match:      Filter{Subsystem: "iio", Device: "lps25h*", Type: "pressure"},
				Mode:       "poll",
				Statistics: []string{"mean"},
			},
		}
		// The metrics config records which settings the user set in an
		// unexported field, so check it by value and compare the rest whole.
		assert.False(t, cfg.Metrics.IndustrialSensorSamples.Enabled)
		assert.True(t, cfg.Metrics.HwTemperature.Enabled, "unset metrics keep their default")
		want.MetricsBuilderConfig = cfg.MetricsBuilderConfig

		assert.Equal(t, want, cfg)
		require.NoError(t, confmap.Validate(cfg))
	})
}

func loadConfig(t *testing.T, cm *confmap.Conf, id component.ID) *Config {
	t.Helper()
	cfg := NewFactory().CreateDefaultConfig().(*Config)
	sub, err := cm.Sub(id.String())
	require.NoError(t, err)
	require.NoError(t, sub.Unmarshal(cfg))
	return cfg
}
