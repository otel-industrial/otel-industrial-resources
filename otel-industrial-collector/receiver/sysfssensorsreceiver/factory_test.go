package sysfssensorsreceiver

import (
	"context"
	"runtime"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/component/componenttest"
	"go.opentelemetry.io/collector/consumer/consumertest"
	"go.opentelemetry.io/collector/receiver/receivertest"

	"github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/receiver/sysfssensorsreceiver/internal/metadata"
)

func TestCreateDefaultConfig(t *testing.T) {
	cfg, ok := NewFactory().CreateDefaultConfig().(*Config)
	require.True(t, ok, "expected *Config")

	assert.Equal(t, 10*time.Second, cfg.CollectionInterval)
	assert.Equal(t, "/sys", cfg.RootPath)
	assert.Equal(t, "/dev", cfg.DevPath)
	assert.True(t, cfg.Hwmon.Enabled)
	assert.True(t, cfg.IIO.Enabled)
	assert.Equal(t, 10.0, cfg.IIO.SampleRate)
	assert.Empty(t, cfg.Include)
	assert.Empty(t, cfg.Exclude)
	assert.Empty(t, cfg.Devices)
	assert.Equal(t, metadata.NewDefaultMetricsBuilderConfig(), cfg.MetricsBuilderConfig)
	require.NoError(t, cfg.Validate())
}

func TestCreateMetricsReceiver(t *testing.T) {
	factory := NewFactory()
	cfg := factory.CreateDefaultConfig().(*Config)
	cfg.RootPath = t.TempDir()
	cfg.DevPath = t.TempDir()

	recv, err := factory.CreateMetrics(
		context.Background(),
		receivertest.NewNopSettings(metadata.Type),
		cfg,
		consumertest.NewNop(),
	)
	require.NoError(t, err)
	require.NotNil(t, recv)

	err = recv.Start(context.Background(), componenttest.NewNopHost())
	if runtime.GOOS != "linux" {
		require.EqualError(t, err, "sysfs sensors receiver requires Linux")
	} else {
		require.NoError(t, err)
	}
	require.NoError(t, recv.Shutdown(context.Background()))
}
