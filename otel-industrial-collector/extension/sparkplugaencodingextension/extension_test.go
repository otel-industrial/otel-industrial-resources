// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package sparkplugaencodingextension

import (
	"context"
	"math"
	"testing"
	"time"

	"github.com/open-telemetry/opentelemetry-collector-contrib/extension/encoding"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/client"
	"go.opentelemetry.io/collector/extension/extensiontest"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/pmetric"
	"google.golang.org/protobuf/encoding/protowire"
)

// Kura payload wire format, written by hand so the tests do not depend on
// the decoder's own constants.
func kuraMetric(name string, typ uint64, enc func([]byte) []byte) []byte {
	var b []byte
	b = protowire.AppendTag(b, 1, protowire.BytesType)
	b = protowire.AppendString(b, name)
	b = protowire.AppendTag(b, 2, protowire.VarintType)
	b = protowire.AppendVarint(b, typ)
	if enc != nil {
		b = enc(b)
	}
	return b
}

func doubleMetric(name string, v float64) []byte {
	return kuraMetric(name, 0, func(b []byte) []byte {
		b = protowire.AppendTag(b, 3, protowire.Fixed64Type)
		return protowire.AppendFixed64(b, math.Float64bits(v))
	})
}

func floatMetric(name string, v float32) []byte {
	return kuraMetric(name, 1, func(b []byte) []byte {
		b = protowire.AppendTag(b, 4, protowire.Fixed32Type)
		return protowire.AppendFixed32(b, math.Float32bits(v))
	})
}

func longMetric(name string, v int64) []byte {
	return kuraMetric(name, 2, func(b []byte) []byte {
		b = protowire.AppendTag(b, 5, protowire.VarintType)
		return protowire.AppendVarint(b, uint64(v))
	})
}

func intMetric(name string, v int32) []byte {
	return kuraMetric(name, 3, func(b []byte) []byte {
		b = protowire.AppendTag(b, 6, protowire.VarintType)
		return protowire.AppendVarint(b, uint64(int64(v)))
	})
}

func boolMetric(name string, v bool) []byte {
	return kuraMetric(name, 4, func(b []byte) []byte {
		b = protowire.AppendTag(b, 7, protowire.VarintType)
		return protowire.AppendVarint(b, protowire.EncodeBool(v))
	})
}

func stringMetric(name, v string) []byte {
	return kuraMetric(name, 5, func(b []byte) []byte {
		b = protowire.AppendTag(b, 8, protowire.BytesType)
		return protowire.AppendString(b, v)
	})
}

func payload(tsMS int64, metrics ...[]byte) []byte {
	var b []byte
	if tsMS != 0 {
		b = protowire.AppendTag(b, 1, protowire.VarintType)
		b = protowire.AppendVarint(b, uint64(tsMS))
	}
	for _, m := range metrics {
		b = protowire.AppendTag(b, 5000, protowire.BytesType)
		b = protowire.AppendBytes(b, m)
	}
	b = protowire.AppendTag(b, 5001, protowire.BytesType)
	return protowire.AppendBytes(b, []byte("ignored body"))
}

func newExt(t *testing.T) *sparkplugAExtension {
	t.Helper()
	f := NewFactory()
	e, err := f.Create(context.Background(), extensiontest.NewNopSettings(f.Type()), f.CreateDefaultConfig())
	require.NoError(t, err)
	return e.(*sparkplugAExtension)
}

func md(topic string) encoding.MessageDecodeOption {
	return encoding.WithMessageMetadata(client.NewMetadata(map[string][]string{"mqtt.topic": {topic}}))
}

func byName(t *testing.T, m pmetric.Metrics) map[string]pmetric.NumberDataPoint {
	t.Helper()
	out := map[string]pmetric.NumberDataPoint{}
	for i := 0; i < m.ResourceMetrics().Len(); i++ {
		sms := m.ResourceMetrics().At(i).ScopeMetrics()
		for j := 0; j < sms.Len(); j++ {
			ms := sms.At(j).Metrics()
			for k := 0; k < ms.Len(); k++ {
				out[ms.At(k).Name()] = ms.At(k).Gauge().DataPoints().At(0)
			}
		}
	}
	return out
}

