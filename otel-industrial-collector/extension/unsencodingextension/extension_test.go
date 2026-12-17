// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package unsencodingextension

import (
	"context"
	"testing"
	"time"

	"github.com/open-telemetry/opentelemetry-collector-contrib/extension/encoding"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/client"
	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/extension/extensiontest"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/pmetric"
)

func newExt(t *testing.T) *unsExtension {
	t.Helper()
	f := NewFactory()
	e, err := f.Create(context.Background(), extensiontest.NewNopSettings(f.Type()), f.CreateDefaultConfig())
	require.NoError(t, err)
	require.NoError(t, e.Start(context.Background(), nil))
	return e.(*unsExtension)
}

func md(topic string) encoding.MessageDecodeOption {
	return encoding.WithMessageMetadata(client.NewMetadata(map[string][]string{"mqtt.topic": {topic}}))
}

func gauge(t *testing.T, m pmetric.Metrics, name string) pmetric.NumberDataPoint {
	t.Helper()
	require.Equal(t, 1, m.ResourceMetrics().Len())
	ms := m.ResourceMetrics().At(0).ScopeMetrics().At(0).Metrics()
	for i := 0; i < ms.Len(); i++ {
		if ms.At(i).Name() == name {
			return ms.At(i).Gauge().DataPoints().At(0)
		}
	}
	t.Fatalf("metric %q not found", name)
	return pmetric.NumberDataPoint{}
}

func resourceAttrs(m pmetric.Metrics) map[string]any {
	return m.ResourceMetrics().At(0).Resource().Attributes().AsRaw()
}

func TestImplementsMessageDecoders(t *testing.T) {
	var e any = newExt(t)
	_, ok := e.(encoding.LogsMessageDecoderExtension)
	assert.True(t, ok)
	_, ok = e.(encoding.MetricsMessageDecoderExtension)
	assert.True(t, ok)
}

func TestScalarPayload(t *testing.T) {
	m, err := newExt(t).DecodeMetrics(context.Background(), []byte("21.5"), md("acme/detroit/press/line1/cell3/temperature"))
	require.NoError(t, err)
	assert.Equal(t, map[string]any{
		"industrial.facility.enterprise": "acme",
		"industrial.facility.site":       "detroit",
		"industrial.facility.area":       "press",
		"industrial.facility.line":       "line1",
		"industrial.facility.cell":       "cell3",
	}, resourceAttrs(m))
	assert.InDelta(t, 21.5, gauge(t, m, "temperature").DoubleValue(), 1e-9)
}

func TestValueObjectWithTimestamp(t *testing.T) {
	m, err := newExt(t).DecodeMetrics(context.Background(),
		[]byte(`{"value": 3, "timestamp_ms": 1700000000000}`),
		md("acme/detroit/press/line1/cell3/motor/current"))
	require.NoError(t, err)
	dp := gauge(t, m, "motor.current")
	assert.InDelta(t, 3.0, dp.DoubleValue(), 1e-9)
	assert.Equal(t, pcommon.NewTimestampFromTime(time.UnixMilli(1700000000000)), dp.Timestamp())
}

func TestObjectWithSeveralFields(t *testing.T) {
	m, err := newExt(t).DecodeMetrics(context.Background(),
		[]byte(`{"current": 3.2, "running": true, "mode": "auto"}`),
		md("acme/detroit/press/line1/cell3/motor"))
	require.NoError(t, err)
	assert.InDelta(t, 3.2, gauge(t, m, "motor.current").DoubleValue(), 1e-9)
	assert.InDelta(t, 1.0, gauge(t, m, "motor.running").DoubleValue(), 1e-9)
	ms := m.ResourceMetrics().At(0).ScopeMetrics().At(0).Metrics()
	assert.Equal(t, 2, ms.Len(), "string fields are not metrics")
}

func TestShortTopicFillsOnlyPresentLevels(t *testing.T) {
	m, err := newExt(t).DecodeMetrics(context.Background(), []byte("1"), md("acme/detroit/temperature"))
	require.NoError(t, err)
	assert.Equal(t, map[string]any{
		"industrial.facility.enterprise": "acme",
		"industrial.facility.site":       "detroit",
	}, resourceAttrs(m))
	gauge(t, m, "temperature")
}

func TestCustomLevels(t *testing.T) {
	f := NewFactory()
	cfg := f.CreateDefaultConfig().(*Config)
	cfg.Levels = []string{"site"}
	e, err := f.Create(context.Background(), extensiontest.NewNopSettings(f.Type()), cfg)
	require.NoError(t, err)
	m, err := e.(*unsExtension).DecodeMetrics(context.Background(), []byte("1"), md("detroit/line1/temp"))
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"industrial.facility.site": "detroit"}, resourceAttrs(m))
	gauge(t, m, "line1.temp")
}

func TestErrors(t *testing.T) {
	e := newExt(t)
	for name, tc := range map[string]struct{ topic, payload string }{
		"no topic":        {"", "1"},
		"no tag level":    {"acme/detroit/press/line1/cell3", "1"},
		"invalid json":    {"acme/detroit/press/line1/cell3/t", "{"},
		"string scalar":   {"acme/detroit/press/line1/cell3/t", `"hot"`},
		"bad timestamp":   {"acme/detroit/press/line1/cell3/t", `{"value": 1, "timestamp_ms": "x"}`},
		"non-numeric val": {"acme/detroit/press/line1/cell3/t", `{"value": "x"}`},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := e.DecodeMetrics(context.Background(), []byte(tc.payload), md(tc.topic))
			assert.Error(t, err)
		})
	}
}

func TestDecodeLogs(t *testing.T) {
	ld, err := newExt(t).DecodeLogs(context.Background(),
		[]byte(`{"event": "jam", "severity": "warn"}`),
		md("acme/detroit/press/line1/cell3/alarms"))
	require.NoError(t, err)
	rl := ld.ResourceLogs().At(0)
	assert.Equal(t, "line1", rl.Resource().Attributes().AsRaw()["industrial.facility.line"])
	lr := rl.ScopeLogs().At(0).LogRecords().At(0)
	assert.Equal(t, map[string]any{"event": "jam", "severity": "warn"}, lr.Body().Map().AsRaw())
	assert.Equal(t, "alarms", lr.Attributes().AsRaw()["uns.tag"])
}

func TestDecodeLogsTextPayload(t *testing.T) {
	ld, err := newExt(t).DecodeLogs(context.Background(), []byte("door opened"), md("acme/detroit/press/line1/cell3/events"))
	require.NoError(t, err)
	assert.Equal(t, "door opened", ld.ResourceLogs().At(0).ScopeLogs().At(0).LogRecords().At(0).Body().Str())
}

func TestDecodeLogsNeedsTopic(t *testing.T) {
	_, err := newExt(t).DecodeLogs(context.Background(), []byte("x"), md(""))
	assert.Error(t, err)
	_, err = newExt(t).DecodeLogs(context.Background(), []byte("x"))
	assert.Error(t, err)
}

func TestFactoryType(t *testing.T) {
	assert.Equal(t, component.MustNewType("uns_encoding"), NewFactory().Type())
}
