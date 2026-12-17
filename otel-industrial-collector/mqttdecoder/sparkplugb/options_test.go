// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package sparkplugb

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/pdata/pmetric"

	"github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/mqttdecoder/sparkplugb/sparkplug"
	sparkproto "github.com/otel-industrial/otel-industrial-resources/otel-industrial-collector/mqttdecoder/sparkplugb/sparkplug/proto"
)

// optoDevice publishes a BIRTH with the metric names an Opto 22 groov EPIC
// controller sends.
func optoDevice(t *testing.T, cfg *Config) pmetric.ResourceMetrics {
	t.Helper()
	var out pmetric.ResourceMetrics
	synctest.Test(t, func(t *testing.T) {
		sink := &metricsSink{}
		cfg.FlushInterval = time.Second
		d := newTestDecoder(t, cfg, sink, nil)
		require.NoError(t, d.Start(t.Context(), &hostRecorder{}))
		ctx := context.Background()
		now := uint64(time.Now().UnixMilli())
		require.NoError(t, d.Handle(ctx, msg(t, sparkplug.NewTopic("g", sparkplug.NBIRTH, "n", ""), &sparkproto.Payload{
			Timestamp: &now, Seq: u64(0),
			Metrics: []*sparkproto.Payload_Metric{
				{Name: str("bdSeq"), Timestamp: &now, Value: &sparkproto.Payload_Metric_IntValue{IntValue: 0}},
				{Name: str("Node Properties/Model"), Timestamp: &now, Value: &sparkproto.Payload_Metric_StringValue{StringValue: "EPIC"}},
			},
		})))
		require.NoError(t, d.Handle(ctx, msg(t, sparkplug.NewTopic("g", sparkplug.DBIRTH, "n", "dev"), &sparkproto.Payload{
			Timestamp: &now, Seq: u64(1),
			Metrics: []*sparkproto.Payload_Metric{
				{Name: str("OptoMMP/Modules/Channels/Temp"), Timestamp: &now, Value: &sparkproto.Payload_Metric_DoubleValue{DoubleValue: 20}},
				{Name: str("Device Properties/Tag Access Time Ms"), Timestamp: &now, Value: &sparkproto.Payload_Metric_IntValue{IntValue: 3}},
				{Name: str("Device Properties/Serial"), Timestamp: &now, Value: &sparkproto.Payload_Metric_StringValue{StringValue: "S1"}},
				{Name: str("Device Control/Rebirth"), Timestamp: &now, Value: &sparkproto.Payload_Metric_BooleanValue{BooleanValue: false}},
			},
		})))
		time.Sleep(time.Second)
		synctest.Wait()
		require.NoError(t, d.Shutdown(t.Context()))
		for _, md := range sink.all() {
			for i := 0; i < md.ResourceMetrics().Len(); i++ {
				rm := md.ResourceMetrics().At(i)
				if v, ok := rm.Resource().Attributes().Get("device_id"); ok && v.Str() == "dev" {
					out = pmetric.NewResourceMetrics()
					rm.CopyTo(out)
				}
			}
		}
	})
	require.NotEqual(t, pmetric.ResourceMetrics{}, out, "no device resource flushed")
	return out
}

func names(rm pmetric.ResourceMetrics) []string {
	var out []string
	ms := rm.ScopeMetrics().At(0).Metrics()
	for i := 0; i < ms.Len(); i++ {
		out = append(out, ms.At(i).Name())
	}
	return out
}

func defaultConfig() *Config { return NewFactory().CreateDefaultConfig().(*Config) }

func TestDefaultsAreGeneric(t *testing.T) {
	cfg := defaultConfig()
	assert.Equal(t, DefaultScopeName, cfg.ScopeName)
	assert.Empty(t, cfg.MetricNameTrimPrefix)
	assert.Empty(t, cfg.DenyMetrics)
	assert.Equal(t, "Node Properties/", cfg.NodePropertiesPrefix)
	assert.Equal(t, "Node Control/", cfg.NodeControlPrefix)
	assert.Equal(t, "Device Properties/", cfg.DevicePropertiesPrefix)
	assert.Equal(t, "Device Control/", cfg.DeviceControlPrefix)

	rm := optoDevice(t, cfg)
	assert.Equal(t, DefaultScopeName, rm.ScopeMetrics().At(0).Scope().Name())
	assert.Contains(t, names(rm), "optommp_modules_channels_temp", "no prefix is trimmed by default")
	attrs := rm.Resource().Attributes().AsRaw()
	assert.Contains(t, attrs, "tag_access_time_ms", "nothing is denied by default")
	assert.Equal(t, "S1", attrs["serial"])
	assert.Equal(t, "EPIC", attrs["model"])
	assert.NotContains(t, names(rm), "device control_rebirth")
}

func TestOptoSettings(t *testing.T) {
	cfg := defaultConfig()
	cfg.ScopeName = "OptoMMP/Modules/Channels"
	cfg.MetricNameTrimPrefix = "OptoMMP/Modules/Channels/"
	cfg.DenyMetrics = []string{"Device Properties/Tag Access Time Ms"}

	rm := optoDevice(t, cfg)
	assert.Equal(t, "OptoMMP/Modules/Channels", rm.ScopeMetrics().At(0).Scope().Name())
	assert.Contains(t, names(rm), "temp")
	assert.NotContains(t, rm.Resource().Attributes().AsRaw(), "tag_access_time_ms")
}

func TestCustomPropertyPrefixes(t *testing.T) {
	cfg := defaultConfig()
	cfg.DevicePropertiesPrefix = ""
	cfg.DeviceControlPrefix = ""

	rm := optoDevice(t, cfg)
	assert.NotContains(t, rm.Resource().Attributes().AsRaw(), "serial", "an empty prefix turns property handling off")
	assert.Contains(t, names(rm), "device control_rebirth")
}