func TestImplementsDecoders(t *testing.T) {
	var e any = newExt(t)
	_, ok := e.(encoding.MetricsMessageDecoderExtension)
	assert.True(t, ok)
	_, ok = e.(interface {
		UnmarshalMetrics([]byte) (pmetric.Metrics, error)
	})
	assert.True(t, ok)
}

func TestDecodeDeviceData(t *testing.T) {
	p := payload(1700000000000,
		doubleMetric("temperature", 21.5),
		floatMetric("pressure", 1.5),
		longMetric("count", -7),
		intMetric("rpm", 1200),
		boolMetric("running", true),
		stringMetric("mode", "auto"),
	)
	m, err := newExt(t).DecodeMetrics(context.Background(), p, md("spAv1.0/plant1/DDATA/edge1/press4"))
	require.NoError(t, err)
	require.Equal(t, 1, m.ResourceMetrics().Len())
	assert.Equal(t, map[string]any{
		"group_id":    "plant1",
		"edgenode_id": "edge1",
		"device_id":   "press4",
	}, m.ResourceMetrics().At(0).Resource().Attributes().AsRaw())

	got := byName(t, m)
	assert.Len(t, got, 5, "string metrics are not exported")
	assert.InDelta(t, 21.5, got["temperature"].DoubleValue(), 1e-9)
	assert.InDelta(t, 1.5, got["pressure"].DoubleValue(), 1e-6)
	assert.Equal(t, int64(-7), got["count"].IntValue())
	assert.Equal(t, int64(1200), got["rpm"].IntValue())
	assert.Equal(t, int64(1), got["running"].IntValue())
	assert.Equal(t, pcommon.NewTimestampFromTime(time.UnixMilli(1700000000000)), got["temperature"].Timestamp())
}

func TestDecodeNodeBirth(t *testing.T) {
	m, err := newExt(t).DecodeMetrics(context.Background(), payload(0, doubleMetric("uptime", 3)), md("spAv1.0/plant1/NBIRTH/edge1"))
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"group_id": "plant1", "edgenode_id": "edge1"},
		m.ResourceMetrics().At(0).Resource().Attributes().AsRaw())
	assert.Contains(t, byName(t, m), "uptime")
}

func TestNonDataMessagesYieldNoMetrics(t *testing.T) {
	for _, typ := range []string{"NDEATH", "DDEATH", "NCMD", "DCMD"} {
		t.Run(typ, func(t *testing.T) {
			m, err := newExt(t).DecodeMetrics(context.Background(), payload(0, doubleMetric("x", 1)), md("spAv1.0/g/"+typ+"/n/d"))
			require.NoError(t, err)
			assert.Equal(t, 0, m.DataPointCount())
		})
	}
}

func TestUnmarshalMetricsWithoutTopic(t *testing.T) {
	m, err := newExt(t).UnmarshalMetrics(payload(0, doubleMetric("temperature", 2)))
	require.NoError(t, err)
	assert.Equal(t, 0, m.ResourceMetrics().At(0).Resource().Attributes().Len())
	assert.Contains(t, byName(t, m), "temperature")
}

func TestDecodeErrors(t *testing.T) {
	e := newExt(t)
	for name, tc := range map[string]struct {
		topic   string
		payload []byte
	}{
		"not sparkplug a topic": {"spBv1.0/g/DDATA/n/d", payload(0)},
		"short topic":           {"spAv1.0/g/DDATA", payload(0)},
		"unknown message type":  {"spAv1.0/g/XDATA/n", payload(0)},
		"truncated payload":     {"spAv1.0/g/DDATA/n/d", []byte{0x0a}},
		"metric without name":   {"spAv1.0/g/DDATA/n/d", payload(0, protowire.AppendVarint(protowire.AppendTag(nil, 2, protowire.VarintType), 0))},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := e.DecodeMetrics(context.Background(), tc.payload, md(tc.topic))
			assert.Error(t, err)
		})
	}
}
